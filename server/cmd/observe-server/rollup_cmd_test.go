// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	seedStore, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithoutProjectUsageWarmup())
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
}
