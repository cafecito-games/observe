// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
)

type capturedLogRecord struct {
	level   slog.Level
	message string
	attrs   map[string]string
}

type capturingLogHandler struct {
	mu      sync.Mutex
	records []capturedLogRecord
}

func (h *capturingLogHandler) Enabled(_ context.Context, _ slog.Level) bool {
	return true
}

func (h *capturingLogHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make(map[string]string)
	record.Attrs(func(attr slog.Attr) bool {
		attrs[attr.Key] = attr.Value.String()
		return true
	})
	h.mu.Lock()
	h.records = append(h.records, capturedLogRecord{
		level:   record.Level,
		message: record.Message,
		attrs:   attrs,
	})
	h.mu.Unlock()
	return nil
}

func (h *capturingLogHandler) WithAttrs(_ []slog.Attr) slog.Handler {
	return h
}

func (h *capturingLogHandler) WithGroup(_ string) slog.Handler {
	return h
}

func (h *capturingLogHandler) snapshot() []capturedLogRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]capturedLogRecord, len(h.records))
	copy(out, h.records)
	return out
}

func mustCoarseResolution(t *testing.T, name string) config.MetricResolution {
	t.Helper()
	res, ok := config.MetricResolutionByName(name)
	require.True(t, ok, "resolution %q must exist in registry", name)
	require.True(t, res.Coarse, "resolution %q must be coarse", name)
	return res
}

func retentionPrunedCount(t *testing.T, store *Store, kind string) int64 {
	t.Helper()
	for _, sample := range store.RetentionPrunedSamples() {
		if sample.Attributes["kind"] == kind {
			return int64(sample.Value)
		}
	}
	return 0
}

func TestPeriodKeyHelpers(t *testing.T) {
	t.Parallel()

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	ts := time.Date(2026, 11, 15, 23, 30, 0, 0, time.UTC)
	assert.Equal(t, "2026-11", periodKeyFor(res1h, ts))
	assert.Equal(t, "2026", periodKeyFor(res1d, ts))

	// Non-UTC timezone converts to UTC before computing period key.
	loc := time.FixedZone("UTC-5", -5*3600)
	nearBoundary := time.Date(2026, 12, 31, 22, 0, 0, 0, loc) // 2027-01-01T03:00:00Z
	assert.Equal(t, "2027-01", periodKeyFor(res1h, nearBoundary))
	assert.Equal(t, "2027", periodKeyFor(res1d, nearBoundary))

	assert.Equal(t,
		[]string{"2026-11", "2026-12", "2027-01"},
		periodKeysInRange(res1h,
			time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
			time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
		),
	)
	assert.Equal(t,
		[]string{"2024", "2025", "2026"},
		periodKeysInRange(res1d,
			time.Date(2024, 12, 31, 23, 59, 59, 0, time.UTC),
			time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		),
	)
	assert.Nil(t, periodKeysInRange(res1h, time.Time{}, ts))
	assert.Nil(t, periodKeysInRange(res1h, ts, ts.Add(-time.Second)))
}

