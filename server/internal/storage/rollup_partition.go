// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
)

const (
	rollupMonthLayout = "2006-01"
	rollupYearLayout  = "2006"

	currentRollupSchemaVersion int64 = 1

	maxReadHandleAcquireAttempts = 16
)

var (
	errRollupMetaMissing         = errors.New("rollup_meta missing")
	errRollupMetaMismatch        = errors.New("rollup_meta mismatch")
	errRollupSchemaVersionFuture = errors.New("rollup schema_version newer than supported")
)

type rollupPeriodRef struct {
	resolution config.MetricResolution
	periodKey  string
}

func rollupHandleKey(resolutionName, periodKey string) string {
	return "rollup:" + resolutionName + ":" + periodKey
}

func lookupCoarseResolutionExact(resolutionName string) (config.MetricResolution, bool) {
	for _, res := range config.SupportedCoarseResolutions() {
		if res.Name == resolutionName {
			return res, true
		}
	}
	return config.MetricResolution{}, false
}

func (s *Store) rollupTierDir(resolutionName string) string {
	return filepath.Join(s.cfg.DataDir, "rollups", resolutionName)
}

func (s *Store) rollupPartitionPath(resolutionName, periodKey string) string {
	return filepath.Join(s.cfg.DataDir, "rollups", resolutionName, periodKey+".db")
}

// periodKeyFor returns the UTC calendar period key covering ts for resolution,
// derived from the resolution's PartitionPeriod.
func periodKeyFor(resolution config.MetricResolution, ts time.Time) string {
	utc := ts.UTC()
	switch resolution.PartitionPeriod {
	case config.PeriodMonth:
		return utc.Format(rollupMonthLayout)
	case config.PeriodYear:
		return utc.Format(rollupYearLayout)
	case config.PeriodDay:
		return utc.Format(dayLayout)
	default:
		return ""
	}
}

// periodKeysInRange returns all UTC calendar period keys for resolution that
// overlap the inclusive range [from, to], sorted ascending.
func periodKeysInRange(resolution config.MetricResolution, from, to time.Time) []string {
	if from.IsZero() || to.IsZero() {
		return nil
	}
	fromUTC := from.UTC()
	toUTC := to.UTC()
	if toUTC.Before(fromUTC) {
		return nil
	}

	var (
		cursor time.Time
		step   func(time.Time) time.Time
	)
	switch resolution.PartitionPeriod {
	case config.PeriodMonth:
		cursor = time.Date(fromUTC.Year(), fromUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
		step = func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }
	case config.PeriodYear:
		cursor = time.Date(fromUTC.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		step = func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }
	case config.PeriodDay:
		cursor = time.Date(fromUTC.Year(), fromUTC.Month(), fromUTC.Day(), 0, 0, 0, 0, time.UTC)
		step = func(t time.Time) time.Time { return t.AddDate(0, 0, 1) }
	default:
		return nil
	}

	var keys []string
	for !cursor.After(toUTC) {
		keys = append(keys, periodKeyFor(resolution, cursor))
		cursor = step(cursor)
	}
	return keys
}

// parseRollupPeriodBounds validates a canonical coarse period key for period
// and returns its half-open UTC bounds [start, end).
func parseRollupPeriodBounds(period config.PartitionPeriod, periodKey string) (start, end time.Time, ok bool) {
	switch period {
	case config.PeriodMonth:
		parsed, err := time.Parse(rollupMonthLayout, periodKey)
		if err != nil || parsed.Format(rollupMonthLayout) != periodKey {
			return time.Time{}, time.Time{}, false
		}
		start = time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, 0), true
	case config.PeriodYear:
		parsed, err := time.Parse(rollupYearLayout, periodKey)
		if err != nil || parsed.Format(rollupYearLayout) != periodKey {
			return time.Time{}, time.Time{}, false
		}
		start = time.Date(parsed.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(1, 0, 0), true
	default:
		return time.Time{}, time.Time{}, false
	}
}

