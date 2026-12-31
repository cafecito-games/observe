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
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/partitiondb"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

// minDiskPressureRetainedDays is the minimum number of daily partitions kept on
// disk when early pruning runs under disk budget pressure.
const minDiskPressureRetainedDays = 1

// RunMaintenance seals past UTC daily partitions (10s -> 1m metric rollup, WAL checkpoint, optimize),
// uploads sealed partitions and attachments via archiver when provided, and prunes local partitions
// and attachments older than RetentionDays. When a disk budget is configured and usage remains at
// or above MaxDiskBytes after retention pruning, it also prunes the oldest safe past days down to
// the configured resume threshold.
func (s *Store) RunMaintenance(ctx context.Context, now time.Time, archiver archive.Archiver) error {
	if s.readOnly {
		return ErrReadOnly
	}
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()

	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	if err := s.Flush(ctx); err != nil {
		return fmt.Errorf("flush before maintenance: %w", err)
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return err
	}

	today := now.Format(dayLayout)
	cutoff := s.retentionCutoff(now)
	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return fmt.Errorf("load archive manifest: %w", err)
	}
	prunedDays, err := s.loadPrunedPartitionDaysStrict(ctx)
	if err != nil {
		return fmt.Errorf("load pruned partition days: %w", err)
	}

	// Include any tombstoned day that still has residual files on disk (for
	// example an attachment directory left behind after an interrupted unlink),
	// then process oldest days first.
	daySet := make(map[string]struct{}, len(days))
	for _, day := range days {
		daySet[day] = struct{}{}
	}
	for day := range prunedDays {
		if _, exists := daySet[day]; exists {
			continue
		}
		if s.hasResidualPartitionDayFiles(day) {
			days = append(days, day)
			daySet[day] = struct{}{}
		}
	}
	slices.Sort(days)

	var errs []error
	for _, day := range days {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if prunedDays[day] {
			if pruneErr := s.pruneDayAt(ctx, day, now); pruneErr != nil {
				errs = append(errs, fmt.Errorf("retry prune cleanup for day %q: %w", day, pruneErr))
			} else {
				s.recordRetentionPruned("partition", 1)
			}
			continue
		}
		if day >= today {
			continue
		}

		status := manifest[day]
		wasSealed := status.sealed
		sealErrs, sealed := s.sealAndArchiveDay(ctx, day, now, &status, archiver)
		errs = append(errs, sealErrs...)
		if !sealed {
			continue
		}
		if wasSealed {
			errs = append(errs, s.catchUpCoarseRollupsForDay(ctx, day, now)...)
		}

		dayTime, parseErr := time.Parse(dayLayout, day)
		if parseErr != nil {
			continue
		}
		if dayTime.Before(cutoff) {
			if s.cfg.Archive.RequireBeforeDelete && (!status.partitionUploaded || !status.attachmentsUploaded) {
				continue
			}
			if pruneErr := s.pruneDayAt(ctx, day, now); pruneErr != nil {
				errs = append(errs, fmt.Errorf("prune day %q: %w", day, pruneErr))
			} else {
				s.recordRetentionPruned("partition", 1)
			}
		}
	}

	rollupManifest := s.loadRollupManifest(ctx)
	errs = append(errs, s.sealAndArchiveRollupTiers(ctx, now, archiver, rollupManifest)...)
	errs = append(errs, s.pruneExpiredRollupTiers(ctx, now, rollupManifest)...)

	if prunedCodes, pruneErr := s.pruneExpiredCodesAt(ctx, now); pruneErr != nil {
		errs = append(errs, fmt.Errorf("prune expired enroll_codes: %w", pruneErr))
	} else {
		s.recordRetentionPruned("enroll_codes", prunedCodes)
	}
	if prunedStates, pruneErr := s.pruneExpiredGitHubOAuthStatesAt(ctx, now); pruneErr != nil {
		errs = append(errs, fmt.Errorf("prune expired github_oauth_states: %w", pruneErr))
	} else {
		s.recordRetentionPruned("github_oauth_states", prunedStates)
	}
	if report, pruneErr := s.PruneDebugFiles(ctx, now); pruneErr != nil {
		errs = append(errs, fmt.Errorf("prune debug_files: %w", pruneErr))
	} else {
		debugPruned := int64(len(report.ExpiredPruned) + len(report.OrphanRowsRemoved) + len(report.OrphanFilesRemoved))
		s.recordRetentionPruned("debug_files", debugPruned)
	}
	if prunedQuarantine, pruneErr := s.PruneExpiredQuarantineSamples(ctx, now); pruneErr != nil {
		errs = append(errs, fmt.Errorf("prune expired quarantine_samples: %w", pruneErr))
	} else {
		s.recordRetentionPruned("quarantine_samples", prunedQuarantine)
	}

	if s.cfg.MaxDiskBytes > 0 {
		usedBytes, usageErr := s.DiskUsageBytes()
		if usageErr != nil {
			errs = append(errs, fmt.Errorf("measure disk usage during maintenance: %w", usageErr))
		} else if usedBytes >= s.cfg.MaxDiskBytes {
			_, _, pressureErr := s.pruneForDiskPressureLocked(ctx, now, archiver, s.cfg.EffectiveResumeDiskBytes())
			if pressureErr != nil {
				errs = append(errs, pressureErr)
			}
		}
	}

	if s.IsProjectUsageUnavailable() {
		if reconcileErr := s.reconcileProjectUsageLocked(ctx); reconcileErr != nil {
			errs = append(errs, fmt.Errorf("reconcile project storage usage: %w", reconcileErr))
		}
	}

	return errors.Join(errs...)
}

