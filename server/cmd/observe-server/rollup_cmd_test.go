// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func writeTestObserveConfig(t *testing.T, dataDir, extraStorageYAML string) string {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "observe.yaml")
	content := `server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_auth: none

storage:
  data_dir: ` + dataDir + `
  retention_days: 30
` + extraStorageYAML + `
projects:
  - id: "1"
    slug: test-project
    public_keys:
      - "11111111111111111111111111111111"
`
	require.NoError(t, os.WriteFile(cfgPath, []byte(content), 0o600))
	return cfgPath
}

func TestRollupBackfillCLIFlagValidation(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfgPath := writeTestObserveConfig(t, dataDir, "")
	only1dCfgPath := writeTestObserveConfig(t, t.TempDir(), `  metric_rollups:
    enabled: true
    tiers:
      - resolution: 1d
        retention_days: 365
`)

	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStderr string
	}{
		{
			name:       "missing_config",
			args:       []string{"rollup", "backfill", "--from", "2026-01-01", "--to", "2026-01-02"},
			wantCode:   exitCodeUsage,
			wantStderr: "--config is required",
		},
		{
			name:       "missing_from",
			args:       []string{"rollup", "backfill", "--config", cfgPath, "--to", "2026-01-02"},
			wantCode:   exitCodeUsage,
			wantStderr: "--from is required",
		},
		{
			name:       "invalid_to_format",
			args:       []string{"rollup", "backfill", "--config", cfgPath, "--from", "2026-01-01", "--to", "2026-01"},
			wantCode:   exitCodeUsage,
			wantStderr: "invalid --to",
		},
		{
			name:       "reversed_dates",
			args:       []string{"rollup", "backfill", "--config", cfgPath, "--from", "2026-01-10", "--to", "2026-01-05"},
			wantCode:   exitCodeUsage,
			wantStderr: "must not be after",
		},
		{
			name:       "invalid_source",
			args:       []string{"rollup", "backfill", "--config", cfgPath, "--from", "2026-01-01", "--to", "2026-01-02", "--source", "s3"},
			wantCode:   exitCodeUsage,
			wantStderr: "unsupported --source",
		},
		{
			name:       "unsupported_registry_tier_5m",
			args:       []string{"rollup", "backfill", "--config", cfgPath, "--from", "2026-01-01", "--to", "2026-01-02", "--tier", "5m"},
			wantCode:   exitCodeUsage,
			wantStderr: "1h, 1d (24h)",
		},
		{
			name:       "unconfigured_tier_on_server",
			args:       []string{"rollup", "backfill", "--config", only1dCfgPath, "--from", "2026-01-01", "--to", "2026-01-02", "--tier", "1h"},
			wantCode:   exitCodeUsage,
			wantStderr: `tier "1h" is not configured`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := runServerCLI(ctx, tc.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tc.wantCode, code, "stderr=%s", stderr.String())
			assert.Contains(t, stderr.String(), tc.wantStderr)
			assert.Empty(t, stdout.String(), "flag validation errors must not write to stdout")
		})
	}
}