func (s *Store) warnRollupPathOnce(path, message string, args ...any) {
	s.warnedRollupPathsMu.Lock()
	if s.warnedRollupPaths == nil {
		s.warnedRollupPaths = make(map[string]struct{})
	}
	_, alreadyWarned := s.warnedRollupPaths[path]
	if !alreadyWarned {
		s.warnedRollupPaths[path] = struct{}{}
	}
	s.warnedRollupPathsMu.Unlock()
	if !alreadyWarned {
		s.logger().Warn(message, args...)
	}
}

// listRollupPeriods returns available coarse rollup period keys on disk for
// resolutionName, sorted ascending. Unknown resolution names and absent tier
// directories return empty without error. Files whose basename does not parse
// as the tier's canonical period layout are ignored and logged once at warn.
func (s *Store) listRollupPeriods(resolutionName string) ([]string, error) {
	if s.archiveMode {
		return nil, nil
	}
	res, ok := lookupCoarseResolutionExact(resolutionName)
	if !ok {
		return nil, nil
	}

	dir := s.rollupTierDir(res.Name)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read rollup directory %q: %w", res.Name, err)
	}

	periods := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".db-wal") || strings.HasSuffix(name, ".db-shm") || strings.HasSuffix(name, ".db-journal") {
			continue
		}
		fullPath := filepath.Join(dir, name)
		if !strings.HasSuffix(name, ".db") {
			s.warnRollupPathOnce(fullPath, "ignoring unexpected file in coarse rollup directory",
				"path", fullPath,
				"resolution", res.Name,
			)
			continue
		}
		periodKey := strings.TrimSuffix(name, ".db")
		if _, _, valid := parseRollupPeriodBounds(res.PartitionPeriod, periodKey); !valid {
			s.warnRollupPathOnce(fullPath, "ignoring coarse rollup file with unparseable period name",
				"path", fullPath,
				"resolution", res.Name,
			)
			continue
		}
		periods = append(periods, periodKey)
	}
	slices.Sort(periods)
	return periods, nil
}

func (s *Store) listAllKnownRollupPeriods() ([]rollupPeriodRef, error) {
	if s.archiveMode {
		return nil, nil
	}
	var refs []rollupPeriodRef
	for _, res := range config.SupportedCoarseResolutions() {
		periods, err := s.listRollupPeriods(res.Name)
		if err != nil {
			return nil, err
		}
		for _, periodKey := range periods {
			refs = append(refs, rollupPeriodRef{
				resolution: res,
				periodKey:  periodKey,
			})
		}
	}
	return refs, nil
}