// PruneForDiskPressure prunes the oldest past daily partitions ahead of
// RetentionDays until disk usage drops below targetBytes or no safe candidates
// remain. It never prunes today's or any future partition, always keeps at
// least minDiskPressureRetainedDays partitions on disk, and skips any day not
// yet uploaded when Archive.RequireBeforeDelete is enabled.
func (s *Store) PruneForDiskPressure(ctx context.Context, now time.Time, archiver archive.Archiver, targetBytes int64) (int, int64, error) {
	if s.readOnly {
		return 0, 0, ErrReadOnly
	}
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	return s.pruneForDiskPressureLocked(ctx, now, archiver, targetBytes)
}

func (s *Store) pruneForDiskPressureLocked(
	ctx context.Context,
	now time.Time,
	archiver archive.Archiver,
	targetBytes int64,
) (int, int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	usedBytes, err := s.DiskUsageBytes()
	if err != nil {
		return 0, 0, err
	}
	if targetBytes <= 0 || usedBytes < targetBytes {
		return 0, usedBytes, nil
	}

	// Always flush pending writes before enumerating daily partitions so any
	// envelope queued since an earlier maintenance flush (for example during
	// archival of yesterday's partition) creates today's daily file before the
	// daily-vs-coarse floor decision is made.
	if flushErr := s.Flush(ctx); flushErr != nil {
		return 0, usedBytes, fmt.Errorf("flush before disk pressure prune: %w", flushErr)
	}
	usedBytes, err = s.DiskUsageBytes()
	if err != nil {
		return 0, 0, err
	}
	if usedBytes < targetBytes {
		return 0, usedBytes, nil
	}

	days, err := s.listPartitionDays()
	if err != nil {
		return 0, usedBytes, err
	}
	// Process oldest days first.
	slices.Reverse(days)

	today := now.Format(dayLayout)
	manifest, err := s.loadArchiveManifestStrict(ctx)
	if err != nil {
		return 0, usedBytes, fmt.Errorf("load archive manifest before disk pressure prune: %w", err)
	}
	prunedDays, err := s.loadPrunedPartitionDaysStrict(ctx)
	if err != nil {
		return 0, usedBytes, fmt.Errorf("load pruned partition days before disk pressure prune: %w", err)
	}
	remainingDays := len(days)
	pruned := 0
	var errs []error

	// First reclaim any residual files (e.g., orphaned attachment directories or
	// WAL sidecars) left behind by an interrupted prune whose .db file was
	// already removed; these days are already durably closed and do not count
	// against the live minimum retained-day floor.
	var orphanPrunedDays []string
	for day := range prunedDays {
		if !slices.Contains(days, day) && s.hasResidualPartitionDayFiles(day) {
			orphanPrunedDays = append(orphanPrunedDays, day)
		}
	}
	slices.Sort(orphanPrunedDays)
	for _, day := range orphanPrunedDays {
		if ctx.Err() != nil {
			return pruned, usedBytes, ctx.Err()
		}
		if pruneErr := s.pruneDayAt(ctx, day, now); pruneErr != nil {
			errs = append(errs, fmt.Errorf("retry prune cleanup for day %q under disk pressure: %w", day, pruneErr))
			continue
		}
		s.recordRetentionPruned("partition", 1)
		pruned++

		updatedBytes, measureErr := s.DiskUsageBytes()
		if measureErr != nil {
			errs = append(errs, measureErr)
			break
		}
		usedBytes = updatedBytes
	}

	if usedBytes >= targetBytes && len(days) > minDiskPressureRetainedDays {
		for _, day := range days {
			if ctx.Err() != nil {
				return pruned, usedBytes, ctx.Err()
			}
			if usedBytes < targetBytes || remainingDays <= minDiskPressureRetainedDays {
				break
			}
			if day >= today {
				continue
			}

			if !prunedDays[day] {
				status := manifest[day]
				if archiver != nil && (!status.partitionUploaded || !status.attachmentsUploaded) {
					sealErrs, _ := s.sealAndArchiveDay(ctx, day, now, &status, archiver)
					errs = append(errs, sealErrs...)
				}

				if s.cfg.Archive.RequireBeforeDelete && (!status.partitionUploaded || !status.attachmentsUploaded) {
					continue
				}
			}

			if pruneErr := s.pruneDayAt(ctx, day, now); pruneErr != nil {
				errs = append(errs, fmt.Errorf("prune day %q under disk pressure: %w", day, pruneErr))
				continue
			}
			s.recordRetentionPruned("partition", 1)
			pruned++
			remainingDays--

			updatedBytes, measureErr := s.DiskUsageBytes()
			if measureErr != nil {
				errs = append(errs, measureErr)
				break
			}
			usedBytes = updatedBytes
		}
	}

	// Coarse rollup partitions are only candidates after every prunable daily
	// partition has been removed and the minimum daily partition floor is
	// reached, then pruned oldest-period-first across all tiers.
	if ctx.Err() == nil && usedBytes >= targetBytes && remainingDays <= minDiskPressureRetainedDays {
		candidates, collectErrs := s.collectDiskPressureRollupCandidates(ctx, now)
		errs = append(errs, collectErrs...)
		rollupManifest := s.loadRollupManifest(ctx)

		for _, candidate := range candidates {
			if ctx.Err() != nil {
				return pruned, usedBytes, ctx.Err()
			}
			if usedBytes < targetBytes {
				break
			}
			key := rollupManifestKey{
				resolutionName: candidate.resolutionName,
				periodKey:      candidate.periodKey,
			}
			status := rollupManifest[key]
			if archiver != nil && (!status.sealed || !status.uploaded) {
				if res, ok := lookupCoarseResolutionExact(candidate.resolutionName); ok {
					errs = append(errs, s.sealAndArchiveRollupPeriod(ctx, res, candidate.periodKey, now, &status, archiver)...)
					rollupManifest[key] = status
				}
			}
			if s.cfg.Archive.RequireBeforeDelete && !status.uploaded {
				continue
			}
			if pruneErr := s.pruneRollupPeriod(candidate.resolutionName, candidate.periodKey); pruneErr != nil {
				errs = append(errs, fmt.Errorf(
					"prune rollup %q/%q under disk pressure: %w",
					candidate.resolutionName, candidate.periodKey, pruneErr,
				))
				continue
			}
			s.recordRetentionPruned("rollup_"+candidate.resolutionName, 1)
			pruned++

			updatedBytes, measureErr := s.DiskUsageBytes()
			if measureErr != nil {
				errs = append(errs, measureErr)
				break
			}
			usedBytes = updatedBytes
		}
	}

	return pruned, usedBytes, errors.Join(errs...)
}