func TestRollupBackfillCLIDryRunRealRunIdempotentUnavailableAndLockRefusal(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfgPath := writeTestObserveConfig(t, dataDir, "")

	// Seed 2 local daily partitions in January 2026 and close store so CLI can acquire lock.
	cfg, err := config.Load(cfgPath)
	require.NoError(t, err)
	seedNow := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	seedStore, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithoutProjectUsageWarmup(), storage.WithClock(func() time.Time { return seedNow }))
	require.NoError(t, err)
	for _, day := range []time.Time{
		time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC),
		time.Date(2026, 1, 2, 11, 0, 0, 0, time.UTC),
	} {
		require.NoError(t, seedStore.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics: []model.MetricSample{{
				Timestamp: day,
				ProjectID: "1",
				Name:      "cli.backfill.metric",
				Type:      model.MetricTypeGauge,
				Value:     10,
				Service:   "api",
			}},
		}))
	}
	require.NoError(t, seedStore.Flush(ctx))
	require.NoError(t, seedStore.Close())

	// 1. --dry-run --json: clean JSON on stdout, progress on stderr, zero files under rollups/.
	var dryOut, dryErr bytes.Buffer
	code := runServerCLI(ctx, []string{
		"--json", "rollup", "backfill",
		"--config", cfgPath,
		"--from", "2026-01-01",
		"--to", "2026-01-02",
		"--source", "local",
		"--dry-run",
	}, strings.NewReader(""), &dryOut, &dryErr)
	require.Equal(t, exitCodeOK, code, "stderr=%s", dryErr.String())
	assert.Contains(t, dryErr.String(), "would write")

	var dryReport storage.BackfillReport
	require.NoError(t, json.Unmarshal(dryOut.Bytes(), &dryReport), "stdout must be valid JSON")
	assert.True(t, dryReport.DryRun)
	assert.Equal(t, 2, dryReport.DaysProcessed)
	assert.Equal(t, int64(4), dryReport.BucketsWritten) // 2 days * (1h + 1d)

	rollupEntries, err := os.ReadDir(filepath.Join(dataDir, "rollups"))
	require.NoError(t, err)
	assert.Empty(t, rollupEntries, "dry-run must not create any file under rollups/")

	// 2. Real backfill --json: writes exact planned count.
	var runOut, runErr bytes.Buffer
	code = runServerCLI(ctx, []string{
		"--json", "rollup", "backfill",
		"--config", cfgPath,
		"--from", "2026-01-01",
		"--to", "2026-01-02",
		"--source", "local",
	}, strings.NewReader(""), &runOut, &runErr)
	require.Equal(t, exitCodeOK, code, "stderr=%s", runErr.String())
	var runReport storage.BackfillReport
	require.NoError(t, json.Unmarshal(runOut.Bytes(), &runReport))
	assert.Equal(t, dryReport.BucketsWritten, runReport.BucketsWritten)
	assert.Equal(t, 2, runReport.DaysProcessed)

	// 3. Re-run with an unavailable day (2026-01-03 missing): exits non-zero AND stdout JSON names 2026-01-03.
	var unavailOut, unavailErr bytes.Buffer
	code = runServerCLI(ctx, []string{
		"--json", "rollup", "backfill",
		"--config", cfgPath,
		"--from", "2026-01-01",
		"--to", "2026-01-03",
		"--source", "local",
	}, strings.NewReader(""), &unavailOut, &unavailErr)
	assert.Equal(t, exitCodeFailure, code)
	var unavailReport storage.BackfillReport
	require.NoError(t, json.Unmarshal(unavailOut.Bytes(), &unavailReport))
	assert.Equal(t, 2, unavailReport.DaysSkipped)
	assert.Equal(t, 1, unavailReport.DaysUnavailable)
	require.Len(t, unavailReport.UnavailableDays, 1)
	assert.Equal(t, "2026-01-03", unavailReport.UnavailableDays[0].Day)

	// 4. While a live server Store holds the data directory write lock, CLI backfill is refused.
	liveStore, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithoutProjectUsageWarmup())
	require.NoError(t, err)
	defer func() { _ = liveStore.Close() }()

	var lockedOut, lockedErr bytes.Buffer
	code = runServerCLI(ctx, []string{
		"rollup", "backfill",
		"--config", cfgPath,
		"--from", "2026-01-01",
		"--to", "2026-01-02",
	}, strings.NewReader(""), &lockedOut, &lockedErr)
	assert.Equal(t, exitCodeFailure, code)
	assert.Contains(t, lockedErr.String(), "locked")

	// Dry-run also refuses while a live server Store holds the data directory write lock.
	var lockedDryOut, lockedDryErr bytes.Buffer
	code = runServerCLI(ctx, []string{
		"rollup", "backfill",
		"--config", cfgPath,
		"--from", "2026-01-01",
		"--to", "2026-01-02",
		"--dry-run",
	}, strings.NewReader(""), &lockedDryOut, &lockedDryErr)
	assert.Equal(t, exitCodeFailure, code)
	assert.Contains(t, lockedDryErr.String(), "locked")
}

func snapshotDirTree(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		require.NoError(t, err)
		rel, relErr := filepath.Rel(root, path)
		require.NoError(t, relErr)
		if rel == "." {
			return nil
		}
		kind := "f"
		if d.IsDir() {
			kind = "d"
		}
		entries = append(entries, kind+":"+filepath.ToSlash(rel))
		return nil
	}))
	slices.Sort(entries)
	return entries
}