func (s *Store) validateRollupMeta(
	ctx context.Context,
	db *sql.DB,
	path string,
	res config.MetricResolution,
	periodKey string,
) (rollupdb.GetRollupMetaRow, error) {
	meta, err := rollupdb.New(db).GetRollupMeta(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table") {
			s.logger().Warn("refusing coarse rollup partition with missing rollup_meta",
				"path", path,
				"resolution", res.Name,
				"period", periodKey,
			)
			return rollupdb.GetRollupMetaRow{}, fmt.Errorf("%w in %q", errRollupMetaMissing, path)
		}
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf("read rollup_meta from %q: %w", path, err)
	}

	if meta.ResolutionName != res.Name {
		s.logger().Warn("refusing coarse rollup partition with mismatched resolution_name",
			"path", path,
			"expected_resolution", res.Name,
			"actual_resolution", meta.ResolutionName,
			"period", periodKey,
		)
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf(
			"%w in %q: directory resolution %q disagrees with rollup_meta.resolution_name %q",
			errRollupMetaMismatch, path, res.Name, meta.ResolutionName,
		)
	}

	if meta.ResolutionSeconds != res.Seconds {
		s.logger().Warn("refusing coarse rollup partition with mismatched resolution_seconds",
			"path", path,
			"resolution", res.Name,
			"expected_seconds", res.Seconds,
			"actual_seconds", meta.ResolutionSeconds,
			"period", periodKey,
		)
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf(
			"%w in %q: resolution %q expects %d seconds, got %d",
			errRollupMetaMismatch, path, res.Name, res.Seconds, meta.ResolutionSeconds,
		)
	}

	if meta.SchemaVersion > currentRollupSchemaVersion {
		s.logger().Error("refusing coarse rollup partition written by newer schema version",
			"path", path,
			"resolution", res.Name,
			"period", periodKey,
			"schema_version", meta.SchemaVersion,
			"supported_schema_version", currentRollupSchemaVersion,
		)
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf(
			"%w in %q: schema_version %d exceeds supported version %d",
			errRollupSchemaVersionFuture, path, meta.SchemaVersion, currentRollupSchemaVersion,
		)
	}

	if meta.SchemaVersion <= 0 {
		s.logger().Warn("refusing coarse rollup partition with invalid schema_version",
			"path", path,
			"resolution", res.Name,
			"period", periodKey,
			"schema_version", meta.SchemaVersion,
		)
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf(
			"%w in %q: invalid schema_version %d",
			errRollupMetaMismatch, path, meta.SchemaVersion,
		)
	}

	expectedStart, expectedEnd, valid := parseRollupPeriodBounds(res.PartitionPeriod, periodKey)
	if !valid {
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf(
			"%w in %q: invalid rollup period %q for resolution %q",
			errRollupMetaMismatch, path, periodKey, res.Name,
		)
	}
	if meta.PeriodStartTs != expectedStart.Unix() || meta.PeriodEndTs != expectedEnd.Unix() {
		s.logger().Warn("refusing coarse rollup partition with mismatched period bounds",
			"path", path,
			"resolution", res.Name,
			"period", periodKey,
			"expected_start_ts", expectedStart.Unix(),
			"actual_start_ts", meta.PeriodStartTs,
			"expected_end_ts", expectedEnd.Unix(),
			"actual_end_ts", meta.PeriodEndTs,
		)
		return rollupdb.GetRollupMetaRow{}, fmt.Errorf(
			"%w in %q: period %q expects [%d, %d), got [%d, %d)",
			errRollupMetaMismatch, path, periodKey,
			expectedStart.Unix(), expectedEnd.Unix(),
			meta.PeriodStartTs, meta.PeriodEndTs,
		)
	}

	return meta, nil
}

func installRollupSchemaAndMeta(
	ctx context.Context,
	db *sql.DB,
	res config.MetricResolution,
	periodStart, periodEnd, createdAt time.Time,
) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin rollup schema transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, rollupSchemaSQL); err != nil {
		return fmt.Errorf("execute rollup schema: %w", err)
	}
	if _, err := rollupdb.New(tx).InitRollupMeta(ctx, rollupdb.InitRollupMetaParams{
		ResolutionName:    res.Name,
		ResolutionSeconds: res.Seconds,
		PeriodStartTs:     periodStart.UTC().Unix(),
		PeriodEndTs:       periodEnd.UTC().Unix(),
		SchemaVersion:     currentRollupSchemaVersion,
		CreatedAtTs:       createdAt.UTC().Unix(),
	}); err != nil {
		return fmt.Errorf("insert rollup_meta: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit rollup schema: %w", err)
	}
	return nil
}

