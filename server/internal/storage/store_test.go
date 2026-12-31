// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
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

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
)

func testProjects() []config.ProjectConfig {
	return []config.ProjectConfig{
		{ID: "1", Slug: "game-server", PublicKeys: []string{"key-game"}},
		{ID: "2", Slug: "game-client", PublicKeys: []string{"key-client"}},
	}
}

func fixedClock(ts time.Time) Option {
	return WithClock(func() time.Time { return ts })
}

type mutableTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func newMutableTestClock(initial time.Time) *mutableTestClock {
	return &mutableTestClock{now: initial}
}

func (c *mutableTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *mutableTestClock) Set(ts time.Time) {
	c.mu.Lock()
	c.now = ts
	c.mu.Unlock()
}

func openTestStore(t *testing.T, overrides func(*config.StorageConfig), opts ...Option) *Store {
	t.Helper()
	cfg := config.StorageConfig{
		DataDir:             t.TempDir(),
		RetentionDays:       14,
		MaxSeriesPerProject: 50000,
		FlushInterval:       100 * time.Millisecond,
	}
	if overrides != nil {
		overrides(&cfg)
	}
	store, err := Open(cfg, testProjects(), opts...)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})
	return store
}

func TestMetricsAggregationQuantilesCardinalityAndTop(t *testing.T) {
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.MaxSeriesPerProject = 4
	}, fixedClock(base.Add(time.Hour)))
	ctx := context.Background()

	// Ingest tick durations for three ECS systems across two 10s buckets.
	// Volatile attributes (sentry.sdk.name, trace_id, span_id) MUST NOT multiply series.
	var samples []model.MetricSample
	for index := range 100 {
		ts := base.Add(time.Duration(index%20) * time.Second)
		samples = append(samples,
			model.MetricSample{
				Timestamp:   ts,
				ProjectID:   "game-server", // Resolve via slug.
				Name:        "game.tick.system_ms",
				Type:        model.MetricTypeDistribution,
				Value:       1.0 + float64(index)*0.2, // [1.0, 20.8]
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Release:     "v1.0.0",
				Attributes: map[string]any{
					"system":             "physics",
					"sentry.sdk.name":    fmt.Sprintf("sentry.go.%d", index),
					"sentry.sdk.version": "0.46.2",
					"trace_id":           fmt.Sprintf("trace-%d", index),
					"span_id":            fmt.Sprintf("span-%d", index),
				},
			},
			model.MetricSample{
				Timestamp:   ts,
				ProjectID:   "1",
				Name:        "game.tick.system_ms",
				Type:        model.MetricTypeDistribution,
				Value:       5.0 + float64(index)*0.5, // [5.0, 54.5] (slowest)
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Release:     "v1.0.0",
				Attributes:  map[string]any{"system": "ai"},
			},
			model.MetricSample{
				Timestamp:   ts,
				ProjectID:   "1",
				Name:        "game.tick.system_ms",
				Type:        model.MetricTypeDistribution,
				Value:       0.5 + float64(index)*0.05, // [0.5, 5.45] (fastest)
				Unit:        "millisecond",
				Service:     "gameserver",
				ServerID:    "node-1",
				Environment: "prod",
				Release:     "v1.0.0",
				Attributes:  map[string]any{"system": "network"},
			},
		)
	}

	// Add a counter metric (series #4, hitting MaxSeriesPerProject=4).
	samples = append(samples,
		model.MetricSample{
			Timestamp: base.Add(2 * time.Second),
			ProjectID: "1",
			Name:      "game.chat.messages",
			Type:      model.MetricTypeCounter,
			Value:     15,
			Service:   "gameserver",
			ServerID:  "node-1",
		},
		model.MetricSample{
			Timestamp: base.Add(5 * time.Second),
			ProjectID: "1",
			Name:      "game.chat.messages",
			Type:      model.MetricTypeCounter,
			Value:     45,
			Service:   "gameserver",
			ServerID:  "node-1",
		},
	)

	// Series #5 should be dropped by MaxSeriesPerProject=4.
	samples = append(samples, model.MetricSample{
		Timestamp: base.Add(3 * time.Second),
		ProjectID: "1",
		Name:      "game.high_card.dropped",
		Type:      model.MetricTypeGauge,
		Value:     999,
		Service:   "gameserver",
	})

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics:   samples,
	}))
	require.NoError(t, store.Flush(ctx))

	// Ingest a late sample into the SAME 10s bucket for physics to verify read-merge-upsert of DDSketch!
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp:   base.Add(19 * time.Second),
			ProjectID:   "1",
			Name:        "game.tick.system_ms",
			Type:        model.MetricTypeDistribution,
			Value:       95.0,
			Unit:        "millisecond",
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v1.0.0",
			Attributes:  map[string]any{"system": "physics"},
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	names, err := store.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	require.Len(t, names, 2)
	assert.Equal(t, "game.chat.messages", names[0].Name)
	assert.Equal(t, 1, names[0].Series)
	assert.Equal(t, "game.tick.system_ms", names[1].Name)
	assert.Equal(t, 3, names[1].Series)
	assert.Equal(t, []string{"ai", "network", "physics"}, names[1].Attributes["system"])

	// Top 2 slowest systems by p99.
	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "game-server",
		Name:         "game.tick.system_ms",
		From:         base,
		To:           base.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"p99", "p95", "p90", "p50", "avg", "min", "max", "last", "count"},
		Where:        map[string]string{"server_id": "node-1"},
		GroupBy:      []string{"system"},
		Top:          2,
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 2)
	assert.Equal(t, "ai", res.Series[0].Labels["system"])
	assert.Equal(t, "physics", res.Series[1].Labels["system"])

	// Verify physics includes the late 95.0 sample merged into existing bucket!
	physicsSummary := res.Series[1].Summary
	assert.InDelta(t, 101, physicsSummary["count"], 1e-9)
	assert.InDelta(t, 95.0, physicsSummary["max"], 1e-9)
	assert.InDelta(t, 1.0, physicsSummary["min"], 1e-9)
	assert.InDelta(t, 95.0, physicsSummary["last"], 1e-9)

	// Verify AI quantiles are accurate within 1.5%.
	aiSummary := res.Series[0].Summary
	assert.InDelta(t, 54.5, aiSummary["max"], 1e-9)
	assert.InDelta(t, 29.75, aiSummary["p50"], 1.0)
	assert.InDelta(t, 52.0, aiSummary["p95"], 1.5)
	assert.InDelta(t, 54.0, aiSummary["p99"], 1.5)

	// Verify counter sum & rate.
	counterRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.chat.messages",
		From:         base,
		To:           base.Add(30 * time.Second),
		Step:         10 * time.Second,
		Aggregations: []string{"sum", "rate", "count"},
	})
	require.NoError(t, err)
	require.Len(t, counterRes.Series, 1)
	require.Len(t, counterRes.Series[0].Points, 1)
	assert.InDelta(t, 60.0, counterRes.Series[0].Points[0].Values["sum"], 1e-9)
	assert.InDelta(t, 6.0, counterRes.Series[0].Points[0].Values["rate"], 1e-9)
}