type coarsePruneCandidate struct {
	resolutionName string
	periodKey      string
	periodStartTs  int64
	periodEndTs    int64
}

func (s *Store) sealAndArchiveRollupTiers(
	ctx context.Context,
	now time.Time,
	archiver archive.Archiver,
	rollupManifest map[rollupManifestKey]rollupManifestStatus,
) []error {
	var errs []error
	nowUnix := now.UTC().Unix()

	for _, tier := range s.cfg.EffectiveMetricRollupTiers() {
		periods, err := s.listRollupPeriods(tier.Resolution.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("list rollup periods for %q: %w", tier.Resolution.Name, err))
			continue
		}
		for _, periodKey := range periods {
			if ctx.Err() != nil {
				errs = append(errs, ctx.Err())
				return errs
			}
			meta, found, metaErr := s.inspectRollupMeta(ctx, tier.Resolution, periodKey)
			if metaErr != nil {
				errs = append(errs, fmt.Errorf("inspect rollup %q/%q: %w", tier.Resolution.Name, periodKey, metaErr))
				continue
			}
			if !found {
				continue
			}
			if meta.PeriodEndTs <= 0 || meta.PeriodEndTs <= meta.PeriodStartTs || meta.PeriodEndTs > nowUnix {
				continue
			}

			key := rollupManifestKey{
				resolutionName: tier.Resolution.Name,
				periodKey:      periodKey,
			}
			status := rollupManifest[key]
			errs = append(errs, s.sealAndArchiveRollupPeriod(ctx, tier.Resolution, periodKey, now, &status, archiver)...)
			rollupManifest[key] = status
		}
	}
	return errs
}

