// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

const (
	// queryCancellationCheckRows is how often a partition scan checks whether
	// its request context has been cancelled.
	queryCancellationCheckRows = 512

	// maxMetricQueryTop caps the requested series count. Ranking happens after
	// all scanning and aggregation, so a huge Top buys nothing but response
	// size.
	maxMetricQueryTop = 1000
)

// ListMetricNames returns distinct metric names, types, units, series counts, and known attribute values.
func (s *Store) ListMetricNames(ctx context.Context, project string) ([]model.MetricNameInfo, error) {
	projectID := s.resolveProjectID(project)
	seriesList, err := s.seriesMetaMatching(ctx, projectID, "", nil)
	if err != nil {
		return nil, err
	}

	type groupKey struct {
		projectID  string
		name       string
		metricType model.MetricType
		unit       string
	}
	type aggInfo struct {
		info    model.MetricNameInfo
		attrSet map[string]map[string]struct{}
	}

	grouped := make(map[groupKey]*aggInfo)
	addAttr := func(target *aggInfo, key, value string) {
		if value == "" {
			return
		}
		vals, ok := target.attrSet[key]
		if !ok {
			vals = make(map[string]struct{})
			target.attrSet[key] = vals
		}
		vals[value] = struct{}{}
	}

	for _, meta := range seriesList {
		key := groupKey{
			projectID:  meta.projectID,
			name:       meta.name,
			metricType: meta.metricType,
			unit:       meta.unit,
		}
		entry, ok := grouped[key]
		if !ok {
			entry = &aggInfo{
				info: model.MetricNameInfo{
					ProjectID: meta.projectID,
					Name:      meta.name,
					Type:      meta.metricType,
					Unit:      meta.unit,
					Origin:    config.MetricOriginForName(meta.name),
				},
				attrSet: make(map[string]map[string]struct{}),
			}
			grouped[key] = entry
		}
		entry.info.Series++
		addAttr(entry, "service", meta.service)
		addAttr(entry, "server_id", meta.serverID)
		addAttr(entry, "environment", meta.environment)
		addAttr(entry, "release", meta.release)
		for attrKey, attrVal := range meta.attrs {
			addAttr(entry, attrKey, attrVal)
		}
	}

	result := make([]model.MetricNameInfo, 0, len(grouped))
	for _, entry := range grouped {
		if len(entry.attrSet) > 0 {
			entry.info.Attributes = make(map[string][]string, len(entry.attrSet))
			for attrKey, vals := range entry.attrSet {
				sorted := make([]string, 0, len(vals))
				for val := range vals {
					sorted = append(sorted, val)
				}
				slices.Sort(sorted)
				entry.info.Attributes[attrKey] = sorted
			}
		}
		result = append(result, entry.info)
	}

	slices.SortFunc(result, func(left, right model.MetricNameInfo) int {
		if left.ProjectID != right.ProjectID {
			return strings.Compare(left.ProjectID, right.ProjectID)
		}
		if left.Name != right.Name {
			return strings.Compare(left.Name, right.Name)
		}
		return strings.Compare(string(left.Type), string(right.Type))
	})
	return result, nil
}

// QueryMetrics executes a cross-partition time-series metric query, merging 10s/1m buckets
// and DDSketches across the requested step and group_by dimensions.
// errQueryPointBudget unwinds the partition scan the moment the point budget is
// reached. It is internal: the caller translates it into ErrQueryBudgetExceeded
// with the limit named, so the scan loop does not have to format a message.
var errQueryPointBudget = errors.New("query point budget reached")

func (s *Store) QueryMetrics(ctx context.Context, query model.MetricQuery) (*model.MetricQueryResult, error) {
	return s.queryMetrics(ctx, query, model.QueryOptions{})
}