func TestRollupPartitionCreateSchemaIdempotencyAndReadAbsent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	// Absent tier directory is not an error for reads or listing.
	periods, err := store.listRollupPeriods("1h")
	require.NoError(t, err)
	assert.Empty(t, periods)

	called := false
	require.NoError(t, store.withReadRollupPartition(res1h, "2026-11", func(_ *sql.DB) error {
		called = true
		return nil
	}))
	assert.False(t, called, "absent rollup file should skip reader callback cleanly")

	// Create 1h/2026-11 lazily on first write.
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(db *sql.DB) error {
		// Verify singleton CHECK constraint prevents a second rollup_meta row.
		_, execErr := db.Exec(
			`INSERT INTO rollup_meta (singleton_id, resolution_name, resolution_seconds, period_start_ts, period_end_ts, schema_version, created_at_ts) VALUES (2, '1h', 3600, 0, 1, 1, 1)`,
		)
		require.Error(t, execErr, "CHECK (singleton_id = 1) must reject non-singleton rows")
		return nil
	}))

	// Verify file path, permissions, tables, and exact rollup_meta contents.
	filePath := store.rollupPartitionPath("1h", "2026-11")
	info, err := os.Stat(filePath)
	require.NoError(t, err)
	assert.Equal(t, privateFileMode, info.Mode().Perm())

	require.NoError(t, store.withReadRollupPartition(res1h, "2026-11", func(db *sql.DB) error {
		called = true
		tables, tblErr := listPartitionTables(ctx, db)
		require.NoError(t, tblErr)
		assert.True(t, tables["metric_buckets"])
		assert.True(t, tables["metric_series"])
		assert.True(t, tables["rollup_meta"])
		assert.True(t, tables["rollup_source_days"])

		var rowCount int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rollup_meta`).Scan(&rowCount))
		assert.Equal(t, 1, rowCount)

		meta, metaErr := rollupdb.New(db).GetRollupMeta(ctx)
		require.NoError(t, metaErr)
		assert.Equal(t, "1h", meta.ResolutionName)
		assert.Equal(t, int64(3600), meta.ResolutionSeconds)
		assert.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix(), meta.PeriodStartTs)
		assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix(), meta.PeriodEndTs)
		assert.Equal(t, currentRollupSchemaVersion, meta.SchemaVersion)
		assert.Positive(t, meta.CreatedAtTs)
		return nil
	}))
	assert.True(t, called)

	// Re-invoking write creation on an existing file (and after reopen) is idempotent.
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(db *sql.DB) error {
		return installRollupSchemaAndMeta(ctx, db, res1h,
			time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			time.Now().UTC(),
		)
	}))
	require.NoError(t, store.withWriteRollupPartition(res1d, "2026", func(_ *sql.DB) error {
		return nil
	}))
	require.NoError(t, store.Close())

	reopened, err := Open(config.StorageConfig{
		DataDir:             dataDir,
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects())
	require.NoError(t, err)
	defer func() { _ = reopened.Close() }()

	require.NoError(t, reopened.withWriteRollupPartition(res1h, "2026-11", func(db *sql.DB) error {
		var rowCount int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rollup_meta`).Scan(&rowCount))
		assert.Equal(t, 1, rowCount)
		return nil
	}))
	meta1d, found, err := reopened.inspectRollupMeta(ctx, res1d, "2026")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "1d", meta1d.ResolutionName)
	assert.Equal(t, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix(), meta1d.PeriodStartTs)
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Unix(), meta1d.PeriodEndTs)
}

func TestListRollupPeriodsFilteringAndWarnOnce(t *testing.T) {
	t.Parallel()

	logHandler := &capturingLogHandler{}
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects(), WithLogger(slog.New(logHandler)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-12", func(_ *sql.DB) error { return nil }))
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(_ *sql.DB) error { return nil }))
	require.NoError(t, store.withWriteRollupPartition(res1d, "2026", func(_ *sql.DB) error { return nil }))
	require.NoError(t, store.withWriteRollupPartition(res1d, "2025", func(_ *sql.DB) error { return nil }))

	tier1hDir := store.rollupTierDir("1h")
	for _, bogus := range []string{"2026-11-03.db", "notes.txt", "2026-13.db"} {
		require.NoError(t, os.WriteFile(filepath.Join(tier1hDir, bogus), []byte("garbage"), privateFileMode))
	}
	// Sidecars (both active WAL/SHM from open DBs and stray sidecars) must be
	// silently ignored without warning.
	require.NoError(t, os.WriteFile(filepath.Join(tier1hDir, "2026-10.db-wal"), []byte{}, privateFileMode))
	require.NoError(t, os.WriteFile(filepath.Join(tier1hDir, "2026-10.db-shm"), []byte{}, privateFileMode))

	tier1dDir := store.rollupTierDir("1d")
	require.NoError(t, os.WriteFile(filepath.Join(tier1dDir, "2026-11.db"), []byte("month-in-year"), privateFileMode))

	// Unrecognized resolution directory under rollups/ must be ignored and never pruned.
	unknownDir := filepath.Join(store.cfg.DataDir, "rollups", "5m")
	require.NoError(t, ensurePrivateDir(unknownDir))
	unknownFile := filepath.Join(unknownDir, "2020-01.db")
	require.NoError(t, os.WriteFile(unknownFile, []byte("unrecognized"), privateFileMode))

	periods1h, err := store.listRollupPeriods("1h")
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-11", "2026-12"}, periods1h)

	// Calling listRollupPeriods a second time must not re-log the same bogus files.
	periods1hAgain, err := store.listRollupPeriods("1h")
	require.NoError(t, err)
	assert.Equal(t, []string{"2026-11", "2026-12"}, periods1hAgain)

	warnCount := 0
	for _, rec := range logHandler.snapshot() {
		if rec.level == slog.LevelWarn {
			warnCount++
			assert.NotContains(t, rec.attrs["path"], "-wal")
			assert.NotContains(t, rec.attrs["path"], "-shm")
		}
	}
	assert.Equal(t, 3, warnCount, "each stray unparseable filename should be logged exactly once at warn")

	periods1d, err := store.listRollupPeriods("1d")
	require.NoError(t, err)
	assert.Equal(t, []string{"2025", "2026"}, periods1d)

	unknownPeriods, err := store.listRollupPeriods("5m")
	require.NoError(t, err)
	assert.Empty(t, unknownPeriods)

	// Unknown directory survives RunMaintenance untouched.
	require.NoError(t, store.RunMaintenance(context.Background(), time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC), nil))
	_, err = os.Stat(unknownFile)
	require.NoError(t, err, "unrecognized rollup resolution directory must never be pruned")
}