func (s *Store) sealAndArchiveRollupPeriod(
	ctx context.Context,
	res config.MetricResolution,
	periodKey string,
	now time.Time,
	status *rollupManifestStatus,
	archiver archive.Archiver,
) []error {
	var errs []error
	if !status.sealed {
		if sealErr := s.sealRollupPeriod(ctx, res, periodKey, now); sealErr != nil {
			errs = append(errs, fmt.Errorf("seal rollup %q/%q: %w", res.Name, periodKey, sealErr))
			return errs
		}
		status.sealed = true
	}

	if archiver != nil && !status.uploaded {
		dbPath := s.rollupPartitionPath(res.Name, periodKey)
		if upErr := archiver.UploadRollup(ctx, res.Name, periodKey, dbPath); upErr != nil {
			s.archiveSyncFailed.Add(1)
			errs = append(errs, fmt.Errorf("upload rollup %q/%q: %w", res.Name, periodKey, upErr))
		} else {
			s.archiveSyncOK.Add(1)
			if markErr := s.markRollupUploaded(ctx, res.Name, periodKey, now); markErr != nil {
				errs = append(errs, markErr)
			} else {
				status.uploaded = true
			}
		}
	}
	return errs
}

func (s *Store) sealRollupPeriod(
	ctx context.Context,
	res config.MetricResolution,
	periodKey string,
	now time.Time,
) error {
	key := rollupHandleKey(res.Name, periodKey)
	dbPath := s.rollupPartitionPath(res.Name, periodKey)

	err := func() error {
		s.rollupWriteMu.Lock()
		defer s.rollupWriteMu.Unlock()

		s.rollupLifecycleMu.Lock()
		defer s.rollupLifecycleMu.Unlock()

		if db, ok := s.rollupWriteDBs[key]; ok {
			delete(s.rollupWriteDBs, key)
			if closeErr := db.Close(); closeErr != nil {
				return closeErr
			}
		}
		if closeErr := s.closeReadRollupPartition(res.Name, periodKey); closeErr != nil {
			return closeErr
		}

		db, openErr := openCompactionDB(dbPath)
		if openErr != nil {
			return openErr
		}
		defer func() { _ = db.Close() }()

		if _, execErr := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`); execErr != nil {
			return fmt.Errorf("wal_checkpoint: %w", execErr)
		}
		if _, execErr := db.ExecContext(ctx, `PRAGMA optimize;`); execErr != nil {
			return fmt.Errorf("pragma optimize: %w", execErr)
		}
		if _, execErr := db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`); execErr != nil {
			return fmt.Errorf("switch journal_mode to DELETE: %w", execErr)
		}
		if closeErr := db.Close(); closeErr != nil {
			return closeErr
		}

		_ = os.Remove(dbPath + "-wal")
		_ = os.Remove(dbPath + "-shm")
		return enforcePrivateSQLiteFiles(dbPath)
	}()
	if err != nil {
		return err
	}

	s.metaWriteMu.Lock()
	_, err = metadb.New(s.metaWriteDB).SealRollupPeriod(ctx, metadb.SealRollupPeriodParams{
		ResolutionName: res.Name,
		PeriodKey:      periodKey,
		SealedAt:       now.UTC().Unix(),
	})
	s.metaWriteMu.Unlock()
	return err
}

func (s *Store) markRollupUploaded(ctx context.Context, resolutionName, periodKey string, now time.Time) error {
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).MarkRollupUploaded(ctx, metadb.MarkRollupUploadedParams{
		ResolutionName: resolutionName,
		PeriodKey:      periodKey,
		UploadedAt:     now.UTC().Unix(),
	})
	return err
}

func (s *Store) resetRollupManifestPeriod(ctx context.Context, resolutionName, periodKey string) error {
	if s.metaWriteDB == nil {
		return nil
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).ResetRollupManifestPeriod(ctx, metadb.ResetRollupManifestPeriodParams{
		ResolutionName: resolutionName,
		PeriodKey:      periodKey,
	})
	return err
}

func (s *Store) pruneExpiredRollupTiers(
	ctx context.Context,
	now time.Time,
	rollupManifest map[rollupManifestKey]rollupManifestStatus,
) []error {
	var errs []error
	nowUTC := now.UTC()
	nowUnix := nowUTC.Unix()

	for _, tier := range s.cfg.EffectiveMetricRollupTiers() {
		if tier.RetentionDays <= 0 {
			continue
		}
		periods, err := s.listRollupPeriods(tier.Resolution.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("list rollup periods for %q: %w", tier.Resolution.Name, err))
			continue
		}
		tierCutoff := nowUTC.Truncate(24*time.Hour).AddDate(0, 0, -tier.RetentionDays)

		for _, periodKey := range periods {
			if ctx.Err() != nil {
				errs = append(errs, ctx.Err())
				return errs
			}
			meta, found, metaErr := s.inspectRollupMeta(ctx, tier.Resolution, periodKey)
			if metaErr != nil {
				errs = append(errs, fmt.Errorf("inspect rollup %q/%q: %w", tier.Resolution.Name, periodKey, metaErr))
				continue
			}
			if !found {
				continue
			}
			if meta.PeriodEndTs <= 0 || meta.PeriodEndTs <= meta.PeriodStartTs {
				s.logger().Warn("skipping coarse rollup prune due to invalid period bounds",
					"path", s.rollupPartitionPath(tier.Resolution.Name, periodKey),
					"resolution", tier.Resolution.Name,
					"period", periodKey,
					"period_start_ts", meta.PeriodStartTs,
					"period_end_ts", meta.PeriodEndTs,
				)
				continue
			}
			if meta.PeriodEndTs > nowUnix {
				continue
			}
			periodEnd := time.Unix(meta.PeriodEndTs, 0).UTC()
			if !periodEnd.After(tierCutoff) {
				status := rollupManifest[rollupManifestKey{
					resolutionName: tier.Resolution.Name,
					periodKey:      periodKey,
				}]
				if s.cfg.Archive.RequireBeforeDelete && !status.uploaded {
					continue
				}
				if pruneErr := s.pruneRollupPeriod(tier.Resolution.Name, periodKey); pruneErr != nil {
					errs = append(errs, fmt.Errorf("prune rollup %q/%q: %w", tier.Resolution.Name, periodKey, pruneErr))
				} else {
					s.recordRetentionPruned("rollup_"+tier.Resolution.Name, 1)
				}
			}
		}
	}
	return errs
}

