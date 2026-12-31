// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"time"

	sq "github.com/Masterminds/squirrel"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

type coarseBucketActionKind int

const (
	coarseActionDelete coarseBucketActionKind = iota + 1
	coarseActionRebuild
	coarseActionDestroyUnrebuildable
)

type coarseBucketAction struct {
	kind     coarseBucketActionKind
	seriesID int64
	bucketTS int64
	rebuilt  metricBucketRow
}

type coarsePeriodPlan struct {
	resolution         config.MetricResolution
	periodKey          string
	unboundedDelete    bool
	deletedCount       int64
	rebuiltCount       int64
	unrebuildableCount int64
	sketchDecodeFails  int64
	actions            []coarseBucketAction
}

func (p coarsePeriodPlan) hasChanges() bool {
	return p.deletedCount > 0 || p.rebuiltCount > 0 || p.unrebuildableCount > 0
}

// floorToResolution floors a Unix timestamp in seconds to the start of the
// containing bucket of width seconds (handling negative timestamps cleanly).
func floorToResolution(ts, seconds int64) int64 {
	if seconds <= 0 {
		return ts
	}
	if ts >= 0 {
		return (ts / seconds) * seconds
	}
	return ((ts - (seconds - 1)) / seconds) * seconds
}

// coveredDaysForCoarseBucket returns every UTC calendar day (YYYY-MM-DD, sorted
// ascending) overlapped by the half-open coarse bucket interval
// [bucketTS, bucketTS + resolutionSeconds).
func coveredDaysForCoarseBucket(bucketTS, resolutionSeconds int64) []string {
	if resolutionSeconds <= 0 {
		return nil
	}
	startUTC := time.Unix(bucketTS, 0).UTC()
	cursor := time.Date(startUTC.Year(), startUTC.Month(), startUTC.Day(), 0, 0, 0, 0, time.UTC)
	endExclusive := time.Unix(bucketTS+resolutionSeconds, 0).UTC()

	var days []string
	for cursor.Before(endExclusive) {
		days = append(days, cursor.Format(dayLayout))
		cursor = cursor.AddDate(0, 0, 1)
	}
	return days
}

// coarseBucketFullyCovered reports whether every possible 10-second source
// bucket inside [bucketTS, bucketTS + resolutionSeconds) falls within the
// inclusive delete window [fromSec, toSec].
func coarseBucketFullyCovered(
	bucketTS, resolutionSeconds int64,
	hasFrom bool, fromSec int64,
	hasTo bool, toSec int64,
) bool {
	if !hasFrom && !hasTo {
		return true
	}
	coversStart := !hasFrom || fromSec <= bucketTS
	coversEnd := !hasTo || toSec >= bucketTS+resolutionSeconds-10
	return coversStart && coversEnd
}

func float64Equal(a, b float64) bool {
	return a == b || (math.IsNaN(a) && math.IsNaN(b))
}

func coarseBucketRowEquals(existing rollupdb.MetricBucket, rebuilt metricBucketRow) bool {
	return existing.Count == rebuilt.count &&
		float64Equal(existing.Sum, rebuilt.sum) &&
		float64Equal(existing.Min, rebuilt.min) &&
		float64Equal(existing.Max, rebuilt.max) &&
		float64Equal(existing.Last, rebuilt.last) &&
		bytes.Equal(existing.Sketch, rebuilt.sketchBlob)
}

func (s *Store) coarsePeriodsInRange(
	res config.MetricResolution,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) ([]string, error) {
	periods, err := s.listRollupPeriods(res.Name)
	if err != nil {
		return nil, err
	}
	if !hasFrom && !hasTo {
		return periods, nil
	}
	matched := make([]string, 0, len(periods))
	for _, periodKey := range periods {
		start, end, ok := parseRollupPeriodBounds(res.PartitionPeriod, periodKey)
		if !ok {
			continue
		}
		if hasFrom && end.Unix() <= fromSec {
			continue
		}
		if hasTo && start.Unix() > toSec {
			continue
		}
		matched = append(matched, periodKey)
	}
	return matched, nil
}

func listAffectedCoarseBuckets(
	ctx context.Context,
	db *sql.DB,
	seriesIDs []int64,
	fromTS int64,
	toTS int64,
) ([]rollupdb.MetricBucket, error) {
	queries := rollupdb.New(db)
	var affected []rollupdb.MetricBucket
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		rows, err := queries.ListAffectedCoarseBuckets(ctx, rollupdb.ListAffectedCoarseBucketsParams{
			FromTs:    fromTS,
			ToTs:      toTS,
			SeriesIds: chunk,
		})
		if err != nil {
			return nil, err
		}
		affected = append(affected, rows...)
	}
	return affected, nil
}

