// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
)

const (
	minMetricStep    = 10 * time.Second
	rawMinuteStep    = time.Minute
	sevenDays        = 7 * 24 * time.Hour
	ninetyDays       = 90 * 24 * time.Hour
	oneDayDuration   = 24 * time.Hour
	tenSecondSeconds = int64(10)
	oneMinuteSeconds = int64(60)
)

// metricTierCoverage captures the actual on-disk partition keys available for
// raw daily partitions and each coarse rollup tier so selectMetricResolution
// stays pure and unit-testable without a Store.
type metricTierCoverage struct {
	// dailyDays holds on-disk daily partition keys (YYYY-MM-DD), in any order.
	dailyDays []string
	// coarsePeriods maps canonical coarse resolution name ("1h", "1d") to its
	// on-disk period keys reported by listRollupPeriods.
	coarsePeriods map[string][]string
}

// metricResolutionSelection is the single-resolution routing decision for one
// metric query.
type metricResolutionSelection struct {
	Resolution   config.MetricResolution
	CoveredFrom  time.Time
	Partial      bool
	PromotedStep time.Duration
}

type coarseTierEval struct {
	tier        config.ResolvedMetricTier
	configFloor time.Time
	covers      bool
	tiles       bool
	coveredFrom time.Time
	partial     bool
	hasOnDisk   bool
	onDiskFull  bool
}

// selectMetricResolution chooses the single MetricResolution that serves a
// metric query over [from, to] given the active coarse tiers, daily retention,
// and on-disk partition inventory. It is the single source of truth for
// resolution routing across QueryMetrics, QueryMetricDistribution, batch
// queries, Prometheus range queries, and alerts.
func selectMetricResolution(
	tiers []config.ResolvedMetricTier,
	retentionDays int,
	coverage metricTierCoverage,
	now, from, to time.Time,
	step time.Duration,
	explicitStep bool,
) (metricResolutionSelection, error) {
	if retentionDays <= 0 {
		retentionDays = config.DefaultRetentionDays
	}

	raw10s, raw1m, err := rawResolutionsFromRegistry()
	if err != nil {
		return metricResolutionSelection{}, err
	}

	// Assert that all active resolutions are distinct and strictly increasing
	// so two resolutions can never tie on eligibility.
	if err := validateOrderedDistinctResolutions(raw10s, raw1m, tiers); err != nil {
		return metricResolutionSelection{}, err
	}

	nowUTC := now.UTC()
	fromUTC := from.UTC()
	toUTC := to.UTC()
	if toUTC.Before(fromUTC) {
		fromUTC, toUTC = toUTC, fromUTC
	}

	// When rollups are disabled (no active coarse tiers), preserve existing
	// raw-partition behavior with resolution disclosure and no new refusal.
	if len(tiers) == 0 {
		return selectRawResolution(raw10s, raw1m, step), nil
	}

	todayStart := nowUTC.Truncate(oneDayDuration)
	rawFloor := todayStart.AddDate(0, 0, -retentionDays)

	if rawCoversRange(fromUTC, toUTC, rawFloor, coverage.dailyDays) {
		return selectRawResolution(raw10s, raw1m, step), nil
	}

	// Raw does not cover from; evaluate active coarse tiers in finest-first
	// order.
	evals := make([]coarseTierEval, len(tiers))
	var eligible []int
	var covering []int

	for i, tier := range tiers {
		configFloor := truncateToPeriodBoundary(
			tier.Resolution.PartitionPeriod,
			todayStart.AddDate(0, 0, -tier.RetentionDays),
		)
		onDisk := coverage.coarsePeriods[tier.Resolution.Name]
		coveredFrom, partial, hasOnDisk, onDiskFull := evaluateCoarseOnDiskCoverage(
			tier.Resolution, configFloor, onDisk, fromUTC, toUTC, todayStart,
		)
		configCovers := !fromUTC.Before(configFloor)
		onDiskCovers := onDiskCoversRangeBeforeConfigFloor(
			tier.Resolution, configFloor, onDisk, fromUTC, toUTC,
		)
		covers := configCovers || onDiskCovers
		resDur := tier.Resolution.Duration()
		tiles := step > 0 && step%resDur == 0

		evals[i] = coarseTierEval{
			tier:        tier,
			configFloor: configFloor,
			covers:      covers,
			tiles:       tiles,
			coveredFrom: coveredFrom,
			partial:     partial,
			hasOnDisk:   hasOnDisk,
			onDiskFull:  onDiskFull,
		}
		if covers {
			covering = append(covering, i)
			if tiles {
				eligible = append(eligible, i)
			}
		}
	}

	// Branch A: at least one coarse tier both covers from and tiles step.
	// Among equally complete eligible coarse tiers, choose the coarsest tiling
	// tier so e.g. a 13-month default-step (24h) query reads 1d directly rather
	// than scanning 24x as many 1h buckets; prefer complete on-disk coverage
	// over an incomplete/gapped tier when both are eligible.
	if len(eligible) > 0 {
		chosenIdx := pickBestEligibleCoarseTier(evals, eligible)
		chosen := evals[chosenIdx]
		return metricResolutionSelection{
			Resolution:   chosen.tier.Resolution,
			CoveredFrom:  chosen.coveredFrom,
			Partial:      chosen.partial,
			PromotedStep: step,
		}, nil
	}

	// Branch B: at least one coarse tier covers from, but none tiles step.
	if len(covering) > 0 {
		// covering[0] is the finest covering resolution (smallest workable step).
		finestIdx := covering[0]
		finest := evals[finestIdx]
		minStep := finest.tier.Resolution.Duration()
		if !explicitStep {
			promoted := alignUpStep(step, minStep)
			return metricResolutionSelection{
				Resolution:   finest.tier.Resolution,
				CoveredFrom:  finest.coveredFrom,
				Partial:      finest.partial,
				PromotedStep: promoted,
			}, nil
		}
		return metricResolutionSelection{}, &model.ResolutionUnavailableError{
			From:              fromUTC,
			To:                toUTC,
			RequestedStep:     step,
			MinStep:           minStep,
			ServingResolution: finest.tier.Resolution.Name,
			RetainedBefore:    previousFinerFloor(finestIdx, evals, rawFloor),
		}
	}

	// Branch C: from starts before every configured tier's retention horizon.
	// Serve the covered sub-range from the coarsest configured tier and
	// disclose covered_from (never refuse if the step is tiled or omitted).
	coarsestIdx := len(evals) - 1
	coarsest := evals[coarsestIdx]
	minStep := coarsest.tier.Resolution.Duration()
	if coarsest.tiles {
		return metricResolutionSelection{
			Resolution:   coarsest.tier.Resolution,
			CoveredFrom:  coarsest.coveredFrom,
			Partial:      coarsest.partial,
			PromotedStep: step,
		}, nil
	}
	if !explicitStep {
		promoted := alignUpStep(step, minStep)
		return metricResolutionSelection{
			Resolution:   coarsest.tier.Resolution,
			CoveredFrom:  coarsest.coveredFrom,
			Partial:      coarsest.partial,
			PromotedStep: promoted,
		}, nil
	}
	return metricResolutionSelection{}, &model.ResolutionUnavailableError{
		From:              fromUTC,
		To:                toUTC,
		RequestedStep:     step,
		MinStep:           minStep,
		ServingResolution: coarsest.tier.Resolution.Name,
		RetainedBefore:    previousFinerFloor(coarsestIdx, evals, rawFloor),
	}
}

