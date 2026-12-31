// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package client_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
)

func TestClientBearerAuthAndCoreEndpoints(t *testing.T) {
	t.Parallel()

	const expectedToken = "secret-observe-token"
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	mux := http.NewServeMux()
	requireAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+expectedToken {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("GET /v1/healthz", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))

	mux.HandleFunc("GET /v1/readyz", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	}))

	mux.HandleFunc("GET /v1/stats", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(client.ServerStats{
			UptimeSeconds:      3600,
			EnvelopesAccepted:  1200,
			MetricsIngested:    95000,
			LogsIngested:       420,
			SDKDiscardedEvents: 92935,
			SDKDiscards: []client.SDKDiscardCount{
				{ProjectID: "2", Reason: "sample_rate", Category: "span", Quantity: 45124},
				{ProjectID: "2", Reason: "sample_rate", Category: "transaction", Quantity: 45124},
				{ProjectID: "4", Reason: "ratelimit_backoff", Category: "error", Quantity: 2687},
			},
			QueueDepth:          7,
			IngestInflightBytes: 1024,
			IngestQueuedBytes:   2048,
			IngestRejections: map[string]int64{
				"rate_limited": 3,
			},
			SeriesCount:    128,
			TotalDiskBytes: 104857600,
			Partitions: []client.PartitionInfo{
				{Day: "2026-12-07", SizeBytes: 104857600, Sealed: false, Archived: false},
			},
		})
	}))

	mux.HandleFunc("GET /v1/projects", requireAuth(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"projects": []client.ProjectSummary{
				{ID: "1", Slug: "game-server", StripIP: true},
				{ID: "2", Slug: "game-client", StripIP: true},
			},
		})
	}))

	mux.HandleFunc("GET /v1/metrics/names", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "game-server", r.URL.Query().Get("project"))
		_ = json.NewEncoder(w).Encode([]client.MetricNameInfo{
			{
				ProjectID: "1",
				Name:      "game.tick.duration_ms",
				Type:      client.MetricTypeDistribution,
				Unit:      "millisecond",
				Origin:    client.MetricOriginIngested,
				Series:    4,
				Attributes: map[string][]string{
					"server_id": {"node-1", "node-2"},
				},
			},
		})
	}))

	mux.HandleFunc("GET /v1/metrics/query", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, "game-server", q.Get("project"))
		assert.Equal(t, "game.tick.duration_ms", q.Get("name"))
		assert.Equal(t, now.Add(-time.Hour).Format(time.RFC3339Nano), q.Get("from"))
		assert.Equal(t, now.Format(time.RFC3339Nano), q.Get("to"))
		assert.Equal(t, "1m0s", q.Get("step"))
		assert.Equal(t, "p50,p95,p99", q.Get("agg"))
		assert.Equal(t, []string{"server_id=node-1", "service=gameserver"}, q["where"])
		assert.Equal(t, "system", q.Get("group_by"))
		assert.Equal(t, "10", q.Get("top"))

		_ = json.NewEncoder(w).Encode(client.MetricQueryResult{
			Name: "game.tick.duration_ms",
			From: now.Add(-time.Hour),
			To:   now,
			Step: time.Minute,
			Series: []client.MetricSeriesResult{
				{
					Name:   "game.tick.duration_ms",
					Type:   client.MetricTypeDistribution,
					Unit:   "ms",
					Labels: map[string]string{"system": "physics"},
					Points: []client.MetricPoint{
						{Timestamp: now, Values: map[string]float64{"p50": 12.5, "p95": 24.0, "p99": 38.2}, Count: 1200},
					},
					Summary: map[string]float64{"p99": 38.2},
				},
			},
		})
	}))

	mux.HandleFunc("GET /v1/logs", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, "game-server", q.Get("project"))
		assert.Equal(t, "slow tick", q.Get("q"))
		assert.Equal(t, "warn,error", q.Get("level"))
		assert.Equal(t, "gameserver", q.Get("service"))
		assert.Equal(t, "node-1", q.Get("server_id"))
		assert.Equal(t, "prod", q.Get("env"))
		assert.Equal(t, "v1.4.2", q.Get("release"))
		assert.Equal(t, "trace-123", q.Get("trace_id"))
		assert.Equal(t, []string{"subsystem=combat", "url=https://x?a=b"}, q["attr"])
		assert.False(t, q.Has("attr.subsystem"))
		assert.False(t, q.Has("attr.url"))
		assert.Equal(t, "50", q.Get("limit"))
		assert.Equal(t, "eyJ2IjoxLCJ0IjoxNzAwMDAwMDAwMDAwMDAwMDAwLCJpZCI6OTl9", q.Get("cursor"))

		_ = json.NewEncoder(w).Encode(client.LogPage{
			Logs: []client.LogRecord{
				{
					ID:        100,
					Timestamp: now,
					ProjectID: "1",
					Level:     "warn",
					Body:      "slow tick detected",
					TraceID:   "trace-123",
				},
			},
			NextCursor: "eyJ2IjoxLCJ0IjoxNzAwMDAwMDAwMDAwMDAwMDAwLCJpZCI6MTAwfQ",
			HasMore:    true,
		})
	}))

	mux.HandleFunc("GET /v1/issues", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, "game-server", q.Get("project"))
		assert.Equal(t, "unresolved", q.Get("status"))
		assert.Equal(t, "error", q.Get("level"))
		assert.Equal(t, "gameserver", q.Get("service"))
		assert.Equal(t, "panic", q.Get("q"))
		assert.Equal(t, "25", q.Get("limit"))

		_ = json.NewEncoder(w).Encode([]client.IssueGroup{
			{
				GroupID:    "grp-1",
				ProjectID:  "1",
				Status:     client.IssueStatusUnresolved,
				Level:      "error",
				Title:      "nil pointer dereference",
				EventCount: 14,
			},
		})
	}))

	mux.HandleFunc("GET /v1/issues/{group_id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "grp-1", r.PathValue("group_id"))
		assert.Equal(t, "5", r.URL.Query().Get("limit"))
		_ = json.NewEncoder(w).Encode(client.IssueDetail{
			Issue: client.IssueGroup{GroupID: "grp-1", Title: "nil pointer dereference"},
			Events: []client.EventRecord{
				{EventID: "evt-1", GroupID: "grp-1", Title: "nil pointer dereference"},
			},
		})
	}))

	mux.HandleFunc("PATCH /v1/issues/{group_id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "grp-1", r.PathValue("group_id"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		var body struct {
			Status client.IssueStatus `json:"status"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, client.IssueStatusResolved, body.Status)

		_ = json.NewEncoder(w).Encode(client.IssueGroup{
			GroupID: "grp-1",
			Status:  client.IssueStatusResolved,
			Title:   "nil pointer dereference",
		})
	}))

	mux.HandleFunc("GET /v1/events/{event_id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "evt-1", r.PathValue("event_id"))
		_ = json.NewEncoder(w).Encode(client.EventRecord{
			EventID:    "evt-1",
			GroupID:    "grp-1",
			Title:      "nil pointer dereference",
			RawPayload: json.RawMessage(`{"message":"boom"}`),
			Attachments: []client.AttachmentMeta{
				{EventID: "evt-1", Filename: "bug_report.json", SizeBytes: 18},
			},
		})
	}))

	mux.HandleFunc("GET /v1/feedback", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "game-client", r.URL.Query().Get("project"))
		assert.Equal(t, "stuck", r.URL.Query().Get("q"))
		_ = json.NewEncoder(w).Encode([]client.FeedbackRecord{
			{ID: "fb-1", Name: "Alden", Message: "stuck behind tree", AssociatedEventID: "evt-1"},
		})
	}))

	mux.HandleFunc("GET /v1/transactions", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, "http.server", q.Get("op"))
		assert.Equal(t, "25.5", q.Get("min_ms"))
		_ = json.NewEncoder(w).Encode([]client.TransactionRecord{
			{EventID: "tx-1", TraceID: "trace-123", Name: "GET /v1/characters", DurationMs: 42.1},
		})
	}))

	mux.HandleFunc("GET /v1/traces/{trace_id}", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "trace-123", r.PathValue("trace_id"))
		_ = json.NewEncoder(w).Encode(client.TraceBundle{
			TraceID: "trace-123",
			Transactions: []client.TransactionRecord{
				{EventID: "tx-1", TraceID: "trace-123", Name: "GET /v1/characters", DurationMs: 42.1},
			},
			Logs: []client.LogRecord{
				{ID: 1, Body: "db query finished", TraceID: "trace-123"},
			},
		})
	}))

	mux.HandleFunc("GET /v1/sessions", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "v1.4.2", r.URL.Query().Get("release"))
		assert.Equal(t, "prod", r.URL.Query().Get("env"))
		_ = json.NewEncoder(w).Encode([]client.SessionRollup{
			{ProjectID: "2", Release: "v1.4.2", Environment: "prod", Total: 200, OK: 198, Crashed: 2, CrashFreeRate: 0.99},
		})
	}))

	mux.HandleFunc("GET /v1/alerts", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "20", r.URL.Query().Get("limit"))
		val := 52.3
		_ = json.NewEncoder(w).Encode(client.AlertsSnapshot{
			States: []client.AlertState{
				{RuleID: "tick-overrun", State: client.AlertStatusFiring, Severity: "critical", LastValue: &val},
			},
			History: []client.AlertTransition{
				{ID: 1, RuleID: "tick-overrun", FromState: client.AlertStatusPending, ToState: client.AlertStatusFiring, Summary: "p99 > 45ms", Notified: true},
			},
		})
	}))

	mux.HandleFunc("POST /v1/alerts/{rule_id}/test", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "tick-overrun", r.PathValue("rule_id"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"sent":true}`))
	}))

	server := httptest.NewServer(mux)
	defer server.Close()

	ctx := context.Background()
	c := client.New(server.URL+"/", expectedToken, client.WithHTTPClient(server.Client()))

	require.NoError(t, c.Health(ctx))
	require.NoError(t, c.Ready(ctx))

	stats, err := c.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(3600), stats.UptimeSeconds)
	assert.Equal(t, int64(92935), stats.SDKDiscardedEvents)
	assert.Equal(t, []client.SDKDiscardCount{
		{ProjectID: "2", Reason: "sample_rate", Category: "span", Quantity: 45124},
		{ProjectID: "2", Reason: "sample_rate", Category: "transaction", Quantity: 45124},
		{ProjectID: "4", Reason: "ratelimit_backoff", Category: "error", Quantity: 2687},
	}, stats.SDKDiscards)
	assert.Equal(t, int64(1024), stats.IngestInflightBytes)
	assert.Equal(t, int64(2048), stats.IngestQueuedBytes)
	assert.Equal(t, map[string]int64{"rate_limited": 3}, stats.IngestRejections)
	assert.Len(t, stats.Partitions, 1)

	projects, err := c.ListProjects(ctx)
	require.NoError(t, err)
	require.Len(t, projects, 2)
	assert.Equal(t, "game-server", projects[0].Slug)

	names, err := c.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	require.Len(t, names, 1)
	assert.Equal(t, "game.tick.duration_ms", names[0].Name)
	assert.Equal(t, client.MetricOriginIngested, names[0].Origin)

	metricRes, err := c.QueryMetrics(ctx, client.MetricQuery{
		Project:      "game-server",
		Name:         "game.tick.duration_ms",
		From:         now.Add(-time.Hour),
		To:           now,
		Step:         time.Minute,
		Aggregations: []string{"p50", "p95", "p99"},
		Where:        map[string]string{"service": "gameserver", "server_id": "node-1"},
		GroupBy:      []string{"system"},
		Top:          10,
	})
	require.NoError(t, err)
	require.Len(t, metricRes.Series, 1)
	assert.InDelta(t, 38.2, metricRes.Series[0].Summary["p99"], 0.001)

	logPage, err := c.QueryLogs(ctx, client.LogQuery{
		Project:     "game-server",
		From:        now.Add(-time.Hour),
		To:          now,
		Search:      "slow tick",
		Levels:      []string{"warn", "error"},
		Service:     "gameserver",
		ServerID:    "node-1",
		Environment: "prod",
		Release:     "v1.4.2",
		TraceID:     "trace-123",
		Attributes:  map[string]string{"subsystem": "combat", "url": "https://x?a=b"},
		Limit:       50,
		Cursor:      "eyJ2IjoxLCJ0IjoxNzAwMDAwMDAwMDAwMDAwMDAwLCJpZCI6OTl9",
	})
	require.NoError(t, err)
	assert.True(t, logPage.HasMore)
	assert.Equal(t, "eyJ2IjoxLCJ0IjoxNzAwMDAwMDAwMDAwMDAwMDAwLCJpZCI6MTAwfQ", logPage.NextCursor)
	require.Len(t, logPage.Logs, 1)
	assert.Equal(t, "slow tick detected", logPage.Logs[0].Body)

	issues, err := c.ListIssues(ctx, client.IssueQuery{
		Project: "game-server",
		Status:  client.IssueStatusUnresolved,
		Level:   "error",
		Service: "gameserver",
		Search:  "panic",
		Limit:   25,
	})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, "grp-1", issues[0].GroupID)

	detail, err := c.GetIssue(ctx, "grp-1", 5)
	require.NoError(t, err)
	assert.Equal(t, "grp-1", detail.Issue.GroupID)
	assert.Len(t, detail.Events, 1)

	updated, err := c.UpdateIssueStatus(ctx, "grp-1", client.IssueStatusResolved)
	require.NoError(t, err)
	assert.Equal(t, client.IssueStatusResolved, updated.Status)

	evt, err := c.GetEvent(ctx, "evt-1")
	require.NoError(t, err)
	assert.Equal(t, "evt-1", evt.EventID)
	assert.Len(t, evt.Attachments, 1)

	feedback, err := c.QueryFeedback(ctx, client.FeedbackQuery{
		Project: "game-client",
		From:    now.Add(-24 * time.Hour),
		To:      now,
		Search:  "stuck",
		Limit:   10,
	})
	require.NoError(t, err)
	require.Len(t, feedback, 1)
	assert.Equal(t, "Alden", feedback[0].Name)

	txs, err := c.QueryTransactions(ctx, client.TransactionQuery{
		Project:       "game-server",
		Op:            "http.server",
		MinDurationMs: 25.5,
		Limit:         10,
	})
	require.NoError(t, err)
	require.Len(t, txs, 1)

	trace, err := c.GetTrace(ctx, "trace-123")
	require.NoError(t, err)
	assert.Equal(t, "trace-123", trace.TraceID)
	assert.Len(t, trace.Logs, 1)

	sessions, err := c.QuerySessions(ctx, client.SessionQuery{
		Project:     "game-client",
		Release:     "v1.4.2",
		Environment: "prod",
	})
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.InDelta(t, 0.99, sessions[0].CrashFreeRate, 0.0001)

	alerts, err := c.GetAlerts(ctx, 20)
	require.NoError(t, err)
	require.Len(t, alerts.States, 1)
	assert.Equal(t, client.AlertStatusFiring, alerts.States[0].State)
	assert.Len(t, alerts.History, 1)

	require.NoError(t, c.TestAlert(ctx, "tick-overrun"))
}