func countCoarseBucketsInRange(
	ctx context.Context,
	db *sql.DB,
	seriesIDs []int64,
	fromTS int64,
	toTS int64,
) (int64, error) {
	queries := rollupdb.New(db)
	var total int64
	for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
		chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
		count, err := queries.CountCoarseBucketsInRange(ctx, rollupdb.CountCoarseBucketsInRangeParams{
			FromTs:    fromTS,
			ToTs:      toTS,
			SeriesIds: chunk,
		})
		if err != nil {
			return 0, err
		}
		total += count
	}
	return total, nil
}

// projectSurvivingMinuteBucket projects the post-delete 1-minute bucket for
// (seriesID, minuteTS) from surviving 10-second rows outside [fromSec, toSec],
// matching reconcile1mRollupsInRange without mutating disk.
func projectSurvivingMinuteBucket(
	ctx context.Context,
	db *sql.DB,
	seriesID int64,
	minuteTS int64,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) (metricBucketRow, bool, error) {
	builder := sq.Select("bucket_ts, count, sum, min, max, last, sketch").
		From("metric_buckets_10s").
		Where("series_id = ? AND bucket_ts >= ? AND bucket_ts < ?", seriesID, minuteTS, minuteTS+60).
		OrderBy("bucket_ts ASC")
	if hasFrom || hasTo {
		builder = builder.Where(outsideBucketRange(hasFrom, fromSec, hasTo, toSec))
	}
	rows, err := queryRows(ctx, db, builder)
	if err != nil {
		return metricBucketRow{}, false, err
	}
	defer func() { _ = rows.Close() }()

	var (
		agg     *coarseBucketAgg
		scratch = sketch.New()
	)
	for rows.Next() {
		var row metricBucketRow
		row.seriesID = seriesID
		if scanErr := rows.Scan(
			&row.bucketTS,
			&row.count,
			&row.sum,
			&row.min,
			&row.max,
			&row.last,
			&row.sketchBlob,
		); scanErr != nil {
			return metricBucketRow{}, false, scanErr
		}
		var rowSketch *sketch.DDSketch
		if len(row.sketchBlob) > 0 {
			if unmarshalErr := scratch.UnmarshalBinary(row.sketchBlob); unmarshalErr == nil && scratch.Count() > 0 {
				rowSketch = scratch
			}
		}
		agg = foldCoarseBucketRow(agg, row, rowSketch)
	}
	if err := rows.Err(); err != nil {
		return metricBucketRow{}, false, err
	}
	if agg == nil {
		return metricBucketRow{}, false, nil
	}

	var blob []byte
	if agg.sketch != nil && agg.sketch.Count() > 0 {
		encoded, marshalErr := agg.sketch.MarshalBinary()
		if marshalErr != nil {
			return metricBucketRow{}, false, marshalErr
		}
		blob = encoded
	}
	return metricBucketRow{
		seriesID:   seriesID,
		bucketTS:   minuteTS,
		count:      agg.count,
		sum:        agg.sum,
		min:        agg.min,
		max:        agg.max,
		last:       agg.last,
		sketchBlob: blob,
	}, true, nil
}