func TestLogsFTS5PaginationAttributesAndPubSub(t *testing.T) {
	base := time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)
	store := openTestStore(t, nil, fixedClock(base.Add(time.Hour)))
	ctx := context.Background()

	subCh, unsubscribe := store.SubscribeLogs()
	defer unsubscribe()

	// Slow subscriber that never reads must not stall ingest.
	_, unsubSlow := store.SubscribeLogs()
	defer unsubSlow()

	logs := []model.LogRecord{
		{
			Timestamp:   base.Add(1 * time.Second),
			ProjectID:   "1",
			Level:       "warn",
			Severity:    13,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v1.0.0",
			TraceID:     "trace-abc",
			Body:        "slow tick detected on server-1 during pathfinding",
			Attributes:  map[string]any{"tick_ms": 62.5, "zone": "town_square"},
		},
		{
			Timestamp:   base.Add(2 * time.Second),
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "prod",
			Release:     "v1.0.0",
			TraceID:     "trace-abc",
			Body:        "slow tick timeout waiting for db-shard:02",
			Attributes:  map[string]any{"tick_ms": 115.0, "zone": "town_square"},
		},
		{
			Timestamp:   base.Add(3 * time.Second),
			ProjectID:   "1",
			Level:       "info",
			Severity:    9,
			Service:     "gameserver",
			ServerID:    "node-2",
			Environment: "prod",
			Release:     "v1.0.0",
			Body:        "player joined lobby",
			Attributes:  map[string]any{"zone": "town"},
		},
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      logs,
	}))
	require.NoError(t, store.Flush(ctx))

	// Pub-sub received all 3 records immediately.
	for range 3 {
		select {
		case rec := <-subCh:
			assert.Equal(t, "1", rec.ProjectID)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for live log pub-sub")
		}
	}

	// FTS5 phrase search + level + attribute filter.
	page1, err := store.QueryLogs(ctx, model.LogQuery{
		Project:    "game-server",
		From:       base,
		To:         base.Add(time.Minute),
		Search:     `"slow tick"`,
		Levels:     []string{"warn", "error"},
		Service:    "gameserver",
		ServerID:   "node-1",
		Attributes: map[string]string{"zone": "town_square"},
		Limit:      1,
	})
	require.NoError(t, err)
	require.Len(t, page1.Logs, 1)
	assert.True(t, page1.HasMore)
	assert.Contains(t, page1.Logs[0].Body, "timeout")
	assert.NotEmpty(t, page1.NextCursor)

	// Cursor second page.
	page2, err := store.QueryLogs(ctx, model.LogQuery{
		Project:    "game-server",
		From:       base,
		To:         base.Add(time.Minute),
		Search:     `"slow tick"`,
		Levels:     []string{"warn", "error"},
		Service:    "gameserver",
		ServerID:   "node-1",
		Attributes: map[string]string{"zone": "town_square"},
		Limit:      5,
		Cursor:     page1.NextCursor,
	})
	require.NoError(t, err)
	require.Len(t, page2.Logs, 1)
	assert.False(t, page2.HasMore)
	assert.Contains(t, page2.Logs[0].Body, "pathfinding")

	// Punctuation-heavy search falls back cleanly to quoted FTS5 terms.
	punctPage, err := store.QueryLogs(ctx, model.LogQuery{
		Search: "db-shard:02",
	})
	require.NoError(t, err)
	require.Len(t, punctPage.Logs, 1)
	assert.Contains(t, punctPage.Logs[0].Body, "db-shard:02")
}

