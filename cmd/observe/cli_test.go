// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/internal/archive"
	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
)

func execCLI(t *testing.T, args ...string) (exitCode int, stdout, stderr string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code := runCLI(context.Background(), args, strings.NewReader(""), &outBuf, &errBuf)
	return code, outBuf.String(), errBuf.String()
}

func TestParseDuration(t *testing.T) {
	cases := []struct {
		input string
		want  time.Duration
	}{
		{input: "30s", want: 30 * time.Second},
		{input: "15m", want: 15 * time.Minute},
		{input: "1h", want: time.Hour},
		{input: "1h30m", want: 90 * time.Minute},
		{input: "7d", want: 7 * 24 * time.Hour},
		{input: "14d", want: 14 * 24 * time.Hour},
		{input: "2w", want: 14 * 24 * time.Hour},
		{input: "1w2d3h", want: (9*24 + 3) * time.Hour},
		{input: "500ms", want: 500 * time.Millisecond},
	}
	for _, tc := range cases {
		got, err := parseDuration(tc.input)
		require.NoError(t, err, "input=%q", tc.input)
		assert.Equal(t, tc.want, got, "input=%q", tc.input)
	}

	for _, invalid := range []string{"", "0s", "-1h", "7x", "abc", "10"} {
		_, err := parseDuration(invalid)
		require.Error(t, err, "expected error for %q", invalid)
	}
}

func TestVersionAndDescribeJSON(t *testing.T) {
	t.Setenv(envObserveToken, "super-secret-token-must-not-leak")
	t.Setenv(envObserveURL, "http://100.64.0.9:8081")

	code, stdout, stderr := execCLI(t, "version", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)

	var ver versionInfo
	require.NoError(t, json.Unmarshal([]byte(stdout), &ver))
	assert.Equal(t, version, ver.Version)
	assert.Equal(t, commit, ver.Commit)
	assert.Equal(t, date, ver.Date)
	assert.NotEmpty(t, ver.GoVersion)

	code, stdout, stderr = execCLI(t, "describe", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.NotContains(t, stdout, "super-secret-token-must-not-leak")

	var schema describeSchema
	require.NoError(t, json.Unmarshal([]byte(stdout), &schema))
	assert.Equal(t, "observe", schema.Name)
	assert.Equal(t, exitCodeOK, schema.ExitCodes["ok"])
	assert.Equal(t, exitCodeFailure, schema.ExitCodes["failure"])
	assert.Equal(t, exitCodeUsage, schema.ExitCodes["usage_error"])
	assert.Contains(t, schema.MetricAggregations, "p99")
	assert.Contains(t, schema.MetricAggregations, "rate")
	assert.Contains(t, schema.TimeRangeFormats.DurationExamples, "7d")
	assert.Contains(t, schema.TimeRangeFormats.DurationExamples, "2w")
	assert.Contains(t, schema.EnvironmentVars, envObserveProfile)
	assert.Contains(t, schema.EnvironmentVars, envObserveConfigFile)
	assert.Contains(t, schema.EnvironmentVars, envObserveAdminToken)

	cmdPaths := make([]string, 0, len(schema.Commands))
	for _, entry := range schema.Commands {
		cmdPaths = append(cmdPaths, entry.Path)
	}
	for _, expected := range []string{
		"alerts", "archive", "configure", "describe", "events", "feedback",
		"issues", "logs", "metrics", "projects", "serve",
		"sessions", "stats", "top", "traces", "tui", "version",
	} {
		assert.Contains(t, cmdPaths, expected)
	}

	// Non-JSON describe works cleanly too.
	code, stdout, stderr = execCLI(t, "describe")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "observe describe --json")
}

