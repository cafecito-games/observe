// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

const (
	secondsPerUTCHour int64 = 3600
	secondsPerUTCDay  int64 = 86400

	// rollupSourceResolution10s records the provenance of coarse rollup rows
	// built directly from a daily partition's metric_buckets_10s table when
	// metric_buckets_1m is empty or absent.
	rollupSourceResolution10s = "10s"

	// rollupSourceResolution1m records the provenance of coarse rollup rows
	// built from a sealed daily partition's metric_buckets_1m table.
	rollupSourceResolution1m = "1m"

	// RollupBuildDurationMetricName is the self-telemetry distribution for
	// per-tier coarse metric rollup build durations in milliseconds.
	RollupBuildDurationMetricName = "observe.storage.rollup_build_duration_ms"

	// RollupRowsWrittenMetricName is the self-telemetry counter for coarse
	// metric bucket rows written per tier.
	RollupRowsWrittenMetricName = "observe.storage.rollup_rows_written"

	// RollupSketchDecodeFailedMetricName is the self-telemetry counter for
	// source 1m sketch blobs that failed UnmarshalBinary during coarse rollup
	// builds, labeled by target tier.
	RollupSketchDecodeFailedMetricName = "observe.storage.rollup_sketch_decode_failed"
)

// metricBucketRow holds one decoded source bucket row streamed from
// metric_buckets_1m (or an equivalent bucket table).
type metricBucketRow struct {
	seriesID   int64
	bucketTS   int64
	count      int64
	sum        float64
	min        float64
	max        float64
	last       float64
	sketchBlob []byte
}

// coarseBucketAgg accumulates metrics for one (series_id, coarse_bucket_ts)
// target bucket across contributing source rows.
type coarseBucketAgg struct {
	count      int64
	sum        float64
	min        float64
	max        float64
	last       float64
	lastBucket int64
	sketch     *sketch.DDSketch
}

// alignCoarseBucketTS floors bucketTS to the resolution's UTC bucket boundary.
func alignCoarseBucketTS(bucketTS, resolutionSeconds int64) int64 {
	return (bucketTS / resolutionSeconds) * resolutionSeconds
}

// foldCoarseBucketRow merges row (and optional decoded rowSketch) into agg.
// If agg is nil, it allocates and initializes a new coarseBucketAgg. When
// rowSketch is non-nil and agg.sketch is nil, rowSketch is cloned so callers
// can reuse a single scratch DDSketch across rows.
func foldCoarseBucketRow(agg *coarseBucketAgg, row metricBucketRow, rowSketch *sketch.DDSketch) *coarseBucketAgg {
	if agg == nil {
		created := &coarseBucketAgg{
			count:      row.count,
			sum:        row.sum,
			min:        row.min,
			max:        row.max,
			last:       row.last,
			lastBucket: row.bucketTS,
		}
		if rowSketch != nil && rowSketch.Count() > 0 {
			created.sketch = rowSketch.Clone()
		}
		return created
	}

	agg.count += row.count
	agg.sum += row.sum
	if row.min < agg.min {
		agg.min = row.min
	}
	if row.max > agg.max {
		agg.max = row.max
	}
	if row.bucketTS >= agg.lastBucket {
		agg.last = row.last
		agg.lastBucket = row.bucketTS
	}
	if rowSketch != nil && rowSketch.Count() > 0 {
		if agg.sketch == nil {
			agg.sketch = rowSketch.Clone()
		} else {
			agg.sketch.Merge(rowSketch)
		}
	}
	return agg
}

// coarseBucketAccumulator streams time-ordered source rows into coarse buckets
// of width resolutionSeconds, flushing one coarse bucket window at a time so
// peak memory stays O(active series in one coarse bucket). Recycled
// coarseBucketAgg and DDSketch instances are reused across windows to keep
// allocations bounded on high-series days.
//
// When resolutionSeconds is a multi-hour multiple of 1h (such as 1d = 86400s),
// sketches are staged per UTC hour per series and merged into the coarse bucket
// at each completed hour boundary in chronological order. Because DDSketch
// enforces MaxBins lazily during Merge, staging by UTC hour guarantees
// byte-identical MarshalBinary output between 1m->1h->1d and direct 1m->1d
// builds without coupling the 1d build to the 1h partition on disk.
type coarseBucketAccumulator struct {
	resolutionSeconds int64
	stageByHour       bool
	currentBucketTS   int64
	hasCurrent        bool
	current           map[int64]*coarseBucketAgg
	currentHourTS     int64
	hasCurrentHour    bool
	currentHourSketch map[int64]*sketch.DDSketch
	seriesScratch     []int64
	aggPool           []*coarseBucketAgg
	sketchPool        []*sketch.DDSketch
	rowScratch        *sketch.DDSketch
	sketchDecodeFails int64
}

