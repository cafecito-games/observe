// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func openDiagnosticTestStore(t *testing.T) *storage.Store {
	t.Helper()
	store, err := storage.Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "uzir"},
	}, storage.WithClock(func() time.Time {
		return time.Date(2026, 7, 5, 18, 0, 0, 0, time.UTC)
	}))
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, store.Close())
	})
	return store
}

func TestBuildFullBundleFromStorage(t *testing.T) {
	t.Parallel()

	store := openDiagnosticTestStore(t)
	ctx := context.Background()

	baseTime := time.Date(2026, 7, 1, 14, 25, 0, 0, time.UTC)
	traceID := "abcdef0123456789abcdef0123456789"
	groupID := "grp-world-panic"

	primaryRawPayload, err := json.Marshal(map[string]any{
		"event_id":    "evt-latest",
		"level":       "error",
		"transaction": "POST /api/v1/zone/transfer",
		"culprit":     "world/transfer.go in TransferEntity",
		"exception": map[string]any{
			"values": []map[string]any{
				{
					"type":      "ZoneTransferError",
					"value":     "failed request to https://secretuser:topsecret@db.internal/zone?token=leak123",
					"mechanism": map[string]any{"type": "generic"},
					"stacktrace": map[string]any{
						"frames": []map[string]any{
							{
								"module":   "net/http",
								"filename": "net/http/server.go",
								"function": "HandlerFunc.ServeHTTP",
								"lineno":   2171,
								"in_app":   false,
							},
							{
								"module":       "world",
								"filename":     "world/transfer.go",
								"abs_path":     "/srv/uzir/world/transfer.go",
								"function":     "TransferEntity",
								"lineno":       142,
								"colno":        18,
								"in_app":       true,
								"pre_context":  []string{"\tentity := zone.Lookup(id)"},
								"context_line": "\treturn entity.MoveTo(dest)",
								"post_context": []string{"}"},
							},
						},
					},
				},
			},
		},
		"breadcrumbs": map[string]any{
			"values": []map[string]any{
				{
					"timestamp": baseTime.Add(-3 * time.Second).Format(time.RFC3339),
					"type":      "http",
					"category":  "http.client",
					"level":     "info",
					"message":   "GET https://api.internal/player?api_key=supersecretkey",
					"data": map[string]any{
						"status_code": 200,
						"auth_token":  "ghp_1234567890abcdefghij1234567890abcd",
					},
				},
			},
		},
		"request": map[string]any{
			"method":       "POST",
			"url":          "https://world.example.com/api/v1/zone/transfer?token=should_be_scrubbed&zone=north",
			"query_string": "token=should_be_scrubbed&zone=north",
			"headers": [][]any{
				{"Authorization", "Bearer super-secret-jwt-token-value"},
				{"Cookie", "session=abc123def456"},
				{"X-API-Key", "api-key-999999"},
				{"Content-Type", "application/json"},
			},
		},
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"span_id":  "span-root-1",
			},
			"runtime": map[string]any{
				"name":    "go",
				"version": "go1.26.0",
			},
			"os": map[string]any{
				"name":    "linux",
				"version": "6.8",
			},
		},
		"extra": map[string]any{
			"zone_id":     "north-7",
			"token_count": 42,
			"db_password": "plain-db-password",
		},
	})
	require.NoError(t, err)

	txRawPayload, err := json.Marshal(map[string]any{
		"event_id":        "tx-1",
		"transaction":     "POST /api/v1/zone/transfer",
		"start_timestamp": float64(baseTime.Add(-250*time.Millisecond).UnixNano()) / 1e9,
		"timestamp":       float64(baseTime.UnixNano()) / 1e9,
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"span_id":  "span-root-1",
				"op":       "http.server",
				"status":   "internal_error",
			},
		},
		"spans": []map[string]any{
			{
				"span_id":         "span-db-1",
				"parent_span_id":  "span-root-1",
				"op":              "db.query",
				"description":     "SELECT entity FROM zones",
				"status":          "ok",
				"start_timestamp": float64(baseTime.Add(-200*time.Millisecond).UnixNano()) / 1e9,
				"timestamp":       float64(baseTime.Add(-150*time.Millisecond).UnixNano()) / 1e9,
				"data": map[string]any{
					"db.system": "sqlite",
				},
			},
			{
				"span_id":         "span-handoff-2",
				"parent_span_id":  "span-db-1",
				"op":              "rpc.client",
				"description":     "handoff.Transfer",
				"status":          "internal_error",
				"start_timestamp": float64(baseTime.Add(-120*time.Millisecond).UnixNano()) / 1e9,
				"timestamp":       float64(baseTime.Add(-10*time.Millisecond).UnixNano()) / 1e9,
				"data": map[string]any{
					"peer.service":  "shard-east",
					"authorization": "Bearer nested-span-secret",
				},
			},
		},
	})
	require.NoError(t, err)

	envelope := &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    baseTime,
		Events: []model.EventRecord{
			{
				EventID:        "evt-earlier",
				GroupID:        groupID,
				Timestamp:      baseTime.Add(-2 * time.Hour),
				ProjectID:      "1",
				Level:          "error",
				Service:        "world-server",
				ServerID:       "prod-us-02",
				Environment:    "staging",
				Release:        "uzir@1.4.0",
				Title:          "ZoneTransferError: earlier timeout",
				Culprit:        "world/transfer.go in TransferEntity",
				ExceptionType:  "ZoneTransferError",
				ExceptionValue: "earlier timeout",
				Tags:           map[string]string{"region": "us-east"},
				RawPayload:     json.RawMessage(`{"event_id":"evt-earlier"}`),
			},
			{
				EventID:        "evt-latest",
				GroupID:        groupID,
				Timestamp:      baseTime,
				ProjectID:      "1",
				Level:          "error",
				Service:        "world-server",
				ServerID:       "prod-us-01",
				Environment:    "production",
				Release:        "uzir@1.4.1",
				Title:          "ZoneTransferError: failed request to https://secretuser:topsecret@db.internal/zone",
				Culprit:        "world/transfer.go in TransferEntity",
				ExceptionType:  "ZoneTransferError",
				ExceptionValue: "failed request to https://secretuser:topsecret@db.internal/zone",
				TraceID:        traceID,
				Tags: map[string]string{
					"service":    "world-server",
					"region":     "us-west",
					"sentry_dsn": "https://deadbeef@observe.example.com/1",
				},
				RawPayload: primaryRawPayload,
			},
		},
		Transactions: []model.TransactionRecord{
			{
				EventID:     "tx-1",
				TraceID:     traceID,
				SpanID:      "span-root-1",
				Timestamp:   baseTime,
				ProjectID:   "1",
				Name:        "POST /api/v1/zone/transfer",
				Op:          "http.server",
				Status:      "internal_error",
				DurationMs:  250.0,
				Service:     "world-server",
				ServerID:    "prod-us-01",
				Environment: "production",
				Release:     "uzir@1.4.1",
				SpanCount:   2,
				RawPayload:  txRawPayload,
			},
		},
		Logs: []model.LogRecord{
			{
				Timestamp:   baseTime.Add(-20 * time.Second),
				ProjectID:   "1",
				Level:       "warn",
				Severity:    13,
				Service:     "world-server",
				ServerID:    "prod-us-01",
				Environment: "production",
				Release:     "uzir@1.4.1",
				Body:        "retrying handoff with Authorization: Bearer log-secret-value-1234",
				Attributes: map[string]any{
					"attempt":    2,
					"api_key":    "secret-attr-key",
					"max_tokens": 512,
				},
			},
			{
				Timestamp:   baseTime.Add(-50 * time.Millisecond),
				ProjectID:   "1",
				Level:       "error",
				Severity:    17,
				Service:     "world-server",
				ServerID:    "prod-us-01",
				Environment: "production",
				Release:     "uzir@1.4.1",
				TraceID:     traceID,
				SpanID:      "span-handoff-2",
				Body:        `shard-east returned status 500 headers={"Cookie":"sid=json-log-cookie","X-API-Key":"json-log-apikey"} token github_pat_11ABCDEFGH1234567890_secret`,
			},
		},
		Feedback: []model.FeedbackRecord{
			{
				ID:                "fb-1",
				AssociatedEventID: "evt-latest",
				ProjectID:         "1",
				Timestamp:         baseTime.Add(5 * time.Second),
				Name:              "PlayerOne",
				Message:           "Disconnected when crossing bridge",
				Release:           "uzir@1.4.1",
				Environment:       "production",
				Payload:           json.RawMessage(`{"message":"Disconnected when crossing bridge"}`),
			},
		},
		Attachments: []model.AttachmentInput{
			{
				EventID:        "evt-latest",
				ProjectID:      "1",
				Timestamp:      baseTime,
				Filename:       "zone-state.log",
				ContentType:    "text/plain",
				AttachmentType: "event.attachment",
				Data:           []byte("tick=9941\nCookie: sid=secret-cookie-999\n{\"X-API-Key\":\"json-att-apikey\"}\n```fence-test```\n"),
			},
			{
				EventID:        "evt-latest",
				ProjectID:      "1",
				Timestamp:      baseTime,
				Filename:       "crash.dmp",
				ContentType:    "application/octet-stream",
				AttachmentType: "event.minidump",
				Data:           []byte{0x00, 0x01, 0x02, 0xff, 0xfe},
			},
		},
		Sessions: []model.SessionUpdate{
			{ProjectID: "1", Timestamp: baseTime, Release: "uzir@1.4.1", Environment: "production", Status: "ok"},
			{ProjectID: "1", Timestamp: baseTime, Release: "uzir@1.4.1", Environment: "production", Status: "ok"},
			{ProjectID: "1", Timestamp: baseTime, Release: "uzir@1.4.1", Environment: "production", Status: "ok"},
			{ProjectID: "1", Timestamp: baseTime, Release: "uzir@1.4.1", Environment: "production", Status: "crashed"},
		},
	}

	require.NoError(t, store.Ingest(ctx, envelope))
	require.NoError(t, store.Flush(ctx))

	fixedClock := func() time.Time { return baseTime.Add(time.Minute) }
	options := Options{
		EventLimit:      20,
		AdditionalNotes: "Triaged by @ops during deploy; saw token ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456",
		Now:             fixedClock,
	}

	bundle, err := Build(ctx, store, groupID, options)
	require.NoError(t, err)
	require.NotNil(t, bundle)

	// Determinism check: identical output across repeated invocations.
	secondBundle, err := Build(ctx, store, groupID, options)
	require.NoError(t, err)
	assert.Equal(t, bundle.SuggestedTitle, secondBundle.SuggestedTitle)
	assert.Equal(t, bundle.Markdown, secondBundle.Markdown)
	assert.Equal(t, bundle.Sections, secondBundle.Sections)

	// Verify title, budget, and project slug.
	assert.True(t, strings.HasPrefix(bundle.SuggestedTitle, "[world-server] "))
	assert.LessOrEqual(t, utf8.RuneCountInString(bundle.SuggestedTitle), MaxGitHubTitleLength)
	assert.False(t, bundle.Truncated)
	assert.Equal(t, len(bundle.Markdown), bundle.MarkdownLength)
	assert.Equal(t, DefaultMaxMarkdownLength, bundle.MaxMarkdownLength)
	assert.Equal(t, "uzir", bundle.Bundle.ProjectSlug)

	// Verify affected dimensions & 24h hourly buckets.
	assert.Equal(t, []string{"prod-us-01", "prod-us-02"}, bundle.Bundle.AffectedServers)
	assert.Equal(t, []string{"production", "staging"}, bundle.Bundle.AffectedEnvironments)
	assert.Equal(t, []string{"uzir@1.4.0", "uzir@1.4.1"}, bundle.Bundle.AffectedReleases)
	assert.Len(t, bundle.Bundle.HourlyCounts24h, 2)

	// Verify stack frames reversed (innermost in_app frame first) with source context lines.
	require.NotNil(t, bundle.Bundle.PrimaryEvent)
	require.Len(t, bundle.Bundle.PrimaryEvent.Exceptions, 1)
	frames := bundle.Bundle.PrimaryEvent.Exceptions[0].Frames
	require.Len(t, frames, 2)
	assert.True(t, frames[0].InApp)
	assert.Equal(t, "TransferEntity", frames[0].Function)
	assert.Equal(t, 142, frames[0].LineNumber)
	assert.Equal(t, 18, frames[0].ColumnNumber)
	assert.Equal(t, "return entity.MoveTo(dest)", strings.TrimSpace(frames[0].ContextLine))
	assert.False(t, frames[1].InApp)

	// Verify trace waterfall and error spans.
	require.NotNil(t, bundle.Bundle.Trace)
	require.NotNil(t, bundle.Bundle.Trace.RootTransaction)
	assert.Equal(t, "POST /api/v1/zone/transfer", bundle.Bundle.Trace.RootTransaction.Name)
	require.Len(t, bundle.Bundle.Trace.ErrorSpans, 1)
	assert.Equal(t, "span-handoff-2", bundle.Bundle.Trace.ErrorSpans[0].SpanID)
	assert.Equal(t, 2, bundle.Bundle.Trace.ErrorSpans[0].Depth)

	// Verify correlated logs (both trace and surrounding, chronological).
	require.Len(t, bundle.Bundle.CorrelatedLogs, 2)
	assert.Equal(t, "surrounding", bundle.Bundle.CorrelatedLogs[0].Source)
	assert.Equal(t, "trace", bundle.Bundle.CorrelatedLogs[1].Source)

	// Verify feedback, attachments, and release health.
	require.Len(t, bundle.Bundle.Feedback, 1)
	assert.Equal(t, "Disconnected when crossing bridge", bundle.Bundle.Feedback[0].Message)
	require.Len(t, bundle.Bundle.Attachments, 2)
	assert.Contains(t, bundle.Bundle.Attachments[0].TextExcerpt, "tick=9941")
	assert.Empty(t, bundle.Bundle.Attachments[1].TextExcerpt)
	require.NotNil(t, bundle.Bundle.ReleaseHealth)
	assert.Equal(t, int64(4), bundle.Bundle.ReleaseHealth.TotalSessions)
	assert.InDelta(t, 0.75, bundle.Bundle.ReleaseHealth.CrashFreeRate, 0.001)

	// Verify secret & PII scrubbing across all outputs (Markdown + structured JSON).
	serializedJSON, err := json.Marshal(bundle)
	require.NoError(t, err)
	combinedOutput := bundle.Markdown + "\n" + string(serializedJSON)
	for _, leaked := range []string{
		"secretuser:topsecret",
		"leak123",
		"supersecretkey",
		"ghp_1234567890abcdefghij1234567890abcd",
		"should_be_scrubbed",
		"super-secret-jwt-token-value",
		"abc123def456",
		"api-key-999999",
		"plain-db-password",
		"deadbeef@observe.example.com",
		"nested-span-secret",
		"log-secret-value-1234",
		"secret-attr-key",
		"json-log-cookie",
		"json-log-apikey",
		"json-att-apikey",
		"github_pat_11ABCDEFGH1234567890_secret",
		"secret-cookie-999",
		"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ123456",
	} {
		assert.NotContains(t, combinedOutput, leaked, "secret %q must be scrubbed from output", leaked)
	}
	assert.Greater(t, bundle.Bundle.RedactionsApplied, 10)
	// Non-sensitive counters must NOT be redacted.
	assert.Equal(t, json.Number("42"), bundle.Bundle.PrimaryEvent.Extra["token_count"])
	assert.EqualValues(t, 512, bundle.Bundle.CorrelatedLogs[0].Attributes["max_tokens"])

	// Verify fenced code block escaped triple-backtick inside attachment excerpt safely.
	assert.Contains(t, bundle.Markdown, "````text")

	// Verify real observe CLI follow-up commands.
	assert.Contains(t, bundle.Bundle.FollowUpCommands, "observe issues get grp-world-panic")
	assert.Contains(t, bundle.Bundle.FollowUpCommands, "observe traces get "+traceID)
	assert.Contains(t, bundle.Bundle.FollowUpCommands, "observe logs query --trace "+traceID)
	assert.Contains(t, bundle.Bundle.FollowUpCommands, "observe events attachment -- evt-latest zone-state.log")
	assert.Contains(t, bundle.Bundle.FollowUpCommands, "observe sessions list --project uzir --release uzir@1.4.1")
}

