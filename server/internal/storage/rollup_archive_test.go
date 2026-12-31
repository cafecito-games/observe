// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type rollupRecordingArchiver struct {
	mu               sync.Mutex
	failRollup       bool
	uploadedRollups  []string
	uploadedRollupDB map[string][]byte
}

func newRollupRecordingArchiver() *rollupRecordingArchiver {
	return &rollupRecordingArchiver{
		uploadedRollupDB: make(map[string][]byte),
	}
}

func (a *rollupRecordingArchiver) UploadPartition(_ context.Context, _, _ string) error   { return nil }
func (a *rollupRecordingArchiver) UploadAttachments(_ context.Context, _, _ string) error { return nil }
func (a *rollupRecordingArchiver) DownloadPartition(_ context.Context, _, _ string) error { return nil }
func (a *rollupRecordingArchiver) PresignPutDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}
func (a *rollupRecordingArchiver) PresignGetDebugFile(_ context.Context, _ string, _ time.Duration) (archive.PresignedURL, error) {
	return archive.PresignedURL{}, nil
}

func (a *rollupRecordingArchiver) UploadRollup(_ context.Context, resolutionName, periodKey, dbPath string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failRollup {
		return errors.New("simulated rollup upload failure")
	}
	key := "rollups/" + resolutionName + "/" + periodKey + ".db.zst"
	a.uploadedRollups = append(a.uploadedRollups, key)
	data, err := os.ReadFile(dbPath)
	if err != nil {
		return err
	}
	a.uploadedRollupDB[key] = data
	return nil
}

func TestCoarsePeriodSealUploadIdempotencyRetryAndRequireBeforeDelete(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
		cfg.Archive.RequireBeforeDelete = true
		enabled := true
		cfg.MetricRollups = config.MetricRollupsConfig{
			Enabled: &enabled,
			Tiers: []config.MetricRollupTier{
				{Resolution: time.Hour, RetentionDays: 60},
				{Resolution: 24 * time.Hour, RetentionDays: 365},
			},
		}
	})

	// Ingest one metric on 2026-01-15 and one on 2026-02-01.
	janDay := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	febDay := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{
			{Timestamp: janDay, ProjectID: "1", Name: "cpu.pct", Type: model.MetricTypeGauge, Value: 42.0, Service: "api"},
			{Timestamp: febDay, ProjectID: "1", Name: "cpu.pct", Type: model.MetricTypeGauge, Value: 55.0, Service: "api"},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// Run maintenance on 2026-02-02 with failing rollup upload first:
	// - 2026-01-15 and 2026-02-01 seal into 1h/2026-01.db, 1h/2026-02.db, and 1d/2026.db.
	// - 1h/2026-01 has completed (period_end_ts = 2026-02-01 <= 2026-02-02), so it MUST be sealed
	//   in rollup_manifest, upload attempted (fails), and uploaded_at stays 0.
	// - 1h/2026-02 and 1d/2026 have NOT completed yet, so neither is sealed or uploaded.
	nowFeb2 := time.Date(2026, 2, 2, 12, 0, 0, 0, time.UTC)
	arch := newRollupRecordingArchiver()
	arch.failRollup = true

	err := store.RunMaintenance(ctx, nowFeb2, arch)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upload rollup")

	manifest := store.loadRollupManifest(ctx)
	janStatus := manifest[rollupManifestKey{resolutionName: "1h", periodKey: "2026-01"}]
	assert.True(t, janStatus.sealed, "completed 1h/2026-01 must be marked sealed in rollup_manifest")
	assert.False(t, janStatus.uploaded, "failed upload must leave uploaded_at unset")
	assert.False(t, manifest[rollupManifestKey{resolutionName: "1h", periodKey: "2026-02"}].sealed, "in-progress month must not be sealed")
	assert.False(t, manifest[rollupManifestKey{resolutionName: "1d", periodKey: "2026"}].sealed, "in-progress year must not be sealed")

	// Verify journal_mode is DELETE and sidecars are gone on sealed 1h/2026-01.db.
	janPath := store.rollupPartitionPath("1h", "2026-01")
	_, walErr := os.Stat(janPath + "-wal")
	assert.True(t, os.IsNotExist(walErr))
	_, shmErr := os.Stat(janPath + "-shm")
	assert.True(t, os.IsNotExist(shmErr))
	checkDB, err := openReaderDB(janPath, true)
	require.NoError(t, err)
	var journalMode string
	require.NoError(t, checkDB.QueryRow(`PRAGMA journal_mode;`).Scan(&journalMode))
	require.NoError(t, checkDB.Close())
	assert.Equal(t, "delete", journalMode)

	// Advance past 1h retention (60d after 2026-02-01 -> 2026-04-10) while upload still fails:
	// RequireBeforeDelete must prevent pruning 1h/2026-01.db!
	nowApril := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	err = store.RunMaintenance(ctx, nowApril, arch)
	require.Error(t, err)
	_, statErr := os.Stat(janPath)
	require.NoError(t, statErr, "RequireBeforeDelete must protect un-uploaded expired coarse period")

	// Re-enable upload on 2026-02-03 (before expiry): retries and succeeds!
	arch.failRollup = false
	require.NoError(t, store.RunMaintenance(ctx, nowFeb2.Add(24*time.Hour), arch))
	manifest = store.loadRollupManifest(ctx)
	assert.True(t, manifest[rollupManifestKey{resolutionName: "1h", periodKey: "2026-01"}].uploaded)
	assert.Equal(t, []string{"rollups/1h/2026-01.db.zst"}, arch.uploadedRollups)

	// Second maintenance run must NOT re-upload 1h/2026-01.
	require.NoError(t, store.RunMaintenance(ctx, nowFeb2.Add(48*time.Hour), arch))
	assert.Equal(t, []string{"rollups/1h/2026-01.db.zst"}, arch.uploadedRollups, "already uploaded coarse period must not be re-uploaded")

	// Now advance to April 10: uploaded expired 1h/2026-01.db is pruned!
	require.NoError(t, store.RunMaintenance(ctx, nowApril, arch))
	_, statErr = os.Stat(janPath)
	assert.True(t, os.IsNotExist(statErr), "uploaded expired coarse period should be pruned")
}