func newCoarseBucketAccumulator(resolutionSeconds int64) *coarseBucketAccumulator {
	stageByHour := resolutionSeconds > secondsPerUTCHour && resolutionSeconds%secondsPerUTCHour == 0
	acc := &coarseBucketAccumulator{
		resolutionSeconds: resolutionSeconds,
		stageByHour:       stageByHour,
		current:           make(map[int64]*coarseBucketAgg),
		rowScratch:        sketch.New(),
	}
	if stageByHour {
		acc.currentHourSketch = make(map[int64]*sketch.DDSketch)
	}
	return acc
}

func (a *coarseBucketAccumulator) acquireSketch(src *sketch.DDSketch) *sketch.DDSketch {
	if len(a.sketchPool) == 0 {
		return src.Clone()
	}
	n := len(a.sketchPool) - 1
	dst := a.sketchPool[n]
	a.sketchPool[n] = nil
	a.sketchPool = a.sketchPool[:n]
	dst.Merge(src)
	return dst
}

func (a *coarseBucketAccumulator) recycleSketch(sk *sketch.DDSketch) {
	if sk == nil {
		return
	}
	sk.Reset()
	a.sketchPool = append(a.sketchPool, sk)
}

func (a *coarseBucketAccumulator) acquireAgg(row metricBucketRow, rowSketch *sketch.DDSketch) *coarseBucketAgg {
	var agg *coarseBucketAgg
	if len(a.aggPool) > 0 {
		n := len(a.aggPool) - 1
		agg = a.aggPool[n]
		a.aggPool[n] = nil
		a.aggPool = a.aggPool[:n]
	} else {
		agg = &coarseBucketAgg{}
	}
	agg.count = row.count
	agg.sum = row.sum
	agg.min = row.min
	agg.max = row.max
	agg.last = row.last
	agg.lastBucket = row.bucketTS
	agg.sketch = nil
	if rowSketch != nil && rowSketch.Count() > 0 {
		agg.sketch = a.acquireSketch(rowSketch)
	}
	return agg
}

func (a *coarseBucketAccumulator) flushHourSketches() {
	if !a.stageByHour || !a.hasCurrentHour {
		return
	}
	for seriesID, hourSk := range a.currentHourSketch {
		if hourSk == nil || hourSk.Count() == 0 {
			a.recycleSketch(hourSk)
			continue
		}
		if agg := a.current[seriesID]; agg != nil {
			if agg.sketch == nil {
				agg.sketch = a.acquireSketch(hourSk)
			} else {
				agg.sketch.Merge(hourSk)
			}
		}
		a.recycleSketch(hourSk)
	}
	clear(a.currentHourSketch)
	a.hasCurrentHour = false
}

func (a *coarseBucketAccumulator) addRow(
	row metricBucketRow,
	emit func(seriesID, coarseBucketTS int64, agg *coarseBucketAgg) error,
) error {
	coarseTS := alignCoarseBucketTS(row.bucketTS, a.resolutionSeconds)
	if a.hasCurrent && coarseTS != a.currentBucketTS {
		if err := a.flush(emit); err != nil {
			return err
		}
	}
	a.currentBucketTS = coarseTS
	a.hasCurrent = true

	var rowSketch *sketch.DDSketch
	if len(row.sketchBlob) > 0 {
		if err := a.rowScratch.UnmarshalBinary(row.sketchBlob); err != nil {
			a.sketchDecodeFails++
		} else if a.rowScratch.Count() > 0 {
			rowSketch = a.rowScratch
		}
	}

	if a.stageByHour {
		hourTS := alignCoarseBucketTS(row.bucketTS, secondsPerUTCHour)
		if a.hasCurrentHour && hourTS != a.currentHourTS {
			a.flushHourSketches()
		}
		a.currentHourTS = hourTS
		a.hasCurrentHour = true

		existing := a.current[row.seriesID]
		if existing == nil {
			a.current[row.seriesID] = a.acquireAgg(row, nil)
		} else {
			foldCoarseBucketRow(existing, row, nil)
		}
		if rowSketch != nil {
			hourSk := a.currentHourSketch[row.seriesID]
			if hourSk == nil {
				a.currentHourSketch[row.seriesID] = a.acquireSketch(rowSketch)
			} else {
				hourSk.Merge(rowSketch)
			}
		}
		return nil
	}

	existing := a.current[row.seriesID]
	if existing == nil {
		a.current[row.seriesID] = a.acquireAgg(row, rowSketch)
		return nil
	}
	if rowSketch != nil && rowSketch.Count() > 0 && existing.sketch == nil {
		existing.sketch = a.acquireSketch(rowSketch)
		foldCoarseBucketRow(existing, row, nil)
		return nil
	}
	foldCoarseBucketRow(existing, row, rowSketch)
	return nil
}