func (s *Store) queryMetrics(ctx context.Context, query model.MetricQuery, opts model.QueryOptions) (*model.MetricQueryResult, error) {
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
		from, to = to, from
	}

	// The requested window is bounded before any series, routing, or partition
	// work, so an arbitrarily wide range costs nothing to refuse.
	if maxWindow := s.cfg.MaxQueryWindow; maxWindow > 0 && to.Sub(from) > maxWindow {
		return nil, fmt.Errorf(
			"%w: requested range %s exceeds the maximum query window of %s",
			ErrQueryBudgetExceeded, to.Sub(from).Round(time.Second), maxWindow,
		)
	}
	if err := opts.Budget.CheckWindow(from, to); err != nil {
		return nil, err
	}

	effectiveTo := to
	emptyExclusiveWindow := false
	if opts.ExclusiveTo {
		if !to.After(from) {
			emptyExclusiveWindow = true
		} else {
			effectiveTo = to.Add(-time.Nanosecond)
		}
	}

	explicitStep := query.Step > 0 && !query.ImplicitStep
	requestedStep := query.Step
	if requestedStep <= 0 {
		requestedStep = defaultStepForRange(to.Sub(from))
	}

	// Select a single serving resolution above the scan loop and before the
	// bucket-count budget check so explicit untileable steps return
	// ErrResolutionUnavailable and omitted steps promote together with
	// resolution.
	selection, err := s.routeMetricQuery(ctx, now, from, effectiveTo, requestedStep, explicitStep, query.RawOnly)
	if err != nil {
		return nil, err
	}
	windowDur := to.Sub(from)
	if opts.StrictBucketBounds && windowDur > 0 {
		resDur := selection.Resolution.Duration()
		if resDur > 0 && windowDur%resDur != 0 {
			return nil, &model.ResolutionUnavailableError{
				From:              from,
				To:                to,
				RequestedStep:     requestedStep,
				MinStep:           alignUpStep(windowDur, resDur),
				ServingResolution: selection.Resolution.Name,
			}
		}
	}
	step := max(selection.PromotedStep, minMetricStep)
	stepSec := int64(step / time.Second)

	result := &model.MetricQueryResult{
		Name:        query.Name,
		From:        from,
		To:          to,
		Step:        step,
		Resolution:  selection.Resolution.Duration(),
		CoveredFrom: selection.CoveredFrom,
		Partial:     selection.Partial,
		Series:      []model.MetricSeriesResult{},
	}
	if emptyExclusiveWindow {
		return result, nil
	}

	// A single series cannot exceed the point budget on its own, so an absurd
	// range-over-step combination is refused before any partition is opened.
	bucketsInRange := int64(effectiveTo.Sub(from)/step) + 1
	effectiveMaxPoints := s.cfg.MaxQueryPoints
	if opts.Budget != nil {
		if budgetMax := opts.Budget.Limits().MaxPoints; budgetMax > 0 && (effectiveMaxPoints <= 0 || budgetMax < effectiveMaxPoints) {
			effectiveMaxPoints = budgetMax
		}
	}
	if effectiveMaxPoints > 0 && bucketsInRange > int64(effectiveMaxPoints) {
		return nil, fmt.Errorf(
			"%w: %d time buckets exceeds the maximum of %d points; widen 'step' or narrow the range",
			ErrQueryBudgetExceeded, bucketsInRange, effectiveMaxPoints,
		)
	}

	aggs := normalizeAggregations(query.Aggregations)

	matched, seriesByID, err := s.matchMetricSeries(ctx, query.Project, query.Name, query.Where)
	if err != nil {
		return nil, err
	}
	if len(matched) == 0 {
		return result, nil
	}
	if err := opts.Budget.ChargeMatchedSeries(len(matched)); err != nil {
		return nil, err
	}

	partitions, err := s.metricPartitionsForSelection(selection.Resolution, from, effectiveTo)
	if err != nil {
		return nil, err
	}
	if len(partitions.keys) == 0 {
		return result, nil
	}

	toSec := to.Unix()

	type bucketAgg struct {
		count      int64
		sum        float64
		min        float64
		max        float64
		last       float64
		lastBucket int64
		sketch     *sketch.DDSketch
	}
	type seriesGroup struct {
		key        string
		metricType model.MetricType
		unit       string
		labels     map[string]string
		buckets    map[int64]*bucketAgg
		summary    *bucketAgg
	}

	mergeInto := func(dst *bucketAgg, count int64, sum, minVal, maxVal, lastVal float64, rawBucketTS int64, sk *sketch.DDSketch) {
		if dst.count == 0 {
			dst.count = count
			dst.sum = sum
			dst.min = minVal
			dst.max = maxVal
			dst.last = lastVal
			dst.lastBucket = rawBucketTS
			if sk != nil {
				dst.sketch = sk.Clone()
			}
			return
		}
		dst.count += count
		dst.sum += sum
		if minVal < dst.min {
			dst.min = minVal
		}
		if maxVal > dst.max {
			dst.max = maxVal
		}
		if rawBucketTS >= dst.lastBucket {
			dst.last = lastVal
			dst.lastBucket = rawBucketTS
		}
		if sk != nil {
			if dst.sketch == nil {
				dst.sketch = sk.Clone()
			} else {
				dst.sketch.Merge(sk)
			}
		}
	}

	groups := make(map[string]*seriesGroup)

	// A series' group key and labels depend only on its metadata, so they are
	// resolved once per matched series instead of once per scanned bucket row.
	// A query with no group_by builds no table at all and the scan's lookups
	// simply miss, which is the empty key and nil labels it wants anyway.
	groupings := buildSeriesGroupings(matched, query.GroupBy)

	// Charged as points are materialized during the scan below, so a query that
	// would blow the budget stops partway instead of completing the work first.
	maxPoints := s.cfg.MaxQueryPoints
	materializedPoints := 0

	seriesIDs := matchedSeriesIDs(matched)

	// One scratch sketch decodes every stored row of the scan. mergeInto clones
	// it the first time a bucket needs a sketch and merges into the bucket's own
	// sketch after that, so the scratch is read and never retained.
	rowScratch := sketch.New()

	for _, partKey := range partitions.keys {
		err := partitions.open(partKey, func(db *sql.DB) error {
			table, bucketSec, tableErr := resolveMetricScanTable(ctx, db, selection.Resolution)
			if tableErr != nil {
				return tableErr
			}
			if opts.StrictBucketBounds && windowDur > 0 {
				bucketDur := time.Duration(bucketSec) * time.Second
				if bucketDur > 0 && windowDur%bucketDur != 0 {
					return &model.ResolutionUnavailableError{
						From:              from,
						To:                to,
						RequestedStep:     requestedStep,
						MinStep:           alignUpStep(windowDur, bucketDur),
						ServingResolution: selection.Resolution.Name,
					}
				}
			}

			queryFromSec := floorToSeconds(from.Unix(), bucketSec)
			queryToSec := toSec
			if opts.StrictBucketBounds {
				queryFromSec = ceilTimeToSeconds(from, bucketSec)
				if opts.ExclusiveTo {
					queryToSec = ceilTimeToSeconds(to, bucketSec)
				}
			} else if opts.ExclusiveTo {
				queryToSec = floorToSeconds(to.Unix(), bucketSec)
			}

			b := sq.Select("series_id, bucket_ts, count, sum, min, max, last, sketch").
				From(table).
				Where(sq.Eq{"series_id": seriesIDs}).
				Where("bucket_ts >= ?", queryFromSec)
			if opts.ExclusiveTo {
				b = b.Where("bucket_ts < ?", queryToSec)
			} else {
				b = b.Where("bucket_ts <= ?", queryToSec)
			}
			rows, queryErr := queryRows(ctx, db, b.OrderBy("bucket_ts ASC"))
			if queryErr != nil {
				return queryErr
			}
			defer func() { _ = rows.Close() }()

			scanned := 0
			for rows.Next() {
				// Cancellation is checked periodically so an abandoned request
				// stops its partition work promptly instead of running to
				// completion on the server.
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
					sumVal     float64
					minVal     float64
					maxVal     float64
					lastVal    float64
					sketchBlob []byte
				)
				if scanErr := rows.Scan(&seriesID, &bucketTS, &count, &sumVal, &minVal, &maxVal, &lastVal, &sketchBlob); scanErr != nil {
					return scanErr
				}
				if count <= 0 {
					continue
				}

				meta, ok := seriesByID[seriesID]
				if !ok {
					continue
				}

				var rowSketch *sketch.DDSketch
				if len(sketchBlob) > 0 {
					if unmarshalErr := rowScratch.UnmarshalBinary(sketchBlob); unmarshalErr == nil {
						rowSketch = rowScratch
					}
				}

				grouping := groupings[seriesID]
				groupKey, labels := grouping.key, grouping.labels
				group, exists := groups[groupKey]
				if !exists {
					group = &seriesGroup{
						key:        groupKey,
						metricType: meta.metricType,
						unit:       meta.unit,
						labels:     labels,
						buckets:    make(map[int64]*bucketAgg),
						summary:    &bucketAgg{},
					}
					groups[groupKey] = group
				}

				alignedTS := (bucketTS / stepSec) * stepSec
				bucket, ok := group.buckets[alignedTS]
				if !ok {
					// The budget is charged as each point is materialized, not
					// after the scan completes: a grouped query over many series
					// allocates one bucket per group and aligned timestamp, so
					// counting afterwards would mean the memory the budget
					// exists to bound has already been committed.
					materializedPoints++
					if maxPoints > 0 && materializedPoints > maxPoints {
						return errQueryPointBudget
					}
					if budgetErr := opts.Budget.ChargePoints(1); budgetErr != nil {
						return budgetErr
					}
					bucket = &bucketAgg{}
					group.buckets[alignedTS] = bucket
				}

				mergeInto(bucket, count, sumVal, minVal, maxVal, lastVal, bucketTS, rowSketch)
				mergeInto(group.summary, count, sumVal, minVal, maxVal, lastVal, bucketTS, rowSketch)
			}
			return rows.Err()
		})
		if err != nil {
			if errors.Is(err, errQueryPointBudget) {
				return nil, fmt.Errorf(
					"%w: result exceeds the maximum of %d points; widen 'step', narrow the range, or set 'top'",
					ErrQueryBudgetExceeded, maxPoints,
				)
			}
			if errors.Is(err, ErrQueryBudgetExceeded) || errors.Is(err, model.ErrResolutionUnavailable) {
				return nil, err
			}
			return nil, fmt.Errorf("query metrics %s %q: %w", partitions.kind, partKey, err)
		}
	}

	windowSeconds := to.Sub(from).Seconds()
	if windowSeconds < step.Seconds() {
		windowSeconds = step.Seconds()
	}

	type rankedSeries struct {
		key   string
		score float64
		res   model.MetricSeriesResult
	}
	ranked := make([]rankedSeries, 0, len(groups))
	primaryAgg := aggs[0]

	for _, group := range groups {
		timestamps := make([]int64, 0, len(group.buckets))
		for ts := range group.buckets {
			timestamps = append(timestamps, ts)
		}
		slices.Sort(timestamps)

		points := make([]model.MetricPoint, 0, len(timestamps))
		for _, ts := range timestamps {
			bucket := group.buckets[ts]
			values := evaluateAggregations(aggs, bucket.count, bucket.sum, bucket.min, bucket.max, bucket.last, bucket.sketch, step.Seconds())
			points = append(points, model.MetricPoint{
				Timestamp: time.Unix(ts, 0).UTC(),
				Values:    values,
				Count:     bucket.count,
			})
		}

		summaryValues := evaluateAggregations(aggs, group.summary.count, group.summary.sum, group.summary.min, group.summary.max, group.summary.last, group.summary.sketch, windowSeconds)

		var labelsOut map[string]string
		if len(group.labels) > 0 {
			labelsOut = maps.Clone(group.labels)
		}

		ranked = append(ranked, rankedSeries{
			key:   group.key,
			score: summaryValues[primaryAgg],
			res: model.MetricSeriesResult{
				Name:    query.Name,
				Type:    group.metricType,
				Unit:    group.unit,
				Labels:  labelsOut,
				Points:  points,
				Summary: summaryValues,
			},
		})
	}

	topLimit := min(query.Top, maxMetricQueryTop)
	if topLimit > 0 {
		slices.SortFunc(ranked, func(left, right rankedSeries) int {
			if left.score != right.score {
				if left.score > right.score {
					return -1
				}
				return 1
			}
			return strings.Compare(left.key, right.key)
		})
		if len(ranked) > topLimit {
			ranked = ranked[:topLimit]
		}
	} else {
		slices.SortFunc(ranked, func(left, right rankedSeries) int {
			return strings.Compare(left.key, right.key)
		})
	}

	result.Series = make([]model.MetricSeriesResult, 0, len(ranked))
	for _, item := range ranked {
		result.Series = append(result.Series, item.res)
	}
	return result, nil
}