func TestRollupMetaFailClosedRefusalsAndSurviveMaintenance(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	logHandler := &capturingLogHandler{}
	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 1000,
		FlushInterval:       50 * time.Millisecond,
	}, testProjects(), WithLogger(slog.New(logHandler)))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	// 1. Mismatched resolution_name: create a valid 1d file and move it into rollups/1h/2020-01.db.
	require.NoError(t, store.withWriteRollupPartition(res1d, "2020", func(_ *sql.DB) error { return nil }))
	require.NoError(t, store.closeWriteRollupPartition("1d", "2020"))
	require.NoError(t, store.closeReadRollupPartition("1d", "2020"))
	require.NoError(t, ensurePrivateDir(store.rollupTierDir("1h")))
	mismatchedPath := store.rollupPartitionPath("1h", "2020-01")
	require.NoError(t, os.Rename(store.rollupPartitionPath("1d", "2020"), mismatchedPath))

	readErr := store.withReadRollupPartition(res1h, "2020-01", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on mismatched resolution_name")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupMetaMismatch)
	assert.Contains(t, readErr.Error(), "1h")
	assert.Contains(t, readErr.Error(), "1d")

	writeErr := store.withWriteRollupPartition(res1h, "2020-01", func(_ *sql.DB) error {
		t.Fatal("writer callback must not run on mismatched resolution_name")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupMetaMismatch)
	assert.Contains(t, writeErr.Error(), "1h")
	assert.Contains(t, writeErr.Error(), "1d")

	// 2. Future schema_version (currentRollupSchemaVersion + 1).
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-02", func(db *sql.DB) error {
		_, execErr := db.Exec(`UPDATE rollup_meta SET schema_version = ?`, currentRollupSchemaVersion+1)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2020-02"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2020-02"))
	futureVersionPath := store.rollupPartitionPath("1h", "2020-02")

	readErr = store.withReadRollupPartition(res1h, "2020-02", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on future schema_version")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupSchemaVersionFuture)

	writeErr = store.withWriteRollupPartition(res1h, "2020-02", func(_ *sql.DB) error {
		t.Fatal("writer callback must not run on future schema_version")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupSchemaVersionFuture)

	// 3. Missing rollup_meta row in an existing file: must be refused and never repaired from filename.
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-03", func(db *sql.DB) error {
		_, execErr := db.Exec(`DELETE FROM rollup_meta`)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2020-03"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2020-03"))
	missingMetaPath := store.rollupPartitionPath("1h", "2020-03")

	readErr = store.withReadRollupPartition(res1h, "2020-03", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run when rollup_meta is missing")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupMetaMissing)

	writeErr = store.withWriteRollupPartition(res1h, "2020-03", func(_ *sql.DB) error {
		t.Fatal("writer callback must not repair missing rollup_meta from filename")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupMetaMissing)

	// 4. Corrupt SQLite file: open error must surface and never degrade to empty.
	corruptPath := store.rollupPartitionPath("1h", "2020-04")
	require.NoError(t, os.WriteFile(corruptPath, []byte("this is not a valid sqlite database"), privateFileMode))

	readErr = store.withReadRollupPartition(res1h, "2020-04", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on corrupt file")
		return nil
	})
	require.Error(t, readErr)

	// 5. Unparseable period_end_ts (non-integer stored in SQLite dynamic column).
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-05", func(db *sql.DB) error {
		_, execErr := db.Exec(`UPDATE rollup_meta SET period_end_ts = 'not-a-timestamp'`)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2020-05"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2020-05"))
	badEndTSPath := store.rollupPartitionPath("1h", "2020-05")

	// 5b. Mismatched period_start_ts (valid 1h resolution/schema_version, wrong start).
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-07", func(db *sql.DB) error {
		_, execErr := db.Exec(`UPDATE rollup_meta SET period_start_ts = period_start_ts - 3600`)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2020-07"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2020-07"))
	badStartTSPath := store.rollupPartitionPath("1h", "2020-07")

	readErr = store.withReadRollupPartition(res1h, "2020-07", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on mismatched period_start_ts")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupMetaMismatch)
	writeErr = store.withWriteRollupPartition(res1h, "2020-07", func(_ *sql.DB) error {
		t.Fatal("writer callback must not run on mismatched period_start_ts")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupMetaMismatch)

	// 5c. Mismatched period_end_ts (e.g., November 2024 bounds inside 2026-11.db).
	require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(db *sql.DB) error {
		nov2024Start := time.Date(2024, 11, 1, 0, 0, 0, 0, time.UTC).Unix()
		nov2024End := time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC).Unix()
		_, execErr := db.Exec(`UPDATE rollup_meta SET period_start_ts = ?, period_end_ts = ?`, nov2024Start, nov2024End)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2026-11"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2026-11"))
	badBoundsPath := store.rollupPartitionPath("1h", "2026-11")

	readErr = store.withReadRollupPartition(res1h, "2026-11", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on mismatched period bounds")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupMetaMismatch)
	writeErr = store.withWriteRollupPartition(res1h, "2026-11", func(_ *sql.DB) error {
		t.Fatal("writer callback must not run on mismatched period bounds")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupMetaMismatch)

	// 5d. Mismatched period_end_ts alone.
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-08", func(db *sql.DB) error {
		_, execErr := db.Exec(`UPDATE rollup_meta SET period_end_ts = period_end_ts - 3600`)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2020-08"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2020-08"))
	badEndOnlyPath := store.rollupPartitionPath("1h", "2020-08")

	readErr = store.withReadRollupPartition(res1h, "2020-08", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on mismatched period_end_ts")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupMetaMismatch)
	writeErr = store.withWriteRollupPartition(res1h, "2020-08", func(_ *sql.DB) error {
		t.Fatal("writer callback must not run on mismatched period_end_ts")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupMetaMismatch)

	// 5e. Mismatched resolution_seconds (1h directory with 60s metadata).
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-09", func(db *sql.DB) error {
		_, execErr := db.Exec(`UPDATE rollup_meta SET resolution_seconds = 60`)
		return execErr
	}))
	require.NoError(t, store.closeWriteRollupPartition("1h", "2020-09"))
	require.NoError(t, store.closeReadRollupPartition("1h", "2020-09"))
	badSecondsPath := store.rollupPartitionPath("1h", "2020-09")

	readErr = store.withReadRollupPartition(res1h, "2020-09", func(_ *sql.DB) error {
		t.Fatal("reader callback must not run on mismatched resolution_seconds")
		return nil
	})
	require.ErrorIs(t, readErr, errRollupMetaMismatch)
	writeErr = store.withWriteRollupPartition(res1h, "2020-09", func(_ *sql.DB) error {
		t.Fatal("writer callback must not run on mismatched resolution_seconds")
		return nil
	})
	require.ErrorIs(t, writeErr, errRollupMetaMismatch)

	// 6. Valid expired coarse file alongside the bad ones MUST still be pruned,
	// while all anomalous files survive RunMaintenance and PruneForDiskPressure!
	require.NoError(t, store.withWriteRollupPartition(res1h, "2020-06", func(_ *sql.DB) error { return nil }))
	validExpiredPath := store.rollupPartitionPath("1h", "2020-06")

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	maintErr := store.RunMaintenance(ctx, now, nil)
	require.Error(t, maintErr, "RunMaintenance must surface coarse inspection failures via errors.Join")
	require.ErrorIs(t, maintErr, errRollupMetaMismatch)
	require.ErrorIs(t, maintErr, errRollupSchemaVersionFuture)
	require.ErrorIs(t, maintErr, errRollupMetaMissing)

	// Valid expired period was still pruned despite neighboring failures.
	_, err = os.Stat(validExpiredPath)
	assert.True(t, os.IsNotExist(err), "valid expired coarse period must still be pruned")
	assert.Equal(t, int64(1), retentionPrunedCount(t, store, "rollup_1h"))

	// Every anomalous file must survive both RunMaintenance and aggressive PruneForDiskPressure.
	_, _, pressureErr := store.PruneForDiskPressure(ctx, now, nil, 1)
	require.Error(t, pressureErr)

	for label, path := range map[string]string{
		"mismatched resolution_name":    mismatchedPath,
		"future schema_version":         futureVersionPath,
		"missing rollup_meta":           missingMetaPath,
		"corrupt sqlite":                corruptPath,
		"unparseable period_end_ts":     badEndTSPath,
		"mismatched period_start_ts":    badStartTSPath,
		"mismatched period bounds":      badBoundsPath,
		"mismatched period_end_ts":      badEndOnlyPath,
		"mismatched resolution_seconds": badSecondsPath,
	} {
		_, statErr := os.Stat(path)
		require.NoErrorf(t, statErr, "%s file must survive RunMaintenance and PruneForDiskPressure", label)
	}

	// Verify logging severity contract: future schema_version logs at Error, missing meta logs at Warn naming path.
	var sawFutureError, sawMissingWarn bool
	for _, rec := range logHandler.snapshot() {
		if rec.level == slog.LevelError && rec.attrs["path"] == futureVersionPath {
			sawFutureError = true
		}
		if rec.level == slog.LevelWarn && rec.attrs["path"] == missingMetaPath {
			sawMissingWarn = true
		}
	}
	assert.True(t, sawFutureError, "future schema_version must be logged at Error")
	assert.True(t, sawMissingWarn, "missing rollup_meta must be logged at Warn naming the path")
}