// rebuildCoarseBucketFromDailyPartitions recomputes a single coarse bucket
// (seriesID, bucketTS) of width resolutionSeconds from surviving
// metric_buckets_1m rows across coveredDays using Child 3's shared
// coarseBucketAccumulator (including UTC-hour sketch staging for 1d so rebuilt
// sketches match seal-built sketches byte-for-byte). When projectDryRun is
// true, 1m buckets overlapping [fromSec, toSec] are projected read-only from
// their surviving 10s buckets so dry-run reports exact parity with live runs.
func (s *Store) rebuildCoarseBucketFromDailyPartitions(
	ctx context.Context,
	seriesID int64,
	bucketTS int64,
	resolutionSeconds int64,
	coveredDays []string,
	projectDryRun bool,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
) (metricBucketRow, bool, int64, error) {
	acc := newCoarseBucketAccumulator(resolutionSeconds)
	endExclusive := bucketTS + resolutionSeconds
	from1m := floorMinuteSec(fromSec)
	to1m := floorMinuteSec(toSec)

	var (
		rebuilt metricBucketRow
		hasRows bool
	)
	emit := func(emittedSeriesID, emittedBucketTS int64, agg *coarseBucketAgg) error {
		var blob []byte
		if agg.sketch != nil && agg.sketch.Count() > 0 {
			encoded, marshalErr := agg.sketch.MarshalBinary()
			if marshalErr != nil {
				return fmt.Errorf("marshal rebuilt coarse sketch for series %d bucket %d: %w", emittedSeriesID, emittedBucketTS, marshalErr)
			}
			blob = encoded
		}
		rebuilt = metricBucketRow{
			seriesID:   emittedSeriesID,
			bucketTS:   emittedBucketTS,
			count:      agg.count,
			sum:        agg.sum,
			min:        agg.min,
			max:        agg.max,
			last:       agg.last,
			sketchBlob: blob,
		}
		hasRows = true
		return nil
	}

	for _, day := range coveredDays {
		if ctx.Err() != nil {
			return metricBucketRow{}, false, 0, ctx.Err()
		}
		dayErr := s.withReadPartition(day, func(db *sql.DB) error {
			minuteRows, err := partitiondb.New(db).SurvivingMinuteBuckets(ctx, partitiondb.SurvivingMinuteBucketsParams{
				SeriesID: seriesID,
				StartTs:  bucketTS,
				EndTs:    endExclusive,
			})
			if err != nil {
				return err
			}
			for _, m := range minuteRows {
				if projectDryRun && (!hasFrom || m.BucketTs >= from1m) && (!hasTo || m.BucketTs <= to1m) {
					projected, ok, projErr := projectSurvivingMinuteBucket(ctx, db, seriesID, m.BucketTs, hasFrom, fromSec, hasTo, toSec)
					if projErr != nil {
						return projErr
					}
					if !ok {
						continue
					}
					if err := acc.addRow(projected, emit); err != nil {
						return err
					}
					continue
				}
				if err := acc.addRow(metricBucketRow{
					seriesID:   seriesID,
					bucketTS:   m.BucketTs,
					count:      m.Count,
					sum:        m.Sum,
					min:        m.Min,
					max:        m.Max,
					last:       m.Last,
					sketchBlob: m.Sketch,
				}, emit); err != nil {
					return err
				}
			}
			return nil
		})
		if dayErr != nil {
			return metricBucketRow{}, false, 0, fmt.Errorf("read surviving 1m buckets for day %q: %w", day, dayErr)
		}
	}

	if err := acc.flush(emit); err != nil {
		return metricBucketRow{}, false, 0, err
	}
	return rebuilt, hasRows, acc.sketchDecodeFails, nil
}