func TestIssuesEventsReopenAndAttachments(t *testing.T) {
	base := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	store := openTestStore(t, nil, fixedClock(base.Add(time.Hour)))
	ctx := context.Background()

	bugPayload := []byte(`{"summary":"crash opening inventory","fps":59}`)
	rawEvent := json.RawMessage(`{"event_id":"evt-1","message":"nil pointer dereference"}`)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		EventID:   "evt-1",
		Events: []model.EventRecord{{
			EventID:        "evt-1",
			GroupID:        "grp-nilptr",
			Timestamp:      base,
			ProjectID:      "2",
			Level:          "error",
			Service:        "client",
			Environment:    "prod",
			Release:        "client@1.2.0",
			Title:          "NullReferenceException: inventory nil",
			Culprit:        "inventory.gd:42",
			ExceptionType:  "NullReferenceException",
			ExceptionValue: "inventory nil",
			TraceID:        "trace-evt-1",
			Tags:           map[string]string{"os": "windows"},
			RawPayload:     rawEvent,
		}},
		Attachments: []model.AttachmentInput{{
			EventID:        "evt-1",
			ProjectID:      "2",
			Timestamp:      base,
			Filename:       "../../evil/bug_report.json",
			ContentType:    "application/json",
			AttachmentType: "event.attachment",
			Data:           bugPayload,
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	issues, err := store.ListIssues(ctx, model.IssueQuery{Project: "game-client", Status: model.IssueStatusUnresolved})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	assert.Equal(t, int64(1), issues[0].EventCount)
	assert.Equal(t, "client@1.2.0", issues[0].LastRelease)

	// Verify event decompression and sanitized attachment retrieval.
	ev, err := store.GetEvent(ctx, "evt-1")
	require.NoError(t, err)
	assert.JSONEq(t, string(rawEvent), string(ev.RawPayload))
	require.Len(t, ev.Attachments, 1)
	assert.Equal(t, "bug_report.json", ev.Attachments[0].Filename)

	attMeta, attBytes, err := store.GetAttachment(ctx, "evt-1", "bug_report.json")
	require.NoError(t, err)
	assert.Equal(t, bugPayload, attBytes)
	expectedHash := sha256.Sum256(bugPayload)
	assert.Equal(t, hex.EncodeToString(expectedHash[:]), attMeta.SHA256)

	// Resolve issue.
	updated, err := store.UpdateIssueStatus(ctx, "grp-nilptr", model.IssueStatusResolved)
	require.NoError(t, err)
	assert.Equal(t, model.IssueStatusResolved, updated.Status)

	// Late event from an OLDER release (1.1.9) must NOT reopen the resolved issue.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		Events: []model.EventRecord{{
			EventID:    "evt-old",
			GroupID:    "grp-nilptr",
			Timestamp:  base.Add(time.Minute),
			ProjectID:  "2",
			Level:      "error",
			Release:    "client@1.1.9",
			Title:      "NullReferenceException: inventory nil",
			RawPayload: json.RawMessage(`{"event_id":"evt-old"}`),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	detail, err := store.GetIssue(ctx, "grp-nilptr", 10)
	require.NoError(t, err)
	assert.Equal(t, model.IssueStatusResolved, detail.Issue.Status)
	assert.Equal(t, int64(2), detail.Issue.EventCount)

	// Event from a NEWER release (1.2.1) MUST reopen the resolved issue to unresolved!
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "2",
		Events: []model.EventRecord{{
			EventID:    "evt-regress",
			GroupID:    "grp-nilptr",
			Timestamp:  base.Add(2 * time.Minute),
			ProjectID:  "2",
			Level:      "error",
			Release:    "client@1.2.1",
			Title:      "NullReferenceException: inventory nil",
			RawPayload: json.RawMessage(`{"event_id":"evt-regress"}`),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	detail, err = store.GetIssue(ctx, "grp-nilptr", 10)
	require.NoError(t, err)
	assert.Equal(t, model.IssueStatusUnresolved, detail.Issue.Status)
	assert.Equal(t, int64(3), detail.Issue.EventCount)
	assert.Equal(t, "evt-regress", detail.Issue.LastEventID)
	assert.Equal(t, "client@1.2.1", detail.Issue.LastRelease)
	assert.Len(t, detail.Events, 3)
}

func TestFeedbackTransactionsTracesSessionsAndMultiDay(t *testing.T) {
	day1 := time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 6, 0, 15, 0, 0, time.UTC)
	store := openTestStore(t, nil, fixedClock(day2.Add(time.Hour)))
	ctx := context.Background()

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Feedback: []model.FeedbackRecord{
			{
				ID:                "fb-1",
				AssociatedEventID: "evt-d1",
				ProjectID:         "2",
				Timestamp:         day1,
				Name:              "Alden",
				Message:           "Stuck behind tavern door",
				Release:           "1.0.0",
				Environment:       "prod",
				Payload:           json.RawMessage(`{"x":12,"y":34}`),
			},
			{
				ID:          "fb-2",
				ProjectID:   "2",
				Timestamp:   day2,
				Name:        "Lyra",
				Message:     "Audio crackle in dungeon",
				Release:     "1.0.0",
				Environment: "prod",
			},
		},
		Transactions: []model.TransactionRecord{
			{
				EventID:    "tx-1",
				TraceID:    "trace-cross-day",
				SpanID:     "span-1",
				Timestamp:  day1,
				ProjectID:  "1",
				Name:       "GET /api/character",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 42.5,
				Service:    "api",
				SpanCount:  4,
				RawPayload: json.RawMessage(`{"spans":[{"op":"db"}]}`),
			},
			{
				EventID:    "tx-2",
				TraceID:    "trace-cross-day",
				SpanID:     "span-2",
				Timestamp:  day2,
				ProjectID:  "1",
				Name:       "tick.dispatch",
				Op:         "game.tick",
				Status:     "ok",
				DurationMs: 12.1,
				Service:    "gameserver",
				ServerID:   "node-1",
				SpanCount:  2,
				RawPayload: json.RawMessage(`{"spans":[]}`),
			},
		},
		Logs: []model.LogRecord{{
			Timestamp: day1.Add(time.Second),
			ProjectID: "1",
			Level:     "info",
			Severity:  9,
			TraceID:   "trace-cross-day",
			Body:      "loaded character inventory",
		}},
		Events: []model.EventRecord{{
			EventID:    "evt-trace",
			GroupID:    "grp-trace",
			Timestamp:  day2.Add(time.Second),
			ProjectID:  "1",
			Level:      "error",
			TraceID:    "trace-cross-day",
			Title:      "dispatch failed",
			RawPayload: json.RawMessage(`{"err":"boom"}`),
		}},
		Sessions: []model.SessionUpdate{
			{ProjectID: "2", Timestamp: day1, Release: "1.0.0", Environment: "prod", Status: "ok"},
			{ProjectID: "2", Timestamp: day1.Add(time.Minute), Release: "1.0.0", Environment: "prod", Status: "exited"},
			{ProjectID: "2", Timestamp: day1.Add(2 * time.Minute), Release: "1.0.0", Environment: "prod", Status: "errored"},
			{ProjectID: "2", Timestamp: day1.Add(3 * time.Minute), Release: "1.0.0", Environment: "prod", Status: "crashed"},
			{ProjectID: "2", Timestamp: day2, Release: "1.0.0", Environment: "prod", Status: "ok"},
		},
		ClientReports: []model.ClientReportDiscard{
			{ProjectID: "2", Reason: "sample_rate", Category: "transaction", Quantity: 2},
			{ProjectID: "1", Reason: "queue_overflow", Category: "error", Quantity: 3},
			{ProjectID: "2", Reason: "sample_rate", Category: "span", Quantity: 1},
			{ProjectID: "1", Reason: "queue_overflow", Category: "error", Quantity: 1},
		},
		UnknownItems: 2,
	}))
	require.NoError(t, store.Flush(ctx))

	feedbacks, err := store.QueryFeedback(ctx, model.FeedbackQuery{
		Project: "game-client",
		From:    day1.Add(-time.Hour),
		To:      day2.Add(time.Hour),
	})
	require.NoError(t, err)
	require.Len(t, feedbacks, 2)
	assert.Equal(t, "fb-2", feedbacks[0].ID)

	txs, err := store.QueryTransactions(ctx, model.TransactionQuery{
		Project:       "game-server",
		From:          day1.Add(-time.Hour),
		To:            day2.Add(time.Hour),
		MinDurationMs: 20,
	})
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "tx-1", txs[0].EventID)
	assert.JSONEq(t, `{"spans":[{"op":"db"}]}`, string(txs[0].RawPayload))

	trace, err := store.GetTrace(ctx, "trace-cross-day")
	require.NoError(t, err)
	assert.Len(t, trace.Transactions, 2)
	assert.Len(t, trace.Logs, 1)
	assert.Len(t, trace.Events, 1)

	missingTrace, err := store.GetTrace(ctx, "00000000000000000000000000000000")
	require.ErrorIs(t, err, ErrNotFound)
	assert.Nil(t, missingTrace)

	sessions, err := store.QuerySessions(ctx, model.SessionQuery{
		Project: "game-client",
		From:    day1.Add(-time.Hour),
		To:      day2.Add(time.Hour),
	})
	require.NoError(t, err)
	require.Len(t, sessions, 2)
	assert.Equal(t, int64(4), sessions[0].Total)
	assert.Equal(t, int64(2), sessions[0].OK)
	assert.Equal(t, int64(1), sessions[0].Errored)
	assert.Equal(t, int64(1), sessions[0].Crashed)
	assert.InDelta(t, 0.75, sessions[0].CrashFreeRate, 1e-9)
	assert.InDelta(t, 1.0, sessions[1].CrashFreeRate, 1e-9)

	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(7), stats.SDKDiscardedEvents)
	expectedDiscards := []model.SDKDiscardCount{
		{ProjectID: "1", Reason: "queue_overflow", Category: "error", Quantity: 4},
		{ProjectID: "2", Reason: "sample_rate", Category: "span", Quantity: 1},
		{ProjectID: "2", Reason: "sample_rate", Category: "transaction", Quantity: 2},
	}
	assert.Equal(t, expectedDiscards, stats.SDKDiscards)
	var breakdownSum int64
	for _, discard := range stats.SDKDiscards {
		breakdownSum += discard.Quantity
	}
	assert.Equal(t, stats.SDKDiscardedEvents, breakdownSum)
	assert.Equal(t, int64(2), stats.UnknownItems)
	assert.Len(t, stats.Partitions, 2)
}