func TestRunMaintenancePrunesCoarseTiersAtPeriodBoundary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 14
		// Default coarse tiers: 1h = 400 days, 1d = 1095 days.
	})

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	// With now = 2026-11-15T12:00:00Z:
	// - 1h cutoff (400d) = 2025-10-11T00:00:00Z:
	//   - 2025-09.db ends 2025-10-01 -> wholly older -> pruned
	//   - 2025-10.db ends 2025-11-01 -> partially inside horizon -> kept
	//   - 2026-11.db ends 2026-12-01 -> future period_end_ts -> kept
	// - 1d cutoff (1095d) = 2023-11-16T00:00:00Z:
	//   - 2022.db ends 2023-01-01 -> wholly older -> pruned
	//   - 2023.db ends 2024-01-01 -> partially inside horizon -> kept
	for _, periodKey := range []string{"2025-09", "2025-10", "2026-11"} {
		require.NoError(t, store.withWriteRollupPartition(res1h, periodKey, func(_ *sql.DB) error { return nil }))
	}
	for _, periodKey := range []string{"2022", "2023"} {
		require.NoError(t, store.withWriteRollupPartition(res1d, periodKey, func(_ *sql.DB) error { return nil }))
	}

	// Also verify pruneRollupPeriod is idempotent on a missing file.
	require.NoError(t, store.pruneRollupPeriod("1h", "2024-01"))

	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	require.NoError(t, store.RunMaintenance(ctx, now, nil))

	_, err := os.Stat(store.rollupPartitionPath("1h", "2025-09"))
	assert.True(t, os.IsNotExist(err), "2025-09.db wholly older than 400d must be pruned")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2025-10"))
	require.NoError(t, err, "2025-10.db partially inside 400d horizon must remain")
	_, err = os.Stat(store.rollupPartitionPath("1h", "2026-11"))
	require.NoError(t, err, "active 2026-11.db must remain")

	_, err = os.Stat(store.rollupPartitionPath("1d", "2022"))
	assert.True(t, os.IsNotExist(err), "2022.db wholly older than 1095d must be pruned")
	_, err = os.Stat(store.rollupPartitionPath("1d", "2023"))
	require.NoError(t, err, "2023.db partially inside 1095d horizon must remain")

	assert.Equal(t, int64(1), retentionPrunedCount(t, store, "rollup_1h"))
	assert.Equal(t, int64(1), retentionPrunedCount(t, store, "rollup_1d"))

	// Pruning the already-pruned period again is a clean no-op.
	require.NoError(t, store.pruneRollupPeriod("1h", "2025-09"))
}