func (s *Store) createNewRollupPartitionFile(
	ctx context.Context,
	res config.MetricResolution,
	periodStart, periodEnd time.Time,
	finalPath string,
) error {
	rollupsRoot := filepath.Join(s.cfg.DataDir, "rollups")
	if err := ensurePrivateDir(rollupsRoot); err != nil {
		return fmt.Errorf("create rollups root directory: %w", err)
	}
	tmpFile, err := os.CreateTemp(rollupsRoot, ".rollup-init-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp rollup file: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()

	cleanupTemp := func() {
		for _, candidate := range []string{tmpPath, tmpPath + "-wal", tmpPath + "-shm", tmpPath + "-journal"} {
			_ = os.Remove(candidate)
		}
	}

	params := []string{
		"_pragma=busy_timeout(5000)",
		"_pragma=journal_mode(DELETE)",
		"_pragma=synchronous(FULL)",
		"_pragma=temp_store(MEMORY)",
		"_pragma=mmap_size(0)",
	}
	initDB, err := sql.Open("sqlite", sqliteFileDSN(tmpPath, params))
	if err != nil {
		cleanupTemp()
		return fmt.Errorf("open temp rollup sqlite %q: %w", tmpPath, err)
	}
	initDB.SetMaxOpenConns(1)
	initDB.SetMaxIdleConns(1)

	if err := initDB.PingContext(ctx); err != nil {
		_ = initDB.Close()
		cleanupTemp()
		return fmt.Errorf("ping temp rollup sqlite %q: %w", tmpPath, err)
	}
	if err := installRollupSchemaAndMeta(ctx, initDB, res, periodStart, periodEnd, s.currentTimeUTC()); err != nil {
		_ = initDB.Close()
		cleanupTemp()
		return err
	}
	if err := initDB.Close(); err != nil {
		cleanupTemp()
		return fmt.Errorf("close temp rollup sqlite %q: %w", tmpPath, err)
	}
	if err := os.Chmod(tmpPath, privateFileMode); err != nil {
		cleanupTemp()
		return fmt.Errorf("restrict permissions on temp rollup file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanupTemp()
		return fmt.Errorf("install rollup partition %q: %w", finalPath, err)
	}
	return nil
}

// withWriteRollupPartition opens (creating lazily if absent) the coarse rollup
// partition for (res, periodKey) and invokes fn while holding rollupWriteMu.
// Existing files whose rollup_meta is missing, mismatched, or from a newer
// schema version are refused without modification.
func (s *Store) withWriteRollupPartition(
	res config.MetricResolution,
	periodKey string,
	fn func(db *sql.DB) error,
) error {
	return s.withWriteRollupPartitionUsage(res, periodKey, func(db *sql.DB) (map[string]int64, error) {
		return nil, fn(db)
	})
}

// withWriteRollupPartitionUsage opens (creating lazily if absent) the coarse
// rollup partition for (res, periodKey), invokes fn while holding
// rollupWriteMu, and atomically applies any returned per-project usage deltas
// before releasing rollupWriteMu so concurrent warmup/reconciliation scans
// cannot observe committed SQLite rows without their live usage delta.
func (s *Store) withWriteRollupPartitionUsage(
	res config.MetricResolution,
	periodKey string,
	fn func(db *sql.DB) (map[string]int64, error),
) error {
	return s.withWriteRollupPartitionInternal(res, periodKey, true, fn)
}

// withExistingWriteRollupPartition opens an existing coarse rollup partition
// for (res, periodKey) and invokes fn while holding rollupWriteMu. Missing
// files return nil without creating directories or files; existing files whose
// rollup_meta is missing, mismatched, or from a newer schema version are
// refused without modification.
func (s *Store) withExistingWriteRollupPartition(
	res config.MetricResolution,
	periodKey string,
	fn func(db *sql.DB) error,
) error {
	return s.withWriteRollupPartitionInternal(res, periodKey, false, func(db *sql.DB) (map[string]int64, error) {
		return nil, fn(db)
	})
}

func (s *Store) withWriteRollupPartitionInternal(
	res config.MetricResolution,
	periodKey string,
	createIfMissing bool,
	fn func(db *sql.DB) (map[string]int64, error),
) error {
	if s.readOnly {
		return ErrReadOnly
	}
	canonicalRes, ok := lookupCoarseResolutionExact(res.Name)
	if !ok || !res.Coarse || canonicalRes.Seconds != res.Seconds || canonicalRes.PartitionPeriod != res.PartitionPeriod {
		return fmt.Errorf("unsupported coarse rollup resolution %q", res.Name)
	}
	periodStart, periodEnd, valid := parseRollupPeriodBounds(canonicalRes.PartitionPeriod, periodKey)
	if !valid {
		return fmt.Errorf("invalid rollup period %q for resolution %q", periodKey, canonicalRes.Name)
	}

	var (
		observer ProjectUsageObserver
		updates  []projectUsageUpdate
	)

	err := func() error {
		s.rollupWriteMu.Lock()
		defer s.rollupWriteMu.Unlock()

		if s.closed.Load() {
			return ErrReadOnly
		}

		key := rollupHandleKey(canonicalRes.Name, periodKey)
		db, exists := s.rollupWriteDBs[key]
		if !exists {
			path := s.rollupPartitionPath(canonicalRes.Name, periodKey)
			ctx := context.Background()
			createdNew := false

			_, statErr := os.Stat(path)
			switch {
			case errors.Is(statErr, os.ErrNotExist):
				if !createIfMissing {
					return nil
				}
				if err := ensurePrivateDir(s.rollupTierDir(canonicalRes.Name)); err != nil {
					return fmt.Errorf("create rollup tier directory %q: %w", canonicalRes.Name, err)
				}
				s.rollupLifecycleMu.Lock()
				createErr := s.createNewRollupPartitionFile(ctx, canonicalRes, periodStart, periodEnd, path)
				if createErr == nil {
					_ = s.closeReadRollupPartition(canonicalRes.Name, periodKey)
				}
				s.rollupLifecycleMu.Unlock()
				if createErr != nil {
					return createErr
				}
				createdNew = true
			case statErr != nil:
				return fmt.Errorf("stat rollup partition %q: %w", path, statErr)
			default:
				// Probe read-only before opening for write so missing-meta,
				// mismatched-resolution, or future-schema files are never mutated.
				probeDB, probeErr := openReaderDB(path, false)
				if probeErr != nil {
					return fmt.Errorf("open rollup partition %q: %w", path, probeErr)
				}
				_, metaErr := s.validateRollupMeta(ctx, probeDB, path, canonicalRes, periodKey)
				_ = probeDB.Close()
				if metaErr != nil {
					return metaErr
				}
			}

			if resetErr := s.resetRollupManifestPeriod(ctx, canonicalRes.Name, periodKey); resetErr != nil {
				return fmt.Errorf("reset rollup_manifest for %s/%s: %w", canonicalRes.Name, periodKey, resetErr)
			}

			openedDB, openErr := openWriterDB(path)
			if openErr != nil {
				return openErr
			}
			if _, metaErr := s.validateRollupMeta(ctx, openedDB, path, canonicalRes, periodKey); metaErr != nil {
				_ = openedDB.Close()
				return metaErr
			}
			if !createdNew {
				if _, execErr := openedDB.ExecContext(ctx, rollupSchemaSQL); execErr != nil {
					_ = openedDB.Close()
					return fmt.Errorf("ensure rollup schema for %q: %w", path, execErr)
				}
			}
			db = openedDB
		} else {
			if resetErr := s.resetRollupManifestPeriod(context.Background(), canonicalRes.Name, periodKey); resetErr != nil {
				return fmt.Errorf("reset rollup_manifest for %s/%s: %w", canonicalRes.Name, periodKey, resetErr)
			}
		}

		deltas, fnErr := fn(db)
		if fnErr != nil {
			if !exists {
				_ = db.Close()
			}
			return fnErr
		}
		if !exists {
			if s.rollupWriteDBs == nil {
				s.rollupWriteDBs = make(map[string]*sql.DB)
			}
			s.rollupWriteDBs[key] = db
		}
		if len(deltas) > 0 && s.projectUsage != nil {
			observer, updates = s.projectUsage.applyDayDelta(key, deltas)
		}
		return nil
	}()
	if err != nil {
		return err
	}
	notifyProjectUsageObserver(observer, updates)
	return nil
}

func (s *Store) closeWriteRollupPartition(resolutionName, periodKey string) error {
	key := rollupHandleKey(resolutionName, periodKey)
	s.rollupWriteMu.Lock()
	db, ok := s.rollupWriteDBs[key]
	if ok {
		delete(s.rollupWriteDBs, key)
	}
	s.rollupWriteMu.Unlock()
	if db != nil {
		return db.Close()
	}
	return nil
}

func (s *Store) closeReadRollupPartition(resolutionName, periodKey string) error {
	return s.closeReadPartition(rollupHandleKey(resolutionName, periodKey))
}

// withDryRunReadRollupPartition reads a coarse rollup partition for dry-run
// previews without creating WAL/SHM sidecars on cold checkpointed WAL files.
// When no cached write/read handle is open for (res, periodKey) and no
// non-empty -wal sidecar exists on disk, it opens a short-lived immutable
// reader under rollupLifecycleMu.RLock(); otherwise it falls back to the
// standard WAL-aware withReadRollupPartition path.
func (s *Store) withDryRunReadRollupPartition(
	res config.MetricResolution,
	periodKey string,
	fn func(db *sql.DB) error,
) error {
	canonicalRes, ok := lookupCoarseResolutionExact(res.Name)
	if !ok || !res.Coarse || canonicalRes.Seconds != res.Seconds || canonicalRes.PartitionPeriod != res.PartitionPeriod {
		return fmt.Errorf("unsupported coarse rollup resolution %q", res.Name)
	}
	if _, _, valid := parseRollupPeriodBounds(canonicalRes.PartitionPeriod, periodKey); !valid {
		return fmt.Errorf("invalid rollup period %q for resolution %q", periodKey, canonicalRes.Name)
	}
	if s.archiveMode {
		return fmt.Errorf("archive store does not support live rollup partition %q/%q", canonicalRes.Name, periodKey)
	}

	key := rollupHandleKey(canonicalRes.Name, periodKey)

	// Check open write handles before acquiring rollupLifecycleMu to preserve
	// the global lock order (rollupWriteMu -> rollupLifecycleMu -> partReadMu).
	s.rollupWriteMu.Lock()
	if s.closed.Load() {
		s.rollupWriteMu.Unlock()
		return ErrReadOnly
	}
	_, hasWriter := s.rollupWriteDBs[key]
	s.rollupWriteMu.Unlock()

	if hasWriter {
		return s.withReadRollupPartition(canonicalRes, periodKey, fn)
	}

	useFallback := false
	err := func() error {
		s.rollupLifecycleMu.RLock()
		defer s.rollupLifecycleMu.RUnlock()

		s.partReadMu.Lock()
		_, hasReader := s.readDBs[key]
		_, inflight := s.readOpenInflight[key]
		s.partReadMu.Unlock()
		if hasReader || inflight {
			useFallback = true
			return nil
		}

		path := s.rollupPartitionPath(canonicalRes.Name, periodKey)
		if _, statErr := os.Stat(path); statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return nil
			}
			return statErr
		}

		walInfo, walErr := os.Stat(path + "-wal")
		if walErr == nil && walInfo.Size() > 0 {
			useFallback = true
			return nil
		}
		if walErr != nil && !errors.Is(walErr, os.ErrNotExist) {
			return walErr
		}

		db, openErr := openReaderDB(path, true)
		if openErr != nil {
			return openErr
		}
		defer func() { _ = db.Close() }()

		if _, metaErr := s.validateRollupMeta(context.Background(), db, path, canonicalRes, periodKey); metaErr != nil {
			return metaErr
		}
		return fn(db)
	}()
	if err != nil {
		return err
	}
	if useFallback {
		return s.withReadRollupPartition(canonicalRes, periodKey, fn)
	}
	return nil
}