func TestClientGetAttachment(t *testing.T) {
	t.Parallel()

	rawBinary := []byte{0x4d, 0x44, 0x4d, 0x50, 0x93, 0xa7, 0x00, 0x01, 0xff}
	expectedSum := sha256.Sum256(rawBinary)
	expectedHex := hex.EncodeToString(expectedSum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/events/evt-1/attachments/event.minidump":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Attachment-Type", "event.minidump")
			_, _ = w.Write(rawBinary)
		case "/v1/events/evt-1/attachments/bug_report.json":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Attachment-SHA256", "custom-header-hash")
			_, _ = w.Write([]byte(`{"zone":"town_square"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"attachment not found"}`))
		}
	}))
	defer server.Close()

	c := client.New(server.URL, "tok", client.WithHTTPClient(server.Client()))

	meta, data, err := c.GetAttachment(context.Background(), "evt-1", "event.minidump")
	require.NoError(t, err)
	assert.Equal(t, rawBinary, data)
	assert.Equal(t, "application/octet-stream", meta.ContentType)
	assert.Equal(t, "event.minidump", meta.AttachmentType)
	assert.Equal(t, int64(len(rawBinary)), meta.SizeBytes)
	assert.Equal(t, expectedHex, meta.SHA256)

	meta2, data2, err := c.GetAttachment(context.Background(), "evt-1", "bug_report.json")
	require.NoError(t, err)
	assert.JSONEq(t, `{"zone":"town_square"}`, string(data2))
	assert.Equal(t, "custom-header-hash", meta2.SHA256)

	_, _, err = c.GetAttachment(context.Background(), "evt-1", "missing.bin")
	var apiErr *client.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	assert.Equal(t, "attachment not found", apiErr.Message)
}