func TestSharedReadHandlePoolConcurrentLRUWithDayAndCoarseKeys(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.FlushInterval = time.Hour
	})

	res1h := mustCoarseResolution(t, "1h")
	res1d := mustCoarseResolution(t, "1d")

	days := []string{"2026-11-01", "2026-11-02", "2026-11-03", "2026-11-04"}
	for _, day := range days {
		ts, err := time.Parse(dayLayout, day)
		require.NoError(t, err)
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Logs: []model.LogRecord{{
				Timestamp: ts.Add(time.Hour),
				ProjectID: "1",
				Level:     "info",
				Body:      "lru-day-" + day,
			}},
		}))
	}
	require.NoError(t, store.Flush(ctx))

	coarse1h := []string{"2026-09", "2026-10", "2026-11", "2026-12"}
	for _, period := range coarse1h {
		require.NoError(t, store.withWriteRollupPartition(res1h, period, func(_ *sql.DB) error { return nil }))
	}
	coarse1d := []string{"2025", "2026"}
	for _, period := range coarse1d {
		require.NoError(t, store.withWriteRollupPartition(res1d, period, func(_ *sql.DB) error { return nil }))
	}

	// Enforce a tight LRU limit across 10 total daily + coarse handles.
	const tightLimit = 3
	store.partReadMu.Lock()
	store.maxOpenReadParts = tightLimit
	store.partReadMu.Unlock()

	var waitGroup sync.WaitGroup
	errCh := make(chan error, 64)

	for worker := range 8 {
		waitGroup.Go(func() {
			for iter := range 30 {
				day := days[(worker+iter)%len(days)]
				if readErr := store.withReadPartition(day, func(db *sql.DB) error {
					var cnt int
					return db.QueryRowContext(ctx, `SELECT COUNT(*) FROM logs`).Scan(&cnt)
				}); readErr != nil {
					errCh <- fmt.Errorf("day %s: %w", day, readErr)
					return
				}

				p1h := coarse1h[(worker+iter)%len(coarse1h)]
				if readErr := store.withReadRollupPartition(res1h, p1h, func(db *sql.DB) error {
					meta, metaErr := rollupdb.New(db).GetRollupMeta(ctx)
					if metaErr != nil {
						return metaErr
					}
					if meta.ResolutionName != "1h" {
						return fmt.Errorf("unexpected resolution %q", meta.ResolutionName)
					}
					return nil
				}); readErr != nil {
					errCh <- fmt.Errorf("rollup 1h/%s: %w", p1h, readErr)
					return
				}

				p1d := coarse1d[(worker+iter)%len(coarse1d)]
				if readErr := store.withReadRollupPartition(res1d, p1d, func(db *sql.DB) error {
					meta, metaErr := rollupdb.New(db).GetRollupMeta(ctx)
					if metaErr != nil {
						return metaErr
					}
					if meta.ResolutionName != "1d" {
						return fmt.Errorf("unexpected resolution %q", meta.ResolutionName)
					}
					return nil
				}); readErr != nil {
					errCh <- fmt.Errorf("rollup 1d/%s: %w", p1d, readErr)
					return
				}
			}
		})
	}

	// Concurrent invalidations interleaved with readers.
	waitGroup.Go(func() {
		for iter := range 15 {
			if closeErr := store.closeReadPartition(days[iter%len(days)]); closeErr != nil {
				errCh <- closeErr
				return
			}
			if closeErr := store.closeReadRollupPartition("1h", coarse1h[iter%len(coarse1h)]); closeErr != nil {
				errCh <- closeErr
				return
			}
		}
	})

	waitGroup.Wait()
	close(errCh)
	for runErr := range errCh {
		require.NoError(t, runErr)
	}

	store.partReadMu.Lock()
	cached := len(store.readDBs)
	store.partReadMu.Unlock()
	assert.LessOrEqual(t, cached, tightLimit, "shared LRU must keep total open handles bounded")
}