func (a *coarseBucketAccumulator) flush(
	emit func(seriesID, coarseBucketTS int64, agg *coarseBucketAgg) error,
) error {
	a.flushHourSketches()

	if !a.hasCurrent || len(a.current) == 0 {
		a.hasCurrent = false
		return nil
	}

	a.seriesScratch = a.seriesScratch[:0]
	for seriesID := range a.current {
		a.seriesScratch = append(a.seriesScratch, seriesID)
	}
	slices.Sort(a.seriesScratch)

	for _, seriesID := range a.seriesScratch {
		agg := a.current[seriesID]
		if err := emit(seriesID, a.currentBucketTS, agg); err != nil {
			return err
		}
		a.recycleSketch(agg.sketch)
		agg.sketch = nil
		a.aggPool = append(a.aggPool, agg)
	}

	clear(a.current)
	a.hasCurrent = false
	return nil
}

type coarseRollupBuildResult struct {
	skipped           bool
	rowsWritten       int64
	writeOps          int64
	sketchDecodeFails int64
	projectUsageDelta map[string]int64
	missingSeriesIDs  []int64
	partialBuckets    []BackfillPartialBucket
}

type coarseRollupSourceKind string

const (
	coarseRollupSource1m  coarseRollupSourceKind = rollupSourceResolution1m
	coarseRollupSource10s coarseRollupSourceKind = rollupSourceResolution10s
)

var errRollupSourceRowOutOfDay = errors.New("source bucket timestamp outside requested UTC day")

