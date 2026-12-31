// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricsQueryCLIDisclosesResolutionCoveredFromAndPartial(t *testing.T) {
	t.Parallel()

	t.Run("json and human output over clipped partial year query", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/metrics/query" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"name": "api.latency",
				"from": "2021-01-01T00:00:00Z",
				"to": "2026-01-01T00:00:00Z",
				"step": 86400000000000,
				"resolution": 86400000000000,
				"covered_from": "2024-01-01T00:00:00Z",
				"partial": true,
				"series": [{
					"name": "api.latency",
					"type": "distribution",
					"unit": "ms",
					"points": [{
						"timestamp": "2024-01-01T00:00:00Z",
						"values": {"avg": 18.5},
						"count": 10
					}],
					"summary": {"avg": 18.5}
				}]
			}`))
		}))
		defer srv.Close()

		// --json includes resolution, covered_from, and partial.
		var outBuf, errBuf bytes.Buffer
		app := newCLIApp(strings.NewReader(""), &outBuf, &errBuf)
		app.httpClient = srv.Client()
		code := app.execute(context.Background(), []string{
			"--url", srv.URL,
			"--json",
			"metrics", "query", "api.latency",
			"--from", "2021-01-01",
			"--to", "2026-01-01",
		})
		require.Equal(t, exitCodeOK, code, "stderr=%s", errBuf.String())
		assert.Empty(t, errBuf.String())

		var decoded cliMetricQueryResult
		require.NoError(t, json.Unmarshal(outBuf.Bytes(), &decoded))
		assert.Equal(t, 24*time.Hour, decoded.Resolution)
		assert.Equal(t, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), decoded.CoveredFrom)
		assert.True(t, decoded.Partial)

		// Human-readable table output prints exactly one note line.
		outBuf.Reset()
		errBuf.Reset()
		app = newCLIApp(strings.NewReader(""), &outBuf, &errBuf)
		app.httpClient = srv.Client()
		code = app.execute(context.Background(), []string{
			"--url", srv.URL,
			"metrics", "query", "api.latency",
			"--from", "2021-01-01",
			"--to", "2026-01-01",
		})
		require.Equal(t, exitCodeOK, code, "stderr=%s", errBuf.String())
		assert.Empty(t, errBuf.String())

		noteLines := 0
		for line := range strings.SplitSeq(outBuf.String(), "\n") {
			if strings.HasPrefix(line, "Note: ") {
				noteLines++
				assert.Contains(t, line, "24h0m0s")
				assert.Contains(t, line, "2024-01-01T00:00:00Z")
				assert.Contains(t, line, "partial")
			}
		}
		assert.Equal(t, 1, noteLines, "expected exactly one Note line in output:\n%s", outBuf.String())

		// --chart output also prints one note line.
		outBuf.Reset()
		errBuf.Reset()
		app = newCLIApp(strings.NewReader(""), &outBuf, &errBuf)
		app.httpClient = srv.Client()
		code = app.execute(context.Background(), []string{
			"--url", srv.URL,
			"metrics", "query", "api.latency",
			"--from", "2021-01-01",
			"--to", "2026-01-01",
			"--chart",
		})
		require.Equal(t, exitCodeOK, code, "stderr=%s", errBuf.String())
		assert.Contains(t, outBuf.String(), "Note: ")
	})

	t.Run("normal recent query prints no note line", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"name": "api.latency",
				"from": "2026-06-15T11:00:00Z",
				"to": "2026-06-15T12:00:00Z",
				"step": 60000000000,
				"resolution": 60000000000,
				"series": []
			}`))
		}))
		defer srv.Close()

		var outBuf, errBuf bytes.Buffer
		app := newCLIApp(strings.NewReader(""), &outBuf, &errBuf)
		app.httpClient = srv.Client()
		code := app.execute(context.Background(), []string{
			"--url", srv.URL,
			"metrics", "query", "api.latency",
			"--step", "1m",
		})
		require.Equal(t, exitCodeOK, code, "stderr=%s", errBuf.String())
		assert.NotContains(t, outBuf.String(), "Note:")
	})
}

func TestDashboardsValidateSurfacesLintWarnings(t *testing.T) {
	t.Parallel()

	boardFile := filepath.Join(t.TempDir(), "warn.yaml")
	content := strings.Join([]string{
		"version: 1",
		"dashboard: lint-warn-board",
		"title: Lint Warn",
		"project: checkout-api",
		"range: 1h",
		"queries:",
		"  errors:",
		"    metric: api.errors",
		"  total:",
		"    metric: api.requests",
		"sections:",
		"  - id: overview",
		"    title: Overview",
		"    rows:",
		"      - height: compact",
		"        widgets:",
		"          - type: stat",
		"            title: Error ratio",
		"            formula: errors / total * 100",
		"            agg: sum",
	}, "\n")
	require.NoError(t, os.WriteFile(boardFile, []byte(content), 0o600))

	code, stdout, stderr := execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", boardFile)
	require.Equal(t, exitCodeOK, code, "advisory lint warnings must keep exit code 0; stderr=%s", stderr)
	assert.Contains(t, stdout, "lint-warn-board")
	assert.Contains(t, stderr, "warning:")
	assert.Contains(t, stderr, "formula divides")

	code, stdout, stderr = execDashboardsCLI(t, "", nil, "dashboards", "validate", "--file", boardFile, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var out dashboardValidateOutput
	require.NoError(t, json.Unmarshal([]byte(stdout), &out))
	assert.True(t, out.Valid)
	require.Len(t, out.Dashboards, 1)
	assert.NotEmpty(t, out.Dashboards[0].Warnings)
}