func TestBuildNotFoundAndOptions(t *testing.T) {
	t.Parallel()

	store := openDiagnosticTestStore(t)
	ctx := context.Background()

	_, err := Build(ctx, store, "missing-group", Options{})
	require.ErrorIs(t, err, storage.ErrNotFound)

	now := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	traceID := "fedcba9876543210fedcba9876543210"
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-opt-1",
			GroupID:        "grp-opt",
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "api",
			Title:          "timeout error",
			ExceptionType:  "TimeoutError",
			ExceptionValue: "deadline exceeded",
			TraceID:        traceID,
			RawPayload:     json.RawMessage(`{"event_id":"evt-opt-1"}`),
		}},
		Transactions: []model.TransactionRecord{{
			EventID:    "tx-opt-1",
			TraceID:    traceID,
			SpanID:     "span-opt-root",
			Timestamp:  now,
			ProjectID:  "1",
			Name:       "GET /timeout",
			Op:         "http.server",
			Status:     "deadline_exceeded",
			DurationMs: 120.0,
			Service:    "api",
		}},
		Logs: []model.LogRecord{{
			Timestamp: now.Add(-5 * time.Second),
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Service:   "api",
			TraceID:   traceID,
			Body:      "upstream timed out",
		}},
		Attachments: []model.AttachmentInput{{
			EventID:     "evt-opt-1",
			ProjectID:   "1",
			Timestamp:   now,
			Filename:    "dump.txt",
			ContentType: "text/plain",
			Data:        []byte("hello dump"),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	includeFalse := false
	bundle, err := Build(ctx, store, "grp-opt", Options{
		IncludeLogs:        &includeFalse,
		IncludeAttachments: &includeFalse,
	})
	require.NoError(t, err)
	assert.Empty(t, bundle.Bundle.CorrelatedLogs)
	assert.Empty(t, bundle.Bundle.Attachments)
	require.NotNil(t, bundle.Bundle.Trace)
	assert.Equal(t, 0, bundle.Bundle.Trace.TraceLogCount)
	assert.Len(t, bundle.Bundle.Trace.Transactions, 1)
	assert.NotContains(t, bundle.Markdown, "## Correlated Logs")
	assert.NotContains(t, bundle.Markdown, "## Attachments")
	assert.Contains(t, bundle.Markdown, "## Correlated Trace")
}

func TestBudgetTruncationPriorityAndUTF8Safety(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 3, 8, 0, 0, 0, time.UTC)

	// Create a rich summary with huge lower-priority sections (logs, breadcrumbs, attachments, extra).
	hugeLogs := make([]model.DiagnosticLogEntry, 0, 60)
	for index := range 60 {
		hugeLogs = append(hugeLogs, model.DiagnosticLogEntry{
			Timestamp: now.Add(time.Duration(index) * time.Second),
			Level:     "error",
			Service:   "worker",
			Source:    "surrounding",
			Body:      fmt.Sprintf("log-line-%03d %s", index, strings.Repeat("verbose-payload-data-", 40)),
		})
	}
	hugeBreadcrumbs := make([]model.DiagnosticBreadcrumb, 0, 25)
	for index := range 25 {
		hugeBreadcrumbs = append(hugeBreadcrumbs, model.DiagnosticBreadcrumb{
			Timestamp: now.Format(time.RFC3339),
			Category:  "http",
			Level:     "info",
			Message:   fmt.Sprintf("crumb-%02d %s", index, strings.Repeat("breadcrumb-detail-", 30)),
		})
	}

	summary := model.DiagnosticBundleSummary{
		GeneratedAt:      now,
		ProjectSlug:      "uzir",
		EventSampleCount: 5,
		Issue: model.IssueGroup{
			GroupID:    "grp-large",
			ProjectID:  "1",
			Status:     model.IssueStatusUnresolved,
			Level:      "error",
			Title:      "CriticalPanic: nil pointer dereference in tick loop",
			Service:    "worker",
			FirstSeen:  now.Add(-time.Hour),
			LastSeen:   now,
			EventCount: 99,
		},
		PrimaryEvent: &model.DiagnosticEventSummary{
			EventID:   "evt-big",
			Timestamp: now,
			Level:     "error",
			Title:     "CriticalPanic: nil pointer dereference in tick loop",
			Exceptions: []model.DiagnosticException{{
				Type:  "CriticalPanic",
				Value: "nil pointer dereference in tick loop",
				Frames: []model.DiagnosticStackFrame{{
					Filename:    "worker/tick.go",
					Function:    "ProcessTick",
					LineNumber:  77,
					InApp:       true,
					ContextLine: "state.Current.Advance()",
				}},
			}},
			Breadcrumbs: hugeBreadcrumbs,
			Extra: map[string]any{
				"giant_blob": strings.Repeat("x", 20000),
			},
		},
		CorrelatedLogs: hugeLogs,
		Attachments: []model.DiagnosticAttachmentEntry{{
			EventID:     "evt-big",
			Filename:    "huge.log",
			ContentType: "text/plain",
			SizeBytes:   4096,
			SHA256:      "0123456789abcdef",
			TextExcerpt: strings.Repeat("attachment-text-line\n", 180),
		}},
		FollowUpCommands: []string{"observe issues get grp-large"},
	}

	markdown, truncated, sections := renderMarkdown(summary, DefaultMaxMarkdownLength)
	assert.True(t, truncated)
	assert.LessOrEqual(t, len(markdown), DefaultMaxMarkdownLength)
	assert.True(t, utf8.ValidString(markdown))
	assert.Contains(t, markdown, "truncated to stay within")
	// High-priority primary exception and stack frame MUST be preserved.
	assert.Contains(t, markdown, "CriticalPanic")
	assert.Contains(t, markdown, "worker/tick.go:77")
	assert.Contains(t, markdown, "observe issues get grp-large")

	// Verify lowest-priority sections were truncated/omitted before exception.
	sectionByKey := make(map[string]model.DiagnosticBundleSection, len(sections))
	for _, sec := range sections {
		sectionByKey[sec.Key] = sec
	}
	assert.True(t, sectionByKey["summary"].Included)
	assert.True(t, sectionByKey["exception"].Included)
	assert.False(t, sectionByKey["exception"].Truncated)

	// Tight budget with multi-byte UTF-8 characters must stay strictly bounded and valid UTF-8.
	summary.AdditionalNotes = strings.Repeat("🔥日本語テスト", 200)
	tightMarkdown, tightTruncated, _ := renderMarkdown(summary, 500)
	assert.True(t, tightTruncated)
	assert.LessOrEqual(t, len(tightMarkdown), 500)
	assert.True(t, utf8.ValidString(tightMarkdown))

	// Lower-priority sections without compact variants (json_summary, recent_events) must be omitted
	// BEFORE the priority-2 exception stack trace is compacted.
	largeFrames := make([]model.DiagnosticStackFrame, 0, 20)
	for index := range 20 {
		largeFrames = append(largeFrames, model.DiagnosticStackFrame{
			Filename:    fmt.Sprintf("world/frame_%02d.go", index),
			Function:    fmt.Sprintf("Step%02d", index),
			LineNumber:  100 + index,
			InApp:       index < 12,
			PreContext:  []string{"// pre context " + strings.Repeat("p", 80)},
			ContextLine: "panicLine() // " + strings.Repeat("c", 80),
			PostContext: []string{"// post context " + strings.Repeat("q", 80)},
		})
	}
	recentEvents := make([]model.DiagnosticEventBrief, 0, 10)
	for index := range 10 {
		recentEvents = append(recentEvents, model.DiagnosticEventBrief{
			EventID:   fmt.Sprintf("evt-recent-%02d", index),
			Timestamp: now.Add(-time.Duration(index) * time.Minute),
			Level:     "error",
			ServerID:  "srv-01",
			Title:     "CriticalPanic",
		})
	}
	prioritySummary := model.DiagnosticBundleSummary{
		GeneratedAt:      now,
		ProjectSlug:      "uzir",
		EventSampleCount: 10,
		Issue:            summary.Issue,
		PrimaryEvent: &model.DiagnosticEventSummary{
			EventID:   "evt-priority",
			Timestamp: now,
			Level:     "error",
			Title:     "CriticalPanic",
			Exceptions: []model.DiagnosticException{{
				Type:   "CriticalPanic",
				Value:  "stack overflow",
				Frames: largeFrames,
			}},
		},
		RecentEvents:     recentEvents,
		FollowUpCommands: []string{"observe issues get grp-large"},
	}
	fullDoc, fullTrunc, _ := renderMarkdown(prioritySummary, 100000)
	require.False(t, fullTrunc)

	// Set budget tight enough to force omitting json_summary + recent_events, while still fitting the full exception.
	budget := len(fullDoc) - 800
	trimmedDoc, trimmed, trimmedSections := renderMarkdown(prioritySummary, budget)
	assert.True(t, trimmed)
	assert.LessOrEqual(t, len(trimmedDoc), budget)
	trimmedByKey := make(map[string]model.DiagnosticBundleSection, len(trimmedSections))
	for _, sec := range trimmedSections {
		trimmedByKey[sec.Key] = sec
	}
	assert.False(t, trimmedByKey["json_summary"].Included, "priority-8 json_summary must be omitted before compacting priority-2 exception")
	assert.True(t, trimmedByKey["exception"].Included)
	assert.False(t, trimmedByKey["exception"].Truncated, "priority-2 exception must remain uncompacted when omitting lower-priority sections suffices")
	assert.Contains(t, trimmedDoc, "Full stack trace (20 frames, innermost first)")
}