// streamSourceBucketsIntoCoarseAccumulator streams day's bucket rows from
// sourceDB into acc and emits completed coarse buckets via emitBucket. Every
// streamed row's bucket_ts is validated to fall within [dayStart, dayEnd) so a
// misnamed or misplaced partition can never overwrite another day's coarse
// buckets. When sourceKind is coarseRollupSource10s, 10-second rows are staged
// through a 1-minute accumulator before entering acc so 10s->1h and 10s->1d
// produce buckets byte-identical to the 10s->1m->coarse seal pipeline.
func streamSourceBucketsIntoCoarseAccumulator(
	ctx context.Context,
	sourceDB *sql.DB,
	day string,
	dayStart, dayEnd time.Time,
	sourceKind coarseRollupSourceKind,
	acc *coarseBucketAccumulator,
	emitBucket func(seriesID, coarseTS int64, agg *coarseBucketAgg) error,
) (int64, error) {
	dayStartSec := dayStart.UTC().Unix()
	dayEndSec := dayEnd.UTC().Unix()

	validateRowDayBounds := func(row metricBucketRow) error {
		if row.bucketTS < dayStartSec || row.bucketTS >= dayEndSec {
			return fmt.Errorf(
				"%w: day %s (%s..%s) received %s row for series_id=%d at %s (bucket_ts=%d)",
				errRollupSourceRowOutOfDay,
				day,
				dayStart.UTC().Format(time.RFC3339),
				dayEnd.UTC().Format(time.RFC3339),
				sourceKind,
				row.seriesID,
				time.Unix(row.bucketTS, 0).UTC().Format(time.RFC3339),
				row.bucketTS,
			)
		}
		return nil
	}

	if sourceKind == coarseRollupSource10s {
		rows, err := sourceDB.QueryContext(ctx, partitiondb.RollupBuckets)
		if err != nil {
			return 0, fmt.Errorf("read metric_buckets_10s for %s: %w", day, err)
		}
		defer func() { _ = rows.Close() }()

		acc1m := newCoarseBucketAccumulator(oneMinuteSeconds)
		emitMinute := func(seriesID, minuteTS int64, agg *coarseBucketAgg) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			var blob []byte
			if agg.sketch != nil && agg.sketch.Count() > 0 {
				encoded, marshalErr := agg.sketch.MarshalBinary()
				if marshalErr != nil {
					return fmt.Errorf("marshal staged 1m sketch for series %d bucket %d: %w", seriesID, minuteTS, marshalErr)
				}
				blob = encoded
			}
			return acc.addRow(metricBucketRow{
				seriesID:   seriesID,
				bucketTS:   minuteTS,
				count:      agg.count,
				sum:        agg.sum,
				min:        agg.min,
				max:        agg.max,
				last:       agg.last,
				sketchBlob: blob,
			}, emitBucket)
		}

		for rows.Next() {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			var row metricBucketRow
			if scanErr := rows.Scan(
				&row.seriesID,
				&row.bucketTS,
				&row.count,
				&row.sum,
				&row.min,
				&row.max,
				&row.last,
				&row.sketchBlob,
			); scanErr != nil {
				return 0, fmt.Errorf("scan metric_buckets_10s for %s: %w", day, scanErr)
			}
			if boundErr := validateRowDayBounds(row); boundErr != nil {
				return 0, boundErr
			}
			if foldErr := acc1m.addRow(row, emitMinute); foldErr != nil {
				return 0, foldErr
			}
		}
		if err := rows.Err(); err != nil {
			return 0, fmt.Errorf("iterate metric_buckets_10s for %s: %w", day, err)
		}
		if err := rows.Close(); err != nil {
			return 0, fmt.Errorf("close metric_buckets_10s rows for %s: %w", day, err)
		}
		if err := acc1m.flush(emitMinute); err != nil {
			return 0, err
		}
		if err := acc.flush(emitBucket); err != nil {
			return 0, err
		}
		return acc1m.sketchDecodeFails + acc.sketchDecodeFails, nil
	}

	rows, err := sourceDB.QueryContext(ctx, partitiondb.ReadMinuteBucketsForDay)
	if err != nil {
		return 0, fmt.Errorf("read metric_buckets_1m for %s: %w", day, err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		var row metricBucketRow
		if scanErr := rows.Scan(
			&row.seriesID,
			&row.bucketTS,
			&row.count,
			&row.sum,
			&row.min,
			&row.max,
			&row.last,
			&row.sketchBlob,
		); scanErr != nil {
			return 0, fmt.Errorf("scan metric_buckets_1m for %s: %w", day, scanErr)
		}
		if boundErr := validateRowDayBounds(row); boundErr != nil {
			return 0, boundErr
		}
		if foldErr := acc.addRow(row, emitBucket); foldErr != nil {
			return 0, foldErr
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate metric_buckets_1m for %s: %w", day, err)
	}
	if err := rows.Close(); err != nil {
		return 0, fmt.Errorf("close metric_buckets_1m rows for %s: %w", day, err)
	}
	if err := acc.flush(emitBucket); err != nil {
		return 0, err
	}
	return acc.sketchDecodeFails, nil
}

type seriesSnapshotDetails struct {
	projectID      string
	name           string
	metricType     string
	unit           string
	service        string
	serverID       string
	environment    string
	release        string
	attrsCanonical string
	attrsHash      []byte
	firstSeenTs    int64
	lastSeenTs     int64
}

func validateCoarseRollupInputs(resolution config.MetricResolution, day string) (time.Time, error) {
	if !resolution.Coarse || resolution.Seconds <= 0 || secondsPerUTCDay%resolution.Seconds != 0 {
		return time.Time{}, fmt.Errorf(
			"coarse rollup resolution %q (%ds) must be coarse and evenly divide %ds UTC day",
			resolution.Name, resolution.Seconds, secondsPerUTCDay,
		)
	}
	parsedDay, err := time.Parse(dayLayout, day)
	if err != nil || parsedDay.Format(dayLayout) != day {
		return time.Time{}, fmt.Errorf("invalid UTC rollup day %q", day)
	}
	return parsedDay.UTC(), nil
}

// rollupMinutesToCoarseTier streams day's metric_buckets_1m rows from sourceDB,
// aggregates them into resolution's coarse buckets, copies referenced
// metric_series snapshots when present in sourceDB, and records day in
// rollup_source_days inside a single destination transaction. If day is
// already recorded in destination's rollup_source_days, it returns nil with
// zero writes.
func rollupMinutesToCoarseTier(
	ctx context.Context,
	sourceDB *sql.DB,
	destination *sql.DB,
	resolution config.MetricResolution,
	day string,
) error {
	_, err := rollupMinutesToCoarseTierWithDetails(ctx, sourceDB, destination, nil, resolution, day, time.Now().UTC())
	return err
}

func rollupMinutesToCoarseTierWithDetails(
	ctx context.Context,
	sourceDB *sql.DB,
	destination *sql.DB,
	metaReadDB *sql.DB,
	resolution config.MetricResolution,
	day string,
	builtAt time.Time,
) (coarseRollupBuildResult, error) {
	return buildCoarseRollupFromSource(
		ctx,
		sourceDB,
		destination,
		metaReadDB,
		resolution,
		day,
		coarseRollupSource1m,
		builtAt,
		coarsePartialCheckConfig{},
	)
}

type coarsePartialCheckConfig struct {
	enforce      bool
	allowPartial bool
	now          time.Time
	periodKey    string
	dayAvailable func(day string) bool
}

var errPartialCoarseBucketRefused = errors.New("partial coarse bucket requires --allow-partial")

func buildCoarseRollupFromSource(
	ctx context.Context,
	sourceDB *sql.DB,
	destination *sql.DB,
	metaReadDB *sql.DB,
	resolution config.MetricResolution,
	day string,
	sourceKind coarseRollupSourceKind,
	builtAt time.Time,
	partialCfg coarsePartialCheckConfig,
) (coarseRollupBuildResult, error) {
	dayStart, err := validateCoarseRollupInputs(resolution, day)
	if err != nil {
		return coarseRollupBuildResult{}, err
	}
	if sourceDB == nil {
		return coarseRollupBuildResult{}, fmt.Errorf("source database is nil for day %q", day)
	}
	if destination == nil {
		return coarseRollupBuildResult{}, fmt.Errorf("destination database is nil for %s/%s", resolution.Name, day)
	}
	if err := ctx.Err(); err != nil {
		return coarseRollupBuildResult{}, err
	}
	if builtAt.IsZero() {
		builtAt = time.Now().UTC()
	} else {
		builtAt = builtAt.UTC()
	}
	if sourceKind == "" {
		sourceKind = coarseRollupSource1m
	}

	tx, err := destination.BeginTx(ctx, nil)
	if err != nil {
		return coarseRollupBuildResult{}, fmt.Errorf("begin coarse rollup tx for %s/%s: %w", resolution.Name, day, err)
	}
	defer func() { _ = tx.Rollback() }()

	rollupQ := rollupdb.New(tx)
	present, err := rollupQ.HasSourceDay(ctx, day)
	if err != nil {
		return coarseRollupBuildResult{}, fmt.Errorf("check rollup_source_days for %s/%s: %w", resolution.Name, day, err)
	}
	if present > 0 {
		return coarseRollupBuildResult{skipped: true}, nil
	}

	writeBucketStmt, err := tx.PrepareContext(ctx, rollupdb.WriteCoarseBucket)
	if err != nil {
		return coarseRollupBuildResult{}, fmt.Errorf("prepare coarse bucket insert for %s/%s: %w", resolution.Name, day, err)
	}
	defer func() { _ = writeBucketStmt.Close() }()

	var (
		result      coarseRollupBuildResult
		seriesBytes = make(map[int64]int64)
		acc         = newCoarseBucketAccumulator(resolution.Seconds)
		partialByTS = make(map[int64]string)
		dayEnd      = dayStart.AddDate(0, 0, 1)
	)

	emitBucket := func(seriesID, coarseTS int64, agg *coarseBucketAgg) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if partialCfg.enforce {
			if _, seen := partialByTS[coarseTS]; !seen {
				if isPartial, reason := checkCoarseBucketPartial(resolution, partialCfg.now, coarseTS, partialCfg.dayAvailable); isPartial {
					partialByTS[coarseTS] = reason
				}
			}
		}
		var (
			blob        any
			sketchBytes int64
		)
		if agg.sketch != nil && agg.sketch.Count() > 0 {
			encoded, marshalErr := agg.sketch.MarshalBinary()
			if marshalErr != nil {
				return fmt.Errorf("marshal coarse sketch for series %d bucket %d: %w", seriesID, coarseTS, marshalErr)
			}
			blob = encoded
			sketchBytes = int64(len(encoded))
		}
		if _, execErr := writeBucketStmt.ExecContext(
			ctx,
			seriesID, coarseTS,
			agg.count, agg.sum, agg.min, agg.max, agg.last, blob,
		); execErr != nil {
			return fmt.Errorf("write coarse bucket (%s, series=%d, ts=%d): %w", resolution.Name, seriesID, coarseTS, execErr)
		}
		result.rowsWritten++
		result.writeOps++
		seriesBytes[seriesID] += metricBucketRowFixedBytes + sketchBytes
		return nil
	}

	decodeFails, err := streamSourceBucketsIntoCoarseAccumulator(ctx, sourceDB, day, dayStart, dayEnd, sourceKind, acc, emitBucket)
	if err != nil {
		return coarseRollupBuildResult{}, err
	}
	result.sketchDecodeFails = decodeFails

	if partialCfg.enforce {
		result.partialBuckets = finalizePartialBuckets(resolution, partialCfg.periodKey, day, dayStart, dayEnd, partialCfg.now, partialByTS)
		if len(result.partialBuckets) > 0 && !partialCfg.allowPartial {
			return result, fmt.Errorf(
				"%w: %s/%s has %d partial bucket(s) (%s)",
				errPartialCoarseBucketRefused,
				resolution.Name, day,
				len(result.partialBuckets),
				formatPartialBucketList(result.partialBuckets),
			)
		}
	}

	if len(seriesBytes) > 0 {
		seriesIDs := make([]int64, 0, len(seriesBytes))
		for seriesID := range seriesBytes {
			seriesIDs = append(seriesIDs, seriesID)
		}
		slices.Sort(seriesIDs)

		// Load existing metric_series snapshots inside the build transaction so
		// we never silently overwrite another project's or series's identity if
		// a series_id was reused in meta.db while rollups were disabled.
		existingSnapshots := make(map[int64]rollupdb.ListCoarseSeriesSnapshotsRow)
		for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
			chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
			snaps, snapErr := rollupQ.ListCoarseSeriesSnapshots(ctx, chunk)
			if snapErr != nil {
				return coarseRollupBuildResult{}, fmt.Errorf("read existing coarse metric_series snapshots for %s/%s: %w", resolution.Name, day, snapErr)
			}
			for _, snap := range snaps {
				existingSnapshots[snap.SeriesID] = snap
			}
		}

		writeSeriesStmt, prepErr := tx.PrepareContext(ctx, rollupdb.WriteSeriesSnapshot)
		if prepErr != nil {
			return coarseRollupBuildResult{}, fmt.Errorf("prepare coarse series snapshot insert for %s/%s: %w", resolution.Name, day, prepErr)
		}
		defer func() { _ = writeSeriesStmt.Close() }()

		var (
			metaStmt            *sql.Stmt
			sourceStmt          *sql.Stmt
			sourceHasSeriesInit bool
			sourceHasSeries     bool
		)
		if metaReadDB != nil {
			var metaPrepErr error
			metaStmt, metaPrepErr = metaReadDB.PrepareContext(ctx, metadb.SeriesDetails)
			if metaPrepErr != nil {
				return coarseRollupBuildResult{}, fmt.Errorf("prepare meta.db series lookup: %w", metaPrepErr)
			}
			defer func() { _ = metaStmt.Close() }()
		}
		defer func() {
			if sourceStmt != nil {
				_ = sourceStmt.Close()
			}
		}()

		projectDeltas := make(map[string]int64)
		for _, seriesID := range seriesIDs {
			details, found, lookupErr := lookupVerifiedSeriesSnapshot(
				ctx,
				metaStmt,
				sourceDB,
				&sourceStmt,
				&sourceHasSeriesInit,
				&sourceHasSeries,
				resolution.Name,
				day,
				seriesID,
			)
			if lookupErr != nil {
				return coarseRollupBuildResult{}, lookupErr
			}
			if !found {
				result.missingSeriesIDs = append(result.missingSeriesIDs, seriesID)
				continue
			}
			if existing, hasExisting := existingSnapshots[seriesID]; hasExisting {
				if !seriesDetailsMatchCoarseSnapshot(details, existing) {
					return coarseRollupBuildResult{}, fmt.Errorf(
						"%w in %s/%s for series_id=%d: incoming project=%q name=%q conflicts with existing coarse snapshot project=%q name=%q",
						errCoarseSeriesIdentityConflict,
						resolution.Name, day, seriesID,
						details.projectID, details.name,
						existing.ProjectID, existing.Name,
					)
				}
			}
			if _, execErr := writeSeriesStmt.ExecContext(
				ctx,
				seriesID,
				details.projectID,
				details.name,
				details.metricType,
				details.unit,
				details.service,
				details.serverID,
				details.environment,
				details.release,
				details.attrsCanonical,
				details.attrsHash,
				details.firstSeenTs,
				details.lastSeenTs,
			); execErr != nil {
				return coarseRollupBuildResult{}, fmt.Errorf("write coarse metric_series snapshot (%s, series=%d): %w", resolution.Name, seriesID, execErr)
			}
			result.writeOps++
			if details.projectID != "" {
				projectDeltas[details.projectID] += seriesBytes[seriesID]
			}
		}
		if len(projectDeltas) > 0 {
			result.projectUsageDelta = projectDeltas
		}
	}

	if _, err := rollupQ.RecordSourceDay(ctx, rollupdb.RecordSourceDayParams{
		Day:              day,
		BuiltAtTs:        builtAt.Unix(),
		SourceResolution: string(sourceKind),
	}); err != nil {
		return coarseRollupBuildResult{}, fmt.Errorf("record rollup_source_days (%s/%s): %w", resolution.Name, day, err)
	}
	result.writeOps++

	if err := tx.Commit(); err != nil {
		return coarseRollupBuildResult{}, fmt.Errorf("commit coarse rollup (%s/%s): %w", resolution.Name, day, err)
	}
	return result, nil
}