// planCoarsePeriodReconciliation inspects one (resolution, periodKey) strictly
// read-only (validating rollup_meta and failing closed on unreadable or
// refused files) and returns the exact deletions, rebuilds, and unrebuildable
// destructions required.
func (s *Store) planCoarsePeriodReconciliation(
	ctx context.Context,
	res config.MetricResolution,
	periodKey string,
	matchedIDs []int64,
	allDaysSet map[string]struct{},
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
	projectDryRun bool,
) (coarsePeriodPlan, error) {
	plan := coarsePeriodPlan{
		resolution: res,
		periodKey:  periodKey,
	}

	if !hasFrom && !hasTo {
		var count int64
		err := s.withReadRollupPartition(res, periodKey, func(db *sql.DB) error {
			var countErr error
			count, countErr = countCoarseBucketsInRange(ctx, db, matchedIDs, math.MinInt64, math.MaxInt64)
			return countErr
		})
		if err != nil {
			return coarsePeriodPlan{}, err
		}
		if count > 0 {
			plan.unboundedDelete = true
			plan.deletedCount = count
		}
		return plan, nil
	}

	fromCoarse := int64(math.MinInt64)
	if hasFrom {
		fromCoarse = floorToResolution(fromSec, res.Seconds)
	}
	toCoarse := int64(math.MaxInt64)
	if hasTo {
		toCoarse = floorToResolution(toSec, res.Seconds)
	}

	var (
		sourceDays []string
		affected   []rollupdb.MetricBucket
	)
	err := s.withReadRollupPartition(res, periodKey, func(db *sql.DB) error {
		var queryErr error
		sourceDays, queryErr = rollupdb.New(db).ListSourceDays(ctx)
		if queryErr != nil {
			return queryErr
		}
		affected, queryErr = listAffectedCoarseBuckets(ctx, db, matchedIDs, fromCoarse, toCoarse)
		return queryErr
	})
	if err != nil {
		return coarsePeriodPlan{}, err
	}
	if len(affected) == 0 {
		return plan, nil
	}

	sourceDaysSet := make(map[string]struct{}, len(sourceDays))
	for _, day := range sourceDays {
		sourceDaysSet[day] = struct{}{}
	}

	for _, existing := range affected {
		if ctx.Err() != nil {
			return coarsePeriodPlan{}, ctx.Err()
		}
		if coarseBucketFullyCovered(existing.BucketTs, res.Seconds, hasFrom, fromSec, hasTo, toSec) {
			plan.deletedCount++
			plan.actions = append(plan.actions, coarseBucketAction{
				kind:     coarseActionDelete,
				seriesID: existing.SeriesID,
				bucketTS: existing.BucketTs,
			})
			continue
		}

		coveredDays := coveredDaysForCoarseBucket(existing.BucketTs, res.Seconds)
		rebuildable := len(coveredDays) > 0
		for _, day := range coveredDays {
			if _, onDisk := allDaysSet[day]; !onDisk {
				rebuildable = false
				break
			}
			if _, rolledUp := sourceDaysSet[day]; !rolledUp {
				rebuildable = false
				break
			}
		}

		if !rebuildable {
			plan.unrebuildableCount++
			plan.actions = append(plan.actions, coarseBucketAction{
				kind:     coarseActionDestroyUnrebuildable,
				seriesID: existing.SeriesID,
				bucketTS: existing.BucketTs,
			})
			continue
		}

		rebuilt, hasRows, decodeFails, rebuildErr := s.rebuildCoarseBucketFromDailyPartitions(
			ctx,
			existing.SeriesID,
			existing.BucketTs,
			res.Seconds,
			coveredDays,
			projectDryRun,
			hasFrom,
			fromSec,
			hasTo,
			toSec,
		)
		if rebuildErr != nil {
			return coarsePeriodPlan{}, rebuildErr
		}
		plan.sketchDecodeFails += decodeFails

		if !hasRows {
			plan.deletedCount++
			plan.actions = append(plan.actions, coarseBucketAction{
				kind:     coarseActionDelete,
				seriesID: existing.SeriesID,
				bucketTS: existing.BucketTs,
			})
			continue
		}
		if coarseBucketRowEquals(existing, rebuilt) {
			continue
		}
		plan.rebuiltCount++
		plan.actions = append(plan.actions, coarseBucketAction{
			kind:     coarseActionRebuild,
			seriesID: existing.SeriesID,
			bucketTS: existing.BucketTs,
			rebuilt:  rebuilt,
		})
	}

	return plan, nil
}

func (s *Store) applyCoarsePeriodPlan(
	ctx context.Context,
	plan coarsePeriodPlan,
	matchedIDs []int64,
) (int64, error) {
	var writeOps int64
	err := s.withExistingWriteRollupPartition(plan.resolution, plan.periodKey, func(db *sql.DB) error {
		tx, txErr := db.BeginTx(ctx, nil)
		if txErr != nil {
			return txErr
		}
		defer func() { _ = tx.Rollback() }()

		queries := rollupdb.New(tx)
		if plan.unboundedDelete {
			for start := 0; start < len(matchedIDs); start += deleteSQLChunkSize {
				chunk := matchedIDs[start:min(start+deleteSQLChunkSize, len(matchedIDs))]
				affected, delErr := queries.DeleteCoarseBucketsForSeries(ctx, chunk)
				if delErr != nil {
					return delErr
				}
				writeOps += affected
			}
		} else {
			for _, action := range plan.actions {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				switch action.kind {
				case coarseActionDelete, coarseActionDestroyUnrebuildable:
					if _, delErr := queries.DeleteCoarseBucket(ctx, rollupdb.DeleteCoarseBucketParams{
						SeriesID: action.seriesID,
						BucketTs: action.bucketTS,
					}); delErr != nil {
						return delErr
					}
					writeOps++
				case coarseActionRebuild:
					var blob []byte
					if len(action.rebuilt.sketchBlob) > 0 {
						blob = action.rebuilt.sketchBlob
					}
					if _, upErr := queries.WriteCoarseBucket(ctx, rollupdb.WriteCoarseBucketParams{
						SeriesID: action.seriesID,
						BucketTs: action.bucketTS,
						Count:    action.rebuilt.count,
						Sum:      action.rebuilt.sum,
						Min:      action.rebuilt.min,
						Max:      action.rebuilt.max,
						Last:     action.rebuilt.last,
						Sketch:   blob,
					}); upErr != nil {
						return upErr
					}
					writeOps++
				}
			}
		}
		return tx.Commit()
	})
	if err != nil {
		return 0, err
	}
	return writeOps, nil
}

