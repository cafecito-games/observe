// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
)

var (
	// ErrInvalidBackfillOption is returned when backfill flags or configuration
	// fail validation before any storage work begins.
	ErrInvalidBackfillOption = errors.New("invalid backfill option")

	// ErrBackfillIncomplete is returned alongside a populated BackfillReport
	// when one or more requested days were unavailable, unusable, or refused as
	// partial without --allow-partial.
	ErrBackfillIncomplete = errors.New("rollup backfill incomplete")
)

// BackfillSource controls where BackfillRollupTiers reads daily partitions from.
type BackfillSource string

const (
	// BackfillSourceAuto reads a local daily partition when present and falls
	// back to downloading from the configured cold archive otherwise.
	BackfillSourceAuto BackfillSource = "auto"
	// BackfillSourceLocal reads only local daily partitions and never accesses
	// object storage.
	BackfillSourceLocal BackfillSource = "local"
	// BackfillSourceArchive reads only archived daily partitions from object
	// storage into fresh private temporary directories.
	BackfillSourceArchive BackfillSource = "archive"
)

// BackfillOptions configures a (*Store).BackfillRollupTiers run.
type BackfillOptions struct {
	From         time.Time
	To           time.Time
	Tiers        []string
	Source       BackfillSource
	Archiver     archive.Archiver
	DryRun       bool
	AllowPartial bool
	Now          time.Time
	Progress     func(BackfillProgress)
}

// BackfillProgress reports per-day completion progress for operator feedback on stderr.
type BackfillProgress struct {
	Day            string
	Index          int
	Total          int
	Status         string // "processed", "skipped", "unavailable"
	Source         string // "local", "archive", "none"
	BucketsWritten int64
	Reason         string
}

// BackfillTierReport summarizes backfill work for one coarse rollup tier.
type BackfillTierReport struct {
	Tier           string `json:"tier"`
	DaysProcessed  int    `json:"days_processed"`
	DaysSkipped    int    `json:"days_skipped"`
	DaysFailed     int    `json:"days_failed"`
	BucketsWritten int64  `json:"buckets_written"`
}

// BackfillUnavailableDay records a requested day that could not be rolled up.
type BackfillUnavailableDay struct {
	Day    string `json:"day"`
	Reason string `json:"reason"`
}

// BackfillPartialBucket identifies a coarse bucket whose covered window or days
// are incomplete.
type BackfillPartialBucket struct {
	Tier        string `json:"tier"`
	PeriodKey   string `json:"period_key"`
	Day         string `json:"day"`
	BucketTS    int64  `json:"bucket_ts"`
	BucketStart string `json:"bucket_start"`
	Reason      string `json:"reason"`
}

// BackfillReport is the machine-readable summary emitted by BackfillRollupTiers.
type BackfillReport struct {
	From            string                   `json:"from"`
	To              string                   `json:"to"`
	Source          BackfillSource           `json:"source"`
	DryRun          bool                     `json:"dry_run"`
	AllowPartial    bool                     `json:"allow_partial"`
	Tiers           []BackfillTierReport     `json:"tiers"`
	DaysTotal       int                      `json:"days_total"`
	DaysProcessed   int                      `json:"days_processed"`
	DaysSkipped     int                      `json:"days_skipped"`
	DaysUnavailable int                      `json:"days_unavailable"`
	BucketsWritten  int64                    `json:"buckets_written"`
	UnavailableDays []BackfillUnavailableDay `json:"unavailable_days,omitempty"`
	PartialBuckets  []BackfillPartialBucket  `json:"partial_buckets,omitempty"`
	Warnings        []string                 `json:"warnings,omitempty"`
}

// ParseBackfillSource validates and normalizes the --source flag value.
func ParseBackfillSource(raw string) (BackfillSource, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(BackfillSourceAuto):
		return BackfillSourceAuto, nil
	case string(BackfillSourceLocal):
		return BackfillSourceLocal, nil
	case string(BackfillSourceArchive):
		return BackfillSourceArchive, nil
	default:
		return "", fmt.Errorf("%w: unsupported --source %q (allowed: local, archive, auto)", ErrInvalidBackfillOption, raw)
	}
}

func supportedCoarseTierNamesList() string {
	coarse := config.SupportedCoarseResolutions()
	parts := make([]string, 0, len(coarse))
	for _, res := range coarse {
		if res.Name == "1d" {
			parts = append(parts, "1d (24h)")
		} else {
			parts = append(parts, res.Name)
		}
	}
	return strings.Join(parts, ", ")
}