func seriesSnapshotDetailsMatch(a, b seriesSnapshotDetails) bool {
	return a.projectID == b.projectID &&
		a.name == b.name &&
		a.metricType == b.metricType &&
		a.unit == b.unit &&
		a.service == b.service &&
		a.serverID == b.serverID &&
		a.environment == b.environment &&
		a.release == b.release &&
		a.attrsCanonical == b.attrsCanonical
}

func seriesDetailsMatchCoarseSnapshot(details seriesSnapshotDetails, existing rollupdb.ListCoarseSeriesSnapshotsRow) bool {
	return existing.ProjectID == details.projectID &&
		existing.Name == details.name &&
		existing.MetricType == details.metricType &&
		existing.Unit == details.unit &&
		existing.Service == details.service &&
		existing.ServerID == details.serverID &&
		existing.Environment == details.environment &&
		existing.Release == details.release &&
		existing.AttrsCanonical == details.attrsCanonical
}

// lookupVerifiedSeriesSnapshot resolves series_id from meta.db and the source
// partition's metric_series snapshot. When both hold a row for series_id, all
// nine identity fields must agree; otherwise errCoarseSeriesIdentityConflict is
// returned so archived buckets can never be attributed to a different project
// or series after series_id reuse.
func lookupVerifiedSeriesSnapshot(
	ctx context.Context,
	metaStmt *sql.Stmt,
	sourceDB *sql.DB,
	sourceStmt **sql.Stmt,
	sourceHasSeriesInit *bool,
	sourceHasSeries *bool,
	resolutionName, day string,
	seriesID int64,
) (seriesSnapshotDetails, bool, error) {
	var (
		metaDetails seriesSnapshotDetails
		hasMeta     bool
	)
	if metaStmt != nil {
		scanErr := metaStmt.QueryRowContext(ctx, seriesID).Scan(
			&metaDetails.projectID, &metaDetails.name, &metaDetails.metricType, &metaDetails.unit,
			&metaDetails.service, &metaDetails.serverID, &metaDetails.environment, &metaDetails.release,
			&metaDetails.attrsCanonical, &metaDetails.attrsHash, &metaDetails.firstSeenTs, &metaDetails.lastSeenTs,
		)
		switch {
		case scanErr == nil:
			hasMeta = true
		case !errors.Is(scanErr, sql.ErrNoRows):
			return seriesSnapshotDetails{}, false, fmt.Errorf("lookup meta.db metric_series %d: %w", seriesID, scanErr)
		}
	}

	if !*sourceHasSeriesInit {
		tables, tblErr := listPartitionTables(ctx, sourceDB)
		if tblErr != nil {
			return seriesSnapshotDetails{}, false, tblErr
		}
		*sourceHasSeries = tables["metric_series"]
		if *sourceHasSeries {
			srcPrep, srcPrepErr := sourceDB.PrepareContext(ctx, partitiondb.ReadSeriesSnapshot)
			if srcPrepErr != nil {
				return seriesSnapshotDetails{}, false, fmt.Errorf("prepare source metric_series lookup: %w", srcPrepErr)
			}
			*sourceStmt = srcPrep
		}
		*sourceHasSeriesInit = true
	}

	var (
		sourceDetails seriesSnapshotDetails
		hasSource     bool
	)
	if *sourceHasSeries && *sourceStmt != nil {
		scanErr := (*sourceStmt).QueryRowContext(ctx, seriesID).Scan(
			&sourceDetails.projectID, &sourceDetails.name, &sourceDetails.metricType, &sourceDetails.unit,
			&sourceDetails.service, &sourceDetails.serverID, &sourceDetails.environment, &sourceDetails.release,
			&sourceDetails.attrsCanonical, &sourceDetails.attrsHash, &sourceDetails.firstSeenTs, &sourceDetails.lastSeenTs,
		)
		switch {
		case scanErr == nil:
			hasSource = true
		case !errors.Is(scanErr, sql.ErrNoRows):
			return seriesSnapshotDetails{}, false, fmt.Errorf("lookup source metric_series %d: %w", seriesID, scanErr)
		}
	}

	if hasMeta && hasSource {
		if !seriesSnapshotDetailsMatch(metaDetails, sourceDetails) {
			return seriesSnapshotDetails{}, false, fmt.Errorf(
				"%w in %s/%s for series_id=%d: source snapshot project=%q name=%q conflicts with meta.db project=%q name=%q",
				errCoarseSeriesIdentityConflict,
				resolutionName, day, seriesID,
				sourceDetails.projectID, sourceDetails.name,
				metaDetails.projectID, metaDetails.name,
			)
		}
		return metaDetails, true, nil
	}
	if hasMeta {
		return metaDetails, true, nil
	}
	if hasSource {
		return sourceDetails, true, nil
	}
	return seriesSnapshotDetails{}, false, nil
}