func TestRollupBackfillCLIDryRunLeavesPreUpgradeDataDirUntouched(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfgPath := writeTestObserveConfig(t, dataDir, "")

	// Seed one local partition, then strip the data directory back to a
	// pre-upgrade layout: DELETE-mode meta.db WITHOUT rollup_manifest, no
	// meta.db.lock, and no rollups/ directory.
	cfg, err := config.Load(cfgPath)
	require.NoError(t, err)
	seedStore, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithoutProjectUsageWarmup(), storage.WithClock(func() time.Time { return time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC) }))
	require.NoError(t, err)
	require.NoError(t, seedStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp: time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC),
			ProjectID: "1",
			Name:      "preupgrade.metric",
			Type:      model.MetricTypeGauge,
			Value:     7,
			Service:   "api",
		}},
	}))
	require.NoError(t, seedStore.Flush(ctx))
	require.NoError(t, seedStore.Close())

	metaPath := filepath.Join(dataDir, "meta.db")
	metaDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(metaPath)+"?_pragma=journal_mode(DELETE)")
	require.NoError(t, err)
	_, err = metaDB.Exec(`DROP TABLE IF EXISTS rollup_manifest; PRAGMA wal_checkpoint(TRUNCATE); PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, metaDB.Close())
	_ = os.Remove(metaPath + "-wal")
	_ = os.Remove(metaPath + "-shm")

	partPath := filepath.Join(dataDir, "partitions", "2026-01-05.db")
	partDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(partPath)+"?_pragma=journal_mode(DELETE)")
	require.NoError(t, err)
	_, err = partDB.Exec(`PRAGMA wal_checkpoint(TRUNCATE); PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, partDB.Close())
	_ = os.Remove(partPath + "-wal")
	_ = os.Remove(partPath + "-shm")

	require.NoError(t, os.RemoveAll(filepath.Join(dataDir, "rollups")))
	require.NoError(t, os.RemoveAll(filepath.Join(dataDir, "attachments")))
	require.NoError(t, os.RemoveAll(filepath.Join(dataDir, "symcaches")))
	require.NoError(t, os.Remove(filepath.Join(dataDir, "meta.db.lock")))

	treeBefore := snapshotDirTree(t, dataDir)
	metaBytesBefore, err := os.ReadFile(metaPath)
	require.NoError(t, err)

	var stdout, stderr bytes.Buffer
	code := runServerCLI(ctx, []string{
		"--json", "rollup", "backfill",
		"--config", cfgPath,
		"--from", "2026-01-05",
		"--to", "2026-01-05",
		"--source", "local",
		"--dry-run",
	}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr.String())

	var report storage.BackfillReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	assert.True(t, report.DryRun)
	assert.Equal(t, 1, report.DaysProcessed)
	assert.Equal(t, int64(2), report.BucketsWritten) // 1h + 1d

	treeAfter := snapshotDirTree(t, dataDir)
	metaBytesAfter, err := os.ReadFile(metaPath)
	require.NoError(t, err)
	assert.Equal(t, treeBefore, treeAfter, "--dry-run must not create any file, lock, sidecar, or directory in data_dir")
	assert.Equal(t, metaBytesBefore, metaBytesAfter, "--dry-run must leave meta.db byte-identical")
}