func rawResolutionsFromRegistry() (config.MetricResolution, config.MetricResolution, error) {
	var raw10s, raw1m config.MetricResolution
	var has10s, has1m bool
	for _, res := range config.MetricResolutions() {
		if res.Coarse {
			continue
		}
		switch res.Seconds {
		case tenSecondSeconds:
			raw10s = res
			has10s = true
		case oneMinuteSeconds:
			raw1m = res
			has1m = true
		}
	}
	if !has10s || !has1m {
		return config.MetricResolution{}, config.MetricResolution{}, errors.New("metric resolution registry missing raw 10s or 1m entry")
	}
	return raw10s, raw1m, nil
}

func validateOrderedDistinctResolutions(raw10s, raw1m config.MetricResolution, tiers []config.ResolvedMetricTier) error {
	if raw10s.Seconds <= 0 || raw1m.Seconds <= raw10s.Seconds || raw10s.Name == raw1m.Name {
		return fmt.Errorf("invalid raw resolution ordering: %s (%ds), %s (%ds)", raw10s.Name, raw10s.Seconds, raw1m.Name, raw1m.Seconds)
	}
	seenNames := map[string]struct{}{
		raw10s.Name: {},
		raw1m.Name:  {},
	}
	prevSeconds := raw1m.Seconds
	prevName := raw1m.Name
	for _, tier := range tiers {
		res := tier.Resolution
		if !res.Coarse || res.Seconds <= 0 {
			return fmt.Errorf("invalid coarse metric tier resolution %q (%ds)", res.Name, res.Seconds)
		}
		if _, dup := seenNames[res.Name]; dup {
			return fmt.Errorf("duplicate metric resolution %q in routing tiers", res.Name)
		}
		if res.Seconds <= prevSeconds {
			return fmt.Errorf("metric resolutions must be strictly increasing: %q (%ds) follows %q (%ds)", res.Name, res.Seconds, prevName, prevSeconds)
		}
		seenNames[res.Name] = struct{}{}
		prevSeconds = res.Seconds
		prevName = res.Name
	}
	return nil
}