// hasRollupSourceDay checks read-only whether day is already recorded in the
// coarse rollup file for (res, periodKey). An absent file returns (false, nil).
func (s *Store) hasRollupSourceDay(
	ctx context.Context,
	res config.MetricResolution,
	periodKey string,
	day string,
) (bool, error) {
	var recorded bool
	err := s.withReadRollupPartition(res, periodKey, func(db *sql.DB) error {
		count, queryErr := rollupdb.New(db).HasSourceDay(ctx, day)
		if queryErr != nil {
			return queryErr
		}
		recorded = count > 0
		return nil
	})
	if err != nil {
		return false, err
	}
	return recorded, nil
}

func (s *Store) buildCoarseRollupForTier(
	ctx context.Context,
	sourceDB *sql.DB,
	res config.MetricResolution,
	day string,
	periodKey string,
	now time.Time,
) error {
	start := time.Now()
	var buildRes coarseRollupBuildResult
	err := s.withWriteRollupPartitionUsage(res, periodKey, func(destDB *sql.DB) (map[string]int64, error) {
		var buildErr error
		buildRes, buildErr = rollupMinutesToCoarseTierWithDetails(ctx, sourceDB, destDB, s.metaReadDB, res, day, now)
		if buildErr != nil {
			return nil, buildErr
		}
		return buildRes.projectUsageDelta, nil
	})
	if err != nil {
		return err
	}
	if buildRes.skipped {
		return nil
	}
	if buildRes.writeOps > 0 {
		s.rollupWriteOps.Add(buildRes.writeOps)
	}
	s.recordRollupBuildDuration(res.Name, time.Since(start))
	s.recordRollupRowsWritten(res.Name, buildRes.rowsWritten)
	s.recordRollupSketchDecodeFailed(res.Name, buildRes.sketchDecodeFails)
	return nil
}