func recordCoarsePlanCounts(result *model.MetricDeleteResult, plan coarsePeriodPlan) {
	if !plan.hasChanges() {
		return
	}
	resName := plan.resolution.Name
	result.RollupPeriodsAffected++
	if plan.deletedCount > 0 {
		if result.CoarseBucketsDeleted == nil {
			result.CoarseBucketsDeleted = make(map[string]int64)
		}
		result.CoarseBucketsDeleted[resName] += plan.deletedCount
	}
	if plan.rebuiltCount > 0 {
		if result.CoarseBucketsRebuilt == nil {
			result.CoarseBucketsRebuilt = make(map[string]int64)
		}
		result.CoarseBucketsRebuilt[resName] += plan.rebuiltCount
	}
	if plan.unrebuildableCount > 0 {
		if result.CoarseBucketsDestroyedUnrebuildable == nil {
			result.CoarseBucketsDestroyedUnrebuildable = make(map[string]int64)
		}
		result.CoarseBucketsDestroyedUnrebuildable[resName] += plan.unrebuildableCount
	}
}

// deleteMetricsCoarsePass reconciles every configured coarse rollup tier for
// matchedIDs over [fromSec, toSec]. All overlapping coarse periods are
// validated and planned read-only before any coarse period is modified, so an
// unreadable or rollup_meta-refused file fails closed without modifying other
// coarse periods.
func (s *Store) deleteMetricsCoarsePass(
	ctx context.Context,
	matchedIDs []int64,
	allDays []string,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
	dryRun bool,
	result *model.MetricDeleteResult,
) error {
	tiers := s.cfg.EffectiveMetricRollupTiers()
	if len(tiers) == 0 {
		return nil
	}

	allDaysSet := make(map[string]struct{}, len(allDays))
	for _, day := range allDays {
		allDaysSet[day] = struct{}{}
	}

	var plans []coarsePeriodPlan
	for _, tier := range tiers {
		periods, err := s.coarsePeriodsInRange(tier.Resolution, hasFrom, fromSec, hasTo, toSec)
		if err != nil {
			return fmt.Errorf("list coarse rollup periods for %q: %w", tier.Resolution.Name, err)
		}
		for _, periodKey := range periods {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			plan, err := s.planCoarsePeriodReconciliation(
				ctx,
				tier.Resolution,
				periodKey,
				matchedIDs,
				allDaysSet,
				hasFrom,
				fromSec,
				hasTo,
				toSec,
				dryRun,
			)
			if err != nil {
				return fmt.Errorf("reconcile coarse rollup %q/%q: %w", tier.Resolution.Name, periodKey, err)
			}
			if plan.hasChanges() {
				plans = append(plans, plan)
			}
		}
	}

	if dryRun {
		for _, plan := range plans {
			recordCoarsePlanCounts(result, plan)
		}
		return nil
	}

	for _, plan := range plans {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		writeOps, err := s.applyCoarsePeriodPlan(ctx, plan, matchedIDs)
		if err != nil {
			return fmt.Errorf("apply coarse metric delete to %q/%q: %w", plan.resolution.Name, plan.periodKey, err)
		}
		if writeOps > 0 {
			s.rollupWriteOps.Add(writeOps)
		}
		if plan.sketchDecodeFails > 0 {
			s.recordRollupSketchDecodeFailed(plan.resolution.Name, plan.sketchDecodeFails)
		}
		if err := s.reconcileRollupPeriodUsage(context.WithoutCancel(ctx), plan.resolution.Name, plan.periodKey); err != nil {
			return err
		}
		recordCoarsePlanCounts(result, plan)
	}
	return nil
}

