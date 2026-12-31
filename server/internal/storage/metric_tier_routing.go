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
	minMetricStep         = 10 * time.Second
	rawMinuteStep         = time.Minute
	legacyRawMinuteCutoff = 6 * time.Hour
	sevenDays             = 7 * 24 * time.Hour
	ninetyDays            = 90 * 24 * time.Hour
	oneDayDuration        = 24 * time.Hour
	tenSecondSeconds      = int64(10)
	oneMinuteSeconds      = int64(60)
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
	tier                config.ResolvedMetricTier
	configFloor         time.Time
	earliestOnDiskStart time.Time
	covers              bool
	tiles               bool
	coveredFrom         time.Time
	partial             bool
	hasOnDisk           bool
	hasAnyOnDisk        bool
	onDiskFull          bool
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

	// When rollups are disabled (no active coarse tiers), preserve exact
	// pre-tier raw-partition selection (1m only when range > 6h and step is a
	// minute multiple, otherwise 10s, with no new refusal) while disclosing the
	// serving resolution.
	if len(tiers) == 0 {
		return selectLegacyRawResolution(raw10s, raw1m, fromUTC, toUTC, step), nil
	}

	todayStart := nowUTC.Truncate(oneDayDuration)
	rawFloor := todayStart.AddDate(0, 0, -retentionDays)
	earliestDaily, _, hasDaily := earliestValidDailyStart(coverage.dailyDays)

	// Pre-evaluate on-disk coarse inventory so both raw-fallback detection
	// (early disk-pressure daily pruning) and coarse selection use the exact
	// same authoritative on-disk facts. Only a coarse period actually
	// overlapping the pre-daily slice [from, earliestDaily) may displace
	// configured raw retention; unrelated older rollups must not displace
	// recent raw data.
	anyCoarseTierHasOnDisk := false
	anyCoarseOverlapsPreDaily := false
	preDailyEnd := earliestDaily
	entirelyBeforeDaily := hasDaily && toUTC.Before(earliestDaily)
	if entirelyBeforeDaily {
		preDailyEnd = toUTC.Add(time.Nanosecond)
	}
	for _, tier := range tiers {
		onDisk := coverage.coarsePeriods[tier.Resolution.Name]
		earliest := earliestValidPeriodStart(tier.Resolution.PartitionPeriod, onDisk)
		if !earliest.IsZero() {
			anyCoarseTierHasOnDisk = true
			if hasDaily && fromUTC.Before(earliestDaily) && (!fromUTC.Before(earliest) || entirelyBeforeDaily) &&
				coarseHasOnDiskPeriodOverlapping(tier.Resolution.PartitionPeriod, onDisk, fromUTC, preDailyEnd) {
				anyCoarseOverlapsPreDaily = true
			}
		}
	}

	if rawCoversRange(fromUTC, rawFloor, earliestDaily, hasDaily, anyCoarseOverlapsPreDaily) {
		return selectEnabledRawResolution(raw10s, raw1m, nowUTC, fromUTC, toUTC, step, explicitStep)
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
		earliestOnDisk := earliestValidPeriodStart(tier.Resolution.PartitionPeriod, onDisk)
		coveredFrom, partial, hasOnDiskInRange, onDiskFull := evaluateCoarseOnDiskCoverage(
			tier.Resolution, configFloor, onDisk, fromUTC, toUTC, todayStart,
		)

		// On-disk coverage is authoritative whenever coarse rollup files exist:
		// a tier whose earliest retained file starts after from (or that has no
		// files while another tier retains coarse data) does not cover from.
		// When no coarse tier has any files on disk yet (fresh/empty store),
		// fall back to configured retention floors.
		var covers bool
		if anyCoarseTierHasOnDisk {
			covers = !earliestOnDisk.IsZero() && !fromUTC.Before(earliestOnDisk)
		} else {
			covers = !fromUTC.Before(configFloor)
		}

		resDur := tier.Resolution.Duration()
		tiles := step > 0 && step%resDur == 0

		evals[i] = coarseTierEval{
			tier:                tier,
			configFloor:         configFloor,
			earliestOnDiskStart: earliestOnDisk,
			covers:              covers,
			tiles:               tiles,
			coveredFrom:         coveredFrom,
			partial:             partial,
			hasOnDisk:           hasOnDiskInRange,
			hasAnyOnDisk:        !earliestOnDisk.IsZero(),
			onDiskFull:          onDiskFull,
		}
		if covers {
			covering = append(covering, i)
			if tiles {
				eligible = append(eligible, i)
			}
		}
	}

	// Branch A: at least one coarse tier both covers from and tiles step.
	// For explicit steps, prefer the finest equally complete eligible tier so
	// callers keep the sharpest boundary alignment (e.g. explicit 24h starting
	// at noon served from 1h when 1h covers the window). For omitted/default
	// steps (>90d defaulting to 24h), prefer the coarsest equally complete tier
	// so multi-month default-step queries read 1d directly.
	if len(eligible) > 0 {
		chosenIdx := pickBestEligibleCoarseTier(evals, eligible, explicitStep)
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
			RetainedBefore:    previousFinerFloor(finestIdx, evals, rawFloor, coverage.dailyDays),
		}
	}

	// Branch C: from starts before every retained tier's coverage horizon.
	// Serve the covered sub-range from the coarsest tier that actually has
	// on-disk files (falling back to the coarsest configured tier only when
	// all coarse inventories are empty) and disclose covered_from.
	coarsestIdx := len(evals) - 1
	if anyCoarseTierHasOnDisk {
		for i := len(evals) - 1; i >= 0; i-- {
			if evals[i].hasAnyOnDisk {
				coarsestIdx = i
				break
			}
		}
	}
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
		RetainedBefore:    previousFinerFloor(coarsestIdx, evals, rawFloor, coverage.dailyDays),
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

