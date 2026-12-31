// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCLITelemetryDeleteCommands(t *testing.T) {
	t.Parallel()

	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-admin-token", r.Header.Get("Authorization"))
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/metrics":
			_ = json.NewEncoder(w).Encode(cliMetricDeleteResult{
				DryRun:             r.URL.Query().Get("dry_run") == "true",
				ProjectID:          "1",
				SeriesMatched:      1,
				SeriesPruned:       1,
				Buckets10sDeleted:  4,
				Buckets1mDeleted:   1,
				PartitionsAffected: 1,
			})
		case "/v1/logs":
			_ = json.NewEncoder(w).Encode(cliLogDeleteResult{
				DryRun:             r.URL.Query().Get("dry_run") == "true",
				ProjectID:          "1",
				LogsDeleted:        7,
				PartitionsAffected: 1,
			})
		case "/v1/events":
			_ = json.NewEncoder(w).Encode(cliEventDeleteResult{
				DryRun:             r.URL.Query().Get("dry_run") == "true",
				ProjectID:          "1",
				EventsDeleted:      3,
				AttachmentsDeleted: 1,
				IssueGroupsDeleted: 1,
				IssueGroupsUpdated: 1,
				PartitionsAffected: 1,
			})
		case "/v1/traces":
			_ = json.NewEncoder(w).Encode(cliTraceDeleteResult{
				DryRun:              r.URL.Query().Get("dry_run") == "true",
				ProjectID:           "1",
				TransactionsDeleted: 2,
				PartitionsAffected:  1,
			})
		case "/v1/issues/grp-probe":
			dry := r.URL.Query().Get("dry_run") == "true"
			_ = json.NewEncoder(w).Encode(cliIssueDeleteResult{
				DryRun:             dry,
				GroupID:            "grp-probe",
				ProjectID:          "1",
				Deleted:            !dry,
				EventsDeleted:      5,
				AttachmentsDeleted: 1,
				PartitionsAffected: 1,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	run := func(stdin string, args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		fullArgs := append([]string{"--url", srv.URL, "--admin-token", "test-admin-token"}, args...)
		code := runCLI(context.Background(), fullArgs, strings.NewReader(stdin), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	// 1. Dry-run does not prompt and outputs JSON cleanly.
	code, out, errOut := run("", "--json", "metrics", "delete", "--project", "game-server", "--name", "f1.probe.count", "--dry-run")
	require.Equal(t, exitCodeOK, code, errOut)
	var metricRes cliMetricDeleteResult
	require.NoError(t, json.Unmarshal([]byte(out), &metricRes))
	assert.True(t, metricRes.DryRun)
	assert.Equal(t, 1, metricRes.SeriesPruned)

	// 2. Interactive confirmation on `issues delete`: "n" aborts after dry-run preview.
	calls = nil
	code, _, errOut = run("n\n", "issues", "delete", "grp-probe")
	assert.Equal(t, exitCodeFailure, code)
	assert.Contains(t, errOut, "Delete issue group \"grp-probe\"")
	assert.Contains(t, errOut, "deletion aborted")
	require.Len(t, calls, 1)
	assert.Contains(t, calls[0], "dry_run=true")

	// 3. Interactive confirmation on `issues delete`: "y" runs preview then real delete.
	calls = nil
	code, out, errOut = run("y\n", "issues", "delete", "grp-probe", "--project", "game-server")
	require.Equal(t, exitCodeOK, code, errOut)
	assert.Contains(t, out, "Deleted issue grp-probe")
	require.Len(t, calls, 2)
	assert.Contains(t, calls[0], "dry_run=true")
	assert.NotContains(t, calls[1], "dry_run=true")

	// 4. --yes skips confirmation for logs, events, and traces delete.
	code, out, errOut = run("", "logs", "delete", "--project", "game-server", "--env", "f1-probe", "--yes")
	require.Equal(t, exitCodeOK, code, errOut)
	assert.Contains(t, out, "Deleted logs (project 1): 7 log(s)")

	code, out, errOut = run("", "events", "delete", "--project", "game-server", "--environment", "f1-probe", "--yes")
	require.Equal(t, exitCodeOK, code, errOut)
	assert.Contains(t, out, "Deleted events (project 1): 3 event(s)")

	code, out, errOut = run("", "traces", "delete", "--project", "game-server", "--env", "f1-probe", "--yes")
	require.Equal(t, exitCodeOK, code, errOut)
	assert.Contains(t, out, "Deleted traces (project 1): 2 transaction(s)")

	// 5. Missing selector returns exit code 2 (usage error).
	code, _, errOut = run("", "metrics", "delete", "--project", "game-server", "--yes")
	assert.Equal(t, exitCodeUsage, code)
	assert.Contains(t, errOut, "at least one of --name, --env/--environment, or --release is required")

	// 6. Missing admin token returns exit code 2.
	var stdout, stderr bytes.Buffer
	code = runCLI(context.Background(), []string{"--url", srv.URL, "issues", "delete", "grp-probe", "--yes"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeUsage, code)
	assert.Contains(t, stderr.String(), "admin token is required")
}

func TestCLIMetricsDeleteCoarseSummary(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(cliMetricDeleteResult{
			DryRun:                              r.URL.Query().Get("dry_run") == "true",
			ProjectID:                           "1",
			SeriesMatched:                       1,
			SeriesPruned:                        0,
			Buckets10sDeleted:                   1,
			Buckets1mDeleted:                    0,
			PartitionsAffected:                  1,
			CoarseBucketsDeleted:                map[string]int64{"1h": 2},
			CoarseBucketsRebuilt:                map[string]int64{"1h": 1, "1d": 1},
			CoarseBucketsDestroyedUnrebuildable: map[string]int64{"1d": 1},
			RollupPeriodsAffected:               2,
		})
	}))
	defer srv.Close()

	var stdout, stderr bytes.Buffer
	code := runCLI(
		context.Background(),
		[]string{"--url", srv.URL, "--admin-token", "tok", "--json", "metrics", "delete", "--project", "1", "--name", "m", "--dry-run"},
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	require.Equal(t, exitCodeOK, code, stderr.String())
	var decoded cliMetricDeleteResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &decoded))
	assert.Equal(t, map[string]int64{"1h": 2}, decoded.CoarseBucketsDeleted)
	assert.Equal(t, map[string]int64{"1h": 1, "1d": 1}, decoded.CoarseBucketsRebuilt)
	assert.Equal(t, map[string]int64{"1d": 1}, decoded.CoarseBucketsDestroyedUnrebuildable)
	assert.Equal(t, 2, decoded.RollupPeriodsAffected)

	stdout.Reset()
	stderr.Reset()
	code = runCLI(
		context.Background(),
		[]string{"--url", srv.URL, "--admin-token", "tok", "metrics", "delete", "--project", "1", "--name", "m"},
		strings.NewReader("n\n"),
		&stdout,
		&stderr,
	)
	assert.Equal(t, exitCodeFailure, code)
	assert.Contains(t, stderr.String(), "coarse deleted: 1h=2")
	assert.Contains(t, stderr.String(), "coarse rebuilt: 1d=1 1h=1")
	assert.Contains(t, stderr.String(), "coarse destroyed unrebuildable: 1d=1")
	assert.Contains(t, stderr.String(), "across 2 rollup period(s)")
}