func TestClientTailLogsSSE(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/logs/tail", r.URL.Path)
		assert.Equal(t, "Bearer stream-token", r.Header.Get("Authorization"))
		assert.Equal(t, "text/event-stream", r.Header.Get("Accept"))
		assert.Equal(t, "node-1", r.URL.Query().Get("server_id"))
		assert.Equal(t, "warn,error", r.URL.Query().Get("level"))
		assert.Equal(t, []string{"subsystem=combat", "url=https://x?a=b"}, r.URL.Query()["attr"])
		assert.False(t, r.URL.Query().Has("attr.subsystem"))

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !assert.True(t, ok) {
			return
		}

		// Comment / heartbeat line
		_, _ = io.WriteString(w, ": heartbeat\n\n")
		flusher.Flush()

		// First event
		rec1, _ := json.Marshal(client.LogRecord{
			ID:        1,
			Timestamp: now,
			Level:     "warn",
			Body:      "tick budget warning",
			ServerID:  "node-1",
		})
		_, _ = fmt.Fprintf(w, "id: 1\nevent: log\ndata: %s\n\n", rec1)
		flusher.Flush()

		// Multi-line data event
		_, _ = io.WriteString(w, "data: {\"id\":2,\"level\":\"error\",\n")
		_, _ = io.WriteString(w, "data: \"body\":\"connection reset\"}\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	c := client.New(server.URL, "stream-token", client.WithHTTPClient(server.Client()))
	recordsCh, errCh := c.TailLogs(context.Background(), client.LogQuery{
		ServerID:   "node-1",
		Levels:     []string{"warn", "error"},
		Attributes: map[string]string{"subsystem": "combat", "url": "https://x?a=b"},
	})

	var received []client.LogRecord
	for rec := range recordsCh {
		received = append(received, rec)
	}
	for err := range errCh {
		require.NoError(t, err)
	}

	require.Len(t, received, 2)
	assert.Equal(t, "tick budget warning", received[0].Body)
	assert.Equal(t, "warn", received[0].Level)
	assert.Equal(t, "connection reset", received[1].Body)
	assert.Equal(t, "error", received[1].Level)
}

func TestClientTailLogsCancelAndHTTPError(t *testing.T) {
	t.Parallel()

	t.Run("context cancel closes stream cleanly", func(t *testing.T) {
		t.Parallel()
		started := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, ": ready\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			close(started)
			<-r.Context().Done()
		}))
		defer server.Close()

		ctx, cancel := context.WithCancel(context.Background())
		c := client.New(server.URL, "tok", client.WithHTTPClient(server.Client()))
		recordsCh, errCh := c.TailLogs(ctx, client.LogQuery{})

		<-started
		cancel()

		for range recordsCh {
		}
		for err := range errCh {
			require.NoError(t, err)
		}
	})

	t.Run("http 401 returns APIError on errCh", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid bearer token"}`))
		}))
		defer server.Close()

		c := client.New(server.URL, "bad-token", client.WithHTTPClient(server.Client()))
		recordsCh, errCh := c.TailLogs(context.Background(), client.LogQuery{})

		for range recordsCh {
		}
		err := <-errCh
		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
		assert.Equal(t, "invalid bearer token", apiErr.Message)
	})
}