// withReadRollupPartition acquires an RLock on rollupLifecycleMu and the coarse
// rollup partition's shared read handle, then invokes fn. Holding
// rollupLifecycleMu.RLock() prevents pruneRollupPeriod from unlinking a file
// between existence check, handle open, and fn execution. Missing tier
// directories or absent period files are not errors and skip fn; corrupt files,
// permission errors, and invalid rollup_meta surface their error to the caller.
func (s *Store) withReadRollupPartition(
	res config.MetricResolution,
	periodKey string,
	fn func(db *sql.DB) error,
) error {
	canonicalRes, ok := lookupCoarseResolutionExact(res.Name)
	if !ok || !res.Coarse || canonicalRes.Seconds != res.Seconds || canonicalRes.PartitionPeriod != res.PartitionPeriod {
		return fmt.Errorf("unsupported coarse rollup resolution %q", res.Name)
	}
	if _, _, valid := parseRollupPeriodBounds(canonicalRes.PartitionPeriod, periodKey); !valid {
		return fmt.Errorf("invalid rollup period %q for resolution %q", periodKey, canonicalRes.Name)
	}

	s.rollupLifecycleMu.RLock()
	defer s.rollupLifecycleMu.RUnlock()

	for range maxReadHandleAcquireAttempts {
		handle, err := s.getOrOpenReadRollupPartition(canonicalRes, periodKey)
		if err != nil {
			if errors.Is(err, errPartitionNotReady) {
				return nil
			}
			return err
		}
		handle.mu.RLock()
		if handle.closed || handle.db == nil {
			handle.mu.RUnlock()
			continue
		}
		return func() error {
			defer handle.mu.RUnlock()
			return fn(handle.db)
		}()
	}
	return fmt.Errorf("rollup partition %q/%q closed during query", canonicalRes.Name, periodKey)
}