func TestMaintenanceSealArchiveRetentionAndOfflineOpenArchive(t *testing.T) {
	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	mockS3 := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case http.MethodPut:
			objects[req.URL.Path] = body
			writer.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[req.URL.Path]
			if !ok {
				http.Error(writer, "not found", http.StatusNotFound)
				return
			}
			writer.WriteHeader(http.StatusOK)
			_, _ = writer.Write(data)
		default:
			http.Error(writer, "bad method", http.StatusMethodNotAllowed)
		}
	}))
	defer mockS3.Close()

	s3Archiver, err := archive.NewS3Archiver(config.ArchiveConfig{
		Enabled:   true,
		Endpoint:  mockS3.URL,
		Region:    "us-ord-1",
		Bucket:    "observe-test",
		Prefix:    "prod",
		AccessKey: "ak",
		SecretKey: "sk",
	})
	require.NoError(t, err)

	oldDay := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)    // Older than 7 days -> pruned after archive.
	recentPast := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC) // Sealed + archived, kept locally.
	today := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)      // Active day -> not sealed.
	clock := newMutableTestClock(oldDay.Add(time.Hour))
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.RetentionDays = 7
		cfg.Archive.RequireBeforeDelete = true
	}, WithClock(clock.Now))
	ctx := context.Background()

	for _, ts := range []time.Time{oldDay, recentPast, today} {
		clock.Set(ts.Add(time.Hour))
		var metrics []model.MetricSample
		for sec := range 120 {
			metrics = append(metrics, model.MetricSample{
				Timestamp: ts.Add(time.Duration(sec) * time.Second),
				ProjectID: "1",
				Name:      "game.tick.duration_ms",
				Type:      model.MetricTypeDistribution,
				Value:     10.0 + float64(sec%30),
				Unit:      "millisecond",
				Service:   "gameserver",
				ServerID:  "node-1",
			})
		}
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			Metrics:   metrics,
			Logs: []model.LogRecord{{
				Timestamp: ts.Add(time.Second),
				ProjectID: "1",
				Level:     "warn",
				Severity:  13,
				Service:   "gameserver",
				ServerID:  "node-1",
				Body:      "disconnect timeout on " + ts.Format(dayLayout),
			}},
			Attachments: []model.AttachmentInput{{
				EventID:   "evt-" + ts.Format(dayLayout),
				ProjectID: "1",
				Timestamp: ts,
				Filename:  "telemetry.json",
				Data:      []byte(`{"day":"` + ts.Format(dayLayout) + `"}`),
			}},
		}))
		require.NoError(t, store.Flush(ctx))
	}
	clock.Set(today)

	// First run maintenance WITHOUT archiver: RequireBeforeDelete=true must preserve oldDay on disk,
	// while still sealing oldDay and recentPast!
	require.NoError(t, store.RunMaintenance(ctx, today, nil))
	_, err = os.Stat(store.partitionPath("2026-11-15"))
	require.NoError(t, err, "oldDay must not be deleted before archival when RequireBeforeDelete is true")

	// Verify metric_buckets_1m was populated on recentPast and -wal removed.
	_, err = os.Stat(store.partitionPath("2026-12-05") + "-wal")
	assert.True(t, os.IsNotExist(err))
	var count1m int
	require.NoError(t, store.withReadPartition("2026-12-05", func(db *sql.DB) error {
		return db.QueryRow(`SELECT COUNT(*) FROM metric_buckets_1m`).Scan(&count1m)
	}))
	assert.Equal(t, 2, count1m)

	// Querying > 6h spans sealed (1m) and active (10s fallback) days cleanly!
	multiDayMetrics, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.tick.duration_ms",
		From:         recentPast.Add(-time.Hour),
		To:           today.Add(time.Hour),
		Step:         time.Minute,
		Aggregations: []string{"p95", "count"},
	})
	require.NoError(t, err)
	require.Len(t, multiDayMetrics.Series, 1)
	assert.InDelta(t, 240, multiDayMetrics.Series[0].Summary["count"], 1e-9)

	// Now run maintenance WITH archiver: uploads sealed days and prunes oldDay!
	require.NoError(t, store.RunMaintenance(ctx, today, s3Archiver))

	_, err = os.Stat(store.partitionPath("2026-11-15"))
	assert.True(t, os.IsNotExist(err), "oldDay partition should be pruned after successful upload")
	_, err = os.Stat(store.attachmentsDirForDay("2026-11-15"))
	assert.True(t, os.IsNotExist(err), "oldDay attachments should be pruned after successful upload")

	_, err = os.Stat(store.partitionPath("2026-12-05"))
	require.NoError(t, err, "recentPast should still be retained locally")

	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	for _, part := range stats.Partitions {
		if part.Day == "2026-12-05" {
			assert.True(t, part.Sealed)
			assert.True(t, part.Archived)
		}
		if part.Day == "2026-12-07" {
			assert.False(t, part.Sealed)
			assert.False(t, part.Archived)
		}
	}

	// Download the pruned 2026-11-15.db.zst from S3 and open it offline with OpenArchive!
	offlinePath := filepath.Join(t.TempDir(), "2026-11-15.db.zst")
	require.NoError(t, s3Archiver.DownloadPartition(ctx, "2026-11-15", offlinePath))

	archiveStore, err := OpenArchive(offlinePath)
	require.NoError(t, err)
	tempFile := archiveStore.tempCleanup
	assert.NotEmpty(t, tempFile)

	// FTS5 log query on offline .db.zst archive.
	archiveLogs, err := archiveStore.QueryLogs(ctx, model.LogQuery{Search: "disconnect"})
	require.NoError(t, err)
	require.Len(t, archiveLogs.Logs, 1)
	assert.Contains(t, archiveLogs.Logs[0].Body, "2026-11-15")

	// Offline metric query on .db.zst archive (using snapshotted metric_series!).
	archiveNames, err := archiveStore.ListMetricNames(ctx, "1")
	require.NoError(t, err)
	require.Len(t, archiveNames, 1)
	assert.Equal(t, "game.tick.duration_ms", archiveNames[0].Name)

	archiveMetrics, err := archiveStore.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.tick.duration_ms",
		From:         oldDay.Add(-time.Minute),
		To:           oldDay.Add(5 * time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"p99", "count"},
	})
	require.NoError(t, err)
	require.Len(t, archiveMetrics.Series, 1)
	assert.InDelta(t, 120, archiveMetrics.Series[0].Summary["count"], 1e-9)
	assert.InDelta(t, 39.0, archiveMetrics.Series[0].Summary["p99"], 1.5)

	// Archive store rejects writes cleanly.
	require.ErrorIs(t, archiveStore.Ingest(ctx, &model.DecodedEnvelope{ProjectID: "1"}), ErrReadOnly)

	// Closing archive cleans up temp decompressed DB file.
	require.NoError(t, archiveStore.Close())
	_, err = os.Stat(tempFile)
	assert.True(t, os.IsNotExist(err))
}

