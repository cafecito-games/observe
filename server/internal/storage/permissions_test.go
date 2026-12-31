// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build unix

package storage

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

// withPermissiveUmask runs fn with a umask that masks nothing, so any directory
// or file created with a 0755 or 0644 literal keeps those bits. Without the
// explicit chmod in permissions.go, the assertions below fail under this umask.
func withPermissiveUmask(t *testing.T, fn func()) {
	t.Helper()
	previous := syscall.Umask(0)
	t.Cleanup(func() { syscall.Umask(previous) })
	fn()
}

func requirePrivate(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	require.NoErrorf(t, err, "stat %s", path)
	require.Equalf(t, want, info.Mode().Perm(), "%s has mode %#o, want %#o", path, info.Mode().Perm(), want)
}

func requireTreePrivate(t *testing.T, dataDir string) {
	t.Helper()
	require.NoError(t, filepath.WalkDir(dataDir, func(path string, entry fs.DirEntry, err error) error {
		require.NoError(t, err)
		switch {
		case entry.IsDir():
			requirePrivate(t, path, privateDirMode)
		case entry.Type().IsRegular():
			requirePrivate(t, path, privateFileMode)
		}
		return nil
	}))
}

func ingestOneOfEverything(t *testing.T, store *Store) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		EventID:   "0123456789abcdef0123456789abcdef",
		SentAt:    now,
		Metrics: []model.MetricSample{{
			Timestamp: now, ProjectID: "1", Name: "perm.test", Type: model.MetricTypeCounter, Value: 1,
		}},
		Logs: []model.LogRecord{{
			Timestamp: now, ProjectID: "1", Level: "info", Body: "permission test",
		}},
		Attachments: []model.AttachmentInput{{
			EventID: "0123456789abcdef0123456789abcdef", ProjectID: "1", Timestamp: now,
			Filename: "crash.txt", Data: []byte("attachment body"),
		}},
	}))
	require.NoError(t, store.Flush(ctx))
}

func TestOpenCreatesPrivateStoreUnderPermissiveUmask(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "observe-data")

	var store *Store
	withPermissiveUmask(t, func() {
		var err error
		store, err = Open(config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       50 * time.Millisecond,
		}, testProjects())
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		ingestOneOfEverything(t, store)

		res1h, ok := config.MetricResolutionByName("1h")
		require.True(t, ok)
		require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(_ *sql.DB) error {
			return nil
		}))
	})

	requirePrivate(t, dataDir, privateDirMode)
	requirePrivate(t, filepath.Join(dataDir, "partitions"), privateDirMode)
	requirePrivate(t, filepath.Join(dataDir, "rollups"), privateDirMode)
	requirePrivate(t, filepath.Join(dataDir, "rollups", "1h"), privateDirMode)
	requirePrivate(t, filepath.Join(dataDir, "rollups", "1h", "2026-11.db"), privateFileMode)
	requirePrivate(t, filepath.Join(dataDir, "attachments"), privateDirMode)
	requirePrivate(t, filepath.Join(dataDir, "meta.db"), privateFileMode)

	// Partition databases, their WAL/SHM sidecars, and attachment payloads are
	// all created after Open, so walk whatever the ingest above produced.
	requireTreePrivate(t, dataDir)
}

func TestOpenTightensPreexistingPermissiveStore(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "legacy-data")

	// Simulate a store written by a release that used 0755/0644 literals.
	withPermissiveUmask(t, func() {
		store, err := Open(config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       50 * time.Millisecond,
		}, testProjects())
		require.NoError(t, err)
		ingestOneOfEverything(t, store)
		res1h, ok := config.MetricResolutionByName("1h")
		require.True(t, ok)
		require.NoError(t, store.withWriteRollupPartition(res1h, "2026-11", func(_ *sql.DB) error {
			return nil
		}))
		require.NoError(t, store.Close())

		require.NoError(t, filepath.WalkDir(dataDir, func(path string, entry fs.DirEntry, walkErr error) error {
			require.NoError(t, walkErr)
			if entry.IsDir() {
				return os.Chmod(path, 0o755)
			}
			if entry.Type().IsRegular() {
				return os.Chmod(path, 0o644)
			}
			return nil
		}))
		requirePrivate(t, filepath.Join(dataDir, "meta.db"), 0o644)
		requirePrivate(t, filepath.Join(dataDir, "rollups"), 0o755)
		requirePrivate(t, filepath.Join(dataDir, "rollups", "1h", "2026-11.db"), 0o644)

		reopened, err := Open(config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       50 * time.Millisecond,
		}, testProjects())
		require.NoError(t, err)
		t.Cleanup(func() { _ = reopened.Close() })
	})

	requireTreePrivate(t, dataDir)
}

func TestTightenPathLeavesStricterModeAlone(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "locked")
	require.NoError(t, os.Mkdir(target, 0o500))

	require.NoError(t, tightenPath(target, privateDirMode))
	requirePrivate(t, target, 0o500)
}

func TestEnforcePrivateSQLiteFilesIgnoresMissingSidecars(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "only.db")
	withPermissiveUmask(t, func() {
		require.NoError(t, os.WriteFile(dbPath, []byte("x"), 0o644))
	})

	require.NoError(t, enforcePrivateSQLiteFiles(dbPath))
	requirePrivate(t, dbPath, privateFileMode)
}