func (s *Store) getOrOpenReadRollupPartition(
	res config.MetricResolution,
	periodKey string,
) (*readPartitionHandle, error) {
	key := rollupHandleKey(res.Name, periodKey)

	s.partReadMu.Lock()
	if handle, ok := s.readDBs[key]; ok {
		handle.lastUsed = s.lruCounter.Add(1)
		s.partReadMu.Unlock()
		return handle, nil
	}
	if s.archiveMode {
		s.partReadMu.Unlock()
		return nil, fmt.Errorf("archive store does not support live rollup partition %q/%q", res.Name, periodKey)
	}
	if s.closed.Load() {
		s.partReadMu.Unlock()
		return nil, ErrReadOnly
	}
	if call, ok := s.readOpenInflight[key]; ok {
		s.partReadMu.Unlock()
		<-call.done
		return call.handle, call.err
	}
	if s.readOpenInflight == nil {
		s.readOpenInflight = make(map[string]*readPartitionOpenCall)
	}
	if s.readPartGen == nil {
		s.readPartGen = make(map[string]uint64)
	}
	call := &readPartitionOpenCall{done: make(chan struct{})}
	startGen := s.readPartGen[key]
	s.readOpenInflight[key] = call
	s.partReadMu.Unlock()

	var (
		handle *readPartitionHandle
		err    error
	)
	defer func() {
		s.partReadMu.Lock()
		delete(s.readOpenInflight, key)
		call.handle = handle
		call.err = err
		close(call.done)
		s.partReadMu.Unlock()
	}()

	handle, err = s.openAndCacheReadRollupPartition(res, periodKey, key, startGen)
	return handle, err
}