func TestLiveQueryAPICommands(t *testing.T) {
	const testToken = "test-bearer-token-123"
	now := time.Date(2026, 12, 7, 15, 30, 0, 0, time.UTC)

	attachmentData := []byte(`{"fps":60,"zone":"town_square"}`)
	attSum := sha256.Sum256(attachmentData)
	attSHA := hex.EncodeToString(attSum[:])

	var (
		mu              sync.Mutex
		lastIssuePatch  model.IssueStatus
		lastTestedAlert string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/stats":
			writeJSONResp(w, model.ServerStats{
				UptimeSeconds:     3600,
				EnvelopesAccepted: 420,
				MetricsIngested:   12000,
				LogsIngested:      340,
				EventsIngested:    12,
				SeriesCount:       48,
				TotalDiskBytes:    4 * 1024 * 1024,
				Partitions: []model.PartitionInfo{
					{Day: "2026-12-07", Path: "/data/partitions/2026-12-07.db", SizeBytes: 4 * 1024 * 1024},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects":
			writeJSONResp(w, map[string]any{
				"projects": []model.ProjectSummary{
					{ID: "1", Slug: "game-server", StripIP: true},
					{ID: "2", Slug: "game-client", StripIP: true, AllowedOrigins: []string{"https://example.com"}},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/metrics/names":
			writeJSONResp(w, map[string]any{
				"metrics": []model.MetricNameInfo{
					{
						ProjectID: "1",
						Name:      "game.tick.duration_ms",
						Type:      model.MetricTypeDistribution,
						Unit:      "ms",
						Series:    2,
						Attributes: map[string][]string{
							"server_id": {"node-1", "node-2"},
						},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/metrics/query":
			name := r.URL.Query().Get("name")
			if name == "game.tick.system_ms" {
				writeJSONResp(w, model.MetricQueryResult{
					Name: name,
					From: now.Add(-30 * time.Minute),
					To:   now,
					Step: time.Minute,
					Series: []model.MetricSeriesResult{
						{
							Name:    name,
							Type:    model.MetricTypeDistribution,
							Unit:    "ms",
							Labels:  map[string]string{"system": "combat"},
							Summary: map[string]float64{"p99": 12.4},
							Points:  []model.MetricPoint{{Timestamp: now, Count: 60, Values: map[string]float64{"p99": 12.4}}},
						},
						{
							Name:    name,
							Type:    model.MetricTypeDistribution,
							Unit:    "ms",
							Labels:  map[string]string{"system": "ai"},
							Summary: map[string]float64{"p99": 18.7},
							Points:  []model.MetricPoint{{Timestamp: now, Count: 60, Values: map[string]float64{"p99": 18.7}}},
						},
					},
				})
				return
			}
			writeJSONResp(w, model.MetricQueryResult{
				Name: name,
				From: now.Add(-time.Hour),
				To:   now,
				Step: time.Minute,
				Series: []model.MetricSeriesResult{
					{
						Name:    name,
						Type:    model.MetricTypeDistribution,
						Unit:    "ms",
						Labels:  map[string]string{"server_id": "node-1"},
						Summary: map[string]float64{"p50": 14.2, "p95": 28.6, "p99": 41.3, "max": 48.9},
						Points: []model.MetricPoint{
							{Timestamp: now.Add(-2 * time.Minute), Count: 1200, Values: map[string]float64{"p50": 12.0, "p95": 24.0, "p99": 35.0, "max": 42.0}},
							{Timestamp: now.Add(-1 * time.Minute), Count: 1200, Values: map[string]float64{"p50": 14.2, "p95": 28.6, "p99": 41.3, "max": 48.9}},
						},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/logs":
			assert.Equal(t, "warn,error", r.URL.Query().Get("level"))
			assert.Equal(t, []string{"system=combat", "url=https://x?a=b"}, r.URL.Query()["attr"])
			assert.False(t, r.URL.Query().Has("attr.system"))
			assert.False(t, r.URL.Query().Has("attr.url"))
			writeJSONResp(w, model.LogPage{
				Logs: []model.LogRecord{
					{
						ID:        101,
						Timestamp: now,
						ProjectID: "1",
						Level:     "warn",
						Service:   "gameserver",
						ServerID:  "node-1",
						TraceID:   "trace-abc-123",
						Body:      "slow tick detected",
						Attributes: map[string]any{
							"duration_ms": 54.2,
						},
					},
				},
				NextCursor: 101,
				HasMore:    true,
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/logs/tail":
			assert.Equal(t, []string{"system=combat", "url=https://x?a=b"}, r.URL.Query()["attr"])
			assert.False(t, r.URL.Query().Has("attr.system"))
			assert.False(t, r.URL.Query().Has("attr.url"))
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			rec1, _ := json.Marshal(model.LogRecord{
				ID:        201,
				Timestamp: now,
				ProjectID: "1",
				Level:     "error",
				Service:   "gameserver",
				ServerID:  "node-1",
				Body:      "heartbeat timeout",
			})
			rec2, _ := json.Marshal(model.LogRecord{
				ID:        202,
				Timestamp: now.Add(time.Second),
				ProjectID: "1",
				Level:     "info",
				Service:   "gameserver",
				ServerID:  "node-1",
				Body:      "heartbeat recovered",
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", rec1, rec2)
			if flusher != nil {
				flusher.Flush()
			}

		case r.Method == http.MethodGet && r.URL.Path == "/v1/issues":
			writeJSONResp(w, map[string]any{
				"issues": []model.IssueGroup{
					{
						GroupID:    "grp-deadbeef",
						ProjectID:  "1",
						Status:     model.IssueStatusUnresolved,
						Level:      "error",
						Title:      "nil pointer dereference in movement",
						Service:    "gameserver",
						FirstSeen:  now.Add(-2 * time.Hour),
						LastSeen:   now,
						EventCount: 7,
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/issues/grp-deadbeef":
			writeJSONResp(w, model.IssueDetail{
				Issue: model.IssueGroup{
					GroupID:    "grp-deadbeef",
					ProjectID:  "1",
					Status:     model.IssueStatusUnresolved,
					Level:      "error",
					Title:      "nil pointer dereference in movement",
					EventCount: 7,
					FirstSeen:  now.Add(-2 * time.Hour),
					LastSeen:   now,
				},
				Events: []model.EventRecord{
					{EventID: "evt-1", GroupID: "grp-deadbeef", Timestamp: now, Level: "error", Title: "nil pointer"},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/v1/issues/grp-deadbeef":
			var body struct {
				Status model.IssueStatus `json:"status"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastIssuePatch = body.Status
			mu.Unlock()
			writeJSONResp(w, model.IssueGroup{
				GroupID:   "grp-deadbeef",
				ProjectID: "1",
				Status:    body.Status,
				Level:     "error",
				Title:     "nil pointer dereference in movement",
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/events/evt-1":
			writeJSONResp(w, model.EventRecord{
				EventID:        "evt-1",
				GroupID:        "grp-deadbeef",
				Timestamp:      now,
				ProjectID:      "2",
				Level:          "error",
				Title:          "client crash",
				ExceptionType:  "SIGSEGV",
				ExceptionValue: "invalid memory address",
				RawPayload:     json.RawMessage(`{"message":"client crash"}`),
				Attachments: []model.AttachmentMeta{
					{
						EventID:     "evt-1",
						Filename:    "telemetry.json",
						ContentType: "application/json",
						SizeBytes:   int64(len(attachmentData)),
						SHA256:      attSHA,
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/events/evt-1/attachments/telemetry.json":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Attachment-SHA256", attSHA)
			_, _ = w.Write(attachmentData)

		case r.Method == http.MethodGet && r.URL.Path == "/v1/feedback":
			writeJSONResp(w, map[string]any{
				"feedback": []model.FeedbackRecord{
					{
						ID:                "fb-1",
						AssociatedEventID: "evt-1",
						ProjectID:         "2",
						Timestamp:         now,
						Name:              "Aldric",
						Message:           "Stuck on bridge collision",
						Release:           "client@0.9.1",
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/transactions":
			writeJSONResp(w, map[string]any{
				"transactions": []model.TransactionRecord{
					{
						EventID:    "tx-1",
						TraceID:    "trace-abc-123",
						SpanID:     "span-root",
						Timestamp:  now,
						ProjectID:  "1",
						Name:       "POST /v1/auth/login",
						Op:         "http.server",
						Status:     "ok",
						DurationMs: 42.5,
						Service:    "api",
						SpanCount:  2,
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/traces/trace-abc-123":
			writeJSONResp(w, model.TraceBundle{
				TraceID: "trace-abc-123",
				Transactions: []model.TransactionRecord{
					{
						EventID:    "tx-1",
						TraceID:    "trace-abc-123",
						SpanID:     "span-root",
						Timestamp:  now,
						Name:       "POST /v1/auth/login",
						Op:         "http.server",
						Status:     "ok",
						DurationMs: 42.5,
						Service:    "api",
						RawPayload: json.RawMessage(`{"spans":[{"span_id":"span-db","op":"db.sql","description":"SELECT user","status":"ok","start_timestamp":1700000000.0,"timestamp":1700000000.015}]}`),
					},
				},
				Logs: []model.LogRecord{
					{Timestamp: now, Level: "warn", Service: "api", Body: "slow db query"},
				},
				Events: []model.EventRecord{
					{EventID: "evt-1", GroupID: "grp-deadbeef", Timestamp: now, Level: "error", Title: "timeout"},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions":
			writeJSONResp(w, map[string]any{
				"sessions": []model.SessionRollup{
					{
						ProjectID:     "2",
						BucketHour:    now.Truncate(time.Hour),
						Release:       "client@0.9.1",
						Environment:   "production",
						Total:         100,
						OK:            98,
						Errored:       1,
						Crashed:       1,
						CrashFreeRate: 0.99,
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/alerts":
			val := 52.3
			writeJSONResp(w, model.AlertsSnapshot{
				States: []model.AlertState{
					{
						RuleID:      "slow-tick-p99",
						GroupKey:    "server_id=node-1",
						State:       model.AlertStatusFiring,
						Severity:    "critical",
						Since:       now.Add(-5 * time.Minute),
						LastEval:    now,
						LastValue:   &val,
						LastMessage: "p99 breached 45ms",
					},
				},
				History: []model.AlertTransition{
					{
						ID:           1,
						RuleID:       "slow-tick-p99",
						GroupKey:     "server_id=node-1",
						TransitionAt: now.Add(-5 * time.Minute),
						FromState:    model.AlertStatusPending,
						ToState:      model.AlertStatusFiring,
						Value:        &val,
						Summary:      "p99 breached 45ms",
						Notified:     true,
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/alerts/slow-tick-p99/test":
			mu.Lock()
			lastTestedAlert = "slow-tick-p99"
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))

		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer srv.Close()

	baseArgs := []string{"--url", srv.URL, "--token", testToken}

	t.Run("stats", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs, "stats", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var stats model.ServerStats
		require.NoError(t, json.Unmarshal([]byte(stdout), &stats))
		assert.Equal(t, int64(420), stats.EnvelopesAccepted)

		code, stdout, stderr = execCLI(t, append(baseArgs, "stats")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "2026-12-07")
	})

	t.Run("projects", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs, "projects", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var projects []model.ProjectSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &projects))
		require.Len(t, projects, 2)
		assert.Equal(t, "game-server", projects[0].Slug)
	})

	t.Run("metrics names and query json/table/chart/bars", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs, "metrics", "names", "--project", "game-server", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var names []model.MetricNameInfo
		require.NoError(t, json.Unmarshal([]byte(stdout), &names))
		require.Len(t, names, 1)
		assert.Equal(t, "game.tick.duration_ms", names[0].Name)

		code, stdout, stderr = execCLI(t, append(baseArgs,
			"metrics", "query", "game.tick.duration_ms",
			"--project", "game-server",
			"--where", "server_id=node-1",
			"--agg", "p50,p95,p99,max",
			"--since", "1h",
			"--step", "1m",
			"--json",
		)...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var res model.MetricQueryResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &res))
		require.Len(t, res.Series, 1)
		assert.InDelta(t, 41.3, res.Series[0].Summary["p99"], 1e-6)

		// Braille LineChart output
		code, stdout, stderr = execCLI(t, append(baseArgs,
			"metrics", "query", "game.tick.duration_ms",
			"--agg", "p50,p99",
			"--chart", "--threshold", "50", "--width", "70", "--height", "8",
		)...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "game.tick.duration_ms")
		assert.Contains(t, stdout, "threshold")
		assert.True(t, containsBraille(stdout), "expected Unicode Braille characters in chart output:\n%s", stdout)

		// HorizontalBars output with --top + --group-by + --chart
		code, stdout, stderr = execCLI(t, append(baseArgs,
			"metrics", "query", "game.tick.system_ms",
			"--agg", "p99",
			"--group-by", "system",
			"--top", "10",
			"--chart",
			"--width", "60",
		)...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "system=ai")
		assert.Contains(t, stdout, "system=combat")
		assert.Contains(t, stdout, "█")

		// Aligned table output (no --chart, no --json)
		code, stdout, stderr = execCLI(t, append(baseArgs,
			"metrics", "query", "game.tick.duration_ms",
			"--agg", "p50,p99",
		)...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "SERIES")
		assert.Contains(t, stdout, "TIMESTAMP")
	})

	t.Run("logs query and tail", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs,
			"logs", "query",
			"--project", "game-server",
			"--service", "gameserver",
			"--server", "node-1",
			"--level", "warn,error",
			"--attr", "system=combat",
			"--attr", "url=https://x?a=b",
			"--q", "slow tick",
			"--since", "2h",
			"--json",
		)...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var page model.LogPage
		require.NoError(t, json.Unmarshal([]byte(stdout), &page))
		require.Len(t, page.Logs, 1)
		assert.Equal(t, "slow tick detected", page.Logs[0].Body)

		// SSE live tail in NDJSON mode
		code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "tail", "--project", "game-server", "--attr", "system=combat", "--attr", "url=https://x?a=b", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		require.Len(t, lines, 2)
		var rec model.LogRecord
		require.NoError(t, json.Unmarshal([]byte(lines[0]), &rec))
		assert.Equal(t, "heartbeat timeout", rec.Body)

		// SSE live tail in text mode
		code, stdout, stderr = execCLI(t, append(baseArgs, "logs", "tail", "--project", "game-server", "--attr", "system=combat", "--attr", "url=https://x?a=b")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "heartbeat timeout")
		assert.Contains(t, stdout, "heartbeat recovered")
	})

	t.Run("issues list get resolve ignore reopen", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs, "issues", "list", "--status", "unresolved", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var issues []model.IssueGroup
		require.NoError(t, json.Unmarshal([]byte(stdout), &issues))
		require.Len(t, issues, 1)
		assert.Equal(t, "grp-deadbeef", issues[0].GroupID)

		code, stdout, stderr = execCLI(t, append(baseArgs, "issues", "get", "grp-deadbeef", "--events", "5", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var detail model.IssueDetail
		require.NoError(t, json.Unmarshal([]byte(stdout), &detail))
		assert.Equal(t, "grp-deadbeef", detail.Issue.GroupID)
		require.Len(t, detail.Events, 1)

		for _, tc := range []struct {
			subcmd string
			status model.IssueStatus
		}{
			{subcmd: "resolve", status: model.IssueStatusResolved},
			{subcmd: "ignore", status: model.IssueStatusIgnored},
			{subcmd: "reopen", status: model.IssueStatusUnresolved},
		} {
			code, stdout, stderr = execCLI(t, append(baseArgs, "issues", tc.subcmd, "grp-deadbeef", "--json")...)
			require.Equal(t, exitCodeOK, code, "subcmd=%s stderr=%s", tc.subcmd, stderr)
			assert.Empty(t, stderr)
			var updated model.IssueGroup
			require.NoError(t, json.Unmarshal([]byte(stdout), &updated))
			assert.Equal(t, tc.status, updated.Status)
			mu.Lock()
			assert.Equal(t, tc.status, lastIssuePatch)
			mu.Unlock()
		}
	})

	t.Run("events get and attachment", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs, "events", "get", "evt-1", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var event model.EventRecord
		require.NoError(t, json.Unmarshal([]byte(stdout), &event))
		assert.Equal(t, "evt-1", event.EventID)
		require.Len(t, event.Attachments, 1)

		outFile := filepath.Join(t.TempDir(), "telemetry.json")
		code, stdout, stderr = execCLI(t, append(baseArgs, "events", "attachment", "evt-1", "telemetry.json", "-o", outFile, "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		saved, err := os.ReadFile(outFile)
		require.NoError(t, err)
		assert.Equal(t, attachmentData, saved)
		assert.Contains(t, stdout, outFile)

		// Raw bytes directly to stdout when -o is omitted
		code, stdout, stderr = execCLI(t, append(baseArgs, "events", "attachment", "evt-1", "telemetry.json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Equal(t, string(attachmentData), stdout)
	})

	t.Run("feedback traces sessions alerts", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, append(baseArgs, "feedback", "list", "--since", "7d", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var fb []model.FeedbackRecord
		require.NoError(t, json.Unmarshal([]byte(stdout), &fb))
		require.Len(t, fb, 1)
		assert.Equal(t, "Aldric", fb[0].Name)

		code, stdout, stderr = execCLI(t, append(baseArgs, "traces", "list", "--min-ms", "10", "--since", "1h", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var txs []model.TransactionRecord
		require.NoError(t, json.Unmarshal([]byte(stdout), &txs))
		require.Len(t, txs, 1)
		assert.Equal(t, "trace-abc-123", txs[0].TraceID)

		code, stdout, stderr = execCLI(t, append(baseArgs, "traces", "get", "trace-abc-123", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var bundle model.TraceBundle
		require.NoError(t, json.Unmarshal([]byte(stdout), &bundle))
		assert.Equal(t, "trace-abc-123", bundle.TraceID)
		assert.Len(t, bundle.Transactions, 1)
		assert.Len(t, bundle.Logs, 1)
		assert.Len(t, bundle.Events, 1)

		// Human-readable trace output shows correlated spans, logs, and events.
		code, stdout, stderr = execCLI(t, append(baseArgs, "traces", "get", "trace-abc-123")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "SELECT user")
		assert.Contains(t, stdout, "slow db query")
		assert.Contains(t, stdout, "evt-1")

		code, stdout, stderr = execCLI(t, append(baseArgs, "sessions", "list", "--since", "24h", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var sessions []model.SessionRollup
		require.NoError(t, json.Unmarshal([]byte(stdout), &sessions))
		require.Len(t, sessions, 1)
		assert.InDelta(t, 0.99, sessions[0].CrashFreeRate, 1e-6)

		code, stdout, stderr = execCLI(t, append(baseArgs, "alerts", "list", "--limit", "50", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var snapshot model.AlertsSnapshot
		require.NoError(t, json.Unmarshal([]byte(stdout), &snapshot))
		require.Len(t, snapshot.States, 1)
		require.Len(t, snapshot.History, 1)

		code, stdout, stderr = execCLI(t, append(baseArgs, "alerts", "test", "slow-tick-p99", "--json")...)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "slow-tick-p99")
		mu.Lock()
		assert.Equal(t, "slow-tick-p99", lastTestedAlert)
		mu.Unlock()
	})
}

func TestOfflineArchiveDBQueriesAndMaintenanceCommands(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	oldDay := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

	projects := []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"pub1"}},
	}
	store, err := storage.Open(config.StorageConfig{
		DataDir:       dataDir,
		RetentionDays: 30,
	}, projects)
	require.NoError(t, err)

	samples := make([]model.MetricSample, 0, 60)
	for i := range 60 {
		samples = append(samples, model.MetricSample{
			Timestamp: oldDay.Add(time.Duration(i) * time.Second),
			ProjectID: "1",
			Name:      "game.tick.duration_ms",
			Type:      model.MetricTypeDistribution,
			Value:     float64(10 + i%30),
			Unit:      "ms",
			Service:   "gameserver",
			ServerID:  "node-1",
		})
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics:   samples,
		Logs: []model.LogRecord{
			{
				Timestamp: oldDay.Add(30 * time.Second),
				ProjectID: "1",
				Level:     "warn",
				Severity:  13,
				Service:   "gameserver",
				ServerID:  "node-1",
				TraceID:   "trace-offline-1",
				Body:      "player disconnect on 2026-11-15",
			},
		},
		Feedback: []model.FeedbackRecord{
			{
				ID:        "fb-offline-1",
				ProjectID: "1",
				Timestamp: oldDay.Add(45 * time.Second),
				Name:      "Mira",
				Message:   "offline bug report",
			},
		},
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-offline-1",
				TraceID:    "trace-offline-1",
				SpanID:     "span-offline-1",
				Timestamp:  oldDay.Add(30 * time.Second),
				ProjectID:  "1",
				Name:       "tick.world",
				Op:         "game.tick",
				Status:     "ok",
				DurationMs: 19.5,
				Service:    "gameserver",
				ServerID:   "node-1",
			},
		},
		Sessions: []model.SessionUpdate{
			{
				ProjectID:   "1",
				Timestamp:   oldDay,
				Release:     "server@1.0.0",
				Environment: "production",
				Status:      "ok",
			},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	// Spin up an in-memory mock S3 server to exercise `observe archive run` and `observe archive download`.
	var (
		s3Mu    sync.Mutex
		objects = make(map[string][]byte)
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			body, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			s3Mu.Lock()
			objects[r.URL.Path] = body
			s3Mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			s3Mu.Lock()
			data, ok := objects[r.URL.Path]
			s3Mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "observe.yaml")
	cfgYAML := fmt.Sprintf(`
server:
  query_token: test-query-token
storage:
  data_dir: %q
  retention_days: 30
  archive:
    enabled: true
    endpoint: %q
    region: us-ord-1
    bucket: test-bucket
    prefix: prod
    access_key: test-access
    secret_key: test-secret
projects:
  - id: "1"
    slug: game-server
    public_keys: ["pub1"]
`, dataDir, s3Srv.URL)
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))

	// 1. Run `observe archive run --config <cfg> --json` to seal + upload 2026-11-15.db.zst.
	code, stdout, stderr := execCLI(t, "archive", "run", "--config", cfgPath, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"archive_enabled": true`)

	// 2. Run `observe archive download --config <cfg> --day 2026-11-15 -o <dst.db.zst> --json`.
	downloadedArchive := filepath.Join(t.TempDir(), "2026-11-15.db.zst")
	code, stdout, stderr = execCLI(t, "archive", "download", "--config", cfgPath, "--day", "2026-11-15", "-o", downloadedArchive, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, downloadedArchive)
	_, err = os.Stat(downloadedArchive)
	require.NoError(t, err)

	// 3. Query the downloaded `.db.zst` archive offline with `--db`!
	code, stdout, stderr = execCLI(t, "logs", "query", "--db", downloadedArchive, "--q", "disconnect", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var logPage model.LogPage
	require.NoError(t, json.Unmarshal([]byte(stdout), &logPage))
	require.Len(t, logPage.Logs, 1)
	assert.Contains(t, logPage.Logs[0].Body, "2026-11-15")

	// Offline metric names & metric query (auto-infers 2026-11-15 UTC day window!).
	code, stdout, stderr = execCLI(t, "metrics", "names", "--db", downloadedArchive, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var metricNames []model.MetricNameInfo
	require.NoError(t, json.Unmarshal([]byte(stdout), &metricNames))
	require.Len(t, metricNames, 1)
	assert.Equal(t, "game.tick.duration_ms", metricNames[0].Name)

	code, stdout, stderr = execCLI(t, "metrics", "query", "game.tick.duration_ms", "--db", downloadedArchive, "--agg", "p99,count", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var metricRes model.MetricQueryResult
	require.NoError(t, json.Unmarshal([]byte(stdout), &metricRes))
	require.Len(t, metricRes.Series, 1)
	assert.InDelta(t, 60.0, metricRes.Series[0].Summary["count"], 1e-6)

	// Offline chart rendering
	code, stdout, stderr = execCLI(t, "metrics", "query", "game.tick.duration_ms", "--db", downloadedArchive, "--agg", "p99", "--chart")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.True(t, containsBraille(stdout))

	// Offline feedback, traces, sessions, stats
	code, stdout, stderr = execCLI(t, "feedback", "list", "--db", downloadedArchive, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "offline bug report")

	code, stdout, stderr = execCLI(t, "traces", "get", "trace-offline-1", "--db", downloadedArchive, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	var traceBundle model.TraceBundle
	require.NoError(t, json.Unmarshal([]byte(stdout), &traceBundle))
	assert.Len(t, traceBundle.Transactions, 1)
	assert.Len(t, traceBundle.Logs, 1)

	code, stdout, stderr = execCLI(t, "sessions", "list", "--db", downloadedArchive, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "server@1.0.0")

	code, stdout, stderr = execCLI(t, "stats", "--db", downloadedArchive, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Contains(t, stdout, "2026-11-15")

	// Live-only commands fail cleanly in offline mode (non-zero exit, stderr only).
	code, stdout, stderr = execCLI(t, "logs", "tail", "--db", downloadedArchive)
	assert.Equal(t, exitCodeUsage, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "not supported in offline --db mode")

	// Also ensure a standalone manually compressed .db.zst works via archive.CompressFile.
	plainCopy := filepath.Join(t.TempDir(), "2026-11-15.db")
	require.NoError(t, archive.DecompressFile(downloadedArchive, plainCopy))
	code, stdout, stderr = execCLI(t, "logs", "query", "--db", plainCopy, "--q", "disconnect", "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "player disconnect")
}

func TestStdoutStderrSeparationAndExitCodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/projects":
			if r.Header.Get("Authorization") != "Bearer env-token" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"missing token"}`))
				return
			}
			writeJSONResp(w, map[string]any{"projects": []model.ProjectSummary{{ID: "1", Slug: "game"}}})
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"database unavailable"}`))
		}
	}))
	defer srv.Close()

	// Env var fallback + strict stdout/stderr separation with JSON debug logs on stderr.
	t.Setenv(envObserveURL, srv.URL)
	t.Setenv(envObserveToken, "env-token")

	code, stdout, stderr := execCLI(t, "projects", "--json", "--log-level", "debug", "--log-format", "json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)

	// stdout must be pure valid JSON data with zero log lines mixed in.
	var projects []model.ProjectSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &projects))
	require.Len(t, projects, 1)

	// stderr must contain structured JSON debug log lines.
	require.NotEmpty(t, strings.TrimSpace(stderr))
	firstLogLine := strings.Split(strings.TrimSpace(stderr), "\n")[0]
	var logEntry map[string]any
	require.NoError(t, json.Unmarshal([]byte(firstLogLine), &logEntry))
	assert.Equal(t, "DEBUG", logEntry["level"])

	// Server error -> exitCodeFailure, empty stdout, error on stderr.
	code, stdout, stderr = execCLI(t, "stats", "--json")
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "database unavailable")

	// Invalid flags -> exitCodeUsage, empty stdout, error on stderr.
	for _, args := range [][]string{
		{"--log-level", "verbose", "version"},
		{"--log-format", "xml", "version"},
		{"metrics", "query", "foo", "--where", "broken"},
		{"metrics", "query", "foo", "--since", "-5m"},
		{"issues", "list", "--status", "bogus"},
		{"archive", "download", "--config", "a.yaml", "--day", "not-a-date", "-o", "out.db"},
		{"--unknown-flag"},
	} {
		code, stdout, stderr = execCLI(t, args...)
		assert.Equal(t, exitCodeUsage, code, "args=%v", args)
		assert.Empty(t, stdout, "args=%v", args)
		assert.NotEmpty(t, stderr, "args=%v", args)
	}
}

func writeJSONResp(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func TestAlertsValidateCommand(t *testing.T) {
	// Ensure validate never contacts a server even if an unreachable URL is set.
	t.Setenv(envObserveURL, "http://127.0.0.1:1")
	t.Setenv(envObserveToken, "")
	t.Setenv(envObserveAdminToken, "")

	validPath := filepath.Join("testdata", "alerts_valid.yaml")

	code, stdout, stderr := execCLI(t, "alerts", "validate", "--file", validPath)
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "oakhaven-server")
	assert.Contains(t, stdout, "2 rules")

	code, stdout, stderr = execCLI(t, "alerts", "validate", "--file", validPath, "--json")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	var validateResp struct {
		Valid     bool   `json:"valid"`
		File      string `json:"file"`
		RuleSet   string `json:"ruleset"`
		RuleCount int    `json:"rule_count"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &validateResp))
	assert.True(t, validateResp.Valid)
	assert.Equal(t, validPath, validateResp.File)
	assert.Equal(t, "oakhaven-server", validateResp.RuleSet)
	assert.Equal(t, 2, validateResp.RuleCount)

	badCases := []struct {
		name        string
		fixture     string
		wantContain string
	}{
		{
			name:        "unknown field",
			fixture:     "alerts_unknown_field.yaml",
			wantContain: "unknown_top_field",
		},
		{
			name:        "slash in rule id",
			fixture:     "alerts_bad_rule_id.yaml",
			wantContain: "bad/slash-rule",
		},
		{
			name:        "duplicate rule id",
			fixture:     "alerts_duplicate_rule.yaml",
			wantContain: "dup-rule",
		},
		{
			name:        "invalid metric rule",
			fixture:     "alerts_invalid_rule.yaml",
			wantContain: "broken-metric-rule",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join("testdata", tc.fixture)
			code, stdout, stderr := execCLI(t, "alerts", "validate", "--file", path)
			assert.Equal(t, exitCodeFailure, code)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, path)
			assert.Contains(t, stderr, tc.wantContain)
		})
	}

	missingPath := filepath.Join("testdata", "does_not_exist.yaml")
	code, stdout, stderr = execCLI(t, "alerts", "validate", "--file", missingPath)
	assert.Equal(t, exitCodeFailure, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, missingPath)

	// Default --file resolves to ./alerts.yaml and defaultSubmitSource degrades cleanly outside git.
	validBytes, err := os.ReadFile(validPath)
	require.NoError(t, err)
	nonGitDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(nonGitDir, "alerts.yaml"), validBytes, 0o600))
	t.Chdir(nonGitDir)

	code, stdout, stderr = execCLI(t, "alerts", "validate")
	require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, "oakhaven-server")

	src := defaultSubmitSource(context.Background())
	assert.Contains(t, src, "@")
	assert.NotContains(t, src, ", git ")
}

func TestAlertsSubmitRulesetsAndNotifiersCommands(t *testing.T) {
	const (
		queryToken = "cli-query-token"
		adminToken = "cli-admin-token"
	)
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)

	var (
		mu           sync.Mutex
		requestCount int
		lastPutName  string
		lastPutQuery string
		lastPutBody  struct {
			Source string                  `json:"source"`
			Rules  []config.AlertRuleEntry `json:"rules"`
		}
		lastDeleted   string
		return422     bool
		manyUnchanged bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requestCount++
		shouldReturn422 := return422
		useManyUnchanged := manyUnchanged
		mu.Unlock()

		auth := r.Header.Get("Authorization")
		isQuery := auth == "Bearer "+queryToken
		isAdmin := auth == "Bearer "+adminToken

		switch {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/alerts/rulesets/"):
			if !isAdmin {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"admin token required"}`))
				return
			}
			if shouldReturn422 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeJSONResp(w, map[string]any{
					"error":           "rule oakhaven-server/high-error-rate: unknown notifier \"infra-critical\"",
					"valid_notifiers": []string{"default", "game-alerts", "ops-pager"},
				})
				return
			}
			name := strings.TrimPrefix(r.URL.Path, "/v1/alerts/rulesets/")
			var body struct {
				Source string                  `json:"source"`
				Rules  []config.AlertRuleEntry `json:"rules"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			mu.Lock()
			lastPutName = name
			lastPutQuery = r.URL.RawQuery
			lastPutBody = body
			mu.Unlock()

			unchanged := []string{"disk-absence"}
			if useManyUnchanged {
				unchanged = []string{"r1", "r2", "r3", "r4", "r5", "r6", "r7"}
			}
			writeJSONResp(w, model.AlertRuleSetDiff{
				RuleSet:               name,
				Revision:              4,
				DryRun:                r.URL.Query().Get("dry_run") == "true",
				Created:               []string{"high-error-rate"},
				Updated:               []string{"tick-p99-high"},
				Deleted:               []string{"old-rule"},
				Unchanged:             unchanged,
				ResolvedNotifications: []string{"old-rule"},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/alerts/rulesets":
			if !isQuery && !isAdmin {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			writeJSONResp(w, map[string]any{
				"rulesets": []model.AlertRuleSet{
					{
						Name:      "oakhaven-server",
						Revision:  4,
						RuleCount: 2,
						UpdatedAt: now,
						Source:    "dev@workstation, git abc1234",
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/alerts/rulesets/oakhaven-server":
			if !isQuery && !isAdmin {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			writeJSONResp(w, model.AlertRuleSet{
				Name:      "oakhaven-server",
				Revision:  4,
				UpdatedAt: now,
				Source:    "dev@workstation, git abc1234",
				Rules: []config.AlertRuleEntry{
					{
						ID:        "high-error-rate",
						Type:      "log_rate",
						Severity:  "critical",
						Project:   "oakhaven",
						Notify:    "infra-critical",
						Window:    5 * time.Minute,
						For:       5 * time.Minute,
						Op:        ">",
						Threshold: 20,
					},
				},
			})

		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/alerts/rulesets/"):
			if !isAdmin {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"admin token required"}`))
				return
			}
			mu.Lock()
			lastDeleted = strings.TrimPrefix(r.URL.Path, "/v1/alerts/rulesets/")
			mu.Unlock()
			writeJSONResp(w, map[string]any{
				"ruleset":                lastDeleted,
				"deleted":                []string{"high-error-rate"},
				"resolved_notifications": []string{},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/v1/alerts/notifiers":
			if !isQuery && !isAdmin {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			writeJSONResp(w, map[string]any{
				"notifiers": []model.AlertNotifierInfo{
					{Name: "game-alerts", Type: "vox", Mode: "webhook", Default: true},
					{Name: "infra-critical", Type: "vox", Mode: "bot", Default: false},
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer srv.Close()

	validPath := filepath.Join("testdata", "alerts_valid.yaml")
	invalidPath := filepath.Join("testdata", "alerts_invalid_rule.yaml")

	t.Setenv(envObserveURL, "")
	t.Setenv(envObserveToken, "")
	t.Setenv(envObserveAdminToken, "")
	t.Setenv(envObserveProfile, "")
	t.Setenv(envObserveConfigFile, filepath.Join(t.TempDir(), "nonexistent.yaml"))

	t.Run("submit without admin token fails before any request", func(t *testing.T) {
		mu.Lock()
		before := requestCount
		mu.Unlock()

		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "submit", "--file", validPath)
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--admin-token")
		assert.Contains(t, stderr, envObserveAdminToken)

		mu.Lock()
		after := requestCount
		mu.Unlock()
		assert.Equal(t, before, after, "must not issue any HTTP request when admin token is missing")
	})

	t.Run("submit with invalid local file fails before any request", func(t *testing.T) {
		mu.Lock()
		before := requestCount
		mu.Unlock()

		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "submit", "--file", invalidPath)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, invalidPath)
		assert.Contains(t, stderr, "broken-metric-rule")

		mu.Lock()
		after := requestCount
		mu.Unlock()
		assert.Equal(t, before, after, "must not issue any HTTP request when local validation fails")
	})

	t.Run("submit table and json output with source and prune", func(t *testing.T) {
		code, stdout, stderr := execCLI(t,
			"--url", srv.URL,
			"--admin-token", adminToken,
			"alerts", "submit",
			"--file", validPath,
			"--source", "ci@runner, git deadbee",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "ACTION")
		assert.Contains(t, stdout, "created")
		assert.Contains(t, stdout, "high-error-rate")
		assert.Contains(t, stdout, "updated")
		assert.Contains(t, stdout, "tick-p99-high")
		assert.Contains(t, stdout, "deleted")
		assert.Contains(t, stdout, "old-rule")
		assert.Contains(t, stdout, "unchanged")
		assert.Contains(t, stdout, "disk-absence")
		assert.Contains(t, stdout, "Pruned")

		mu.Lock()
		assert.Equal(t, "oakhaven-server", lastPutName)
		assert.Equal(t, "prune=true", lastPutQuery)
		assert.Equal(t, "ci@runner, git deadbee", lastPutBody.Source)
		require.Len(t, lastPutBody.Rules, 2)
		assert.Equal(t, "oakhaven", lastPutBody.Rules[0].Project)
		assert.Equal(t, "infra-critical", lastPutBody.Rules[0].Notify)
		assert.Equal(t, "oakhaven", lastPutBody.Rules[1].Project)
		assert.Equal(t, "game-alerts", lastPutBody.Rules[1].Notify)
		mu.Unlock()

		// --json shape
		code, stdout, stderr = execCLI(t,
			"--url", srv.URL,
			"--admin-token", adminToken,
			"alerts", "submit",
			"--file", validPath,
			"--json",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var diff model.AlertRuleSetDiff
		require.NoError(t, json.Unmarshal([]byte(stdout), &diff))
		assert.Equal(t, "oakhaven-server", diff.RuleSet)
		assert.Equal(t, int64(4), diff.Revision)
		assert.False(t, diff.DryRun)
		assert.Equal(t, []string{"high-error-rate"}, diff.Created)
		assert.Equal(t, []string{"tick-p99-high"}, diff.Updated)
		assert.Equal(t, []string{"old-rule"}, diff.Deleted)
		assert.Equal(t, []string{"disk-absence"}, diff.Unchanged)
		assert.Equal(t, []string{"old-rule"}, diff.ResolvedNotifications)
		mu.Lock()
		assert.NotEmpty(t, lastPutBody.Source, "default --source should be populated")
		mu.Unlock()
	})

	t.Run("submit dry-run and prune=false with env admin token and summarized unchanged", func(t *testing.T) {
		t.Setenv(envObserveAdminToken, adminToken)
		mu.Lock()
		manyUnchanged = true
		mu.Unlock()
		defer func() {
			mu.Lock()
			manyUnchanged = false
			mu.Unlock()
		}()

		code, stdout, stderr := execCLI(t,
			"--url", srv.URL,
			"alerts", "submit",
			"--file", validPath,
			"--dry-run",
			"--prune=false",
		)
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "dry run")
		assert.Contains(t, stdout, "(7 rules)")
		assert.NotContains(t, stdout, "r1")

		mu.Lock()
		assert.Contains(t, lastPutQuery, "prune=false")
		assert.Contains(t, lastPutQuery, "dry_run=true")
		mu.Unlock()
	})

	t.Run("submit unknown destination prints valid notifier names", func(t *testing.T) {
		mu.Lock()
		return422 = true
		mu.Unlock()
		defer func() {
			mu.Lock()
			return422 = false
			mu.Unlock()
		}()

		code, stdout, stderr := execCLI(t,
			"--url", srv.URL,
			"--admin-token", adminToken,
			"alerts", "submit",
			"--file", validPath,
		)
		assert.Equal(t, exitCodeFailure, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "game-alerts")
		assert.Contains(t, stderr, "ops-pager")
	})

	t.Run("rulesets list table and json", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "rulesets")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "NAME")
		assert.Contains(t, stdout, "oakhaven-server")
		assert.Contains(t, stdout, "dev@workstation")

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "rulesets", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var resp struct {
			RuleSets []model.AlertRuleSet `json:"rulesets"`
		}
		require.NoError(t, json.Unmarshal([]byte(stdout), &resp))
		require.Len(t, resp.RuleSets, 1)
		assert.Equal(t, "oakhaven-server", resp.RuleSets[0].Name)
		assert.Equal(t, int64(4), resp.RuleSets[0].Revision)
		assert.Equal(t, 2, resp.RuleSets[0].RuleCount)
	})

	t.Run("rulesets show table and json", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "rulesets", "show", "oakhaven-server")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "oakhaven-server")
		assert.Contains(t, stdout, "high-error-rate")
		assert.Contains(t, stdout, "infra-critical")

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "rulesets", "show", "oakhaven-server", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var set model.AlertRuleSet
		require.NoError(t, json.Unmarshal([]byte(stdout), &set))
		assert.Equal(t, "oakhaven-server", set.Name)
		require.Len(t, set.Rules, 1)
		assert.Equal(t, "high-error-rate", set.Rules[0].ID)
	})

	t.Run("rulesets delete requires admin token and succeeds with it", func(t *testing.T) {
		mu.Lock()
		before := requestCount
		mu.Unlock()

		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "rulesets", "delete", "oakhaven-server")
		assert.Equal(t, exitCodeUsage, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "--admin-token")
		assert.Contains(t, stderr, envObserveAdminToken)

		mu.Lock()
		after := requestCount
		mu.Unlock()
		assert.Equal(t, before, after)

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "rulesets", "delete", "oakhaven-server")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "oakhaven-server")
		mu.Lock()
		assert.Equal(t, "oakhaven-server", lastDeleted)
		mu.Unlock()

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "rulesets", "delete", "oakhaven-server", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var delResp map[string]any
		require.NoError(t, json.Unmarshal([]byte(stdout), &delResp))
		assert.Equal(t, true, delResp["ok"])
		assert.Equal(t, "oakhaven-server", delResp["ruleset"])
		assert.Equal(t, true, delResp["deleted"])
	})

	t.Run("notifiers list table and json", func(t *testing.T) {
		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "notifiers")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "NAME")
		assert.Contains(t, stdout, "game-alerts")
		assert.Contains(t, stdout, "webhook")
		assert.Contains(t, stdout, "infra-critical")
		assert.Contains(t, stdout, "bot")

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--token", queryToken, "alerts", "notifiers", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		var resp struct {
			Notifiers []model.AlertNotifierInfo `json:"notifiers"`
		}
		require.NoError(t, json.Unmarshal([]byte(stdout), &resp))
		require.Len(t, resp.Notifiers, 2)
		assert.Equal(t, "game-alerts", resp.Notifiers[0].Name)
		assert.True(t, resp.Notifiers[0].Default)
	})

	t.Run("explicit admin token takes precedence over default profile query token on alert reads", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.yaml")
		t.Setenv(envObserveConfigFile, cfgPath)
		require.NoError(t, writeConnectionConfig(cfgPath, connectionConfig{
			DefaultProfile: "other",
			Profiles: map[string]connectionProfile{
				"other": {
					URL:   "https://other.example.com",
					Token: "unrelated-profile-query-token",
				},
			},
		}))

		code, stdout, stderr := execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "rulesets", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "oakhaven-server")

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "rulesets", "show", "oakhaven-server", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "high-error-rate")

		code, stdout, stderr = execCLI(t, "--url", srv.URL, "--admin-token", adminToken, "alerts", "notifiers", "--json")
		require.Equal(t, exitCodeOK, code, "stderr=%s", stderr)
		assert.Empty(t, stderr)
		assert.Contains(t, stdout, "game-alerts")
	})
}

func TestAlertsOfflineModeRefusal(t *testing.T) {
	// Create a valid sealed SQLite archive partition for offline --db testing.
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := storage.Open(config.StorageConfig{
		DataDir:       dataDir,
		RetentionDays: 30,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "game", PublicKeys: []string{"pub1"}},
	})
	require.NoError(t, err)
	day := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{
			{Timestamp: day, ProjectID: "1", Level: "info", Body: "seed"},
		},
	}))
	require.NoError(t, store.Flush(ctx))
	require.NoError(t, store.Close())

	archivePath := filepath.Join(dataDir, "partitions", "2026-11-15.db")
	validPath := filepath.Join("testdata", "alerts_valid.yaml")

	cases := [][]string{
		{"alerts", "submit", "--db", archivePath, "--file", validPath},
		{"alerts", "submit", "--db", archivePath, "--file", validPath, "--admin-token", "secret"},
		{"alerts", "rulesets", "delete", "oakhaven-server", "--db", archivePath},
		{"alerts", "rulesets", "delete", "oakhaven-server", "--db", archivePath, "--admin-token", "secret"},
		{"alerts", "rulesets", "--db", archivePath},
		{"alerts", "rulesets", "show", "oakhaven-server", "--db", archivePath},
		{"alerts", "notifiers", "--db", archivePath},
	}

	for _, args := range cases {
		code, stdout, stderr := execCLI(t, args...)
		assert.Equal(t, exitCodeFailure, code, "args=%v", args)
		assert.Empty(t, stdout, "args=%v", args)
		assert.Contains(t, stderr, "not supported in offline --db mode", "args=%v", args)
	}
}

func containsBraille(s string) bool {
	for _, r := range s {
		if r >= 0x2800 && r <= 0x28FF {
			return true
		}
	}
	return false
}