func TestAlertStorePersistence(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	store := openTestStore(t, nil, fixedClock(now.Add(time.Hour)))
	ctx := context.Background()

	val1 := 52.4
	val2 := 18.2

	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:       "slow-tick-p99",
		GroupKey:     "server_id=node-1",
		State:        model.AlertStatusFiring,
		Severity:     "critical",
		Since:        now.Add(-2 * time.Minute),
		LastEval:     now,
		LastNotified: now,
		LastValue:    &val1,
		LastMessage:  "p99=52.4ms > 45ms",
	}))
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:      "slow-tick-p99",
		GroupKey:    "server_id=node-2",
		State:       model.AlertStatusOK,
		Severity:    "critical",
		Since:       now,
		LastEval:    now,
		LastValue:   &val2,
		LastMessage: "ok",
	}))

	// Update existing (rule_id, group_key) state.
	val3 := 60.1
	require.NoError(t, store.SaveAlertState(ctx, model.AlertState{
		RuleID:       "slow-tick-p99",
		GroupKey:     "server_id=node-1",
		State:        model.AlertStatusFiring,
		Severity:     "critical",
		Since:        now.Add(-2 * time.Minute),
		LastEval:     now.Add(time.Minute),
		LastNotified: now,
		LastValue:    &val3,
		LastMessage:  "p99=60.1ms > 45ms",
	}))

	require.NoError(t, store.AppendAlertTransition(ctx, model.AlertTransition{
		RuleID:       "slow-tick-p99",
		GroupKey:     "server_id=node-1",
		TransitionAt: now,
		FromState:    model.AlertStatusPending,
		ToState:      model.AlertStatusFiring,
		Value:        &val1,
		Summary:      "Tick p99 exceeded 45ms on node-1",
		Notified:     true,
	}))

	snapshot, err := store.GetAlerts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, snapshot.States, 2)
	assert.Equal(t, "server_id=node-1", snapshot.States[0].GroupKey)
	require.NotNil(t, snapshot.States[0].LastValue)
	assert.InDelta(t, 60.1, *snapshot.States[0].LastValue, 1e-9)

	require.Len(t, snapshot.History, 1)
	assert.Equal(t, model.AlertStatusPending, snapshot.History[0].FromState)
	assert.Equal(t, model.AlertStatusFiring, snapshot.History[0].ToState)
	assert.True(t, snapshot.History[0].Notified)
}