func selectRawResolution(raw10s, raw1m config.MetricResolution, step time.Duration) metricResolutionSelection {
	effectiveStep := max(step, minMetricStep)
	chosen := raw10s
	if effectiveStep%rawMinuteStep == 0 {
		chosen = raw1m
	}
	return metricResolutionSelection{
		Resolution:   chosen,
		PromotedStep: effectiveStep,
	}
}

func rawCoversRange(fromUTC, _ time.Time, rawFloor time.Time, dailyDays []string) bool {
	if !fromUTC.Before(rawFloor) {
		return true
	}
	if len(dailyDays) == 0 {
		return false
	}

	// Daily partitions are created lazily (idle days with zero telemetry have
	// no .db file), so the on-disk raw retention floor is the earliest daily
	// partition still retained on disk. If from is at or after that day, raw
	// daily storage has not been pruned past from.
	var earliestDay string
	for _, day := range dailyDays {
		if _, err := time.Parse(dayLayout, day); err != nil {
			continue
		}
		if earliestDay == "" || day < earliestDay {
			earliestDay = day
		}
	}
	if earliestDay == "" {
		return false
	}
	return fromUTC.Format(dayLayout) >= earliestDay
}

func truncateToPeriodBoundary(period config.PartitionPeriod, ts time.Time) time.Time {
	utc := ts.UTC()
	switch period {
	case config.PeriodMonth:
		return time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
	case config.PeriodYear:
		return time.Date(utc.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	}
}

func onDiskCoversRangeBeforeConfigFloor(
	res config.MetricResolution,
	configFloor time.Time,
	onDiskPeriods []string,
	fromUTC, toUTC time.Time,
) bool {
	if !fromUTC.Before(configFloor) || len(onDiskPeriods) == 0 {
		return false
	}
	onDiskSet := make(map[string]struct{}, len(onDiskPeriods))
	var earliestStart time.Time
	for _, pk := range onDiskPeriods {
		start, _, ok := parseRollupPeriodBounds(res.PartitionPeriod, pk)
		if !ok {
			continue
		}
		onDiskSet[pk] = struct{}{}
		if earliestStart.IsZero() || start.Before(earliestStart) {
			earliestStart = start
		}
	}
	if earliestStart.IsZero() || fromUTC.Before(earliestStart) {
		return false
	}
	endCheck := toUTC
	if configFloor.Add(-time.Nanosecond).Before(endCheck) {
		endCheck = configFloor.Add(-time.Nanosecond)
	}
	if endCheck.Before(fromUTC) {
		return false
	}
	for _, pk := range periodKeysInRange(res, fromUTC, endCheck) {
		if _, ok := onDiskSet[pk]; !ok {
			return false
		}
	}
	return true
}

func evaluateCoarseOnDiskCoverage(
	res config.MetricResolution,
	configFloor time.Time,
	onDiskPeriods []string,
	fromUTC, toUTC, todayStart time.Time,
) (coveredFrom time.Time, partial bool, hasOnDisk bool, onDiskFull bool) {
	expected := periodKeysInRange(res, fromUTC, toUTC)
	onDiskSet := make(map[string]struct{}, len(onDiskPeriods))
	var earliestAnyStart time.Time
	for _, pk := range onDiskPeriods {
		start, _, ok := parseRollupPeriodBounds(res.PartitionPeriod, pk)
		if !ok {
			continue
		}
		onDiskSet[pk] = struct{}{}
		if earliestAnyStart.IsZero() || start.Before(earliestAnyStart) {
			earliestAnyStart = start
		}
	}

	firstPresentIdx := -1
	for i, pk := range expected {
		if _, ok := onDiskSet[pk]; ok {
			firstPresentIdx = i
			break
		}
	}

	if firstPresentIdx >= 0 {
		hasOnDisk = true
		firstStart, _, _ := parseRollupPeriodBounds(res.PartitionPeriod, expected[firstPresentIdx])
		if firstStart.After(fromUTC) {
			coveredFrom = firstStart
		}
		for i := firstPresentIdx + 1; i < len(expected); i++ {
			if _, ok := onDiskSet[expected[i]]; ok {
				continue
			}
			pStart, _, ok := parseRollupPeriodBounds(res.PartitionPeriod, expected[i])
			if ok && pStart.Before(todayStart) {
				partial = true
				break
			}
		}
		onDiskFull = coveredFrom.IsZero() && !partial
		return coveredFrom, partial, hasOnDisk, onDiskFull
	}

	// No period overlapping [from, to] exists on disk.
	if !earliestAnyStart.IsZero() {
		if earliestAnyStart.After(fromUTC) {
			coveredFrom = earliestAnyStart
		}
		return coveredFrom, false, false, false
	}
	if configFloor.After(fromUTC) {
		coveredFrom = configFloor
	}
	return coveredFrom, false, false, false
}

func pickBestEligibleCoarseTier(evals []coarseTierEval, eligible []int) int {
	// Prefer a tier with full on-disk coverage (no leading clip, no holes);
	// among equally good tiers, pick the coarsest tiling resolution.
	best := eligible[len(eligible)-1]
	bestRank := coarseTierCompletenessRank(evals[best])
	for i := len(eligible) - 2; i >= 0; i-- {
		idx := eligible[i]
		rank := coarseTierCompletenessRank(evals[idx])
		if rank > bestRank {
			best = idx
			bestRank = rank
		}
	}
	return best
}

func coarseTierCompletenessRank(eval coarseTierEval) int {
	switch {
	case eval.onDiskFull:
		return 3
	case eval.hasOnDisk && !eval.partial:
		return 2
	case eval.hasOnDisk:
		return 1
	default:
		return 0
	}
}

func previousFinerFloor(tierIdx int, evals []coarseTierEval, rawFloor time.Time) time.Time {
	if tierIdx <= 0 {
		return rawFloor
	}
	return evals[tierIdx-1].configFloor
}

func alignUpStep(step, resolution time.Duration) time.Duration {
	if resolution <= 0 {
		return step
	}
	if step <= resolution {
		return resolution
	}
	rem := step % resolution
	if rem == 0 {
		return step
	}
	return step + (resolution - rem)
}

func floorToSeconds(timestamp, bucketSec int64) int64 {
	offset := timestamp % bucketSec
	if offset < 0 {
		offset += bucketSec
	}
	return timestamp - offset
}

// metricPartitionSource abstracts raw daily partitions and coarse rollup
// period partitions behind one scan interface so QueryMetrics and
// QueryMetricDistribution run one single-resolution scan loop without mixing
// resolutions.
type metricPartitionSource struct {
	keys []string
	open func(key string, fn func(db *sql.DB) error) error
	kind string
}

func (s *Store) routeMetricQuery(
	ctx context.Context,
	now, from, effectiveTo time.Time,
	step time.Duration,
	explicitStep bool,
) (metricResolutionSelection, error) {
	if s.archiveMode {
		return s.routeArchiveMetricQuery(ctx, from, effectiveTo, step, explicitStep)
	}

	tiers := s.cfg.EffectiveMetricRollupTiers()
	var coverage metricTierCoverage
	if len(tiers) > 0 {
		retentionDays := s.cfg.RetentionDays
		if retentionDays <= 0 {
			retentionDays = config.DefaultRetentionDays
		}
		rawFloor := now.UTC().Truncate(oneDayDuration).AddDate(0, 0, -retentionDays)
		if from.UTC().Before(rawFloor) {
			dailyDays, err := s.listPartitionDays()
			if err != nil {
				return metricResolutionSelection{}, err
			}
			coverage.dailyDays = dailyDays
			if !rawCoversRange(from.UTC(), effectiveTo.UTC(), rawFloor, dailyDays) {
				coverage.coarsePeriods = make(map[string][]string, len(tiers))
				for _, tier := range tiers {
					periods, err := s.listRollupPeriods(tier.Resolution.Name)
					if err != nil {
						return metricResolutionSelection{}, err
					}
					coverage.coarsePeriods[tier.Resolution.Name] = periods
				}
			}
		}
	}

	return selectMetricResolution(
		tiers,
		s.cfg.RetentionDays,
		coverage,
		now,
		from,
		effectiveTo,
		step,
		explicitStep,
	)
}

func (s *Store) routeArchiveMetricQuery(
	ctx context.Context,
	from, to time.Time,
	step time.Duration,
	explicitStep bool,
) (metricResolutionSelection, error) {
	var (
		hasRollupMeta bool
		metaRow       rollupdb.GetRollupMetaRow
	)
	err := s.withReadPartition(s.archiveDay, func(db *sql.DB) error {
		row, getErr := rollupdb.New(db).GetRollupMeta(ctx)
		if getErr != nil {
			if errors.Is(getErr, sql.ErrNoRows) || strings.Contains(getErr.Error(), "no such table") {
				return nil
			}
			return getErr
		}
		hasRollupMeta = true
		metaRow = row
		return nil
	})
	if err != nil {
		return metricResolutionSelection{}, err
	}

	if hasRollupMeta {
		res, ok := config.MetricResolutionByName(metaRow.ResolutionName)
		if !ok || res.Seconds != metaRow.ResolutionSeconds {
			return metricResolutionSelection{}, fmt.Errorf(
				"archive rollup_meta declares unsupported resolution %q (%ds)",
				metaRow.ResolutionName, metaRow.ResolutionSeconds,
			)
		}
		resDur := res.Duration()
		var coveredFrom time.Time
		if metaRow.PeriodStartTs > 0 {
			periodStart := time.Unix(metaRow.PeriodStartTs, 0).UTC()
			if periodStart.After(from.UTC()) {
				coveredFrom = periodStart
			}
		}
		if step > 0 && step%resDur == 0 {
			return metricResolutionSelection{
				Resolution:   res,
				CoveredFrom:  coveredFrom,
				PromotedStep: step,
			}, nil
		}
		if !explicitStep {
			return metricResolutionSelection{
				Resolution:   res,
				CoveredFrom:  coveredFrom,
				PromotedStep: alignUpStep(step, resDur),
			}, nil
		}
		return metricResolutionSelection{}, &model.ResolutionUnavailableError{
			From:              from.UTC(),
			To:                to.UTC(),
			RequestedStep:     step,
			MinStep:           resDur,
			ServingResolution: res.Name,
			RetainedBefore:    from.UTC(),
		}
	}

	raw10s, raw1m, err := rawResolutionsFromRegistry()
	if err != nil {
		return metricResolutionSelection{}, err
	}
	return selectRawResolution(raw10s, raw1m, step), nil
}

func (s *Store) metricPartitionsForSelection(
	resolution config.MetricResolution,
	from, effectiveTo time.Time,
) (metricPartitionSource, error) {
	if s.archiveMode {
		return metricPartitionSource{
			keys: []string{s.archiveDay},
			open: s.withReadPartition,
			kind: "archive",
		}, nil
	}
	if resolution.Coarse {
		keys := periodKeysInRange(resolution, from, effectiveTo)
		return metricPartitionSource{
			keys: keys,
			open: func(periodKey string, fn func(db *sql.DB) error) error {
				return s.withReadRollupPartition(resolution, periodKey, fn)
			},
			kind: "rollup " + resolution.Name,
		}, nil
	}
	days, err := s.partitionDaysInRange(from, effectiveTo)
	if err != nil {
		return metricPartitionSource{}, err
	}
	// Process days oldest-first so last-value tie-breaking is naturally chronological.
	slices.Reverse(days)
	return metricPartitionSource{
		keys: days,
		open: s.withReadPartition,
		kind: "partition",
	}, nil
}

// resolveMetricScanTable returns the SQLite table name and stored bucket width
// in seconds for a single partition opened under a routed MetricResolution.
//
// Invariant: for coarse resolutions, every partition reads the fixed coarse
// table at the exact routed bucket width. For raw resolutions, the 1m -> 10s
// fallback on an unsealed daily partition (HasMinuteBuckets) is the sole
// permitted intra-query variation, safe because 10s strictly refines 1m
// (60 % 10 == 0) and therefore tiles every step that 1m tiles.
func resolveMetricScanTable(ctx context.Context, db *sql.DB, resolution config.MetricResolution) (string, int64, error) {
	if resolution.Coarse {
		return resolution.TableName, resolution.Seconds, nil
	}
	if resolution.Seconds == oneMinuteSeconds {
		_, checkErr := partitiondb.New(db).HasMinuteBuckets(ctx)
		if checkErr == nil {
			return "metric_buckets_1m", oneMinuteSeconds, nil
		}
		if !errors.Is(checkErr, sql.ErrNoRows) {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", 0, ctxErr
			}
		}
		return "metric_buckets_10s", tenSecondSeconds, nil
	}
	return "metric_buckets_10s", tenSecondSeconds, nil
}