// ValidateBackfillTierNames validates requested --tier values against the
// compiled-in coarse resolution registry before config or storage is opened.
func ValidateBackfillTierNames(tiers []string) error {
	for _, raw := range tiers {
		trimmed := strings.TrimSpace(raw)
		res, ok := config.MetricResolutionByName(trimmed)
		if !ok || !res.Coarse {
			return fmt.Errorf(
				"%w: unsupported coarse tier %q (supported coarse resolutions: %s)",
				ErrInvalidBackfillOption, raw, supportedCoarseTierNamesList(),
			)
		}
	}
	return nil
}

// ResolveBackfillTiers validates requested --tier values against both the
// compiled-in coarse resolution registry and the server's configured tiers.
// When requested is empty, all configured server coarse tiers are returned.
func ResolveBackfillTiers(cfg config.StorageConfig, requested []string) ([]config.ResolvedMetricTier, error) {
	if err := ValidateBackfillTierNames(requested); err != nil {
		return nil, err
	}

	configured := cfg.EffectiveMetricRollupTiers()
	configuredByName := make(map[string]config.ResolvedMetricTier, len(configured))
	configuredNames := make([]string, 0, len(configured))
	for _, tier := range configured {
		configuredByName[tier.Resolution.Name] = tier
		configuredNames = append(configuredNames, tier.Resolution.Name)
	}

	if len(requested) == 0 {
		if len(configured) == 0 {
			return nil, fmt.Errorf("%w: no coarse metric rollup tiers are configured for this server", ErrInvalidBackfillOption)
		}
		return configured, nil
	}

	selectedByName := make(map[string]config.ResolvedMetricTier, len(requested))
	for _, raw := range requested {
		res, _ := config.MetricResolutionByName(strings.TrimSpace(raw))
		tier, ok := configuredByName[res.Name]
		if !ok {
			if len(configuredNames) == 0 {
				return nil, fmt.Errorf(
					"%w: tier %q is not configured for this server (coarse metric rollups are disabled)",
					ErrInvalidBackfillOption, res.Name,
				)
			}
			return nil, fmt.Errorf(
				"%w: tier %q is not configured for this server (configured tiers: %s)",
				ErrInvalidBackfillOption, res.Name, strings.Join(configuredNames, ", "),
			)
		}
		selectedByName[res.Name] = tier
	}

	selected := make([]config.ResolvedMetricTier, 0, len(selectedByName))
	for _, tier := range selectedByName {
		selected = append(selected, tier)
	}
	slices.SortFunc(selected, func(a, b config.ResolvedMetricTier) int {
		if a.Resolution.Seconds < b.Resolution.Seconds {
			return -1
		}
		if a.Resolution.Seconds > b.Resolution.Seconds {
			return 1
		}
		return strings.Compare(a.Resolution.Name, b.Resolution.Name)
	})
	return selected, nil
}