func TestClientErrorHandling(t *testing.T) {
	t.Parallel()

	t.Run("empty base url", func(t *testing.T) {
		t.Parallel()
		c := client.New("", "tok")
		_, err := c.Stats(context.Background())
		require.Error(t, err)
		assert.ErrorContains(t, err, "base URL is required")
	})

	t.Run("json message field and plain text fallback", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/stats":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"sqlite unavailable"}`))
			case "/v1/projects":
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("upstream timeout"))
			case "/v1/alerts":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("{not-json"))
			}
		}))
		defer server.Close()

		c := client.New(server.URL, "tok", client.WithHTTPClient(server.Client()))

		_, err := c.Stats(context.Background())
		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
		assert.Equal(t, "sqlite unavailable", apiErr.Message)
		assert.Contains(t, apiErr.Error(), "sqlite unavailable")

		_, err = c.ListProjects(context.Background())
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
		assert.Equal(t, "upstream timeout", apiErr.Message)

		_, err = c.GetAlerts(context.Background(), 10)
		require.Error(t, err)
		assert.ErrorContains(t, err, "decode response")
	})

	t.Run("rfc7807 problem details with and without errors array, legacy error, and plain text", func(t *testing.T) {
		t.Parallel()

		testCases := []struct {
			name            string
			statusCode      int
			contentType     string
			body            string
			expectedMessage string
			expectInError   []string
		}{
			{
				name:            "rfc7807 detail and title without errors",
				statusCode:      http.StatusNotFound,
				contentType:     "application/problem+json",
				body:            `{"title":"Not Found","status":404,"detail":"issue not found"}`,
				expectedMessage: "issue not found",
				expectInError:   []string{"status 404", "issue not found"},
			},
			{
				name:            "rfc7807 detail with validation errors array",
				statusCode:      http.StatusUnprocessableEntity,
				contentType:     "application/problem+json",
				body:            `{"title":"Unprocessable Entity","status":422,"detail":"validation failed","errors":[{"location":"body.status","message":"expected one of resolved, unresolved, ignored","value":"bogus"},{"location":"query.limit","message":"must be >= 0"}]}`,
				expectedMessage: "validation failed: body.status: expected one of resolved, unresolved, ignored; query.limit: must be >= 0",
				expectInError:   []string{"status 422", "validation failed", "body.status", "query.limit"},
			},
			{
				name:            "rfc7807 detail with message-only error entry",
				statusCode:      http.StatusBadRequest,
				contentType:     "application/problem+json",
				body:            `{"title":"Bad Request","status":400,"detail":"invalid query","errors":[{"message":"missing name parameter"}]}`,
				expectedMessage: "invalid query: missing name parameter",
				expectInError:   []string{"status 400", "invalid query", "missing name parameter"},
			},
			{
				name:            "rfc7807 deduplicates identical detail and single error message",
				statusCode:      http.StatusBadRequest,
				contentType:     "application/problem+json",
				body:            `{"title":"Bad Request","status":400,"detail":"invalid input","errors":[{"message":"invalid input"}]}`,
				expectedMessage: "invalid input",
				expectInError:   []string{"status 400", "invalid input"},
			},
			{
				name:            "rfc7807 errors array without detail",
				statusCode:      http.StatusUnprocessableEntity,
				contentType:     "application/problem+json",
				body:            `{"title":"Unprocessable Entity","status":422,"errors":[{"location":"body.code","message":"is required"}]}`,
				expectedMessage: "body.code: is required",
				expectInError:   []string{"status 422", "body.code: is required"},
			},
			{
				name:            "rfc7807 title fallback when detail and errors absent",
				statusCode:      http.StatusServiceUnavailable,
				contentType:     "application/problem+json",
				body:            `{"title":"Service Unavailable","status":503}`,
				expectedMessage: "Service Unavailable",
				expectInError:   []string{"status 503", "Service Unavailable"},
			},
			{
				name:            "legacy error field",
				statusCode:      http.StatusUnauthorized,
				contentType:     "application/json",
				body:            `{"error":"unauthorized"}`,
				expectedMessage: "unauthorized",
				expectInError:   []string{"status 401", "unauthorized"},
			},
			{
				name:            "plain text fallback",
				statusCode:      http.StatusBadGateway,
				contentType:     "text/plain",
				body:            "  bad gateway from proxy  ",
				expectedMessage: "bad gateway from proxy",
				expectInError:   []string{"status 502", "bad gateway from proxy"},
			},
			{
				name:            "empty body falls back to HTTP status text in Error()",
				statusCode:      http.StatusTooManyRequests,
				contentType:     "text/plain",
				body:            "",
				expectedMessage: "",
				expectInError:   []string{"status 429", "Too Many Requests"},
			},
		}

		for _, testCase := range testCases {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()

				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", testCase.contentType)
					w.WriteHeader(testCase.statusCode)
					_, _ = w.Write([]byte(testCase.body))
				}))
				defer server.Close()

				apiClient := client.New(server.URL, "tok", client.WithHTTPClient(server.Client()))
				_, err := apiClient.Stats(context.Background())

				var apiErr *client.APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, testCase.statusCode, apiErr.StatusCode)
				assert.Equal(t, testCase.expectedMessage, apiErr.Message)
				for _, substr := range testCase.expectInError {
					assert.Contains(t, apiErr.Error(), substr)
				}
			})
		}
	})
}