func (s *Store) collectDiskPressureRollupCandidates(ctx context.Context, now time.Time) ([]coarsePruneCandidate, []error) {
	var (
		candidates []coarsePruneCandidate
		errs       []error
	)
	nowUnix := now.UTC().Unix()

	for _, tier := range s.cfg.EffectiveMetricRollupTiers() {
		periods, err := s.listRollupPeriods(tier.Resolution.Name)
		if err != nil {
			errs = append(errs, fmt.Errorf("list rollup periods for %q under disk pressure: %w", tier.Resolution.Name, err))
			continue
		}
		for _, periodKey := range periods {
			if ctx.Err() != nil {
				return nil, append(errs, ctx.Err())
			}
			meta, found, metaErr := s.inspectRollupMeta(ctx, tier.Resolution, periodKey)
			if metaErr != nil {
				errs = append(errs, fmt.Errorf("inspect rollup %q/%q under disk pressure: %w", tier.Resolution.Name, periodKey, metaErr))
				continue
			}
			if !found {
				continue
			}
			if meta.PeriodEndTs <= 0 || meta.PeriodEndTs <= meta.PeriodStartTs || meta.PeriodEndTs > nowUnix {
				continue
			}
			candidates = append(candidates, coarsePruneCandidate{
				resolutionName: tier.Resolution.Name,
				periodKey:      periodKey,
				periodStartTs:  meta.PeriodStartTs,
				periodEndTs:    meta.PeriodEndTs,
			})
		}
	}

	slices.SortFunc(candidates, func(a, b coarsePruneCandidate) int {
		if a.periodEndTs != b.periodEndTs {
			if a.periodEndTs < b.periodEndTs {
				return -1
			}
			return 1
		}
		if a.periodStartTs != b.periodStartTs {
			if a.periodStartTs < b.periodStartTs {
				return -1
			}
			return 1
		}
		if cmp := strings.Compare(a.resolutionName, b.resolutionName); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.periodKey, b.periodKey)
	})
	return candidates, errs
}

func (s *Store) sealAndArchiveDay(
	ctx context.Context,
	day string,
	now time.Time,
	status *manifestStatus,
	archiver archive.Archiver,
) ([]error, bool) {
	var errs []error
	if !status.sealed {
		rollupErrs, sealErr := s.sealPartitionWithRollups(ctx, day, now)
		if len(rollupErrs) > 0 {
			errs = append(errs, rollupErrs...)
		}
		if sealErr != nil {
			errs = append(errs, fmt.Errorf("seal partition %q: %w", day, sealErr))
			return errs, false
		}
		status.sealed = true
	}

	if archiver != nil {
		if !status.partitionUploaded {
			if upErr := archiver.UploadPartition(ctx, day, s.partitionPath(day)); upErr != nil {
				s.archiveSyncFailed.Add(1)
				errs = append(errs, fmt.Errorf("upload partition %q: %w", day, upErr))
			} else {
				s.archiveSyncOK.Add(1)
				if markErr := s.markArchiveUploaded(ctx, day, true, false, now); markErr != nil {
					errs = append(errs, markErr)
				} else {
					status.partitionUploaded = true
					status.archived = true
				}
			}
		}
		if !status.attachmentsUploaded {
			attachDir := s.attachmentsDirForDay(day)
			_, attachStatErr := os.Stat(attachDir)
			if upErr := archiver.UploadAttachments(ctx, day, attachDir); upErr != nil {
				s.archiveSyncFailed.Add(1)
				errs = append(errs, fmt.Errorf("upload attachments %q: %w", day, upErr))
			} else {
				if attachStatErr == nil {
					s.archiveSyncOK.Add(1)
				}
				if markErr := s.markArchiveUploaded(ctx, day, false, true, now); markErr != nil {
					errs = append(errs, markErr)
				} else {
					status.attachmentsUploaded = true
				}
			}
		}
	}

	return errs, true
}