// BackfillRollupTiers populates configured coarse rollup tiers across the
// inclusive UTC date range [opts.From, opts.To] from local and/or archived
// daily partitions. It shares the exact bucket-building pipeline and
// rollup_source_days ledger used by daily sealing, is resumable and idempotent,
// and in DryRun mode opens coarse partitions read-only without creating files.
func (s *Store) BackfillRollupTiers(ctx context.Context, opts BackfillOptions) (BackfillReport, error) {
	if s.readOnly && (!opts.DryRun || s.archiveMode) {
		return BackfillReport{}, ErrReadOnly
	}
	if opts.From.IsZero() || opts.To.IsZero() {
		return BackfillReport{}, fmt.Errorf("%w: both from and to UTC dates are required", ErrInvalidBackfillOption)
	}
	fromDay := time.Date(opts.From.UTC().Year(), opts.From.UTC().Month(), opts.From.UTC().Day(), 0, 0, 0, 0, time.UTC)
	toDay := time.Date(opts.To.UTC().Year(), opts.To.UTC().Month(), opts.To.UTC().Day(), 0, 0, 0, 0, time.UTC)
	if toDay.Before(fromDay) {
		return BackfillReport{}, fmt.Errorf(
			"%w: from date %s must not be after to date %s",
			ErrInvalidBackfillOption, fromDay.Format(dayLayout), toDay.Format(dayLayout),
		)
	}

	sourceMode, err := ParseBackfillSource(string(opts.Source))
	if err != nil {
		return BackfillReport{}, err
	}

	selectedTiers, err := ResolveBackfillTiers(s.cfg, opts.Tiers)
	if err != nil {
		return BackfillReport{}, err
	}

	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if !opts.DryRun {
		if err := s.Flush(ctx); err != nil {
			return BackfillReport{}, fmt.Errorf("flush before rollup backfill: %w", err)
		}
	}

	now := opts.Now.UTC()
	if opts.Now.IsZero() {
		now = s.currentTimeUTC()
	}

	days := enumerateUTCDays(fromDay, toDay)
	requestedDaysSet := make(map[string]struct{}, len(days))
	for _, day := range days {
		requestedDaysSet[day] = struct{}{}
	}

	type dryRunPeriodKey struct {
		resolutionName string
		periodKey      string
	}
	var previewedSnapshots map[dryRunPeriodKey]map[int64]seriesSnapshotDetails
	if opts.DryRun {
		previewedSnapshots = make(map[dryRunPeriodKey]map[int64]seriesSnapshotDetails)
	}

	report := BackfillReport{
		From:         fromDay.Format(dayLayout),
		To:           toDay.Format(dayLayout),
		Source:       sourceMode,
		DryRun:       opts.DryRun,
		AllowPartial: opts.AllowPartial,
		Tiers:        make([]BackfillTierReport, len(selectedTiers)),
		DaysTotal:    len(days),
	}
	for i, tier := range selectedTiers {
		report.Tiers[i] = BackfillTierReport{Tier: tier.Resolution.Name}
	}

	for dayIdx, day := range days {
		if err := ctx.Err(); err != nil {
			return report, err
		}

		dayTime, _ := time.Parse(dayLayout, day)
		dayUTC := dayTime.UTC()

		type pendingTier struct {
			index      int
			resolution config.MetricResolution
			periodKey  string
		}
		var (
			pending        []pendingTier
			checkFailMsgs  []string
			dayBucketsDone int64
		)

		for tierIdx, tier := range selectedTiers {
			periodKey := periodKeyFor(tier.Resolution, dayUTC)
			recorded, checkErr := s.hasRollupSourceDayDryRun(ctx, tier.Resolution, periodKey, day)
			if checkErr != nil {
				report.Tiers[tierIdx].DaysFailed++
				checkFailMsgs = append(checkFailMsgs, fmt.Sprintf("tier %s: %v", tier.Resolution.Name, checkErr))
				continue
			}
			if recorded {
				report.Tiers[tierIdx].DaysSkipped++
				continue
			}
			pending = append(pending, pendingTier{
				index:      tierIdx,
				resolution: tier.Resolution,
				periodKey:  periodKey,
			})
		}

		if len(pending) == 0 && len(checkFailMsgs) == 0 {
			report.DaysSkipped++
			if opts.Progress != nil {
				opts.Progress(BackfillProgress{
					Day:    day,
					Index:  dayIdx + 1,
					Total:  len(days),
					Status: "skipped",
					Source: "none",
				})
			}
			continue
		}

		if len(pending) == 0 {
			reason := strings.Join(checkFailMsgs, "; ")
			report.DaysUnavailable++
			report.UnavailableDays = append(report.UnavailableDays, BackfillUnavailableDay{
				Day:    day,
				Reason: reason,
			})
			if opts.Progress != nil {
				opts.Progress(BackfillProgress{
					Day:    day,
					Index:  dayIdx + 1,
					Total:  len(days),
					Status: "unavailable",
					Source: "none",
					Reason: reason,
				})
			}
			continue
		}

		sourceDB, sourceOrigin, cleanupSource, unavailableReason, openErr := s.openBackfillSourceDay(
			ctx, day, sourceMode, opts.Archiver, opts.DryRun,
		)
		if openErr != nil {
			if cleanupSource != nil {
				cleanupSource()
			}
			if errors.Is(openErr, context.Canceled) || errors.Is(openErr, context.DeadlineExceeded) {
				return report, openErr
			}
			unavailableReason = openErr.Error()
		}
		if unavailableReason != "" {
			if cleanupSource != nil {
				cleanupSource()
			}
			for _, item := range pending {
				report.Tiers[item.index].DaysFailed++
			}
			allReasons := append(checkFailMsgs, unavailableReason)
			reason := strings.Join(allReasons, "; ")
			report.DaysUnavailable++
			report.UnavailableDays = append(report.UnavailableDays, BackfillUnavailableDay{
				Day:    day,
				Reason: reason,
			})
			if opts.Progress != nil {
				opts.Progress(BackfillProgress{
					Day:    day,
					Index:  dayIdx + 1,
					Total:  len(days),
					Status: "unavailable",
					Source: sourceOrigin,
					Reason: reason,
				})
			}
			continue
		}

		sourceKind, probeReason, probeErr := probeBackfillSourceKind(ctx, sourceDB)
		if probeErr != nil {
			cleanupSource()
			if errors.Is(probeErr, context.Canceled) || errors.Is(probeErr, context.DeadlineExceeded) {
				return report, probeErr
			}
			probeReason = probeErr.Error()
		}
		if probeReason != "" {
			cleanupSource()
			for _, item := range pending {
				report.Tiers[item.index].DaysFailed++
			}
			allReasons := append(checkFailMsgs, probeReason)
			reason := strings.Join(allReasons, "; ")
			report.DaysUnavailable++
			report.UnavailableDays = append(report.UnavailableDays, BackfillUnavailableDay{
				Day:    day,
				Reason: reason,
			})
			if opts.Progress != nil {
				opts.Progress(BackfillProgress{
					Day:    day,
					Index:  dayIdx + 1,
					Total:  len(days),
					Status: "unavailable",
					Source: sourceOrigin,
					Reason: reason,
				})
			}
			continue
		}

		tierFailures := append([]string(nil), checkFailMsgs...)
		for _, item := range pending {
			if ctxErr := ctx.Err(); ctxErr != nil {
				cleanupSource()
				return report, ctxErr
			}

			partialCfg := coarsePartialCheckConfig{
				enforce:      true,
				allowPartial: opts.AllowPartial,
				now:          now,
				periodKey:    item.periodKey,
				dayAvailable: func(coveredDay string) bool {
					if _, inRange := requestedDaysSet[coveredDay]; inRange {
						return true
					}
					coveredTime, parseErr := time.Parse(dayLayout, coveredDay)
					if parseErr != nil {
						return false
					}
					coveredPeriod := periodKeyFor(item.resolution, coveredTime.UTC())
					ok, err := s.hasRollupSourceDayDryRun(ctx, item.resolution, coveredPeriod, coveredDay)
					return err == nil && ok
				},
			}

			var (
				buildRes    coarseRollupBuildResult
				dayResolved map[int64]seriesSnapshotDetails
				buildErr    error
			)
			if opts.DryRun {
				pKey := dryRunPeriodKey{resolutionName: item.resolution.Name, periodKey: item.periodKey}
				buildRes, dayResolved, buildErr = s.dryRunCoarseRollupFromSource(
					ctx, sourceDB, item.resolution, item.periodKey, day, sourceKind, partialCfg, previewedSnapshots[pKey],
				)
				if buildErr == nil && len(dayResolved) > 0 {
					periodMap := previewedSnapshots[pKey]
					if periodMap == nil {
						periodMap = make(map[int64]seriesSnapshotDetails, len(dayResolved))
						previewedSnapshots[pKey] = periodMap
					}
					maps.Copy(periodMap, dayResolved)
				}
			} else {
				start := time.Now()
				buildErr = s.withWriteRollupPartitionUsage(item.resolution, item.periodKey, func(destDB *sql.DB) (map[string]int64, error) {
					var innerErr error
					buildRes, innerErr = buildCoarseRollupFromSource(
						ctx, sourceDB, destDB, s.metaReadDB, item.resolution, day, sourceKind, now, partialCfg,
					)
					if innerErr != nil {
						return nil, innerErr
					}
					return buildRes.projectUsageDelta, nil
				})
				if buildErr == nil && !buildRes.skipped {
					if buildRes.writeOps > 0 {
						s.rollupWriteOps.Add(buildRes.writeOps)
					}
					s.recordRollupBuildDuration(item.resolution.Name, time.Since(start))
					s.recordRollupRowsWritten(item.resolution.Name, buildRes.rowsWritten)
					s.recordRollupSketchDecodeFailed(item.resolution.Name, buildRes.sketchDecodeFails)
				}
			}

			if buildErr != nil {
				if errors.Is(buildErr, context.Canceled) || errors.Is(buildErr, context.DeadlineExceeded) {
					cleanupSource()
					return report, buildErr
				}
				report.Tiers[item.index].DaysFailed++
				if len(buildRes.partialBuckets) > 0 {
					report.PartialBuckets = append(report.PartialBuckets, buildRes.partialBuckets...)
				}
				tierFailures = append(tierFailures, fmt.Sprintf("tier %s: %v", item.resolution.Name, buildErr))
				continue
			}
			if buildRes.skipped {
				report.Tiers[item.index].DaysSkipped++
				continue
			}

			report.Tiers[item.index].DaysProcessed++
			report.Tiers[item.index].BucketsWritten += buildRes.rowsWritten
			dayBucketsDone += buildRes.rowsWritten
			if len(buildRes.partialBuckets) > 0 {
				report.PartialBuckets = append(report.PartialBuckets, buildRes.partialBuckets...)
			}
			if len(buildRes.missingSeriesIDs) > 0 {
				warning := fmt.Sprintf(
					"day %s tier %s: metric_series snapshot incomplete for %d series (missing from both meta.db and source partition)",
					day, item.resolution.Name, len(buildRes.missingSeriesIDs),
				)
				report.Warnings = append(report.Warnings, warning)
				s.logger().Warn("incomplete coarse metric_series snapshot during backfill",
					"day", day,
					"tier", item.resolution.Name,
					"missing_series_count", len(buildRes.missingSeriesIDs),
				)
			}
		}

		cleanupSource()

		if len(tierFailures) > 0 {
			reason := strings.Join(tierFailures, "; ")
			report.DaysUnavailable++
			report.UnavailableDays = append(report.UnavailableDays, BackfillUnavailableDay{
				Day:    day,
				Reason: reason,
			})
			if opts.Progress != nil {
				opts.Progress(BackfillProgress{
					Day:            day,
					Index:          dayIdx + 1,
					Total:          len(days),
					Status:         "unavailable",
					Source:         sourceOrigin,
					BucketsWritten: dayBucketsDone,
					Reason:         reason,
				})
			}
			continue
		}

		report.DaysProcessed++
		if opts.Progress != nil {
			opts.Progress(BackfillProgress{
				Day:            day,
				Index:          dayIdx + 1,
				Total:          len(days),
				Status:         "processed",
				Source:         sourceOrigin,
				BucketsWritten: dayBucketsDone,
			})
		}
	}

	var totalBuckets int64
	for _, tierReport := range report.Tiers {
		totalBuckets += tierReport.BucketsWritten
	}
	report.BucketsWritten = totalBuckets

	if report.DaysUnavailable > 0 {
		names := make([]string, 0, len(report.UnavailableDays))
		for _, item := range report.UnavailableDays {
			names = append(names, item.Day)
		}
		return report, fmt.Errorf(
			"%w: %d of %d requested day(s) could not be backfilled (%s)",
			ErrBackfillIncomplete, report.DaysUnavailable, report.DaysTotal, strings.Join(names, ", "),
		)
	}
	return report, nil
}