func TestClientEnrollCreateAndClaim(t *testing.T) {
	t.Parallel()

	const (
		queryToken = "query-secret-token"
		adminToken = "admin-secret-token"
	)
	now := time.Date(2026, 12, 8, 13, 0, 0, 0, time.UTC)

	t.Run("create and claim round trip", func(t *testing.T) {
		t.Parallel()

		mux := http.NewServeMux()
		mux.HandleFunc("POST /v1/enroll", func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			var req client.EnrollRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			assert.Equal(t, "prod", req.Label)

			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(client.EnrollResponse{
				Code:            "minted-single-use-code",
				Label:           req.Label,
				Grants:          client.DefaultDeviceGrants(),
				CreatedAt:       now,
				ExpiresAt:       now.Add(5 * time.Minute),
				ServerURL:       "https://observe.example.com:8443",
				CertFingerprint: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			})
		})

		mux.HandleFunc("POST /v1/enroll/claim", func(w http.ResponseWriter, r *http.Request) {
			assert.Empty(t, r.Header.Get("Authorization"), "claim must not send Authorization header")
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			var req client.EnrollClaimRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			assert.Equal(t, "minted-single-use-code", req.Code)
			assert.Equal(t, "On-Call iPhone", req.DisplayName)

			_ = json.NewEncoder(w).Encode(client.EnrollClaimResponse{
				DeviceID:    "dev_abc123",
				DisplayName: req.DisplayName,
				Token:       "obs_dev_secret",
				Grants:      client.DefaultDeviceGrants(),
				CreatedAt:   now.Add(15 * time.Second),
			})
		})

		srv := httptest.NewServer(mux)
		defer srv.Close()

		ctx := context.Background()
		adminClient := client.New(srv.URL, queryToken, client.WithAdminToken(adminToken), client.WithHTTPClient(srv.Client()))
		enrollResp, err := adminClient.CreateEnrollCode(ctx, "  prod  ")
		require.NoError(t, err)
		assert.Equal(t, "minted-single-use-code", enrollResp.Code)
		assert.Equal(t, "prod", enrollResp.Label)
		assert.Equal(t, client.DefaultDeviceGrants(), enrollResp.Grants)
		assert.True(t, now.Equal(enrollResp.CreatedAt))
		assert.True(t, now.Add(5*time.Minute).Equal(enrollResp.ExpiresAt))
		assert.Equal(t, "https://observe.example.com:8443", enrollResp.ServerURL)
		assert.Equal(t, "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", enrollResp.CertFingerprint)

		// Unauthenticated client (and client carrying tokens) both claim without Authorization header.
		for _, claimClient := range []*client.Client{
			client.New(srv.URL, "", client.WithHTTPClient(srv.Client())),
			adminClient,
		} {
			claimed, claimErr := claimClient.ClaimEnrollCode(ctx, enrollResp.Code, "On-Call iPhone")
			require.NoError(t, claimErr)
			assert.Equal(t, "dev_abc123", claimed.Device.ID)
			assert.Equal(t, "On-Call iPhone", claimed.Device.DisplayName)
			assert.Equal(t, client.DefaultDeviceGrants(), claimed.Device.Grants)
			assert.True(t, now.Add(15*time.Second).Equal(claimed.Device.CreatedAt))
			assert.Equal(t, "obs_dev_secret", claimed.Token)
		}
	})

	t.Run("create enroll code requires local admin token", func(t *testing.T) {
		t.Parallel()

		var requestCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requestCount.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := client.New(srv.URL, queryToken, client.WithHTTPClient(srv.Client()))
		_, err := c.CreateEnrollCode(context.Background(), "prod")
		require.ErrorIs(t, err, client.ErrAdminTokenRequired)
		assert.Equal(t, int32(0), requestCount.Load())
	})

	t.Run("create and claim error propagation", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/enroll":
				if r.Header.Get("Authorization") == "Bearer wrong-admin" {
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"error":"forbidden: admin token required"}`))
					return
				}
				w.WriteHeader(http.StatusNotImplemented)
				_, _ = w.Write([]byte(`{"error":"write path is disabled: configure server.admin_token or server.admin_token_env"}`))
			case "/v1/enroll/claim":
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid or expired enrollment code"}`))
			}
		}))
		defer srv.Close()

		ctx := context.Background()

		disabledClient := client.New(srv.URL, queryToken, client.WithAdminToken(adminToken), client.WithHTTPClient(srv.Client()))
		_, err := disabledClient.CreateEnrollCode(ctx, "")
		var disabledErr *client.WritePathDisabledError
		require.ErrorAs(t, err, &disabledErr)

		forbiddenClient := client.New(srv.URL, queryToken, client.WithAdminToken("wrong-admin"), client.WithHTTPClient(srv.Client()))
		_, err = forbiddenClient.CreateEnrollCode(ctx, "")
		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)

		anonClient := client.New(srv.URL, "", client.WithHTTPClient(srv.Client()))
		_, err = anonClient.ClaimEnrollCode(ctx, "bad-code", "iPhone")
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
		assert.Equal(t, "invalid or expired enrollment code", apiErr.Message)
	})
}