func TestRollupBackfillCLIDryRunWithPendingWALWithoutSHMLeavesDataDirUntouched(t *testing.T) {
	ctx := context.Background()

	// Step 1: Build a WAL-mode meta.db where series_id=1 exists ONLY in the
	// uncheckpointed meta.db-wal (not in the main meta.db file) and copy only
	// meta.db + meta.db-wal (NO meta.db-shm!) into a fresh writable dataDir.
	stagingDir := t.TempDir()
	stageCfgPath := writeTestObserveConfig(t, stagingDir, "")
	stageCfg, err := config.Load(stageCfgPath)
	require.NoError(t, err)
	initStore, err := storage.Open(stageCfg.Storage, stageCfg.Projects, storage.WithoutProjectUsageWarmup(), storage.WithClock(func() time.Time { return time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC) }))
	require.NoError(t, err)
	require.NoError(t, initStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp: time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC),
			ProjectID: "1",
			Name:      "wal.only.metric",
			Type:      model.MetricTypeGauge,
			Value:     42,
			Service:   "api",
		}},
	}))
	require.NoError(t, initStore.Flush(ctx))
	require.NoError(t, initStore.Close())

	// Delete series_id=1 from main meta.db, checkpoint it out, then re-insert it
	// inside an uncheckpointed WAL transaction while copying meta.db + meta.db-wal
	// (omitting meta.db-shm) into prodDataDir.
	stageMetaPath := filepath.Join(stagingDir, "meta.db")
	metaRW, err := sql.Open("sqlite", "file:"+filepath.ToSlash(stageMetaPath)+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	require.NoError(t, err)
	metaRW.SetMaxOpenConns(1)
	var (
		projectID, name, metricType, unit, service, serverID, env, release, attrsCanon string
		attrsHash                                                                      []byte
		firstSeen, lastSeen                                                            int64
	)
	require.NoError(t, metaRW.QueryRow(
		`SELECT project_id, name, metric_type, unit, service, server_id, environment, release, attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts FROM metric_series WHERE series_id = 1`,
	).Scan(&projectID, &name, &metricType, &unit, &service, &serverID, &env, &release, &attrsCanon, &attrsHash, &firstSeen, &lastSeen))

	_, err = metaRW.Exec(`DELETE FROM metric_series WHERE series_id = 1; PRAGMA wal_checkpoint(TRUNCATE);`)
	require.NoError(t, err)
	// Insert series_id=1 back into the WAL WITHOUT checkpointing!
	_, err = metaRW.Exec(
		`INSERT INTO metric_series (series_id, project_id, name, metric_type, unit, service, server_id, environment, release, attrs_canonical, attrs_hash, first_seen_ts, last_seen_ts)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		projectID, name, metricType, unit, service, serverID, env, release, attrsCanon, attrsHash, firstSeen, lastSeen,
	)
	require.NoError(t, err)

	prodDataDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(prodDataDir, "partitions"), 0o700))

	copyExact := func(src, dst string) {
		raw, readErr := os.ReadFile(src)
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(dst, raw, 0o600))
	}
	copyExact(stageMetaPath, filepath.Join(prodDataDir, "meta.db"))
	copyExact(stageMetaPath+"-wal", filepath.Join(prodDataDir, "meta.db-wal"))
	require.NoError(t, metaRW.Close())

	// Sanity check: prod meta.db-wal is non-empty, meta.db-shm is absent, and
	// series_id=1 is absent from immutable main meta.db (exists ONLY in -wal!).
	walInfo, err := os.Stat(filepath.Join(prodDataDir, "meta.db-wal"))
	require.NoError(t, err)
	require.Positive(t, walInfo.Size())
	_, shmErr := os.Stat(filepath.Join(prodDataDir, "meta.db-shm"))
	require.True(t, os.IsNotExist(shmErr))

	// Also copy the daily partition (without any metric_series table inside it)
	// into prodDataDir/partitions/2026-01-05.db so series metadata can ONLY come
	// from replaying prodDataDir/meta.db-wal!
	stagePartPath := filepath.Join(stagingDir, "partitions", "2026-01-05.db")
	partDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(stagePartPath)+"?_pragma=journal_mode(DELETE)")
	require.NoError(t, err)
	_, err = partDB.Exec(`PRAGMA wal_checkpoint(TRUNCATE); PRAGMA journal_mode = DELETE;`)
	require.NoError(t, err)
	require.NoError(t, partDB.Close())
	copyExact(stagePartPath, filepath.Join(prodDataDir, "partitions", "2026-01-05.db"))

	prodCfgPath := writeTestObserveConfig(t, prodDataDir, "")

	treeBefore := snapshotDirTree(t, prodDataDir)
	metaBefore, err := os.ReadFile(filepath.Join(prodDataDir, "meta.db"))
	require.NoError(t, err)
	walBefore, err := os.ReadFile(filepath.Join(prodDataDir, "meta.db-wal"))
	require.NoError(t, err)

	isolatedTmp := t.TempDir()
	t.Setenv("TMPDIR", isolatedTmp)

	var stdout, stderr bytes.Buffer
	code := runServerCLI(ctx, []string{
		"--json", "rollup", "backfill",
		"--config", prodCfgPath,
		"--from", "2026-01-05",
		"--to", "2026-01-05",
		"--source", "local",
		"--dry-run",
	}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr.String())

	var report storage.BackfillReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	assert.True(t, report.DryRun)
	assert.Equal(t, 1, report.DaysProcessed)
	assert.Equal(t, int64(2), report.BucketsWritten)
	assert.Empty(t, report.Warnings, "dry-run must read series_id=1 from meta.db-wal without reporting missing series snapshot")

	// Zero files created (no meta.db-shm, no meta.db.lock, no rollups/), and
	// both meta.db and meta.db-wal remain byte-identical!
	assert.Equal(t, treeBefore, snapshotDirTree(t, prodDataDir), "--dry-run must not create meta.db-shm or any other file in prod data_dir")
	metaAfter, err := os.ReadFile(filepath.Join(prodDataDir, "meta.db"))
	require.NoError(t, err)
	walAfter, err := os.ReadFile(filepath.Join(prodDataDir, "meta.db-wal"))
	require.NoError(t, err)
	assert.Equal(t, metaBefore, metaAfter)
	assert.Equal(t, walBefore, walAfter)

	// Disposable WAL snapshot temp directory must be removed on Close.
	tmpEntries, err := os.ReadDir(isolatedTmp)
	require.NoError(t, err)
	assert.Empty(t, tmpEntries, "read-only WAL snapshot temp dir must be cleaned up on exit")
}