func (s *Store) openAndCacheReadRollupPartition(
	res config.MetricResolution,
	periodKey, key string,
	startGen uint64,
) (*readPartitionHandle, error) {
	path := s.rollupPartitionPath(res.Name, periodKey)

	for attempt := range 3 {
		if attempt > 0 {
			s.partReadMu.Lock()
			if existing, ok := s.readDBs[key]; ok {
				existing.lastUsed = s.lruCounter.Add(1)
				s.partReadMu.Unlock()
				return existing, nil
			}
			if s.closed.Load() {
				s.partReadMu.Unlock()
				return nil, ErrReadOnly
			}
			startGen = s.readPartGen[key]
			s.partReadMu.Unlock()
		}

		handle, err := s.openAndProbeReadRollupPartition(res, periodKey, key, path)
		if err != nil {
			return nil, err
		}

		s.partReadMu.Lock()
		if s.closed.Load() {
			s.partReadMu.Unlock()
			_ = handle.close()
			return nil, ErrReadOnly
		}
		if s.readPartGen[key] != startGen {
			s.partReadMu.Unlock()
			_ = handle.close()
			continue
		}
		if existing, ok := s.readDBs[key]; ok {
			existing.lastUsed = s.lruCounter.Add(1)
			s.partReadMu.Unlock()
			_ = handle.close()
			return existing, nil
		}

		handle.lastUsed = s.lruCounter.Add(1)
		s.readDBs[key] = handle
		evicted := s.evictReadPartitionsLocked(key)
		s.partReadMu.Unlock()

		for _, old := range evicted {
			_ = old.close()
		}
		return handle, nil
	}

	return nil, errPartitionNotReady
}