func TestInferArchiveDayRecognizesDayMonthYearAndRollupPrefix(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{path: "/tmp/2026-12-05.db.zst", want: "2026-12-05"},
		{path: "/tmp/2026-12-05.db", want: "2026-12-05"},
		{path: "/tmp/2026-01.db.zst", want: "2026-01"},
		{path: "/tmp/2026-01.db", want: "2026-01"},
		{path: "/tmp/rollups-1h-2026-01.db.zst", want: "2026-01"},
		{path: "/tmp/rollups-1h-2026-01.db", want: "2026-01"},
		{path: "/tmp/2026.db.zst", want: "2026"},
		{path: "/tmp/2026.db", want: "2026"},
		{path: "/tmp/rollups-1d-2026.db.zst", want: "2026"},
		{path: "/tmp/arbitrary-export.db.zst", want: "archive"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, inferArchiveDay(tc.path), "inferArchiveDay(%q)", tc.path)
	}
}

func TestOpenArchiveCoarseDBAndZstAndFailClosed(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t, func(cfg *config.StorageConfig) { cfg.RetentionDays = 30 })

	day := time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC)
	var samples []model.MetricSample
	for minute := range 6 {
		samples = append(samples, model.MetricSample{
			Timestamp:   day.Add(time.Duration(minute) * time.Minute),
			ProjectID:   "1",
			Name:        "tick.ms",
			Type:        model.MetricTypeDistribution,
			Value:       12.0 + float64(minute),
			Unit:        "millisecond",
			Service:     "sim",
			Environment: "production",
		})
	}
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "1", Metrics: samples}))
	require.NoError(t, store.Flush(ctx))
	// Run maintenance after 2026 has ended (still within 1h's 400d default
	// retention) so both 1h/2026-01.db and 1d/2026.db are sealed/checkpointed.
	require.NoError(t, store.RunMaintenance(ctx, time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), nil))

	coarse1hDB := store.rollupPartitionPath("1h", "2026-01")
	coarse1hZst := filepath.Join(t.TempDir(), "rollups-1h-2026-01.db.zst")
	require.NoError(t, archive.CompressFile(coarse1hDB, coarse1hZst))

	coarse1dDB := store.rollupPartitionPath("1d", "2026")
	// Even with an arbitrary filename, rollup_meta drives resolution and period key!
	coarse1dRenamedZst := filepath.Join(t.TempDir(), "renamed-year-backup.db.zst")
	require.NoError(t, archive.CompressFile(coarse1dDB, coarse1dRenamedZst))

	for _, tc := range []struct {
		name        string
		path        string
		wantResName string
		wantResDur  time.Duration
		wantPeriod  string
		badStep     time.Duration
	}{
		{name: "1h_raw_db", path: coarse1hDB, wantResName: "1h", wantResDur: time.Hour, wantPeriod: "2026-01", badStep: 5 * time.Minute},
		{name: "1h_zst", path: coarse1hZst, wantResName: "1h", wantResDur: time.Hour, wantPeriod: "2026-01", badStep: 5 * time.Minute},
		{name: "1d_renamed_zst", path: coarse1dRenamedZst, wantResName: "1d", wantResDur: 24 * time.Hour, wantPeriod: "2026", badStep: time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archStore, err := OpenArchive(tc.path)
			require.NoError(t, err)
			tempPath := archStore.tempCleanup

			res, isCoarse := archStore.ArchiveResolution()
			require.True(t, isCoarse)
			assert.Equal(t, tc.wantResName, res.Name)
			assert.Equal(t, tc.wantPeriod, archStore.ArchiveDay())

			names, err := archStore.ListMetricNames(ctx, "1")
			require.NoError(t, err)
			require.Len(t, names, 1)
			assert.Equal(t, "tick.ms", names[0].Name)

			// Explicit valid step returns rows and discloses file resolution.
			qRes, err := archStore.QueryMetrics(ctx, model.MetricQuery{
				Project:      "1",
				Name:         "tick.ms",
				From:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
				To:           time.Date(2026, 1, 31, 23, 59, 59, 0, time.UTC),
				Step:         tc.wantResDur,
				Aggregations: []string{"avg", "min", "max", "count", "p95"},
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantResDur, qRes.Resolution)
			require.Len(t, qRes.Series, 1)
			require.NotEmpty(t, qRes.Series[0].Points)

			// Explicit untileable step is refused with ErrResolutionUnavailable.
			_, err = archStore.QueryMetrics(ctx, model.MetricQuery{
				Project: "1",
				Name:    "tick.ms",
				From:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
				To:      time.Date(2026, 1, 31, 23, 59, 59, 0, time.UTC),
				Step:    tc.badStep,
			})
			require.ErrorIs(t, err, ErrResolutionUnavailable)

			// Distribution query succeeds and discloses file resolution.
			dist, err := archStore.QueryMetricDistribution(ctx, model.MetricDistributionQuery{
				Project: "1",
				Name:    "tick.ms",
				From:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
				To:      time.Date(2026, 1, 31, 23, 59, 59, 0, time.UTC),
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantResDur, dist.Resolution)
			require.Len(t, dist.Series, 1)
			assert.Equal(t, int64(6), dist.Series[0].Count)

			require.NoError(t, archStore.Close())
			if tempPath != "" {
				_, statErr := os.Stat(tempPath)
				assert.True(t, os.IsNotExist(statErr), "temp decompressed archive must be removed on Close")
			}
		})
	}

	// Fail-closed error paths: missing rollup_meta table, empty rollup_meta row, future schema_version.
	// Also verify no temp file leaks when opening compressed .db.zst files that fail validation!
	makeMutatedZst := func(t *testing.T, name, sqlStmt string) string {
		t.Helper()
		raw, err := os.ReadFile(coarse1hDB)
		require.NoError(t, err)
		mutPath := filepath.Join(t.TempDir(), name+".db")
		require.NoError(t, os.WriteFile(mutPath, raw, 0o600))
		mutDB, err := sql.Open("sqlite", sqliteFileDSN(mutPath, []string{"_pragma=journal_mode(DELETE)"}))
		require.NoError(t, err)
		_, err = mutDB.Exec(sqlStmt)
		require.NoError(t, err)
		require.NoError(t, mutDB.Close())
		zstPath := filepath.Join(t.TempDir(), name+".db.zst")
		require.NoError(t, archive.CompressFile(mutPath, zstPath))
		return zstPath
	}

	// Redirect TMPDIR for the error subtests so we can assert zero leftover observe-archive-*.db temp files!
	errorCases := []struct {
		name    string
		sqlStmt string
		wantErr error
	}{
		{name: "dropped_rollup_meta", sqlStmt: `DROP TABLE rollup_meta`, wantErr: errRollupMetaMissing},
		{name: "deleted_rollup_meta_row", sqlStmt: `DELETE FROM rollup_meta`, wantErr: errRollupMetaMissing},
		{name: "future_schema_version", sqlStmt: `UPDATE rollup_meta SET schema_version = 99`, wantErr: errRollupSchemaVersionFuture},
		{name: "invalid_resolution", sqlStmt: `UPDATE rollup_meta SET resolution_name = '5m', resolution_seconds = 300`, wantErr: errRollupMetaMismatch},
	}

	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			zstPath := makeMutatedZst(t, tc.name, tc.sqlStmt)
			isolatedTmp := t.TempDir()
			t.Setenv("TMPDIR", isolatedTmp)

			s, err := OpenArchive(zstPath)
			require.Nil(t, s)
			require.Error(t, err)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Contains(t, err.Error(), zstPath, "error must name the rejected archive path")

			leftovers, readErr := os.ReadDir(isolatedTmp)
			require.NoError(t, readErr)
			assert.Empty(t, leftovers, "OpenArchive must remove temp decompressed file on error path")
		})
	}
}