func TestConcurrentIngestAndQueriesRace(t *testing.T) {
	base := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	store := openTestStore(t, func(cfg *config.StorageConfig) {
		cfg.FlushInterval = 20 * time.Millisecond
	}, fixedClock(base.Add(time.Hour)))
	ctx := context.Background()

	subCh, unsub := store.SubscribeLogs()
	defer unsub()

	var wg sync.WaitGroup
	// Concurrent ingest workers.
	for worker := range 4 {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for idx := range 50 {
				ts := base.Add(time.Duration(idx) * time.Second)
				_ = store.Ingest(ctx, &model.DecodedEnvelope{
					ProjectID: "1",
					Metrics: []model.MetricSample{{
						Timestamp: ts,
						ProjectID: "1",
						Name:      "game.tick.duration_ms",
						Type:      model.MetricTypeDistribution,
						Value:     float64(5 + (workerID+idx)%40),
						Service:   "gameserver",
						ServerID:  fmt.Sprintf("srv-%d", workerID),
					}},
					Logs: []model.LogRecord{{
						Timestamp: ts,
						ProjectID: "1",
						Level:     "info",
						Severity:  9,
						Service:   "gameserver",
						Body:      fmt.Sprintf("worker %d tick %d", workerID, idx),
					}},
				})
			}
		}(worker)
	}

	// Concurrent readers.
	stopReaders := make(chan struct{})
	var readerWG sync.WaitGroup
	readerWG.Add(2)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-stopReaders:
				return
			default:
				_, _ = store.QueryMetrics(ctx, model.MetricQuery{
					Project:      "1",
					Name:         "game.tick.duration_ms",
					From:         base,
					To:           base.Add(2 * time.Minute),
					Aggregations: []string{"p95", "count"},
					GroupBy:      []string{"server_id"},
				})
				_, _ = store.Stats(ctx)
			}
		}
	}()
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-stopReaders:
				return
			case <-subCh:
			default:
				_, _ = store.QueryLogs(ctx, model.LogQuery{Project: "1", Search: "worker", Limit: 10})
			}
		}
	}()

	wg.Wait()
	require.NoError(t, store.Flush(ctx))
	close(stopReaders)
	readerWG.Wait()

	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         "game.tick.duration_ms",
		From:         base,
		To:           base.Add(2 * time.Minute),
		Aggregations: []string{"count"},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 200, res.Series[0].Summary["count"], 1e-9)
}

