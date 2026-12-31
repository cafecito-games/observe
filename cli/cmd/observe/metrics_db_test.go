// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricsQueryDBFlagMutualExclusionAndOfflineDelegation(t *testing.T) {
	ctx := context.Background()

	t.Run("db_and_url_mutually_exclusive", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := runCLI(ctx, []string{
			"--url", "http://127.0.0.1:8081",
			"metrics", "query", "tick.ms",
			"--db", "/tmp/rollups-1h-2026-01.db.zst",
		}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitCodeUsage, code)
		assert.Contains(t, stderr.String(), "mutually exclusive")
		assert.Empty(t, stdout.String())
	})

	if runtime.GOOS == "windows" {
		t.Skip("shell stub helper requires POSIX sh")
	}

	argsLog := filepath.Join(t.TempDir(), "server-args.txt")
	stubBin := filepath.Join(t.TempDir(), "observe-server-stub")
	stubScript := `#!/bin/sh
printf '%s\n' "$@" > "$STUB_ARGS_LOG"
if [ "$STUB_FAIL" = "1" ]; then
  echo "rollup_meta missing in /tmp/broken.db.zst" >&2
  exit 1
fi
cat <<'EOF'
{
  "name": "tick.ms",
  "from": "2026-01-01T00:00:00Z",
  "to": "2026-02-01T00:00:00Z",
  "step": 3600000000000,
  "resolution": 3600000000000,
  "series": [
    {
      "name": "tick.ms",
      "type": "distribution",
      "unit": "millisecond",
      "labels": {"service": "sim"},
      "points": [
        {"timestamp": "2026-01-10T10:00:00Z", "count": 5, "values": {"avg": 14.0, "p95": 16.0}}
      ],
      "summary": {"avg": 14.0, "p95": 16.0}
    }
  ]
}
EOF
`
	require.NoError(t, os.WriteFile(stubBin, []byte(stubScript), 0o700))
	t.Setenv(envObserveServerBin, stubBin)
	t.Setenv("STUB_ARGS_LOG", argsLog)

	t.Run("json_output_and_arg_forwarding", func(t *testing.T) {
		t.Setenv("STUB_FAIL", "0")
		var stdout, stderr bytes.Buffer
		code := runCLI(ctx, []string{
			"--json",
			"metrics", "query", "tick.ms",
			"--db", "/tmp/rollups-1h-2026-01.db.zst",
			"--project", "1",
			"--agg", "avg,p95",
			"--where", "service=sim",
			"--group-by", "service",
			"--top", "5",
		}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr.String())

		var got cliMetricQueryResult
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
		assert.Equal(t, "tick.ms", got.Name)
		assert.Equal(t, time.Hour, got.Resolution)
		require.Len(t, got.Series, 1)

		recordedArgs, err := os.ReadFile(argsLog)
		require.NoError(t, err)
		argLines := strings.Split(strings.TrimSpace(string(recordedArgs)), "\n")
		assert.Equal(t, []string{
			"--json", "archive", "query-metrics",
			"--db", "/tmp/rollups-1h-2026-01.db.zst",
			"--metric", "tick.ms",
			"--project", "1",
			"--agg", "avg,p95",
			"--where", "service=sim",
			"--group-by", "service",
			"--top", "5",
		}, argLines)
	})

	t.Run("table_output_discloses_archive_resolution", func(t *testing.T) {
		t.Setenv("STUB_FAIL", "0")
		var stdout, stderr bytes.Buffer
		code := runCLI(ctx, []string{
			"metrics", "query", "tick.ms",
			"--db", "/tmp/rollups-1h-2026-01.db.zst",
			"--agg", "avg,p95",
		}, strings.NewReader(""), &stdout, &stderr)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr.String())
		assert.Contains(t, stdout.String(), "2026-01-10T10:00:00Z")
		assert.Contains(t, stdout.String(), "Note: served at 1h0m0s resolution")
	})

	t.Run("propagates_archive_refusal_error", func(t *testing.T) {
		t.Setenv("STUB_FAIL", "1")
		var stdout, stderr bytes.Buffer
		code := runCLI(ctx, []string{
			"--json",
			"metrics", "query", "tick.ms",
			"--db", "/tmp/broken.db.zst",
		}, strings.NewReader(""), &stdout, &stderr)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout.String())
		assert.Contains(t, stderr.String(), "rollup_meta missing")
	})
}