func (s *Store) sealPartition(ctx context.Context, day string, now time.Time) error {
	rollupErrs, sealErr := s.sealPartitionWithRollups(ctx, day, now)
	if sealErr == nil && len(rollupErrs) == 0 {
		return nil
	}
	all := make([]error, 0, 1+len(rollupErrs))
	if sealErr != nil {
		all = append(all, sealErr)
	}
	all = append(all, rollupErrs...)
	return errors.Join(all...)
}

func (s *Store) sealPartitionWithRollups(ctx context.Context, day string, now time.Time) ([]error, error) {
	start := time.Now()
	defer func() {
		if s.sealDurationMs != nil {
			s.sealDurationMs.Observe(float64(time.Since(start)) / float64(time.Millisecond))
		}
	}()

	// Linearize sealing with the writer goroutine: drain and flush queued
	// writes, mark the day closing under partWriteMu, then release the barrier
	// so other days continue ingesting while seal runs. The guard clears the
	// closing mark on any genuine pre-commit failure or post-enqueue
	// cancellation, and transitions cleanly once SealPartition is durable.
	guard, err := s.beginDayClose(ctx, day)
	if err != nil {
		return nil, err
	}
	defer guard.abortIfUncommitted(s, day)

	// Close any cached read/write handles so WAL checkpoint and journal_mode switch succeed cleanly.
	if err := s.closeReadPartition(day); err != nil {
		return nil, err
	}
	if err := s.closeWritePartition(day); err != nil {
		return nil, err
	}

	dbPath := s.partitionPath(day)
	// Sealing rebuilds the partition rather than appending to it, so it uses
	// file-backed temporary storage: see openCompactionDB.
	db, err := openCompactionDB(dbPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	if err := rollup10sTo1m(ctx, db); err != nil {
		return nil, fmt.Errorf("rollup 10s->1m: %w", err)
	}

	if err := s.snapshotSeriesIntoPartition(ctx, db); err != nil {
		return nil, fmt.Errorf("snapshot metric_series: %w", err)
	}

	if err := optimizeLogSearchIndex(ctx, db); err != nil {
		return nil, fmt.Errorf("optimize log search index: %w", err)
	}

	if err := ensureEventTraceIndex(ctx, db); err != nil {
		return nil, fmt.Errorf("ensure event trace index for %q: %w", day, err)
	}

	if err := ensureTransactionTimeIndex(ctx, db); err != nil {
		return nil, fmt.Errorf("ensure transaction time index for %q: %w", day, err)
	}

	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE);`); err != nil {
		return nil, fmt.Errorf("wal_checkpoint: %w", err)
	}

	s.compactSealedPartition(ctx, db)

	if _, err := db.ExecContext(ctx, `PRAGMA optimize;`); err != nil {
		return nil, fmt.Errorf("pragma optimize: %w", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode = DELETE;`); err != nil {
		return nil, fmt.Errorf("switch journal_mode to DELETE: %w", err)
	}
	if err := db.Close(); err != nil {
		return nil, err
	}

	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")

	s.metaWriteMu.Lock()
	_, err = metadb.New(s.metaWriteDB).SealPartition(ctx, metadb.SealPartitionParams{
		Day:      day,
		SealedAt: now.UTC().Unix(),
	})
	s.metaWriteMu.Unlock()
	if err != nil {
		return nil, err
	}
	// SealPartition is now durable in meta.db; clear the writer-side closing
	// state and prevent defer from rolling back if a post-seal step fails.
	guard.commit(s, day)

	if reconcileErr := s.reconcilePartitionDayWithBarrier(ctx, day); reconcileErr != nil {
		return nil, fmt.Errorf("reconcile project usage after sealing %q: %w", day, reconcileErr)
	}

	// Build configured coarse rollup tiers only AFTER the daily partition is
	// durably sealed in archive_manifest so an interrupted seal can never leave
	// a day recorded in rollup_source_days before its 1m rows are final. Coarse
	// rollup errors are collected and reported without unsealing the day.
	rollupErrs := s.catchUpCoarseRollupsForDay(ctx, day, now)
	return rollupErrs, nil
}