func TestGracefulCloseFlushesPendingMetricsAndLogs(t *testing.T) {
	dataDir := t.TempDir()
	cfg := config.StorageConfig{
		DataDir:       dataDir,
		FlushInterval: 10 * time.Second, // Long interval so only Close() triggers flush!
	}
	base := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	store, err := Open(cfg, testProjects(), fixedClock(base.Add(time.Hour)))
	require.NoError(t, err)
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Metrics: []model.MetricSample{{
			Timestamp: base,
			ProjectID: "1",
			Name:      "game.players",
			Type:      model.MetricTypeGauge,
			Value:     42,
		}},
		Logs: []model.LogRecord{{
			Timestamp: base,
			ProjectID: "1",
			Level:     "info",
			Body:      "flushed on graceful close",
		}},
	}))
	// Close without explicit Flush().
	require.NoError(t, store.Close())

	// Re-open and verify both metric and log were persisted cleanly.
	reopened, err := Open(cfg, testProjects())
	require.NoError(t, err)
	defer func() { require.NoError(t, reopened.Close()) }()

	logs, err := reopened.QueryLogs(context.Background(), model.LogQuery{Search: "graceful"})
	require.NoError(t, err)
	require.Len(t, logs.Logs, 1)

	metrics, err := reopened.QueryMetrics(context.Background(), model.MetricQuery{
		Project:      "1",
		Name:         "game.players",
		From:         base.Add(-time.Minute),
		To:           base.Add(time.Minute),
		Aggregations: []string{"last"},
	})
	require.NoError(t, err)
	require.Len(t, metrics.Series, 1)
	assert.InDelta(t, 42, metrics.Series[0].Summary["last"], 1e-9)
}

