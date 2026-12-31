// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

// ErrInvalidQuery is returned when a query fails input validation before any
// metadata or partition scan begins.
var ErrInvalidQuery = model.ErrInvalidQuery

// QueryMetricDistribution merges persisted DDSketch blobs across the requested
// inclusive window per canonical label group and projects each group's adaptive
// bins into ascending numeric intervals.
func (s *Store) QueryMetricDistribution(
	ctx context.Context,
	query model.MetricDistributionQuery,
) (*model.MetricDistributionResult, error) {
	metricName := strings.TrimSpace(query.Name)
	if metricName == "" {
		return nil, fmt.Errorf("%w: metric name is required", ErrInvalidQuery)
	}
	if query.Top < 0 {
		return nil, fmt.Errorf("%w: top must be non-negative", ErrInvalidQuery)
	}
	for key := range query.Where {
		if strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("%w: where filter key must not be empty", ErrInvalidQuery)
		}
	}
	groupBy, err := normalizeDistributionGroupBy(query.GroupBy)
	if err != nil {
		return nil, err
	}

	now := s.currentTimeUTC()
	to := query.To.UTC()
	from := query.From.UTC()
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-time.Hour)
	}
	if to.Before(from) {
		return nil, fmt.Errorf(
			"%w: query window is reversed (from=%s, to=%s)",
			ErrInvalidQuery, from.Format(time.RFC3339Nano), to.Format(time.RFC3339Nano),
		)
	}

	if maxWindow := s.cfg.MaxQueryWindow; maxWindow > 0 && to.Sub(from) > maxWindow {
		return nil, fmt.Errorf(
			"%w: requested range %s exceeds the maximum query window of %s",
			ErrQueryBudgetExceeded, to.Sub(from).Round(time.Second), maxWindow,
		)
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}

	if query.Step != 0 {
		if query.Step < 0 || query.Step%minMetricStep != 0 {
			return nil, fmt.Errorf("%w: step must be a positive duration divisible by 10s", ErrInvalidQuery)
		}
		if from.Year() < 0 || to.Year() > 9999 {
			return nil, fmt.Errorf("%w: distribution time range must fit RFC3339", ErrInvalidQuery)
		}
	}

	explicitStep := query.Step > 0
	routeStep := query.Step
	if !explicitStep {
		routeStep = defaultStepForRange(to.Sub(from))
	}
	selection, err := s.routeMetricQuery(ctx, now, from, to, routeStep, explicitStep, false)
	if err != nil {
		return nil, err
	}

	grid, err := newDistributionGrid(from, to, query.Step, s.cfg.MaxQueryPoints)
	if err != nil {
		return nil, err
	}

	result := &model.MetricDistributionResult{
		StepSeconds: int64(query.Step / time.Second),
		Name:        metricName,
		From:        from,
		To:          to,
		Resolution:  selection.Resolution.Duration(),
		CoveredFrom: selection.CoveredFrom,
		Partial:     selection.Partial,
		Series:      []model.MetricDistributionSeries{},
	}

	matched, seriesByID, err := s.matchMetricSeries(ctx, query.Project, metricName, query.Where)
	if err != nil {
		return nil, err
	}
	if len(matched) == 0 {
		return result, nil
	}

	partitions, err := s.metricPartitionsForSelection(selection.Resolution, from, to)
	if err != nil {
		return nil, err
	}
	if len(partitions.keys) == 0 {
		return result, nil
	}

	toSec := to.Unix()
	maxPoints := s.cfg.MaxQueryPoints
	if grid != nil {
		maxPoints = grid.limit
	}
	seriesIDs := matchedSeriesIDs(matched)

	// Group identity is resolved once per matched series rather than once per
	// scanned bucket row, and one scratch sketch decodes every row; a group
	// clones it when it first needs a sketch.
	groupings := buildSeriesGroupings(matched, groupBy)
	rowScratch := sketch.New()

	type distributionGroup struct {
		key           string
		metricType    model.MetricType
		unit          string
		labels        map[string]string
		expectedCount int64
		sketch        *sketch.DDSketch
	}

	groups := make(map[string]*distributionGroup)

	for _, partKey := range partitions.keys {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}

		err := partitions.open(partKey, func(db *sql.DB) error {
			table, bucketSec, tableErr := resolveMetricScanTable(ctx, db, selection.Resolution)
			if tableErr != nil {
				return tableErr
			}

			queryFromSec := distributionSliceStart(from.Unix(), bucketSec)
			b := sq.Select("series_id, bucket_ts, count, sketch").
				From(table).
				Where(sq.Eq{"series_id": seriesIDs}).
				Where("bucket_ts >= ?", queryFromSec).
				Where("bucket_ts <= ?", toSec)
			if grid != nil {
				// Stream in primary-key order so enforcing the scan limit does not
				// require SQLite to sort the entire matching range first.
				b = b.OrderBy("series_id ASC, bucket_ts ASC").Limit(uint64(grid.rowsLeft + 1))
			} else {
				b = b.OrderBy("bucket_ts ASC, series_id ASC")
			}
			rows, queryErr := queryRows(ctx, db, b)
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()

			scanned := 0
			for rows.Next() {
				scanned++
				if scanned%queryCancellationCheckRows == 0 {
					if ctxErr := ctx.Err(); ctxErr != nil {
						return ctxErr
					}
				}

				var (
					seriesID   int64
					bucketTS   int64
					count      int64
					sketchBlob []byte
				)
				if scanErr := rows.Scan(&seriesID, &bucketTS, &count, &sketchBlob); scanErr != nil {
					return scanErr
				}
				if count <= 0 {
					return fmt.Errorf(
						"metric distribution bucket in %s (series_id=%d, bucket_ts=%d): non-positive count %d",
						table, seriesID, bucketTS, count,
					)
				}

				meta, ok := seriesByID[seriesID]
				if !ok {
					continue
				}

				grouping := groupings[seriesID]
				groupKey, labels := grouping.key, grouping.labels
				group, exists := groups[groupKey]
				if !exists {
					// Every non-empty group contributes at least 1 series header
					// and 1 projected bin, so stop the scan immediately once even
					// that lower bound exceeds MaxQueryPoints.
					if maxPoints > 0 && (len(groups)+1)*2 > maxPoints {
						return errQueryPointBudget
					}
					group = &distributionGroup{
						key:        groupKey,
						metricType: meta.metricType,
						unit:       meta.unit,
						labels:     labels,
					}
					groups[groupKey] = group
				} else if group.metricType != meta.metricType || group.unit != meta.unit {
					return fmt.Errorf(
						"metric distribution group %q mixes incompatible metadata: (%s, %q) vs (%s, %q)",
						groupKey, group.metricType, group.unit, meta.metricType, meta.unit,
					)
				}

				if len(sketchBlob) == 0 {
					return fmt.Errorf(
						"metric distribution bucket in %s (series_id=%d, bucket_ts=%d, count=%d): missing sketch bytes",
						table, seriesID, bucketTS, count,
					)
				}

				decoded := rowScratch
				if unmarshalErr := decoded.UnmarshalBinary(sketchBlob); unmarshalErr != nil {
					return fmt.Errorf(
						"metric distribution bucket in %s (series_id=%d, bucket_ts=%d): decode sketch: %w",
						table, seriesID, bucketTS, unmarshalErr,
					)
				}
				if decoded.Count() <= 0 {
					return fmt.Errorf(
						"metric distribution bucket in %s (series_id=%d, bucket_ts=%d, count=%d): empty sketch payload",
						table, seriesID, bucketTS, count,
					)
				}
				if decoded.Count() != count {
					return fmt.Errorf(
						"metric distribution bucket in %s (series_id=%d, bucket_ts=%d): sketch count %d does not match bucket count %d",
						table, seriesID, bucketTS, decoded.Count(), count,
					)
				}

				if count > math.MaxInt64-group.expectedCount {
					return fmt.Errorf("metric distribution group %q: sample count overflow", groupKey)
				}
				group.expectedCount += count
				if grid != nil {
					if err := grid.add(groupKey, bucketTS, decoded, len(sketchBlob)); err != nil {
						return err
					}
				}
				if group.sketch == nil {
					// The scratch sketch is reused by the next row, so the
					// group takes a copy rather than a reference.
					group.sketch = decoded.Clone()
				} else {
					group.sketch.Merge(decoded)
				}
			}
			return rows.Err()
		})
		if err != nil {
			if errors.Is(err, errQueryPointBudget) {
				return nil, fmt.Errorf(
					"%w: distribution result exceeds the maximum of %d points; narrow the filters or reduce 'group_by'",
					ErrQueryBudgetExceeded, maxPoints,
				)
			}
			return nil, fmt.Errorf("query metric distribution %s %q: %w", partitions.kind, partKey, err)
		}
	}

	if len(groups) == 0 {
		return result, nil
	}

	groupKeys := make([]string, 0, len(groups))
	for groupKey := range groups {
		groupKeys = append(groupKeys, groupKey)
	}
	slices.Sort(groupKeys)

	type rankedSeries struct {
		key string
		res model.MetricDistributionSeries
	}
	ranked := make([]rankedSeries, 0, len(groupKeys))
	projectedPoints := 0

	for _, groupKey := range groupKeys {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}

		group := groups[groupKey]
		if group.sketch == nil {
			return nil, fmt.Errorf("metric distribution group %q: missing merged sketch", groupKey)
		}

		// Use the merged observations directly. Projected bins lose precision
		// and partition quartiles cannot be combined into a window quartile.
		p25 := group.sketch.Quantile(0.25)
		p50 := group.sketch.Quantile(0.50)
		p75 := group.sketch.Quantile(0.75)
		dist, distErr := group.sketch.Distribution()
		if distErr != nil {
			return nil, fmt.Errorf("project metric distribution for group %q: %w", groupKey, distErr)
		}
		if dist.Count != group.expectedCount || dist.Count != group.sketch.Count() {
			return nil, fmt.Errorf(
				"metric distribution group %q: projected count %d differs from merged count %d",
				groupKey, dist.Count, group.expectedCount,
			)
		}

		// Charge 1 series header plus every projected bin against MaxQueryPoints.
		projectedPoints += 1 + len(dist.Bins)
		if maxPoints > 0 && projectedPoints > maxPoints {
			return nil, fmt.Errorf(
				"%w: distribution result exceeds the maximum of %d points; narrow the filters or reduce 'group_by'",
				ErrQueryBudgetExceeded, maxPoints,
			)
		}

		buckets := make([]model.MetricDistributionBucket, 0, len(dist.Bins))
		var bucketCountSum int64
		for _, bin := range dist.Bins {
			bucketCountSum += bin.Count
			buckets = append(buckets, model.MetricDistributionBucket{
				Lower: bin.Lower,
				Upper: bin.Upper,
				Count: bin.Count,
			})
		}
		if bucketCountSum != dist.Count {
			return nil, fmt.Errorf(
				"metric distribution group %q: bucket count sum %d differs from sketch count %d",
				groupKey, bucketCountSum, dist.Count,
			)
		}

		var labelsOut map[string]string
		if len(group.labels) > 0 {
			labelsOut = maps.Clone(group.labels)
		}

		ranked = append(ranked, rankedSeries{
			key: group.key,
			res: model.MetricDistributionSeries{
				Type:             group.metricType,
				Unit:             group.unit,
				Labels:           labelsOut,
				Count:            dist.Count,
				Min:              dist.Min,
				Max:              dist.Max,
				P25:              &p25,
				P50:              &p50,
				P75:              &p75,
				RelativeAccuracy: dist.RelativeAccuracy,
				Buckets:          buckets,
			},
		})
	}

	topLimit := min(query.Top, maxMetricQueryTop)
	if topLimit > 0 {
		slices.SortFunc(ranked, func(left, right rankedSeries) int {
			if left.res.Count != right.res.Count {
				if left.res.Count > right.res.Count {
					return -1
				}
				return 1
			}
			return strings.Compare(left.key, right.key)
		})
		if len(ranked) > topLimit {
			ranked = ranked[:topLimit]
		}
	}

	result.Series = make([]model.MetricDistributionSeries, 0, len(ranked))
	for i, item := range ranked {
		result.Series = append(result.Series, item.res)
		groupKeys[i] = item.key
	}
	if grid != nil {
		if err := grid.project(ctx, result, projectedPoints, groupKeys[:len(ranked)]); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func normalizeDistributionGroupBy(groupBy []string) ([]string, error) {
	if len(groupBy) == 0 {
		return nil, nil
	}
	normalized := make([]string, 0, len(groupBy))
	for _, raw := range groupBy {
		dim := strings.TrimSpace(raw)
		if dim == "" {
			return nil, fmt.Errorf("%w: group_by dimension must not be empty", ErrInvalidQuery)
		}
		normalized = append(normalized, dim)
	}
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}