// selectLegacyRawResolution preserves exact pre-tier raw selection behavior
// when rollups are disabled or when RawOnly is forced (alerts): sub-10s floors
// to 10s, 1m is used only when the range exceeds 6 hours and step divides 1m,
// and non-10s steps like 15s are accepted without refusal.
func selectLegacyRawResolution(
	raw10s, raw1m config.MetricResolution,
	fromUTC, toUTC time.Time,
	step time.Duration,
) metricResolutionSelection {
	effectiveStep := max(step, minMetricStep)
	chosen := raw10s
	if toUTC.Sub(fromUTC) > legacyRawMinuteCutoff && effectiveStep%rawMinuteStep == 0 {
		chosen = raw1m
	}
	return metricResolutionSelection{
		Resolution:   chosen,
		PromotedStep: effectiveStep,
	}
}

// selectEnabledRawResolution selects a raw resolution (10s or 1m) when coarse
// rollups are enabled. Steps finer than 10s keep the existing 10s floor; steps
// above 10s that are not divisible by 10s (for example 15s) are refused when
// explicit or promoted to the next 10s multiple when omitted so stored 10s
// buckets are never split across aggregation boundaries.
func selectEnabledRawResolution(
	raw10s, raw1m config.MetricResolution,
	nowUTC, fromUTC, toUTC time.Time,
	step time.Duration,
	explicitStep bool,
) (metricResolutionSelection, error) {
	effectiveStep := max(step, minMetricStep)
	raw10sDur := raw10s.Duration()
	if effectiveStep%raw10sDur != 0 {
		if explicitStep {
			return metricResolutionSelection{}, &model.ResolutionUnavailableError{
				From:              fromUTC,
				To:                toUTC,
				RequestedStep:     step,
				MinStep:           raw10sDur,
				ServingResolution: raw10s.Name,
				RetainedBefore:    nowUTC,
			}
		}
		effectiveStep = alignUpStep(effectiveStep, raw10sDur)
	}
	chosen := raw10s
	if effectiveStep%rawMinuteStep == 0 {
		chosen = raw1m
	}
	return metricResolutionSelection{
		Resolution:   chosen,
		PromotedStep: effectiveStep,
	}, nil
}

func earliestValidDailyStart(dailyDays []string) (time.Time, string, bool) {
	var earliestDay string
	var earliestStart time.Time
	for _, day := range dailyDays {
		parsed, err := time.Parse(dayLayout, day)
		if err != nil {
			continue
		}
		if earliestDay == "" || day < earliestDay {
			earliestDay = day
			earliestStart = parsed.UTC()
		}
	}
	if earliestDay == "" {
		return time.Time{}, "", false
	}
	return earliestStart, earliestDay, true
}

func rawCoversRange(fromUTC, rawFloor, earliestDaily time.Time, hasDaily, anyCoarseOverlapsPreDaily bool) bool {
	if hasDaily {
		// Daily partitions exist on disk. If from is at or after the earliest
		// retained daily partition, raw daily storage has not been pruned past
		// from (idle days with zero telemetry have no .db file due to lazy creation).
		if !fromUTC.Before(earliestDaily) {
			return true
		}
		// from predates the earliest retained daily partition on disk. If a
		// coarse rollup period actually overlaps [from, earliestDaily) (for
		// example, daily partitions were pruned early under disk pressure
		// inside retention_days), route to coarse. Unrelated older coarse
		// periods must not displace recent raw data.
		if anyCoarseOverlapsPreDaily {
			return false
		}
		return !fromUTC.Before(rawFloor)
	}

	// No daily partitions exist on disk (fresh or idle store). Fall back to
	// the configured raw retention floor so recent queries still route to raw
	// while older queries route to coarse tiers.
	return !fromUTC.Before(rawFloor)
}