// catchUpCoarseRollupsForDay ensures a durably sealed local daily partition is
// represented in every configured coarse rollup tier. Tiers are independent: a
// failure in one tier does not block other tiers. Tiers whose
// rollup_source_days already contain day are skipped read-only without opening
// the daily partition or acquiring a coarse write handle.
func (s *Store) catchUpCoarseRollupsForDay(
	ctx context.Context,
	day string,
	now time.Time,
) []error {
	tiers := s.cfg.EffectiveMetricRollupTiers()
	if len(tiers) == 0 {
		return nil
	}
	dayTime, err := time.Parse(dayLayout, day)
	if err != nil || dayTime.Format(dayLayout) != day {
		return []error{fmt.Errorf("coarse rollup catch-up invalid day %q", day)}
	}
	dayUTC := dayTime.UTC()

	type pendingTier struct {
		resolution config.MetricResolution
		periodKey  string
	}
	var (
		pending []pendingTier
		errs    []error
	)
	for _, tier := range tiers {
		if ctxErr := ctx.Err(); ctxErr != nil {
			errs = append(errs, ctxErr)
			return errs
		}
		periodKey := periodKeyFor(tier.Resolution, dayUTC)
		recorded, checkErr := s.hasRollupSourceDay(ctx, tier.Resolution, periodKey, day)
		if checkErr != nil {
			errs = append(errs, fmt.Errorf("check coarse rollup %q for day %q: %w", tier.Resolution.Name, day, checkErr))
			continue
		}
		if recorded {
			continue
		}
		pending = append(pending, pendingTier{
			resolution: tier.Resolution,
			periodKey:  periodKey,
		})
	}
	if len(pending) == 0 {
		return errs
	}

	partPath := s.partitionPath(day)
	if _, statErr := os.Stat(partPath); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return errs
		}
		errs = append(errs, fmt.Errorf("stat sealed partition %q for coarse rollup: %w", day, statErr))
		return errs
	}

	sourceDB, openErr := openReaderDB(partPath, false)
	if openErr != nil {
		errs = append(errs, fmt.Errorf("open sealed partition %q for coarse rollup: %w", day, openErr))
		return errs
	}
	defer func() { _ = sourceDB.Close() }()

	for _, item := range pending {
		if ctxErr := ctx.Err(); ctxErr != nil {
			errs = append(errs, ctxErr)
			return errs
		}
		if buildErr := s.buildCoarseRollupForTier(ctx, sourceDB, item.resolution, day, item.periodKey, now); buildErr != nil {
			errs = append(errs, fmt.Errorf("coarse rollup %q for day %q: %w", item.resolution.Name, day, buildErr))
		}
	}
	return errs
}
