// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestArchiveQueryMetricsCLICoarseArchiveAndFailClosed(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfgPath := writeTestObserveConfig(t, dataDir, "")
	cfg, err := config.Load(cfgPath)
	require.NoError(t, err)

	day := time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC)
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithoutProjectUsageWarmup(), storage.WithClock(func() time.Time { return day.Add(time.Hour) }))
	require.NoError(t, err)
	var samples []model.MetricSample
	for minute := range 5 {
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
	// Seal daily + both 1h/2026-01 and 1d/2026 coarse partitions.
	require.NoError(t, store.RunMaintenance(ctx, time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), nil))
	require.NoError(t, store.Close())

	coarse1hDB := filepath.Join(dataDir, "rollups", "1h", "2026-01.db")
	coarse1hZst := filepath.Join(t.TempDir(), "rollups-1h-2026-01.db.zst")
	require.NoError(t, archive.CompressFile(coarse1hDB, coarse1hZst))

	coarse1dDB := filepath.Join(dataDir, "rollups", "1d", "2026.db")
	coarse1dZst := filepath.Join(t.TempDir(), "rollups-1d-2026.db.zst")
	require.NoError(t, archive.CompressFile(coarse1dDB, coarse1dZst))

	// 1. JSON query against coarse 1h .db.zst without explicit --from/--to defaults to full period.
	var out1h, err1h bytes.Buffer
	code := runServerCLI(ctx, []string{
		"--json", "archive", "query-metrics",
		"--db", coarse1hZst,
		"--metric", "tick.ms",
		"--agg", "avg,p95,count",
	}, strings.NewReader(""), &out1h, &err1h)
	require.Equal(t, exitCodeOK, code, "stderr=%s", err1h.String())

	var res1h model.MetricQueryResult
	require.NoError(t, json.Unmarshal(out1h.Bytes(), &res1h))
	assert.Equal(t, "tick.ms", res1h.Name)
	assert.Equal(t, time.Hour, res1h.Resolution)
	require.Len(t, res1h.Series, 1)
	require.NotEmpty(t, res1h.Series[0].Points)

	// 2. Text query against coarse 1d .db.zst with positional metric name reports 24h resolution.
	var out1d, err1d bytes.Buffer
	code = runServerCLI(ctx, []string{
		"archive", "query-metrics",
		"--db", coarse1dZst,
		"tick.ms",
	}, strings.NewReader(""), &out1d, &err1d)
	require.Equal(t, exitCodeOK, code, "stderr=%s", err1d.String())
	assert.Contains(t, out1d.String(), "resolution=24h0m0s")
	assert.Contains(t, out1d.String(), "series=1")

	// 3. Explicit untileable --step on 1h coarse archive fails with non-zero exit.
	var badStepOut, badStepErr bytes.Buffer
	code = runServerCLI(ctx, []string{
		"--json", "archive", "query-metrics",
		"--db", coarse1hZst,
		"--metric", "tick.ms",
		"--step", "5m",
	}, strings.NewReader(""), &badStepOut, &badStepErr)
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, badStepOut.String())
	assert.Contains(t, badStepErr.String(), "1h")

	// 4. Coarse archive with rollup_meta removed is refused with non-zero exit naming the path.
	rawBytes, err := os.ReadFile(coarse1hDB)
	require.NoError(t, err)
	brokenDB := filepath.Join(t.TempDir(), "no-meta.db")
	require.NoError(t, os.WriteFile(brokenDB, rawBytes, 0o600))
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(brokenDB)+"?_pragma=journal_mode(DELETE)")
	require.NoError(t, err)
	_, err = db.Exec(`DROP TABLE rollup_meta`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	brokenZst := filepath.Join(t.TempDir(), "no-meta.db.zst")
	require.NoError(t, archive.CompressFile(brokenDB, brokenZst))

	var brokenOut, brokenErr bytes.Buffer
	code = runServerCLI(ctx, []string{
		"--json", "archive", "query-metrics",
		"--db", brokenZst,
		"--metric", "tick.ms",
	}, strings.NewReader(""), &brokenOut, &brokenErr)
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, brokenOut.String())
	assert.Contains(t, brokenErr.String(), brokenZst)
}