func coarseHasOnDiskPeriodOverlapping(
	period config.PartitionPeriod,
	onDiskPeriods []string,
	rangeStart, rangeEnd time.Time,
) bool {
	for _, pk := range onDiskPeriods {
		start, end, ok := parseRollupPeriodBounds(period, pk)
		if !ok {
			continue
		}
		if start.Before(rangeEnd) && end.After(rangeStart) {
			return true
		}
	}
	return false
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

func earliestValidPeriodStart(period config.PartitionPeriod, onDiskPeriods []string) time.Time {
	var earliest time.Time
	for _, pk := range onDiskPeriods {
		start, _, ok := parseRollupPeriodBounds(period, pk)
		if !ok {
			continue
		}
		if earliest.IsZero() || start.Before(earliest) {
			earliest = start
		}
	}
	return earliest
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
			// Entire request predates the earliest retained period on disk ->
			// leading-edge clip, not an interior hole.
			return earliestAnyStart, false, false, false
		}
		// from is at or after the earliest retained period on disk, yet every
		// expected period in [from, to] is absent. If at least one expected
		// period is historical (before todayStart), the query falls inside a
		// missing interior period and must disclose partial=true.
		for _, pk := range expected {
			pStart, _, ok := parseRollupPeriodBounds(res.PartitionPeriod, pk)
			if ok && pStart.Before(todayStart) {
				return time.Time{}, true, false, false
			}
		}
		return time.Time{}, false, false, false
	}
	if configFloor.After(fromUTC) {
		coveredFrom = configFloor
	}
	return coveredFrom, false, false, false
}

func pickBestEligibleCoarseTier(evals []coarseTierEval, eligible []int, explicitStep bool) int {
	if explicitStep {
		// For explicit steps, choose the finest equally complete eligible tier
		// so boundary alignment stays as sharp as retained storage allows.
		best := eligible[0]
		bestRank := coarseTierCompletenessRank(evals[best])
		for i := 1; i < len(eligible); i++ {
			idx := eligible[i]
			rank := coarseTierCompletenessRank(evals[idx])
			if rank > bestRank {
				best = idx
				bestRank = rank
			}
		}
		return best
	}

	// For omitted/default steps, choose the coarsest equally complete eligible
	// tier so long-horizon default-step queries read 1d directly.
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

func previousFinerFloor(tierIdx int, evals []coarseTierEval, rawFloor time.Time, dailyDays []string) time.Time {
	if tierIdx <= 0 {
		if earliestDaily, _, ok := earliestValidDailyStart(dailyDays); ok && earliestDaily.After(rawFloor) {
			return earliestDaily
		}
		return rawFloor
	}
	prev := evals[tierIdx-1]
	if !prev.earliestOnDiskStart.IsZero() && prev.earliestOnDiskStart.After(prev.configFloor) {
		return prev.earliestOnDiskStart
	}
	return prev.configFloor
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

// ResolveMetricQueryStep resolves the effective bucket aggregation step for a
// metric window using the store's tier routing rules. It satisfies
// batchmetrics.MetricStepPromoter so batch queries with an omitted step can
// promote consistently across current and comparison windows before executing
// leaves or charging budgets.
func (s *Store) ResolveMetricQueryStep(
	ctx context.Context,
	from, to time.Time,
	exclusiveTo bool,
	step time.Duration,
	explicitStep bool,
) (time.Duration, error) {
	now := s.currentTimeUTC()
	fromUTC := from.UTC()
	toUTC := to.UTC()
	if toUTC.Before(fromUTC) {
		fromUTC, toUTC = toUTC, fromUTC
	}
	effectiveTo := toUTC
	if exclusiveTo && toUTC.After(fromUTC) {
		effectiveTo = toUTC.Add(-time.Nanosecond)
	}
	if step <= 0 {
		step = defaultStepForRange(toUTC.Sub(fromUTC))
	}
	sel, err := s.routeMetricQuery(ctx, now, fromUTC, effectiveTo, step, explicitStep, false)
	if err != nil {
		return 0, err
	}
	return max(sel.PromotedStep, minMetricStep), nil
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
	rawOnly bool,
) (metricResolutionSelection, error) {
	if s.archiveMode {
		return s.routeArchiveMetricQuery(ctx, from, effectiveTo, step, explicitStep)
	}

	if rawOnly {
		raw10s, raw1m, err := rawResolutionsFromRegistry()
		if err != nil {
			return metricResolutionSelection{}, err
		}
		return selectLegacyRawResolution(raw10s, raw1m, from.UTC(), effectiveTo.UTC(), step), nil
	}

	tiers := s.cfg.EffectiveMetricRollupTiers()
	var coverage metricTierCoverage
	if len(tiers) > 0 {
		dailyDays, err := s.listPartitionDays()
		if err != nil {
			return metricResolutionSelection{}, err
		}
		coverage.dailyDays = dailyDays

		// Only scan coarse rollup directories when from is not already covered
		// by an existing on-disk daily partition (that is, when daily storage
		// is empty or from predates the earliest retained daily partition on
		// disk). This keeps normal recent queries free of rollup ReadDir calls
		// while catching early disk-pressure daily pruning inside retention_days.
		earliestDaily, _, hasDaily := earliestValidDailyStart(dailyDays)
		if !hasDaily || from.UTC().Before(earliestDaily) {
			coverage.coarsePeriods = make(map[string][]string, len(tiers))
			for _, tier := range tiers {
				periods, listErr := s.listRollupPeriods(tier.Resolution.Name)
				if listErr != nil {
					return metricResolutionSelection{}, listErr
				}
				coverage.coarsePeriods[tier.Resolution.Name] = periods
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
	return selectEnabledRawResolution(raw10s, raw1m, s.currentTimeUTC(), from.UTC(), to.UTC(), step, explicitStep)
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