// findSeriesWithSurvivingCoarsePoints checks configured coarse rollup tiers
// for any remaining candidate series that still have at least one bucket row
// (or, when excludeRange is true, at least one bucket row outside the floored
// delete window).
func (s *Store) findSeriesWithSurvivingCoarsePoints(
	ctx context.Context,
	remaining []int64,
	surviving map[int64]bool,
	hasFrom bool,
	fromSec int64,
	hasTo bool,
	toSec int64,
	excludeRange bool,
) error {
	if len(remaining) == 0 {
		return nil
	}
	tiers := s.cfg.EffectiveMetricRollupTiers()
	if len(tiers) == 0 {
		return nil
	}
	if excludeRange && !hasFrom && !hasTo {
		return nil
	}

	pending := slices.Clone(remaining)
	for _, tier := range tiers {
		if len(pending) == 0 {
			break
		}
		periods, err := s.listRollupPeriods(tier.Resolution.Name)
		if err != nil {
			return fmt.Errorf("list coarse rollup periods for %q: %w", tier.Resolution.Name, err)
		}
		var outsideClause sq.Or
		if excludeRange {
			outsideClause = outsideBucketRange(
				hasFrom,
				floorToResolution(fromSec, tier.Resolution.Seconds),
				hasTo,
				floorToResolution(toSec, tier.Resolution.Seconds),
			)
		}

		for _, periodKey := range periods {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if len(pending) == 0 {
				break
			}
			partErr := s.withReadRollupPartition(tier.Resolution, periodKey, func(db *sql.DB) error {
				if !excludeRange {
					queries := rollupdb.New(db)
					for _, id := range pending {
						if surviving[id] {
							continue
						}
						present, queryErr := queries.HasAnyCoarseBucketForSeries(ctx, id)
						if queryErr != nil {
							return queryErr
						}
						if present > 0 {
							surviving[id] = true
						}
					}
					return nil
				}

				baseQuery := sq.Select("DISTINCT series_id").From("metric_buckets").Where(outsideClause)
				for start := 0; start < len(pending); start += deleteSQLChunkSize {
					chunk := pending[start:min(start+deleteSQLChunkSize, len(pending))]
					rows, queryErr := queryRows(ctx, db, baseQuery.Where(sq.Eq{"series_id": chunk}))
					if queryErr != nil {
						return queryErr
					}
					for rows.Next() {
						var id int64
						if scanErr := rows.Scan(&id); scanErr != nil {
							_ = rows.Close()
							return scanErr
						}
						surviving[id] = true
					}
					if err := rows.Err(); err != nil {
						_ = rows.Close()
						return err
					}
					_ = rows.Close()
				}
				return nil
			})
			if partErr != nil {
				return fmt.Errorf("check surviving metric series in coarse rollup %q/%q: %w", tier.Resolution.Name, periodKey, partErr)
			}

			nextPending := pending[:0]
			for _, id := range pending {
				if !surviving[id] {
					nextPending = append(nextPending, id)
				}
			}
			pending = nextPending
		}
	}
	return nil
}

// pruneCoarseSeriesMetadata removes pruned seriesIDs from the metric_series
// snapshot table of any on-disk coarse rollup partition that references them.
func (s *Store) pruneCoarseSeriesMetadata(ctx context.Context, seriesIDs []int64) error {
	if len(seriesIDs) == 0 {
		return nil
	}
	tiers := s.cfg.EffectiveMetricRollupTiers()
	if len(tiers) == 0 {
		return nil
	}

	for _, tier := range tiers {
		periods, err := s.listRollupPeriods(tier.Resolution.Name)
		if err != nil {
			return fmt.Errorf("list coarse rollup periods for %q: %w", tier.Resolution.Name, err)
		}
		for _, periodKey := range periods {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var present int64
			readErr := s.withReadRollupPartition(tier.Resolution, periodKey, func(db *sql.DB) error {
				queries := rollupdb.New(db)
				for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
					chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
					count, countErr := queries.CountCoarseMetricSeries(ctx, chunk)
					if countErr != nil {
						return countErr
					}
					present += count
					if present > 0 {
						return nil
					}
				}
				return nil
			})
			if readErr != nil {
				return fmt.Errorf("inspect coarse metric_series snapshot %q/%q: %w", tier.Resolution.Name, periodKey, readErr)
			}
			if present == 0 {
				continue
			}

			writeErr := s.withExistingWriteRollupPartition(tier.Resolution, periodKey, func(db *sql.DB) error {
				tx, txErr := db.BeginTx(ctx, nil)
				if txErr != nil {
					return txErr
				}
				defer func() { _ = tx.Rollback() }()
				queries := rollupdb.New(tx)
				for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
					chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
					if execErr := queries.DeleteCoarseMetricSeries(ctx, chunk); execErr != nil {
						return execErr
					}
				}
				return tx.Commit()
			})
			if writeErr != nil {
				return fmt.Errorf("prune coarse metric_series snapshot %q/%q: %w", tier.Resolution.Name, periodKey, writeErr)
			}
		}
	}
	return nil
}