func TestClientPushTokenRegistrationAndClear(t *testing.T) {
	t.Parallel()

	const deviceToken = "obs_dev_client_test_token"

	t.Run("registers and clears push token with device bearer token", func(t *testing.T) {
		t.Parallel()

		var seenRequests []client.DevicePushRequest
		mux := http.NewServeMux()
		mux.HandleFunc("POST /v1/devices/push", func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer "+deviceToken, r.Header.Get("Authorization"))
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

			var payload client.DevicePushRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			seenRequests = append(seenRequests, payload)

			response := client.DevicePushResponse{
				DeviceID:   "dev_test123",
				Registered: payload.PushToken != "",
			}
			if payload.PushToken != "" {
				response.Environment = payload.Environment
				response.Platform = payload.Platform
				if response.Platform == "" {
					response.Platform = client.PushPlatformIOS
				}
			}
			_ = json.NewEncoder(w).Encode(response)
		})

		srv := httptest.NewServer(mux)
		defer srv.Close()

		ctx := context.Background()
		deviceClient := client.New(srv.URL, deviceToken, client.WithHTTPClient(srv.Client()))

		registerResponse, err := deviceClient.RegisterPushToken(ctx, "apns-hex-token", client.PushEnvironmentSandbox)
		require.NoError(t, err)
		assert.Equal(t, "dev_test123", registerResponse.DeviceID)
		assert.True(t, registerResponse.Registered)
		assert.Equal(t, client.PushEnvironmentSandbox, registerResponse.Environment)
		assert.Equal(t, client.PushPlatformIOS, registerResponse.Platform)

		macResponse, err := deviceClient.RegisterPushTokenWithPlatform(ctx, "apns-mac-token", client.PushEnvironmentProduction, client.PushPlatformMacOS)
		require.NoError(t, err)
		assert.Equal(t, "dev_test123", macResponse.DeviceID)
		assert.True(t, macResponse.Registered)
		assert.Equal(t, client.PushEnvironmentProduction, macResponse.Environment)
		assert.Equal(t, client.PushPlatformMacOS, macResponse.Platform)

		assert.True(t, client.IsValidPushPlatform(client.PushPlatformIOS))
		assert.True(t, client.IsValidPushPlatform(client.PushPlatformMacOS))
		assert.False(t, client.IsValidPushPlatform("android"))

		require.NoError(t, deviceClient.ClearPushToken(ctx))

		require.Len(t, seenRequests, 3)
		assert.Equal(t, client.DevicePushRequest{
			PushToken:   "apns-hex-token",
			Environment: client.PushEnvironmentSandbox,
		}, seenRequests[0])
		assert.Equal(t, client.DevicePushRequest{
			PushToken:   "apns-mac-token",
			Environment: client.PushEnvironmentProduction,
			Platform:    client.PushPlatformMacOS,
		}, seenRequests[1])
		assert.Equal(t, client.DevicePushRequest{
			PushToken: "",
		}, seenRequests[2])
	})

	t.Run("rejects blank push token locally without hitting server", func(t *testing.T) {
		t.Parallel()

		var requestCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requestCount.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		deviceClient := client.New(srv.URL, deviceToken, client.WithHTTPClient(srv.Client()))
		for _, blank := range []string{"", "   ", "\t"} {
			_, err := deviceClient.RegisterPushToken(context.Background(), blank, client.PushEnvironmentProduction)
			require.Error(t, err)
			_, err = deviceClient.RegisterPushTokenWithPlatform(context.Background(), blank, client.PushEnvironmentProduction, client.PushPlatformMacOS)
			require.Error(t, err)
		}
		assert.Equal(t, int32(0), requestCount.Load())
	})

	t.Run("propagates 400, 401, 403, and 422 server errors", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Header.Get("Authorization") {
			case "":
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			case "Bearer obs_dev_no_push_grant":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden: missing required device grant"}`))
			default:
				var payload client.DevicePushRequest
				_ = json.NewDecoder(r.Body).Decode(&payload)
				if payload.Platform == client.PushPlatformMacOS {
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte(`{"title":"Unprocessable Entity","status":422,"detail":"no APNs topic is configured for platform \"macos\"","errors":[{"location":"body.platform","message":"no APNs topic is configured for platform \"macos\""}]}`))
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"push environment must be sandbox or production"}`))
			}
		}))
		defer srv.Close()

		ctx := context.Background()

		var apiErr *client.APIError
		_, err := client.New(srv.URL, "", client.WithHTTPClient(srv.Client())).RegisterPushToken(ctx, "apns-tok", client.PushEnvironmentSandbox)
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnauthorized, apiErr.StatusCode)
		assert.Equal(t, "unauthorized", apiErr.Message)

		_, err = client.New(srv.URL, "obs_dev_no_push_grant", client.WithHTTPClient(srv.Client())).RegisterPushToken(ctx, "apns-tok", client.PushEnvironmentSandbox)
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
		assert.Equal(t, "forbidden: missing required device grant", apiErr.Message)

		_, err = client.New(srv.URL, deviceToken, client.WithHTTPClient(srv.Client())).RegisterPushToken(ctx, "apns-tok", "invalid")
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.Equal(t, "push environment must be sandbox or production", apiErr.Message)

		_, err = client.New(srv.URL, deviceToken, client.WithHTTPClient(srv.Client())).RegisterPushTokenWithPlatform(ctx, "apns-tok", client.PushEnvironmentProduction, client.PushPlatformMacOS)
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
		assert.Contains(t, apiErr.Message, "body.platform")
	})
}

func TestClientListAndRevokeDevices(t *testing.T) {
	t.Parallel()

	const (
		queryToken = "query-secret-token"
		adminToken = "admin-secret-token"
	)
	now := time.Date(2026, 12, 8, 13, 30, 0, 0, time.UTC)

	t.Run("list and revoke round trip", func(t *testing.T) {
		t.Parallel()

		lastSeen := now.Add(-5 * time.Minute)
		revokedAt := now.Add(-time.Minute)
		var deletedIDs []string

		mux := http.NewServeMux()
		mux.HandleFunc("GET /v1/devices", func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
			assert.Empty(t, r.URL.RawQuery)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"devices": []map[string]any{
					{
						"id":           "dev_active",
						"display_name": "On-Call iPhone",
						"grants":       client.DefaultDeviceGrants(),
						"created_at":   now.Add(-2 * time.Hour).Format(time.RFC3339Nano),
						"last_seen_at": lastSeen.Format(time.RFC3339Nano),
					},
					{
						"id":           "dev_revoked",
						"display_name": "Old iPad",
						"grants":       nil,
						"created_at":   now.Add(-24 * time.Hour).Format(time.RFC3339Nano),
						"revoked_at":   revokedAt.Format(time.RFC3339Nano),
					},
				},
			})
		})

		mux.HandleFunc("DELETE /v1/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer "+adminToken, r.Header.Get("Authorization"))
			id := r.PathValue("id")
			deletedIDs = append(deletedIDs, id)
			if id == "dev_no_content" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_id": id,
				"revoked":   true,
			})
		})

		srv := httptest.NewServer(mux)
		defer srv.Close()

		ctx := context.Background()
		adminClient := client.New(srv.URL, queryToken, client.WithAdminToken(adminToken), client.WithHTTPClient(srv.Client()))

		devices, err := adminClient.ListDevices(ctx)
		require.NoError(t, err)
		require.Len(t, devices, 2)

		assert.Equal(t, "dev_active", devices[0].ID)
		assert.Equal(t, "On-Call iPhone", devices[0].DisplayName)
		assert.Equal(t, client.DefaultDeviceGrants(), devices[0].Grants)
		require.NotNil(t, devices[0].LastSeenAt)
		assert.True(t, lastSeen.Equal(*devices[0].LastSeenAt))
		assert.Nil(t, devices[0].RevokedAt)

		assert.Equal(t, "dev_revoked", devices[1].ID)
		assert.Equal(t, []string{}, devices[1].Grants)
		assert.Nil(t, devices[1].LastSeenAt)
		require.NotNil(t, devices[1].RevokedAt)
		assert.True(t, revokedAt.Equal(*devices[1].RevokedAt))

		require.NoError(t, adminClient.RevokeDevice(ctx, "  dev_active  "))
		require.NoError(t, adminClient.RevokeDevice(ctx, "dev_no_content"))
		assert.Equal(t, []string{"dev_active", "dev_no_content"}, deletedIDs)
	})

	t.Run("rejects missing admin token or blank id locally without hitting server", func(t *testing.T) {
		t.Parallel()

		var requestCount atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requestCount.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ctx := context.Background()
		noAdmin := client.New(srv.URL, queryToken, client.WithHTTPClient(srv.Client()))
		_, err := noAdmin.ListDevices(ctx)
		require.ErrorIs(t, err, client.ErrAdminTokenRequired)
		err = noAdmin.RevokeDevice(ctx, "dev_123")
		require.ErrorIs(t, err, client.ErrAdminTokenRequired)

		adminClient := client.New(srv.URL, queryToken, client.WithAdminToken(adminToken), client.WithHTTPClient(srv.Client()))
		for _, blank := range []string{"", "   ", "\t"} {
			err = adminClient.RevokeDevice(ctx, blank)
			require.Error(t, err)
		}

		assert.Equal(t, int32(0), requestCount.Load())
	})

	t.Run("propagates 403, 404, and 501 errors", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Header.Get("Authorization") == "Bearer disabled-admin":
				w.WriteHeader(http.StatusNotImplemented)
				_, _ = w.Write([]byte(`{"error":"write path is disabled"}`))
			case r.Header.Get("Authorization") == "Bearer wrong-admin":
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"forbidden: admin token required"}`))
			case r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"device not found"}`))
			}
		}))
		defer srv.Close()

		ctx := context.Background()

		disabledClient := client.New(srv.URL, queryToken, client.WithAdminToken("disabled-admin"), client.WithHTTPClient(srv.Client()))
		_, err := disabledClient.ListDevices(ctx)
		var disabledErr *client.WritePathDisabledError
		require.ErrorAs(t, err, &disabledErr)
		err = disabledClient.RevokeDevice(ctx, "dev_123")
		require.ErrorAs(t, err, &disabledErr)

		wrongClient := client.New(srv.URL, queryToken, client.WithAdminToken("wrong-admin"), client.WithHTTPClient(srv.Client()))
		_, err = wrongClient.ListDevices(ctx)
		var apiErr *client.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)

		validClient := client.New(srv.URL, queryToken, client.WithAdminToken(adminToken), client.WithHTTPClient(srv.Client()))
		err = validClient.RevokeDevice(ctx, "dev_missing")
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
		assert.Equal(t, "device not found", apiErr.Message)
	})
}

func TestClientIgnoresUnknownAdditiveResponseFields(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/issues", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"issues": [{
				"group_id": "grp-1",
				"project_id": "1",
				"status": "unresolved",
				"level": "error",
				"title": "nil pointer dereference",
				"event_count": 4,
				"future_field": "v2",
				"future_nested": {"symbolication_mode": "dwarf", "score": 99}
			}],
			"future_page_cursor": "cursor-v2"
		}`))
	})
	mux.HandleFunc("GET /v1/events/{event_id}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"event_id": "evt-1",
			"group_id": "grp-1",
			"project_id": "1",
			"title": "crash",
			"level": "error",
			"future_symbolication_version": 2,
			"attachments": [{
				"event_id": "evt-1",
				"filename": "crash.dmp",
				"size_bytes": 128,
				"future_attachment_tag": "minidump"
			}]
		}`))
	})
	mux.HandleFunc("GET /v1/alerts", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"states": [{
				"rule_id": "slow-tick",
				"state": "firing",
				"severity": "critical",
				"future_alert_metadata": {"owner": "ops"}
			}],
			"history": [],
			"future_revision": 42
		}`))
	})
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"projects": [{
				"id": "1",
				"slug": "game-server",
				"strip_ip": true,
				"future_retention_policy": "hot"
			}],
			"future_total": 1
		}`))
	})
	mux.HandleFunc("GET /v1/issues/{group_id}/diagnostic-bundle", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"suggested_title": "nil pointer dereference",
			"markdown": "# Diagnostic Bundle",
			"truncated": false,
			"markdown_length": 19,
			"max_markdown_length": 60000,
			"sections": [{
				"id": "summary",
				"title": "Summary",
				"included": true,
				"truncated": false,
				"future_section_hint": "collapsed"
			}],
			"bundle": {
				"schema_version": "1",
				"generated_at": "2026-12-07T12:00:00Z",
				"issue": {
					"group_id": "grp-1",
					"project_id": "1",
					"status": "unresolved",
					"level": "error",
					"title": "nil pointer dereference",
					"future_issue_field": true
				},
				"future_summary_score": 0.98
			},
			"future_bundle_extension": {"notes": ["additive"]}
		}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	apiClient := client.New(srv.URL, "query-token", client.WithHTTPClient(srv.Client()))
	ctx := context.Background()

	issues, err := apiClient.ListIssues(ctx, client.IssueQuery{})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, "grp-1", issues[0].GroupID)

	event, err := apiClient.GetEvent(ctx, "evt-1")
	require.NoError(t, err)
	assert.Equal(t, "evt-1", event.EventID)
	require.Len(t, event.Attachments, 1)
	assert.Equal(t, "crash.dmp", event.Attachments[0].Filename)

	alertsSnapshot, err := apiClient.GetAlerts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, alertsSnapshot.States, 1)
	assert.Equal(t, "slow-tick", alertsSnapshot.States[0].RuleID)

	projects, err := apiClient.ListProjects(ctx)
	require.NoError(t, err)
	require.Len(t, projects, 1)
	assert.Equal(t, "game-server", projects[0].Slug)

	bundle, err := apiClient.GetIssueDiagnosticBundle(ctx, "grp-1", nil)
	require.NoError(t, err)
	assert.Equal(t, "grp-1", bundle.Bundle.Issue.GroupID)
	assert.Equal(t, "nil pointer dereference", bundle.SuggestedTitle)
}

func TestLogPageCursorCompatibility(t *testing.T) {
	t.Parallel()

	t.Run("decodes opaque string, legacy int64, zero, and null cursors", func(t *testing.T) {
		var opaquePage client.LogPage
		require.NoError(t, json.Unmarshal([]byte(`{"logs":[],"next_cursor":"eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6Mn0","has_more":true}`), &opaquePage))
		assert.Equal(t, "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6Mn0", opaquePage.NextCursor)
		assert.True(t, opaquePage.HasMore)

		var legacyPage client.LogPage
		require.NoError(t, json.Unmarshal([]byte(`{"logs":[],"next_cursor":1796743514202888000,"has_more":true}`), &legacyPage))
		assert.Equal(t, "1796743514202888000", legacyPage.NextCursor)
		assert.True(t, legacyPage.HasMore)

		var zeroPage client.LogPage
		require.NoError(t, json.Unmarshal([]byte(`{"logs":[],"next_cursor":0,"has_more":false}`), &zeroPage))
		assert.Empty(t, zeroPage.NextCursor)

		var nullPage client.LogPage
		require.NoError(t, json.Unmarshal([]byte(`{"logs":[],"next_cursor":null,"has_more":false}`), &nullPage))
		assert.Empty(t, nullPage.NextCursor)
	})

	t.Run("rejects negative, fractional, and non-scalar next_cursor", func(t *testing.T) {
		for _, payload := range []string{
			`{"logs":[],"next_cursor":-1,"has_more":true}`,
			`{"logs":[],"next_cursor":12.5,"has_more":true}`,
			`{"logs":[],"next_cursor":true,"has_more":true}`,
			`{"logs":[],"next_cursor":{},"has_more":true}`,
			`{"logs":[],"next_cursor":[],"has_more":true}`,
		} {
			var page client.LogPage
			err := json.Unmarshal([]byte(payload), &page)
			require.Error(t, err, "payload=%s", payload)
		}
	})

	t.Run("paginates against legacy numeric server", func(t *testing.T) {
		var seenCursors []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cursor := r.URL.Query().Get("cursor")
			seenCursors = append(seenCursors, cursor)
			w.Header().Set("Content-Type", "application/json")
			if cursor == "" {
				_, _ = w.Write([]byte(`{"logs":[{"id":2,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","level":"error","severity":17,"body":"first"}],"next_cursor":1796743514202888000,"has_more":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"logs":[{"id":1,"timestamp":"2026-12-08T15:25:13.000000Z","project_id":"1","level":"info","severity":9,"body":"second"}],"has_more":false}`))
		}))
		defer srv.Close()

		apiClient := client.New(srv.URL, "query-token", client.WithHTTPClient(srv.Client()))
		ctx := context.Background()

		page1, err := apiClient.QueryLogs(ctx, client.LogQuery{Limit: 1})
		require.NoError(t, err)
		assert.True(t, page1.HasMore)
		assert.Equal(t, "1796743514202888000", page1.NextCursor)

		page2, err := apiClient.QueryLogs(ctx, client.LogQuery{Limit: 1, Cursor: page1.NextCursor})
		require.NoError(t, err)
		assert.False(t, page2.HasMore)
		assert.Empty(t, page2.NextCursor)
		require.Len(t, page2.Logs, 1)
		assert.Equal(t, "second", page2.Logs[0].Body)
		assert.Equal(t, []string{"", "1796743514202888000"}, seenCursors)
	})
}

func TestListMetricNamesOriginDecoding(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/metrics/names", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"metrics":[` +
			`{"project_id":"1","name":"game.tick.duration_ms","type":"distribution","unit":"millisecond","origin":"ingested","series":2},` +
			`{"project_id":"1","name":"span.duration","type":"distribution","unit":"millisecond","origin":"derived","series":3,"attributes":{"span.op":["http.server"]}},` +
			`{"project_id":"1","name":"legacy.metric","type":"gauge","series":1}` +
			`]}`))
	}))
	defer srv.Close()

	apiClient := client.New(srv.URL, "query-token", client.WithHTTPClient(srv.Client()))
	names, err := apiClient.ListMetricNames(context.Background(), "game-server")
	require.NoError(t, err)
	require.Len(t, names, 3)

	assert.Equal(t, "game.tick.duration_ms", names[0].Name)
	assert.Equal(t, client.MetricOriginIngested, names[0].Origin)

	assert.Equal(t, "span.duration", names[1].Name)
	assert.Equal(t, client.MetricOriginDerived, names[1].Origin)
	assert.Equal(t, []string{"http.server"}, names[1].Attributes["span.op"])

	assert.Equal(t, "legacy.metric", names[2].Name)
	assert.Empty(t, names[2].Origin)
}