func TestConcurrentWarmupAndReadersAgainstPruneRollupPeriod(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 30
		cfg.FlushInterval = time.Hour
	})

	res1h := mustCoarseResolution(t, "1h")
	periods := []string{"2024-01", "2024-02", "2024-03", "2024-04", "2024-05", "2024-06"}

	for idx, period := range periods {
		seriesID := int64(5000 + idx)
		require.NoError(t, store.withWriteRollupPartitionUsage(res1h, period, func(db *sql.DB) (map[string]int64, error) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				return nil, err
			}
			defer func() { _ = tx.Rollback() }()
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO metric_series (
					series_id, project_id, name, metric_type, unit, service, server_id,
					environment, release, attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts
				) VALUES (?, '1', 'race.metric', 'counter', '', '', '', '', '', '{}', ?, 1700000000, 1700000000)`,
				seriesID, make([]byte, 16),
			); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO metric_buckets (series_id, bucket_ts, count, sum, min, max, last, sketch)
				VALUES (?, 1700000000, 1, 1.0, 1.0, 1.0, 1.0, NULL)`,
				seriesID,
			); err != nil {
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
			return map[string]int64{"1": metricBucketRowFixedBytes}, nil
		}))
	}

	stopCh := make(chan struct{})
	errCh := make(chan error, 64)
	var waitGroup sync.WaitGroup

	// Readers constantly hitting all periods while pruner unlinks them.
	for worker := range 4 {
		waitGroup.Go(func() {
			for iter := 0; ; iter++ {
				select {
				case <-stopCh:
					return
				default:
				}
				period := periods[(worker+iter)%len(periods)]
				if readErr := store.withReadRollupPartition(res1h, period, func(db *sql.DB) error {
					var cnt int
					return db.QueryRowContext(ctx, `SELECT COUNT(*) FROM metric_buckets`).Scan(&cnt)
				}); readErr != nil {
					errCh <- fmt.Errorf("read %s: %w", period, readErr)
					return
				}
			}
		})
	}

	// Warmup workers repeatedly scanning periods while pruner unlinks them.
	for worker := range 2 {
		waitGroup.Go(func() {
			for iter := 0; ; iter++ {
				select {
				case <-stopCh:
					return
				default:
				}
				period := periods[(worker+iter)%len(periods)]
				if warmErr := store.warmProjectUsageRollupPeriod(ctx, "1h", period); warmErr != nil {
					errCh <- fmt.Errorf("warmup %s: %w", period, warmErr)
					return
				}
			}
		})
	}

	// Prune every period while readers and warmup goroutines are actively racing.
	for _, period := range periods {
		time.Sleep(10 * time.Millisecond)
		require.NoError(t, store.pruneRollupPeriod("1h", period))
	}

	close(stopCh)
	waitGroup.Wait()
	close(errCh)

	for runErr := range errCh {
		require.NoError(t, runErr)
	}

	// No cached read or write handle may survive for any unlinked period.
	store.partReadMu.Lock()
	for _, period := range periods {
		_, cachedRead := store.readDBs[rollupHandleKey("1h", period)]
		assert.Falsef(t, cachedRead, "unlinked period %s must not remain in readDBs", period)
	}
	store.partReadMu.Unlock()

	store.rollupWriteMu.Lock()
	for _, period := range periods {
		_, cachedWrite := store.rollupWriteDBs[rollupHandleKey("1h", period)]
		assert.Falsef(t, cachedWrite, "unlinked period %s must not remain in rollupWriteDBs", period)
	}
	store.rollupWriteMu.Unlock()
}