func (s *Store) matchMetricSeries(
	ctx context.Context,
	project string,
	metricName string,
	where map[string]string,
) ([]*seriesMeta, map[int64]*seriesMeta, error) {
	projectID := s.resolveProjectID(project)
	matched, err := s.seriesMetaMatching(ctx, projectID, metricName, where)
	if err != nil {
		return nil, nil, err
	}
	if len(matched) == 0 {
		return nil, nil, nil
	}

	seriesByID := make(map[int64]*seriesMeta, len(matched))
	for _, meta := range matched {
		seriesByID[meta.id] = meta
	}
	if maxSeries := s.cfg.MaxQueryMatchedSeries; maxSeries > 0 && len(matched) > maxSeries {
		return nil, nil, fmt.Errorf(
			"%w: %d matched series exceeds the maximum of %d; add 'where' filters to narrow the query",
			ErrQueryBudgetExceeded, len(matched), maxSeries,
		)
	}
	return matched, seriesByID, nil
}

// seriesMetaMatching returns the series metadata matching projectID,
// metricName, and where. A live store answers from its in-memory cache, which
// metric_series' insert-only lifecycle keeps authoritative. An archive store
// has no such cache and reads the snapshot table embedded in the partition.
func (s *Store) seriesMetaMatching(
	ctx context.Context,
	projectID string,
	metricName string,
	where map[string]string,
) ([]*seriesMeta, error) {
	if !s.archiveMode {
		return s.cachedSeriesMatching(projectID, metricName, where), nil
	}

	allSeries, err := s.loadSeriesMeta(ctx, projectID, metricName)
	if err != nil {
		return nil, err
	}
	matched := make([]*seriesMeta, 0, len(allSeries))
	for _, meta := range allSeries {
		if matchesWhere(meta, where) {
			matched = append(matched, meta)
		}
	}
	return matched, nil
}