func enumerateUTCDays(fromDay, toDay time.Time) []string {
	var days []string
	for cursor := fromDay; !cursor.After(toDay); cursor = cursor.AddDate(0, 0, 1) {
		days = append(days, cursor.Format(dayLayout))
	}
	return days
}

// hasRollupSourceDayDryRun checks rollup_source_days read-only without creating
// coarse rollup files, tier directories, or WAL/SHM sidecars.
func (s *Store) hasRollupSourceDayDryRun(
	ctx context.Context,
	res config.MetricResolution,
	periodKey string,
	day string,
) (bool, error) {
	var recorded bool
	err := s.withDryRunReadRollupPartition(res, periodKey, func(db *sql.DB) error {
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

func (s *Store) openBackfillSourceDay(
	ctx context.Context,
	day string,
	sourceMode BackfillSource,
	archiver archive.Archiver,
	dryRun bool,
) (db *sql.DB, origin string, cleanup func(), unavailableReason string, err error) {
	partPath := s.partitionPath(day)
	localExists := false
	if sourceMode == BackfillSourceLocal || sourceMode == BackfillSourceAuto {
		if _, statErr := os.Stat(partPath); statErr == nil {
			localExists = true
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return nil, "local", nil, "", fmt.Errorf("stat local partition %q: %w", partPath, statErr)
		}
	}

	if localExists {
		if dryRun {
			localDB, cleanupTemp, openErr := openZeroMutationReadDB(partPath)
			if openErr != nil {
				return nil, "local", nil, fmt.Sprintf("open local partition %q: %v", partPath, openErr), nil
			}
			return localDB, "local", func() {
				_ = localDB.Close()
				cleanupTemp()
			}, "", nil
		}
		localDB, openErr := openReaderDB(partPath, false)
		if openErr != nil {
			return nil, "local", nil, fmt.Sprintf("open local partition %q: %v", partPath, openErr), nil
		}
		return localDB, "local", func() { _ = localDB.Close() }, "", nil
	}

	if sourceMode == BackfillSourceLocal {
		return nil, "local", nil, fmt.Sprintf("local partition %s.db not found", day), nil
	}

	if archiver == nil {
		if sourceMode == BackfillSourceAuto {
			return nil, "none", nil, fmt.Sprintf("local partition %s.db not found and no archive configured", day), nil
		}
		return nil, "archive", nil, "no archive configured", nil
	}

	tmpDir, err := os.MkdirTemp("", "observe-backfill-*")
	if err != nil {
		return nil, "archive", nil, "", fmt.Errorf("create temp backfill dir: %w", err)
	}
	if chmodErr := os.Chmod(tmpDir, privateDirMode); chmodErr != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, "archive", nil, "", fmt.Errorf("restrict temp backfill dir %q: %w", tmpDir, chmodErr)
	}

	cleanupDir := func() {
		_ = os.RemoveAll(tmpDir)
	}

	dstPath := filepath.Join(tmpDir, day+".db")
	if dlErr := archiver.DownloadPartition(ctx, day, dstPath); dlErr != nil {
		cleanupDir()
		if errors.Is(dlErr, context.Canceled) || errors.Is(dlErr, context.DeadlineExceeded) {
			return nil, "archive", nil, "", dlErr
		}
		return nil, "archive", nil, fmt.Sprintf("download archived partition %s: %v", day, dlErr), nil
	}

	archiveDB, openErr := openReaderDB(dstPath, true)
	if openErr != nil {
		cleanupDir()
		return nil, "archive", nil, fmt.Sprintf("open archived partition %s as sqlite: %v", day, openErr), nil
	}
	return archiveDB, "archive", func() {
		_ = archiveDB.Close()
		cleanupDir()
	}, "", nil
}

func probeBackfillSourceKind(ctx context.Context, sourceDB *sql.DB) (coarseRollupSourceKind, string, error) {
	tables, err := listPartitionTables(ctx, sourceDB)
	if err != nil {
		return "", "", fmt.Errorf("inspect source partition tables: %w", err)
	}
	has1m := tables["metric_buckets_1m"]
	has10s := tables["metric_buckets_10s"]
	if !has1m && !has10s {
		return "", "partition lacks both metric_buckets_1m and metric_buckets_10s tables", nil
	}

	if has1m {
		var one int
		rowErr := sourceDB.QueryRowContext(ctx, `SELECT 1 FROM metric_buckets_1m LIMIT 1`).Scan(&one)
		if rowErr == nil {
			return coarseRollupSource1m, "", nil
		}
		if !errors.Is(rowErr, sql.ErrNoRows) {
			return "", "", fmt.Errorf("probe metric_buckets_1m: %w", rowErr)
		}
		if has10s {
			row10Err := sourceDB.QueryRowContext(ctx, `SELECT 1 FROM metric_buckets_10s LIMIT 1`).Scan(&one)
			if row10Err == nil {
				return coarseRollupSource10s, "", nil
			}
			if !errors.Is(row10Err, sql.ErrNoRows) {
				return "", "", fmt.Errorf("probe metric_buckets_10s: %w", row10Err)
			}
		}
		return coarseRollupSource1m, "", nil
	}

	return coarseRollupSource10s, "", nil
}

func (s *Store) dryRunCoarseRollupFromSource(
	ctx context.Context,
	sourceDB *sql.DB,
	resolution config.MetricResolution,
	periodKey string,
	day string,
	sourceKind coarseRollupSourceKind,
	partialCfg coarsePartialCheckConfig,
	previewedSnapshots map[int64]seriesSnapshotDetails,
) (coarseRollupBuildResult, map[int64]seriesSnapshotDetails, error) {
	dayStart, err := validateCoarseRollupInputs(resolution, day)
	if err != nil {
		return coarseRollupBuildResult{}, nil, err
	}
	if sourceDB == nil {
		return coarseRollupBuildResult{}, nil, fmt.Errorf("source database is nil for day %q", day)
	}
	if err := ctx.Err(); err != nil {
		return coarseRollupBuildResult{}, nil, err
	}
	if sourceKind == "" {
		sourceKind = coarseRollupSource1m
	}

	var (
		result      coarseRollupBuildResult
		seenSeries  = make(map[int64]struct{})
		acc         = newCoarseBucketAccumulator(resolution.Seconds)
		partialByTS = make(map[int64]string)
		dayEnd      = dayStart.AddDate(0, 0, 1)
	)

	emitDryRun := func(seriesID, coarseTS int64, _ *coarseBucketAgg) error {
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
		result.rowsWritten++
		seenSeries[seriesID] = struct{}{}
		return nil
	}

	decodeFails, err := streamSourceBucketsIntoCoarseAccumulator(ctx, sourceDB, day, dayStart, dayEnd, sourceKind, acc, emitDryRun)
	if err != nil {
		return coarseRollupBuildResult{}, nil, err
	}
	result.sketchDecodeFails = decodeFails

	if partialCfg.enforce {
		result.partialBuckets = finalizePartialBuckets(resolution, partialCfg.periodKey, day, dayStart, dayEnd, partialCfg.now, partialByTS)
		if len(result.partialBuckets) > 0 && !partialCfg.allowPartial {
			return result, nil, fmt.Errorf(
				"%w: %s/%s has %d partial bucket(s) (%s)",
				errPartialCoarseBucketRefused,
				resolution.Name, day,
				len(result.partialBuckets),
				formatPartialBucketList(result.partialBuckets),
			)
		}
	}

	var resolved map[int64]seriesSnapshotDetails
	if len(seenSeries) > 0 {
		var missing []int64
		missing, resolved, err = s.verifyDryRunSeriesSnapshots(ctx, sourceDB, resolution, periodKey, day, seenSeries, previewedSnapshots)
		if err != nil {
			return coarseRollupBuildResult{}, nil, err
		}
		result.missingSeriesIDs = missing
	}

	return result, resolved, nil
}

func (s *Store) verifyDryRunSeriesSnapshots(
	ctx context.Context,
	sourceDB *sql.DB,
	resolution config.MetricResolution,
	periodKey string,
	day string,
	seenSeries map[int64]struct{},
	previewedSnapshots map[int64]seriesSnapshotDetails,
) ([]int64, map[int64]seriesSnapshotDetails, error) {
	seriesIDs := make([]int64, 0, len(seenSeries))
	for id := range seenSeries {
		seriesIDs = append(seriesIDs, id)
	}
	slices.Sort(seriesIDs)

	// Load existing destination coarse snapshots read-only (when the file
	// exists) so dry-run surfaces the exact same series identity conflicts as
	// live backfill without creating any files or sidecars.
	existingSnapshots := make(map[int64]rollupdb.ListCoarseSeriesSnapshotsRow)
	if err := s.withDryRunReadRollupPartition(resolution, periodKey, func(destDB *sql.DB) error {
		rollupQ := rollupdb.New(destDB)
		for start := 0; start < len(seriesIDs); start += deleteSQLChunkSize {
			chunk := seriesIDs[start:min(start+deleteSQLChunkSize, len(seriesIDs))]
			snaps, snapErr := rollupQ.ListCoarseSeriesSnapshots(ctx, chunk)
			if snapErr != nil {
				return fmt.Errorf("read existing coarse metric_series snapshots for %s/%s: %w", resolution.Name, day, snapErr)
			}
			for _, snap := range snaps {
				existingSnapshots[snap.SeriesID] = snap
			}
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}

	var (
		metaStmt            *sql.Stmt
		sourceStmt          *sql.Stmt
		sourceHasSeriesInit bool
		sourceHasSeries     bool
	)
	if s.metaReadDB != nil {
		var err error
		metaStmt, err = s.metaReadDB.PrepareContext(ctx, metadb.SeriesDetails)
		if err != nil {
			return nil, nil, fmt.Errorf("prepare meta.db series lookup: %w", err)
		}
		defer func() { _ = metaStmt.Close() }()
	}
	defer func() {
		if sourceStmt != nil {
			_ = sourceStmt.Close()
		}
	}()

	var (
		missing  []int64
		resolved = make(map[int64]seriesSnapshotDetails, len(seriesIDs))
	)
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
			return nil, nil, lookupErr
		}
		if !found {
			missing = append(missing, seriesID)
			continue
		}
		if existing, hasExisting := existingSnapshots[seriesID]; hasExisting {
			if !seriesDetailsMatchCoarseSnapshot(details, existing) {
				return nil, nil, fmt.Errorf(
					"%w in %s/%s for series_id=%d: incoming project=%q name=%q conflicts with existing coarse snapshot project=%q name=%q",
					errCoarseSeriesIdentityConflict,
					resolution.Name, day, seriesID,
					details.projectID, details.name,
					existing.ProjectID, existing.Name,
				)
			}
		}
		if prev, hasPreviewed := previewedSnapshots[seriesID]; hasPreviewed {
			if !seriesSnapshotDetailsMatch(details, prev) {
				return nil, nil, fmt.Errorf(
					"%w in %s/%s for series_id=%d: incoming project=%q name=%q conflicts with earlier day in backfill project=%q name=%q",
					errCoarseSeriesIdentityConflict,
					resolution.Name, day, seriesID,
					details.projectID, details.name,
					prev.projectID, prev.name,
				)
			}
		}
		resolved[seriesID] = details
	}
	return missing, resolved, nil
}

func checkCoarseBucketPartial(
	res config.MetricResolution,
	nowUTC time.Time,
	coarseTS int64,
	dayAvailable func(day string) bool,
) (bool, string) {
	bucketStart := time.Unix(coarseTS, 0).UTC()
	bucketEnd := time.Unix(coarseTS+res.Seconds, 0).UTC()
	if !nowUTC.IsZero() && bucketEnd.After(nowUTC) {
		elapsed := max(nowUTC.Sub(bucketStart), 0)
		return true, fmt.Sprintf(
			"bucket [%s, %s) extends past current UTC time %s (%s of %s elapsed)",
			bucketStart.Format(time.RFC3339),
			bucketEnd.Format(time.RFC3339),
			nowUTC.Format(time.RFC3339),
			elapsed.Truncate(time.Minute),
			res.Duration(),
		)
	}
	coveredDays := coveredDaysForCoarseBucket(coarseTS, res.Seconds)
	if len(coveredDays) > 1 && dayAvailable != nil {
		var missing []string
		for _, coveredDay := range coveredDays {
			if !dayAvailable(coveredDay) {
				missing = append(missing, coveredDay)
			}
		}
		if len(missing) > 0 {
			return true, fmt.Sprintf("missing covered UTC day(s): %s", strings.Join(missing, ", "))
		}
	}
	return false, ""
}

func finalizePartialBuckets(
	res config.MetricResolution,
	periodKey string,
	day string,
	dayStart, dayEnd, nowUTC time.Time,
	partialByTS map[int64]string,
) []BackfillPartialBucket {
	if !nowUTC.IsZero() && dayEnd.After(nowUTC) && len(partialByTS) == 0 {
		tailTS := dayStart.Unix()
		if !nowUTC.Before(dayStart) {
			tailTS = alignCoarseBucketTS(nowUTC.Unix(), res.Seconds)
		}
		elapsed := max(nowUTC.Sub(dayStart), 0)
		partialByTS[tailTS] = fmt.Sprintf(
			"UTC day %s is still in progress at %s (%s of 24h elapsed)",
			day, nowUTC.Format(time.RFC3339), elapsed.Truncate(time.Minute),
		)
	}
	if len(partialByTS) == 0 {
		return nil
	}
	timestamps := make([]int64, 0, len(partialByTS))
	for ts := range partialByTS {
		timestamps = append(timestamps, ts)
	}
	slices.Sort(timestamps)

	out := make([]BackfillPartialBucket, 0, len(timestamps))
	for _, ts := range timestamps {
		out = append(out, BackfillPartialBucket{
			Tier:        res.Name,
			PeriodKey:   periodKey,
			Day:         day,
			BucketTS:    ts,
			BucketStart: time.Unix(ts, 0).UTC().Format(time.RFC3339),
			Reason:      partialByTS[ts],
		})
	}
	return out
}

func formatPartialBucketList(buckets []BackfillPartialBucket) string {
	parts := make([]string, 0, len(buckets))
	for _, b := range buckets {
		parts = append(parts, b.Tier+"@"+b.BucketStart)
	}
	return strings.Join(parts, ", ")
}