func TestStoreSDKDiscardCardinalityBounded(t *testing.T) {
	store := openTestStore(t, nil)
	ctx := context.Background()
	project := testProjects()[0]

	const (
		totalPairs = 10000
		batchSize  = 250
	)
	for offset := 0; offset < totalPairs; offset += batchSize {
		var payload strings.Builder
		payload.WriteString(`{"discarded_events":[`)
		for index := range batchSize {
			if index > 0 {
				payload.WriteByte(',')
			}
			pairID := offset + index
			fmt.Fprintf(&payload, `{"reason":"junk-reason-%d","category":"junk-category-%d","quantity":1}`, pairID, pairID)
		}
		payload.WriteString(`]}`)
		body := payload.String()

		var envelope bytes.Buffer
		envelope.WriteString(`{"event_id":"a0b1c2d3e4f506172839405162738495"}` + "\n")
		fmt.Fprintf(&envelope, `{"type":"client_report","length":%d}`+"\n", len(body))
		envelope.WriteString(body)
		envelope.WriteByte('\n')

		decoded, err := protocol.DecodeEnvelope(
			project,
			envelope.Bytes(),
			"identity",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			protocol.DefaultEnvelopeLimits(),
		)
		require.NoError(t, err)
		require.NoError(t, store.Ingest(ctx, decoded))
	}
	require.NoError(t, store.Flush(ctx))

	stats, err := store.Stats(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(totalPairs), stats.SDKDiscardedEvents)
	assert.Equal(t, []model.SDKDiscardCount{
		{
			ProjectID: project.ID,
			Reason:    "other",
			Category:  "other",
			Quantity:  totalPairs,
		},
	}, stats.SDKDiscards)
}