// seriesGrouping is the group identity one series contributes to, resolved
// before a scan begins. The labels map is shared by every row of that series
// and is cloned before it leaves the query, so no caller can mutate it.
type seriesGrouping struct {
	key    string
	labels map[string]string
}

// buildSeriesGroupings resolves the group identity of every matched series.
// It returns nil when the query does not group, because the zero grouping is
// then the right answer for every series.
func buildSeriesGroupings(matched []*seriesMeta, groupBy []string) map[int64]seriesGrouping {
	if len(groupBy) == 0 {
		return nil
	}
	groupings := make(map[int64]seriesGrouping, len(matched))
	for _, meta := range matched {
		key, labels := buildGroupLabels(meta, groupBy)
		groupings[meta.id] = seriesGrouping{key: key, labels: labels}
	}
	return groupings
}

func matchedSeriesIDs(matched []*seriesMeta) []int64 {
	ids := make([]int64, len(matched))
	for i, meta := range matched {
		ids[i] = meta.id
	}
	return ids
}

func (s *Store) loadSeriesMeta(ctx context.Context, projectID, metricName string) ([]*seriesMeta, error) {
	querySeries := func(db *sql.DB) ([]*seriesMeta, error) {
		b := sq.Select(`series_id, project_id, name, metric_type, unit, service, server_id, environment, release, attrs_canonical`).
			From("metric_series")

		if projectID != "" {
			b = b.Where("project_id = ?", projectID)
		}
		if metricName != "" {
			b = b.Where("name = ?", metricName)
		}
		rows, err := queryRows(ctx, db, b)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()

		var list []*seriesMeta
		for rows.Next() {
			var (
				meta       seriesMeta
				metricType string
			)
			if err := rows.Scan(
				&meta.id, &meta.projectID, &meta.name, &metricType, &meta.unit,
				&meta.service, &meta.serverID, &meta.environment, &meta.release, &meta.attrsCanonical,
			); err != nil {
				return nil, err
			}
			meta.metricType = model.MetricType(metricType)
			meta.attrs = parseCanonicalSeriesAttrs(meta.attrsCanonical)
			list = append(list, &meta)
		}
		return list, rows.Err()
	}

	if s.archiveMode {
		var list []*seriesMeta
		err := s.withReadPartition(s.archiveDay, func(db *sql.DB) error {
			var tableName string
			if checkErr := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='metric_series'`).Scan(&tableName); checkErr != nil {
				return nil // Archive without embedded metric_series snapshot.
			}
			var qErr error
			list, qErr = querySeries(db)
			return qErr
		})
		return list, err
	}

	return querySeries(s.metaReadDB)
}

func seriesAttrValue(meta *seriesMeta, key string) (string, bool) {
	switch key {
	case "project":
		return meta.projectID, meta.projectID != ""
	case "project_id":
		if meta.projectID == config.SelfTelemetryProjectID {
			if val, ok := meta.attrs["project_id"]; ok && val != "" {
				return val, true
			}
		}
		return meta.projectID, meta.projectID != ""
	case "service":
		return meta.service, meta.service != ""
	case "server_id":
		return meta.serverID, meta.serverID != ""
	case "env", "environment":
		return meta.environment, meta.environment != ""
	case "release":
		return meta.release, meta.release != ""
	default:
		val, ok := meta.attrs[key]
		return val, ok
	}
}

func matchesWhere(meta *seriesMeta, where map[string]string) bool {
	for key, expected := range where {
		actual, ok := seriesAttrValue(meta, key)
		if !ok || actual != expected {
			return false
		}
	}
	return true
}

func buildGroupLabels(meta *seriesMeta, groupBy []string) (string, map[string]string) {
	if len(groupBy) == 0 {
		return "", nil
	}
	sortedDims := slices.Clone(groupBy)
	slices.Sort(sortedDims)
	labels := make(map[string]string, len(sortedDims))
	var builder strings.Builder
	for index, dim := range sortedDims {
		val, _ := seriesAttrValue(meta, dim)
		labels[dim] = val
		if index > 0 {
			builder.WriteByte('\x00')
		}
		builder.WriteString(dim)
		builder.WriteByte('=')
		builder.WriteString(val)
	}
	return builder.String(), labels
}

func defaultStepForRange(dur time.Duration) time.Duration {
	switch {
	case dur <= 15*time.Minute:
		return 10 * time.Second
	case dur <= 6*time.Hour:
		return time.Minute
	case dur <= 24*time.Hour:
		return 5 * time.Minute
	case dur <= sevenDays:
		return time.Hour
	case dur <= ninetyDays:
		return time.Hour
	default:
		return oneDayDuration
	}
}

func normalizeAggregations(aggs []string) []string {
	if len(aggs) == 0 {
		return []string{"avg"}
	}
	out := make([]string, 0, len(aggs))
	seen := make(map[string]struct{}, len(aggs))
	for _, raw := range aggs {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if len(out) == 0 {
		return []string{"avg"}
	}
	return out
}

func evaluateAggregations(
	aggs []string,
	count int64,
	sum, minVal, maxVal, lastVal float64,
	sk *sketch.DDSketch,
	stepSeconds float64,
) map[string]float64 {
	values := make(map[string]float64, len(aggs))
	avgVal := 0.0
	if count > 0 {
		avgVal = sum / float64(count)
	}
	quantileOrAvg := func(q float64) float64 {
		if sk != nil && sk.Count() > 0 {
			return sk.Quantile(q)
		}
		return avgVal
	}

	for _, agg := range aggs {
		switch agg {
		case "avg":
			values[agg] = avgVal
		case "sum":
			values[agg] = sum
		case "min":
			values[agg] = minVal
		case "max":
			values[agg] = maxVal
		case "last":
			values[agg] = lastVal
		case "count":
			values[agg] = float64(count)
		case "rate":
			if stepSeconds > 0 {
				values[agg] = sum / stepSeconds
			} else {
				values[agg] = 0
			}
		case "p50":
			values[agg] = quantileOrAvg(0.50)
		case "p90":
			values[agg] = quantileOrAvg(0.90)
		case "p95":
			values[agg] = quantileOrAvg(0.95)
		case "p99":
			values[agg] = quantileOrAvg(0.99)
		}
	}
	return values
}