// compactSealedPartition repacks a sealed partition, reclaiming the space that
// ingest's random inserts leave behind.
//
// The b-trees a day of ingest builds are filled by inserts arriving in random
// key order, which leaves their pages roughly half used. Vacuuming a 584 MB
// benchmark partition returns it to 531 MB, 9.0% smaller, with the index
// b-trees accounting for most of the difference: idx_logs_ts 30.8 MB to
// 15.6 MB, idx_logs_filter 67.0 MB to 35.7 MB. A sealed partition is immutable
// and about to be compressed and uploaded, so a one-time repack is in keeping
// with the full checkpoint and journal-mode switch sealing already does.
//
// It is off unless storage.compact_on_seal is set, because a repack writes a
// complete second copy of the partition before replacing the original. That
// needs roughly the partition's own size in free disk while it runs, and
// nothing in Observe bounds how large a partition gets: it is the ingest rate
// times a day, and a day of saturated benchmark ingest measured 644 GiB. A
// repack of that would run for hours and need 644 GiB spare, so whether the
// trade is worth making is a property of the deployment and not something to
// decide here.
//
// When it is enabled it stays best-effort, because it is the one step in a seal
// whose failure costs nothing: VACUUM either replaces the database or leaves it
// exactly as it was. Failing the seal over it would leave the day unsealed and
// retry the whole seal indefinitely on a disk that is merely short of headroom,
// so the outcome is counted and the seal proceeds.
func (s *Store) compactSealedPartition(ctx context.Context, db *sql.DB) {
	if !s.cfg.CompactOnSeal {
		return
	}
	if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
		s.sealCompactionsFailed.Add(1)
		return
	}
	s.sealCompactions.Add(1)
}

// optimizeLogSearchIndex merges the partition's FTS5 index into a single
// segment.
//
// FTS5 writes one segment per transaction and merges them in the background
// only as its levels fill, so a day of ingest leaves a partition holding many
// segments across multiple levels. Full-text log searches, counts, and facets
// drive from logs_fts over bounded rowid ranges, where each query still merges
// doclists across the active segments; merging a sealed partition into a single
// segment keeps historical FTS doclist scans fast and compact.
//
// It runs at seal rather than during ingest because each merge rewrites the
// whole index, so holding an actively written partition at one segment would
// cost O(n^2) over a day. A sealed partition is never written again, so it is
// worth merging exactly once, and it is the partitions that have been sealed
// that hold most of the history a search covers.
func optimizeLogSearchIndex(ctx context.Context, db *sql.DB) error {
	// A partition may predate the FTS table or have had it removed, and the
	// log query path already falls back to a plain scan when it is absent, so a
	// missing index is not a seal failure.
	var present int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = 'logs_fts'`,
	).Scan(&present); err != nil {
		return fmt.Errorf("probe for logs_fts: %w", err)
	}
	if present == 0 {
		return nil
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO logs_fts(logs_fts) VALUES('optimize')`); err != nil {
		return fmt.Errorf("merge logs_fts segments: %w", err)
	}
	return nil
}