func TestSuggestedTitleFormatting(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "[api] panic: nil pointer", buildSuggestedTitle(model.IssueGroup{
		Service: "api",
		Title:   "panic:\n\tnil   pointer",
	}))

	// Do not duplicate existing [service] prefix.
	assert.Equal(t, "[api] already prefixed", buildSuggestedTitle(model.IssueGroup{
		Service: "api",
		Title:   "[api] already prefixed",
	}))

	// Bound title to GitHub's 256-character ceiling.
	longTitle := buildSuggestedTitle(model.IssueGroup{
		Service: "world-server",
		Title:   strings.Repeat("a", 400),
	})
	assert.LessOrEqual(t, utf8.RuneCountInString(longTitle), MaxGitHubTitleLength)
	assert.True(t, strings.HasSuffix(longTitle, "..."))
}

func TestScrubberPatterns(t *testing.T) {
	t.Parallel()

	activeScrubber := &scrubber{}
	input := strings.Join([]string{
		"Authorization: Bearer abcdef1234567890",
		"Authorization: ApiKey opaqueCredential123456",
		"Authorization: rawOpaqueSecret987654",
		"Authorization: AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20261208/us-east-1/s3/aws4_request, SignedHeaders=host;x-amz-date, Signature=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		`Authorization: Digest username="Mufasa", realm="testrealm", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", response="6629fae49393a05397450978507c4ef1"`,
		"Basic dXNlcjpwYXNzMTIzNDU=",
		"Cookie: session=xyz; csrf=123",
		"X-Sentry-Auth: Sentry sentry_version=7, sentry_key=deadbeef1234",
		`request headers={"Cookie":"sid=prod-secret-123","Set-Cookie":"s=cookie-val","X-API-Key":"api-secret-999","X-Auth-Token":"auth-tok-888","X-Observe-Token":"obs-tok-777","Authorization":"Token raw-tok-666","safe":"ok"}`,
		`array headers={"Cookie":["sid=arr-secret-1","csrf=arr-secret-2"],"X-API-Key":["arr-key-3"]}`,
		`dict headers={'Cookie': 'sid=py-secret-4', 'X-API-Key': 'py-key-5', 'safe': 'kept'}`,
		"token=opaqueCredential123456 secret=opaqueSecret789012 token_count=42",
		"token=gho_1234567890abcdefghij1234567890abcd",
		"jwt=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"dsn=https://secretkey@observe.example.com/1?password=mysecret&safe=1",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----",
	}, "\n")

	scrubbed := activeScrubber.scrubString(input)
	for _, secret := range []string{
		"abcdef1234567890",
		"opaqueCredential123456",
		"rawOpaqueSecret987654",
		"AKIAIOSFODNN7EXAMPLE",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"dcd98b7102dd2f0e8b11d0f600bfb0c093",
		"6629fae49393a05397450978507c4ef1",
		"opaqueSecret789012",
		"dXNlcjpwYXNzMTIzNDU=",
		"session=xyz",
		"deadbeef1234",
		"sid=prod-secret-123",
		"s=cookie-val",
		"api-secret-999",
		"auth-tok-888",
		"obs-tok-777",
		"raw-tok-666",
		"sid=arr-secret-1",
		"csrf=arr-secret-2",
		"arr-key-3",
		"sid=py-secret-4",
		"py-key-5",
		"gho_1234567890abcdefghij1234567890abcd",
		"eyJhbGciOiJIUzI1NiJ9",
		"secretkey@observe",
		"mysecret",
		"MIIEowIBAAKCAQEA",
	} {
		assert.NotContains(t, scrubbed, secret)
	}
	assert.Contains(t, scrubbed, "Authorization: [REDACTED]")
	assert.Contains(t, scrubbed, "token_count=42")
	assert.Contains(t, scrubbed, "safe=1")
	assert.Contains(t, scrubbed, `"safe":"ok"`)
	assert.Contains(t, scrubbed, `'safe': 'kept'`)
	assert.GreaterOrEqual(t, activeScrubber.redactions, 18)
}

func TestAttachmentFilenameScrubbingAndFollowUpOmission(t *testing.T) {
	t.Parallel()

	store := openDiagnosticTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 4, 9, 0, 0, 0, time.UTC)

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-att-secret",
			GroupID:        "grp-att-secret",
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "api",
			Title:          "AttachmentError",
			ExceptionType:  "AttachmentError",
			ExceptionValue: "crash with sensitive filename",
			RawPayload:     json.RawMessage(`{"event_id":"evt-att-secret"}`),
		}},
		Attachments: []model.AttachmentInput{{
			EventID:     "evt-att-secret",
			ProjectID:   "1",
			Timestamp:   now,
			Filename:    "api_key=prod-live-123.log",
			ContentType: "text/plain",
			Data:        []byte("safe crash log line"),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	bundle, err := Build(ctx, store, "grp-att-secret", Options{})
	require.NoError(t, err)
	require.Len(t, bundle.Bundle.Attachments, 1)

	// Storage lookup still reads the excerpt using the original filename, while exported metadata is scrubbed.
	assert.Equal(t, "safe crash log line", bundle.Bundle.Attachments[0].TextExcerpt)
	assert.NotContains(t, bundle.Bundle.Attachments[0].Filename, "prod-live-123")
	assert.Contains(t, bundle.Bundle.Attachments[0].Filename, "[REDACTED]")
	assert.NotContains(t, bundle.Markdown, "prod-live-123")

	for _, command := range bundle.Bundle.FollowUpCommands {
		assert.NotContains(t, command, "observe events attachment")
		assert.NotContains(t, command, "prod-live-123")
	}

	// Scrubbing that expands short secrets must still enforce the 4 KiB excerpt bound.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-att-expand",
			GroupID:        "grp-att-expand",
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "api",
			Title:          "ExpandError",
			ExceptionType:  "ExpandError",
			ExceptionValue: "expanded redactions",
			RawPayload:     json.RawMessage(`{"event_id":"evt-att-expand"}`),
		}},
		Attachments: []model.AttachmentInput{{
			EventID:     "evt-att-expand",
			ProjectID:   "1",
			Timestamp:   now,
			Filename:    "secrets.log",
			ContentType: "text/plain",
			Data:        []byte(strings.Repeat("pwd=x ", 650)),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	expandedBundle, err := Build(ctx, store, "grp-att-expand", Options{})
	require.NoError(t, err)
	require.Len(t, expandedBundle.Bundle.Attachments, 1)
	assert.LessOrEqual(t, len(expandedBundle.Bundle.Attachments[0].TextExcerpt), MaxAttachmentExcerptBytes)
	assert.True(t, expandedBundle.Bundle.Attachments[0].ExcerptTruncated)
	assert.True(t, utf8.ValidString(expandedBundle.Bundle.Attachments[0].TextExcerpt))
	assert.NotContains(t, expandedBundle.Bundle.Attachments[0].TextExcerpt, "pwd=x")

	// Leading-hyphen attachment filenames must be guarded with `--` so Cobra does not parse them as flags.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-att-dash",
			GroupID:        "grp-att-dash",
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "api",
			Title:          "DashAttachmentError",
			ExceptionType:  "DashAttachmentError",
			ExceptionValue: "leading hyphen filename",
			RawPayload:     json.RawMessage(`{"event_id":"evt-att-dash"}`),
		}},
		Attachments: []model.AttachmentInput{{
			EventID:     "evt-att-dash",
			ProjectID:   "1",
			Timestamp:   now,
			Filename:    "--help",
			ContentType: "text/plain",
			Data:        []byte("not help"),
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	dashBundle, err := Build(ctx, store, "grp-att-dash", Options{})
	require.NoError(t, err)
	assert.Contains(t, dashBundle.Bundle.FollowUpCommands, "observe events attachment -- evt-att-dash --help")
}

func TestMetadataFieldScrubbing(t *testing.T) {
	t.Parallel()

	store := openDiagnosticTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 5, 10, 0, 0, 0, time.UTC)
	traceID := "99998888777766665555444433332222"

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-meta-secret",
			GroupID:        "grp-meta-secret",
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "Authorization: Bearer svc-secret-12345678",
			ServerID:       "host-token=srv-secret-87654321",
			Environment:    "prod-secret=env-secret-11112222",
			Release:        "rel-api_key=rel-secret-33334444",
			Title:          "MetadataLeakError",
			ExceptionType:  "MetadataLeakError",
			ExceptionValue: "boom",
			TraceID:        traceID,
			Tags: map[string]string{
				"Authorization: Bearer ghp_TAGKEYSECRET1234567890123456": "present",
			},
			RawPayload: json.RawMessage(`{
				"event_id": "evt-meta-secret",
				"request": {
					"method": "GET",
					"url": "https://app.example.com/callback?next=https%3A%2F%2Fdownstream.example%2F%3Ftoken%3Dopaque-encoded-cred-9876&safe=1",
					"query_string": "next=https%3A%2F%2Fdownstream.example%2F%3Ftoken%3Dopaque-encoded-cred-9876&safe=1"
				},
				"contexts": {
					"Authorization: Bearer ctxkey-secret-4444": {"field": "ok"}
				},
				"extra": {
					"accessToken": "opaque-camel-credential-1234",
					"stripeApiKey": "opaque-stripe-camel-5678",
					"maxTokens": 256,
					"token=extrakey-secret-5555": "val"
				}
			}`),
		}},
		Transactions: []model.TransactionRecord{{
			EventID:    "tx-meta-1",
			TraceID:    traceID,
			SpanID:     "span-meta-root",
			Timestamp:  now,
			ProjectID:  "1",
			Name:       "GET /meta",
			Op:         "op-token=txop-secret-5555",
			Status:     "status-secret=txst-secret-6666",
			DurationMs: 12.0,
			Service:    "Authorization: Bearer txsvc-secret-7777",
			ServerID:   "token=txsrv-secret-8888",
		}},
		Logs: []model.LogRecord{{
			Timestamp: now.Add(-time.Second),
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Service:   "Authorization: Bearer logsvc-secret-9999",
			ServerID:  "secret=logsrv-secret-0000",
			TraceID:   traceID,
			Body:      "log body",
		}},
		Feedback: []model.FeedbackRecord{{
			ID:                "fb-meta-1",
			AssociatedEventID: "evt-meta-secret",
			ProjectID:         "1",
			Timestamp:         now,
			Name:              "Player",
			Message:           "help",
			Release:           "token=fbrel-secret-1212",
			Environment:       "secret=fbenv-secret-3434",
			Payload:           json.RawMessage(`{}`),
		}},
		Sessions: []model.SessionUpdate{{
			ProjectID:   "1",
			Timestamp:   now,
			Release:     "rel-api_key=rel-secret-33334444",
			Environment: "prod-secret=env-secret-11112222",
			Status:      "crashed",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	bundle, err := Build(ctx, store, "grp-meta-secret", Options{})
	require.NoError(t, err)

	encodedJSON, err := json.Marshal(bundle)
	require.NoError(t, err)
	combined := bundle.SuggestedTitle + "\n" + bundle.Markdown + "\n" + string(encodedJSON)

	for _, leaked := range []string{
		"svc-secret-12345678",
		"srv-secret-87654321",
		"env-secret-11112222",
		"rel-secret-33334444",
		"txop-secret-5555",
		"txst-secret-6666",
		"txsvc-secret-7777",
		"txsrv-secret-8888",
		"logsvc-secret-9999",
		"logsrv-secret-0000",
		"fbrel-secret-1212",
		"fbenv-secret-3434",
		"ghp_TAGKEYSECRET1234567890123456",
		"ctxkey-secret-4444",
		"extrakey-secret-5555",
		"opaque-camel-credential-1234",
		"opaque-stripe-camel-5678",
		"opaque-encoded-cred-9876",
	} {
		assert.NotContains(t, combined, leaked, "metadata secret %q must be redacted everywhere", leaked)
	}
	// Benign camelCase counter keys must remain intact.
	require.NotNil(t, bundle.Bundle.PrimaryEvent)
	assert.Equal(t, json.Number("256"), bundle.Bundle.PrimaryEvent.Extra["maxTokens"])
	// Follow-up commands must not include redacted --service, --server, or --release flags.
	for _, command := range bundle.Bundle.FollowUpCommands {
		assert.NotContains(t, command, "--service")
		assert.NotContains(t, command, "--server")
		assert.NotContains(t, command, "observe sessions list")
		assert.NotContains(t, command, "[REDACTED]")
	}
}

type missingTraceDataSource struct {
	DataSource
}

func (s missingTraceDataSource) GetTrace(_ context.Context, _ string) (*model.TraceBundle, error) {
	return nil, storage.ErrNotFound
}

func TestBuildHandlesTraceNotFoundGracefully(t *testing.T) {
	t.Parallel()

	store := openDiagnosticTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	traceID := "deadbeefdeadbeefdeadbeefdeadbeef"

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Events: []model.EventRecord{{
			EventID:        "evt-missing-trace",
			GroupID:        "grp-missing-trace",
			Timestamp:      now,
			ProjectID:      "1",
			Level:          "error",
			Service:        "api",
			Title:          "transient failure",
			ExceptionType:  "RuntimeError",
			ExceptionValue: "upstream gone",
			TraceID:        traceID,
			RawPayload:     json.RawMessage(`{"event_id":"evt-missing-trace"}`),
		}},
		Logs: []model.LogRecord{{
			Timestamp: now.Add(-10 * time.Second),
			ProjectID: "1",
			Level:     "error",
			Severity:  17,
			Service:   "api",
			Body:      "surrounding error log",
		}},
	}))
	require.NoError(t, store.Flush(ctx))

	bundle, err := Build(ctx, missingTraceDataSource{DataSource: store}, "grp-missing-trace", Options{})
	require.NoError(t, err)
	assert.Nil(t, bundle.Bundle.Trace)
	require.Len(t, bundle.Bundle.CorrelatedLogs, 1)
	assert.Equal(t, "surrounding error log", bundle.Bundle.CorrelatedLogs[0].Body)
	for _, command := range bundle.Bundle.FollowUpCommands {
		assert.NotContains(t, command, "observe traces get")
		assert.NotContains(t, command, "--trace "+traceID)
	}
}