func (s *Store) openAndProbeReadRollupPartition(
	res config.MetricResolution,
	periodKey, key, path string,
) (*readPartitionHandle, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errPartitionNotReady
		}
		return nil, err
	}

	db, err := openReaderDB(path, false)
	if err != nil {
		return nil, err
	}
	if _, err := s.validateRollupMeta(context.Background(), db, path, res, periodKey); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &readPartitionHandle{
		day:  key,
		path: path,
		db:   db,
	}, nil
}

// inspectRollupMeta reads and validates the rollup_meta row for (res, periodKey).
// found is false when the period file does not exist on disk.
func (s *Store) inspectRollupMeta(
	ctx context.Context,
	res config.MetricResolution,
	periodKey string,
) (rollupdb.GetRollupMetaRow, bool, error) {
	var (
		meta  rollupdb.GetRollupMetaRow
		found bool
	)
	err := s.withReadRollupPartition(res, periodKey, func(db *sql.DB) error {
		row, getErr := s.validateRollupMeta(ctx, db, s.rollupPartitionPath(res.Name, periodKey), res, periodKey)
		if getErr != nil {
			return getErr
		}
		meta = row
		found = true
		return nil
	})
	if err != nil {
		return rollupdb.GetRollupMetaRow{}, false, err
	}
	return meta, found, nil
}

// pruneRollupPeriod closes any cached write and read handles for the coarse
// partition, removes its SQLite file and sidecars, and drops its per-project
// retained byte contribution while holding rollupWriteMu and rollupLifecycleMu
// so no concurrent reader or writer can reopen or unlink-race the file. Missing
// files are tolerated so pruning is idempotent; if unlinking fails, the usage
// contribution is left intact.
func (s *Store) pruneRollupPeriod(resolutionName, periodKey string) error {
	key := rollupHandleKey(resolutionName, periodKey)

	var (
		observer ProjectUsageObserver
		updates  []projectUsageUpdate
	)

	err := func() error {
		s.rollupWriteMu.Lock()
		defer s.rollupWriteMu.Unlock()

		s.rollupLifecycleMu.Lock()
		defer s.rollupLifecycleMu.Unlock()

		if db, ok := s.rollupWriteDBs[key]; ok {
			delete(s.rollupWriteDBs, key)
			if err := db.Close(); err != nil {
				return err
			}
		}
		if err := s.closeReadRollupPartition(resolutionName, periodKey); err != nil {
			return err
		}

		dbPath := s.rollupPartitionPath(resolutionName, periodKey)
		for _, path := range []string{dbPath, dbPath + "-wal", dbPath + "-shm", dbPath + "-journal"} {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if s.projectUsage != nil {
			observer, updates = s.projectUsage.replaceDay(key, nil)
		}
		return nil
	}()
	if err != nil {
		return err
	}
	notifyProjectUsageObserver(observer, updates)
	return nil
}