func rollup10sTo1m(ctx context.Context, db *sql.DB) error {
	type rollupKey struct {
		seriesID int64
		bucket1m int64
	}
	type rollupAgg struct {
		count      int64
		sum        float64
		min        float64
		max        float64
		last       float64
		lastBucket int64
		sketch     *sketch.DDSketch
	}

	rows, err := db.QueryContext(ctx, partitiondb.RollupBuckets)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	rolled := make(map[rollupKey]*rollupAgg)
	for rows.Next() {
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
		var rowSketch *sketch.DDSketch
		if len(sketchBlob) > 0 {
			decoded := sketch.New()
			if unmarshalErr := decoded.UnmarshalBinary(sketchBlob); unmarshalErr == nil {
				rowSketch = decoded
			}
		}

		key := rollupKey{seriesID: seriesID, bucket1m: (bucketTS / 60) * 60}
		agg, exists := rolled[key]
		if !exists {
			agg = &rollupAgg{
				count:      count,
				sum:        sumVal,
				min:        minVal,
				max:        maxVal,
				last:       lastVal,
				lastBucket: bucketTS,
				sketch:     rowSketch,
			}
			rolled[key] = agg
			continue
		}
		agg.count += count
		agg.sum += sumVal
		if minVal < agg.min {
			agg.min = minVal
		}
		if maxVal > agg.max {
			agg.max = maxVal
		}
		if bucketTS >= agg.lastBucket {
			agg.last = lastVal
			agg.lastBucket = bucketTS
		}
		if rowSketch != nil {
			if agg.sketch == nil {
				agg.sketch = rowSketch
			} else {
				agg.sketch.Merge(rowSketch)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(rolled) == 0 {
		return nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, partitiondb.WriteMinuteBucket)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()

	for key, agg := range rolled {
		var blob any
		if agg.sketch != nil && agg.sketch.Count() > 0 {
			encoded, marshalErr := agg.sketch.MarshalBinary()
			if marshalErr != nil {
				return marshalErr
			}
			blob = encoded
		}
		if _, execErr := stmt.ExecContext(
			ctx, key.seriesID, key.bucket1m,
			agg.count, agg.sum, agg.min, agg.max, agg.last, blob,
		); execErr != nil {
			return execErr
		}
	}
	return tx.Commit()
}

// snapshotSeriesIntoPartition copies metric_series referenced by this partition from meta.db
// into the sealed partition so offline OpenArchive(.db.zst) supports metric queries without meta.db.
func (s *Store) snapshotSeriesIntoPartition(ctx context.Context, partDB *sql.DB) error {
	if s.metaReadDB == nil {
		return nil
	}
	seriesIDs, err := partitiondb.New(partDB).SnapshotSeriesIDs(ctx)
	if err != nil {
		return err
	}

	if len(seriesIDs) == 0 {
		return nil
	}

	if _, err := partDB.ExecContext(ctx, partitionSeriesSnapshotSQL); err != nil {
		return err
	}

	tx, err := partDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	insertStmt, err := tx.PrepareContext(ctx, partitiondb.WriteSeriesSnapshot)
	if err != nil {
		return err
	}
	defer func() { _ = insertStmt.Close() }()

	for _, id := range seriesIDs {
		row, scanErr := metadb.New(s.metaReadDB).SeriesDetails(ctx, id)
		if errors.Is(scanErr, sql.ErrNoRows) {
			continue
		}
		if scanErr != nil {
			return scanErr
		}
		if _, execErr := insertStmt.ExecContext(
			ctx, id, row.ProjectID, row.Name, row.MetricType, row.Unit, row.Service, row.ServerID, row.Environment, row.Release,
			row.AttrsCanonical, row.AttrsHash, row.FirstSeenTs, row.LastSeenTs,
		); execErr != nil {
			return execErr
		}
	}
	return tx.Commit()
}

func (s *Store) markArchiveUploaded(ctx context.Context, day string, partDone, attachDone bool, now time.Time) error {
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	if partDone {
		_, err := metadb.New(s.metaWriteDB).MarkPartitionUploaded(ctx, metadb.MarkPartitionUploadedParams{
			Day:        day,
			UploadedAt: now.UTC().Unix(),
		})
		return err
	}
	if attachDone {
		_, err := metadb.New(s.metaWriteDB).MarkAttachmentsUploaded(ctx, day)
		return err
	}
	return nil
}

func (s *Store) resetArchiveManifestPartition(ctx context.Context, day string) error {
	if s.metaWriteDB == nil {
		return nil
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).ResetArchiveManifestPartition(ctx, day)
	return err
}

func (s *Store) resetArchiveManifestDay(ctx context.Context, day string) error {
	if s.metaWriteDB == nil {
		return nil
	}
	s.metaWriteMu.Lock()
	defer s.metaWriteMu.Unlock()

	_, err := metadb.New(s.metaWriteDB).ResetArchiveManifestDay(ctx, day)
	return err
}

func (s *Store) pruneDay(day string) error {
	return s.pruneDayAt(context.Background(), day, s.nowUTC())
}

func (s *Store) pruneDayAt(ctx context.Context, day string, now time.Time) error {
	if s.readOnly {
		return ErrReadOnly
	}
	if now.IsZero() {
		now = s.nowUTC()
	} else {
		now = now.UTC()
	}

	guard, err := s.beginDayClose(ctx, day)
	if err != nil {
		return err
	}
	defer guard.abortIfUncommitted(s, day)

	if err := s.closeReadPartition(day); err != nil {
		return err
	}
	if err := s.closeWritePartition(day); err != nil {
		return err
	}

	// Persist the durable prune tombstone idempotently BEFORE unlinking any
	// partition files. If persistence fails, abort the unlink so the day is
	// never deleted without durable proof; once persisted, the day remains
	// permanently closed even if the subsequent unlink is interrupted.
	if err := s.markPartitionPruned(ctx, day, now); err != nil {
		return fmt.Errorf("persist prune tombstone for %q: %w", day, err)
	}
	guard.commit(s, day)

	if err := s.unlinkPartitionDayFiles(day); err != nil {
		return err
	}
	s.removePartitionUsage(day)
	return nil
}

func (s *Store) unlinkPartitionDayFiles(day string) error {
	// Remove attachments and SQLite sidecars before unlinking the main .db file
	// so an interrupted cleanup leaves the day discoverable by listPartitionDays
	// as well as by pruned_partition_days residual scanning.
	if err := os.RemoveAll(s.attachmentsDirForDay(day)); err != nil {
		return err
	}
	dbPath := s.partitionPath(day)
	for _, path := range []string{dbPath + "-wal", dbPath + "-shm", dbPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *Store) hasResidualPartitionDayFiles(day string) bool {
	dbPath := s.partitionPath(day)
	for _, path := range []string{
		s.attachmentsDirForDay(day),
		dbPath,
		dbPath + "-wal",
		dbPath + "-shm",
	} {
		if _, err := os.Stat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}
