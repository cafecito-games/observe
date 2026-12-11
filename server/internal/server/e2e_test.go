// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/getsentry/sentry-go/attribute"
	sentryzap "github.com/getsentry/sentry-go/zap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func TestEndToEndFullStack(t *testing.T) {
	t.Parallel()

	const (
		gameKey    = "11111111111111111111111111111111"
		clientKey  = "22222222222222222222222222222222"
		websiteKey = "33333333333333333333333333333333"
		queryToken = "e2e-super-secret-token"
	)

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{
			{
				ID:         "1",
				Slug:       "game-server",
				PublicKeys: []string{gameKey},
			},
			{
				ID:         "2",
				Slug:       "game-client",
				PublicKeys: []string{clientKey},
			},
			{
				ID:             "3",
				Slug:           "web-app",
				PublicKeys:     []string{websiteKey},
				AllowedOrigins: []string{"https://example.com", "https://www.example.com"},
			},
		},
		Alerts: config.AlertsConfig{
			EvalInterval: time.Hour, // Manual EvaluateOnce in test for determinism.
			Notifier: config.NotifierConfig{
				Type: "noop",
			},
			Rules: []config.AlertRuleEntry{
				{
					ID:             "slow-tick-p99",
					Type:           "metric_threshold",
					Severity:       "critical",
					Project:        "game-server",
					Metric:         "game.tick.duration_ms",
					Agg:            "p99",
					Window:         5 * time.Minute,
					Where:          map[string]string{"service": "gameserver"},
					GroupBy:        []string{"server_id"},
					Op:             ">",
					Threshold:      40,
					For:            0,
					RepeatInterval: time.Hour,
					NotifyResolved: true,
				},
			},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	notifier := &recordingNotifier{}
	evaluator := alerts.NewEvaluator(cfg.Alerts, store, store, alerts.NewSingleNotifierRegistry(notifier))

	srv, err := New(cfg, store, WithEvaluator(evaluator))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))

	queryURL := "http://" + srv.QueryAddr()
	ingestBase := "http://" + srv.IngestAddr()
	apiClient := client.New(queryURL, queryToken)
	httpClient := &http.Client{Timeout: 10 * time.Second}

	ctx := context.Background()

	// 1. Health & Ready
	require.NoError(t, apiClient.Health(ctx))
	require.NoError(t, apiClient.Ready(ctx))

	// 2. Start live SSE TailLogs BEFORE sending telemetry so we receive live logs as they arrive!
	tailCtx, cancelTail := context.WithTimeout(ctx, 10*time.Second)
	defer cancelTail()
	tailRecords, tailErrs := apiClient.TailLogs(tailCtx, client.LogQuery{
		Project:  "game-server",
		Service:  "gameserver",
		ServerID: "node-1",
		Levels:   []string{"warn", "error"},
	})

	// Give SSE subscription a moment to establish cleanly.
	time.Sleep(50 * time.Millisecond)

	// 3. Producer 1: REAL github.com/getsentry/sentry-go v0.46.2 telemetry against live Observe Ingest URL!
	gameDSN := fmt.Sprintf("http://%s@%s/1", gameKey, srv.IngestAddr())
	sentryClient, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:              gameDSN,
		Environment:      "production",
		Release:          "game-server@1.4.2",
		ServerName:       "node-1-node",
		EnableLogs:       true,
		EnableTracing:    true,
		TracesSampleRate: 1.0,
		Tags: map[string]string{
			"service":   "gameserver",
			"server_id": "node-1",
		},
	})
	require.NoError(t, err)

	scope := sentry.NewScope()
	scope.SetTag("service", "gameserver")
	scope.SetTag("server_id", "node-1")
	scope.SetUser(sentry.User{
		ID:        "player-42",
		Username:  "Aria",
		IPAddress: "203.0.113.77",
	})
	hub := sentry.NewHub(sentryClient, scope)
	sentryCtx := sentry.SetHubOnContext(ctx, hub)

	// 3a. sentry.Meter: Counter, Gauge, Distribution (enough samples for accurate p50/p95/p99 + group_by/top)
	meter := sentry.NewMeter(sentryCtx)
	meter.SetAttributes(
		attribute.String("service", "gameserver"),
		attribute.String("server_id", "node-1"),
	)
	meter.Count("game.chat.messages", 12, sentry.WithAttributes(attribute.String("channel", "global")))
	meter.Count("game.chat.messages", 8, sentry.WithAttributes(attribute.String("channel", "global")))
	meter.Gauge("game.players", 142, sentry.WithAttributes(attribute.String("region", "us-ord")))

	for index := 1; index <= 100; index++ {
		val := float64(index) * 0.5 // 0.5ms .. 50.0ms -> p50 ~25, p95 ~47.5, p99 ~49.5 (> alert threshold 40)
		meter.Distribution(
			"game.tick.duration_ms",
			val,
			sentry.WithUnit(sentry.UnitMillisecond),
		)
	}
	meter.Distribution("game.tick.system_ms", 18.0, sentry.WithAttributes(attribute.String("system", "physics")))
	meter.Distribution("game.tick.system_ms", 9.0, sentry.WithAttributes(attribute.String("system", "ai")))
	meter.Distribution("game.tick.system_ms", 2.0, sentry.WithAttributes(attribute.String("system", "weather")))

	// 3b. Correlated Transaction + Child Span + sentryzap structured log + CaptureException on same trace_id
	tx := sentry.StartTransaction(sentryCtx, "world.tick", sentry.WithOpName("game.tick"))
	tx.SetTag("service", "gameserver")
	tx.SetTag("server_id", "node-1")
	txCtx := tx.Context()
	traceID := tx.TraceID.String()

	childSpan := tx.StartChild("ecs.physics")
	time.Sleep(5 * time.Millisecond)
	childSpan.Finish()

	zapCore := sentryzap.NewSentryCore(txCtx, sentryzap.Option{
		Level: []zapcore.Level{zapcore.WarnLevel, zapcore.ErrorLevel},
	})
	zapLogger := zap.New(zapCore).With(
		zap.String("service", "gameserver"),
		zap.String("server_id", "node-1"),
	)
	zapLogger.Warn(
		"slow tick overrun detected",
		zap.Int("tick", 9001),
		zap.Float64("duration_ms", 51.4),
		zap.String("user.ip_address", "198.51.100.123"),
	)

	// CaptureException inside transaction context with scoped attachment
	txHub := sentry.GetHubFromContext(txCtx)
	require.NotNil(t, txHub)
	var gameEventID string
	txHub.WithScope(func(eventScope *sentry.Scope) {
		eventScope.SetTag("service", "gameserver")
		eventScope.SetTag("server_id", "node-1")
		eventScope.AddAttachment(&sentry.Attachment{
			Filename:    "telemetry.json",
			ContentType: "application/json",
			Payload:     []byte(`{"tick":9001,"players":142}`),
		})
		id := txHub.CaptureException(errors.New("physics broadphase overflow"))
		require.NotNil(t, id)
		gameEventID = string(*id)
	})

	tx.Status = sentry.SpanStatusOK
	tx.Finish()

	require.True(t, sentryClient.Flush(5*time.Second))

	// Wait for the live SSE log record from sentryzap!
	var streamedLog client.LogRecord
	select {
	case streamedLog = <-tailRecords:
	case tailErr := <-tailErrs:
		require.NoError(t, tailErr)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SSE live log record")
	}
	assert.Equal(t, "warn", streamedLog.Level)
	assert.Equal(t, "slow tick overrun detected", streamedLog.Body)
	assert.Equal(t, "gameserver", streamedLog.Service)
	assert.Equal(t, "node-1", streamedLog.ServerID)
	assert.NotContains(t, streamedLog.Attributes, "user.ip_address")
	cancelTail()

	// 4. Producer 2: sentry-godot style envelope (event + bug_report.json + binary event.minidump + feedback + session)
	godotEventID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bugReportBytes := []byte(`{"scene":"Town SquareSquare","fps":59.8,"player":"Kael"}`)
	minidumpBytes := []byte{0x4d, 0x44, 0x4d, 0x50, 0x00, 0x0a, 0xff, 0xfe, 0x10, 0x20, '\n', 0x7f, 0x80}
	godotNow := time.Now().UTC()

	godotEnvelope := buildGodotEnvelope(t, godotEventID, godotNow, bugReportBytes, minidumpBytes)
	godotReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ingestBase+"/api/2/envelope/", bytes.NewReader(godotEnvelope))
	require.NoError(t, err)
	godotReq.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+clientKey)
	godotResp, err := httpClient.Do(godotReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, godotResp.StatusCode)
	_ = godotResp.Body.Close()

	// Send one more crashed session to verify crash_free_rate = 0.75 (3 ok, 1 crashed)
	for _, status := range []string{"ok", "ok", "crashed"} {
		sessEnv := buildSessionEnvelope(t, godotNow, "game-client@0.9.0", "production", status)
		sessReq, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, ingestBase+"/api/2/envelope/", bytes.NewReader(sessEnv))
		require.NoError(t, reqErr)
		sessReq.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+clientKey)
		sessResp, reqErr := httpClient.Do(sessReq)
		require.NoError(t, reqErr)
		assert.Equal(t, http.StatusOK, sessResp.StatusCode)
		_ = sessResp.Body.Close()
	}

	// 5. Producer 3: @sentry/react browser style (OPTIONS CORS preflight + POST ?sentry_key=... with gzip + IP scrubbing)
	corsReq, err := http.NewRequestWithContext(ctx, http.MethodOptions, ingestBase+"/api/3/envelope/", nil)
	require.NoError(t, err)
	corsReq.Header.Set("Origin", "https://example.com")
	corsResp, err := httpClient.Do(corsReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, corsResp.StatusCode)
	assert.Equal(t, "https://example.com", corsResp.Header.Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "POST, OPTIONS", corsResp.Header.Get("Access-Control-Allow-Methods"))
	assert.Equal(t, "Content-Type, X-Sentry-Auth, Authorization", corsResp.Header.Get("Access-Control-Allow-Headers"))
	assert.Equal(t, "86400", corsResp.Header.Get("Access-Control-Max-Age"))
	_ = corsResp.Body.Close()

	reactEventID := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	reactEnvelope := buildSimpleEventEnvelope(reactEventID, "", "TypeError: Cannot read properties of undefined")
	reactReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		ingestBase+"/api/3/envelope/?sentry_key="+websiteKey,
		bytes.NewReader(gzipBytes(t, reactEnvelope)),
	)
	require.NoError(t, err)
	reactReq.Header.Set("Origin", "https://example.com")
	reactReq.Header.Set("Content-Encoding", "gzip")
	reactReq.Header.Set("X-Forwarded-For", "198.51.100.200")
	reactResp, err := httpClient.Do(reactReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, reactResp.StatusCode)
	assert.Equal(t, "https://example.com", reactResp.Header.Get("Access-Control-Allow-Origin"))
	_ = reactResp.Body.Close()

	// Wait for all async sentry-go envelopes to arrive, then flush ingest pipeline + storage writer.
	require.Eventually(t, func() bool {
		if flushErr := srv.Flush(ctx); flushErr != nil {
			return false
		}
		current, statsErr := apiClient.Stats(ctx)
		if statsErr != nil {
			return false
		}
		return current.MetricsIngested >= 106 &&
			current.LogsIngested >= 1 &&
			current.EventsIngested >= 3 &&
			current.AttachmentsStored >= 3 &&
			current.FeedbackIngested >= 1 &&
			current.TransactionsStored >= 1 &&
			current.SessionsIngested >= 4
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, srv.Flush(ctx))

	// Evaluate alert rules once against ingested metrics.
	require.NoError(t, evaluator.EvaluateOnce(ctx))

	// 6. Verify EVERY SINGLE pkg/client.Client method!

	// 6a. Stats
	stats, err := apiClient.Stats(ctx)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, stats.EnvelopesAccepted, int64(5))
	assert.GreaterOrEqual(t, stats.MetricsIngested, int64(106))
	assert.GreaterOrEqual(t, stats.LogsIngested, int64(1))
	assert.GreaterOrEqual(t, stats.EventsIngested, int64(3))
	assert.GreaterOrEqual(t, stats.AttachmentsStored, int64(3))
	assert.GreaterOrEqual(t, stats.FeedbackIngested, int64(1))
	assert.GreaterOrEqual(t, stats.TransactionsStored, int64(1))
	assert.GreaterOrEqual(t, stats.SessionsIngested, int64(4))

	// 6b. ListProjects
	projects, err := apiClient.ListProjects(ctx)
	require.NoError(t, err)
	require.Len(t, projects, 3)
	assert.Equal(t, "game-server", projects[0].Slug)
	assert.Equal(t, "game-client", projects[1].Slug)
	assert.Equal(t, "web-app", projects[2].Slug)

	// 6c. ListMetricNames
	metricNames, err := apiClient.ListMetricNames(ctx, "game-server")
	require.NoError(t, err)
	nameSet := make(map[string]client.MetricNameInfo, len(metricNames))
	for _, info := range metricNames {
		nameSet[info.Name] = info
	}
	assert.Contains(t, nameSet, "game.chat.messages")
	assert.Contains(t, nameSet, "game.players")
	assert.Contains(t, nameSet, "game.tick.duration_ms")
	assert.Contains(t, nameSet, "game.tick.system_ms")

	// 6d. QueryMetrics (distribution p50/p95/p99/max + group_by/top + counter sum)
	now := time.Now().UTC()
	distResult, err := apiClient.QueryMetrics(ctx, client.MetricQuery{
		Project:      "game-server",
		Name:         "game.tick.duration_ms",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"p50", "p95", "p99", "max"},
		Where:        map[string]string{"service": "gameserver", "server_id": "node-1"},
	})
	require.NoError(t, err)
	require.Len(t, distResult.Series, 1)
	assert.InDelta(t, 25.0, distResult.Series[0].Summary["p50"], 2.0)
	assert.InDelta(t, 47.5, distResult.Series[0].Summary["p95"], 2.0)
	assert.InDelta(t, 49.5, distResult.Series[0].Summary["p99"], 2.0)
	assert.InDelta(t, 50.0, distResult.Series[0].Summary["max"], 0.1)

	topSystems, err := apiClient.QueryMetrics(ctx, client.MetricQuery{
		Project:      "game-server",
		Name:         "game.tick.system_ms",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"p99"},
		GroupBy:      []string{"system"},
		Top:          2,
	})
	require.NoError(t, err)
	require.Len(t, topSystems.Series, 2)
	assert.Equal(t, "physics", topSystems.Series[0].Labels["system"])
	assert.Equal(t, "ai", topSystems.Series[1].Labels["system"])

	counterResult, err := apiClient.QueryMetrics(ctx, client.MetricQuery{
		Project:      "game-server",
		Name:         "game.chat.messages",
		From:         now.Add(-5 * time.Minute),
		To:           now.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum", "count"},
		Where:        map[string]string{"channel": "global"},
	})
	require.NoError(t, err)
	require.Len(t, counterResult.Series, 1)
	assert.InDelta(t, 20.0, counterResult.Series[0].Summary["sum"], 1e-6)

	// 6e. QueryLogs (FTS5 search + filters)
	logPage, err := apiClient.QueryLogs(ctx, client.LogQuery{
		Project:  "game-server",
		From:     now.Add(-5 * time.Minute),
		To:       now.Add(time.Minute),
		Search:   "overrun",
		Levels:   []string{"warn"},
		Service:  "gameserver",
		ServerID: "node-1",
		TraceID:  traceID,
	})
	require.NoError(t, err)
	require.Len(t, logPage.Logs, 1)
	assert.Equal(t, "slow tick overrun detected", logPage.Logs[0].Body)
	assert.NotContains(t, logPage.Logs[0].Attributes, "user.ip_address")

	// 6f. ListIssues, GetIssue, UpdateIssueStatus
	issues, err := apiClient.ListIssues(ctx, client.IssueQuery{
		Project: "game-server",
		Status:  client.IssueStatusUnresolved,
	})
	require.NoError(t, err)
	require.Len(t, issues, 1)
	groupID := issues[0].GroupID

	issueDetail, err := apiClient.GetIssue(ctx, groupID, 10)
	require.NoError(t, err)
	assert.Equal(t, groupID, issueDetail.Issue.GroupID)
	require.Len(t, issueDetail.Events, 1)
	assert.Equal(t, gameEventID, issueDetail.Events[0].EventID)

	resolved, err := apiClient.UpdateIssueStatus(ctx, groupID, client.IssueStatusResolved)
	require.NoError(t, err)
	assert.Equal(t, client.IssueStatusResolved, resolved.Status)

	// 6g. GetEvent (verify IP scrubbing on both game and website events)
	gameEvent, err := apiClient.GetEvent(ctx, gameEventID)
	require.NoError(t, err)
	assert.Equal(t, "physics broadphase overflow", gameEvent.ExceptionValue)
	assert.NotContains(t, string(gameEvent.RawPayload), "203.0.113.77")
	require.Len(t, gameEvent.Attachments, 1)
	assert.Equal(t, "telemetry.json", gameEvent.Attachments[0].Filename)

	reactEvent, err := apiClient.GetEvent(ctx, reactEventID)
	require.NoError(t, err)
	assert.NotContains(t, string(reactEvent.RawPayload), "198.51.100.42")
	assert.NotContains(t, string(reactEvent.RawPayload), "198.51.100.200")

	// 6h. GetAttachment (bug_report.json + binary event.minidump + X-Observe-SHA256 header check)
	bugMeta, bugData, err := apiClient.GetAttachment(ctx, godotEventID, "bug_report.json")
	require.NoError(t, err)
	assert.Equal(t, bugReportBytes, bugData)
	assert.Equal(t, "application/json", bugMeta.ContentType)
	expectedBugHash := sha256.Sum256(bugReportBytes)
	assert.Equal(t, hex.EncodeToString(expectedBugHash[:]), bugMeta.SHA256)

	dumpMeta, dumpData, err := apiClient.GetAttachment(ctx, godotEventID, "event.minidump")
	require.NoError(t, err)
	assert.Equal(t, minidumpBytes, dumpData)
	assert.Equal(t, "event.minidump", dumpMeta.AttachmentType)

	// Verify X-Observe-SHA256 header directly on HTTP response.
	attReq, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL+"/v1/events/"+godotEventID+"/attachments/bug_report.json", nil)
	require.NoError(t, err)
	attReq.Header.Set("Authorization", "Bearer "+queryToken)
	attResp, err := httpClient.Do(attReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, attResp.StatusCode)
	assert.Equal(t, hex.EncodeToString(expectedBugHash[:]), attResp.Header.Get("X-Observe-SHA256"))
	assert.Equal(t, hex.EncodeToString(expectedBugHash[:]), attResp.Header.Get("X-Attachment-SHA256"))
	_, _ = io.Copy(io.Discard, attResp.Body)
	_ = attResp.Body.Close()

	// 6i. QueryFeedback
	feedbacks, err := apiClient.QueryFeedback(ctx, client.FeedbackQuery{
		Project: "game-client",
		From:    now.Add(-5 * time.Minute),
		To:      now.Add(time.Minute),
		Search:  "fountain",
	})
	require.NoError(t, err)
	require.Len(t, feedbacks, 1)
	assert.Equal(t, godotEventID, feedbacks[0].AssociatedEventID)
	assert.Equal(t, "Kael", feedbacks[0].Name)
	assert.Contains(t, feedbacks[0].Message, "stuck behind the fountain")

	// 6j. QueryTransactions
	txs, err := apiClient.QueryTransactions(ctx, client.TransactionQuery{
		Project:  "game-server",
		From:     now.Add(-5 * time.Minute),
		To:       now.Add(time.Minute),
		Op:       "game.tick",
		Service:  "gameserver",
		ServerID: "node-1",
	})
	require.NoError(t, err)
	require.Len(t, txs, 1)
	assert.Equal(t, "world.tick", txs[0].Name)
	assert.Equal(t, traceID, txs[0].TraceID)
	assert.Equal(t, 1, txs[0].SpanCount)

	// 6k. GetTrace (correlated transaction + log + event)
	traceBundle, err := apiClient.GetTrace(ctx, traceID)
	require.NoError(t, err)
	assert.Equal(t, traceID, traceBundle.TraceID)
	require.Len(t, traceBundle.Transactions, 1)
	require.Len(t, traceBundle.Logs, 1)
	require.Len(t, traceBundle.Events, 1)
	assert.Equal(t, gameEventID, traceBundle.Events[0].EventID)

	// 6l. QuerySessions
	sessions, err := apiClient.QuerySessions(ctx, client.SessionQuery{
		Project:     "game-client",
		From:        now.Add(-time.Hour),
		To:          now.Add(time.Hour),
		Release:     "game-client@0.9.0",
		Environment: "production",
	})
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, int64(4), sessions[0].Total)
	assert.Equal(t, int64(3), sessions[0].OK)
	assert.Equal(t, int64(1), sessions[0].Crashed)
	assert.InDelta(t, 0.75, sessions[0].CrashFreeRate, 1e-6)

	// 6m. GetAlerts & TestAlert
	alertsSnap, err := apiClient.GetAlerts(ctx, 10)
	require.NoError(t, err)
	require.NotEmpty(t, alertsSnap.States)
	assert.Equal(t, "slow-tick-p99", alertsSnap.States[0].RuleID)
	assert.Equal(t, client.AlertStatusFiring, alertsSnap.States[0].State)
	require.NotEmpty(t, alertsSnap.History)

	require.NoError(t, apiClient.TestAlert(ctx, "slow-tick-p99"))
	notifs := notifier.snapshot()
	require.GreaterOrEqual(t, len(notifs), 2)
	assert.Equal(t, alerts.TransitionTest, notifs[len(notifs)-1].Transition)
	assert.Equal(t, "slow-tick-p99", notifs[len(notifs)-1].RuleID)

	// 7. Grafana Prometheus & Loki endpoints with Bearer auth
	promParams := url.Values{
		"query": {`game_tick_duration_ms:p95{service="gameserver",server_id="node-1"}`},
		"start": {fmt.Sprintf("%d", now.Add(-5*time.Minute).Unix())},
		"end":   {fmt.Sprintf("%d", now.Add(time.Minute).Unix())},
		"step":  {"60s"},
	}
	promReq, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL+"/prom/api/v1/query_range?"+promParams.Encode(), nil)
	require.NoError(t, err)
	promReq.Header.Set("Authorization", "Bearer "+queryToken)
	promResp, err := httpClient.Do(promReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, promResp.StatusCode)
	var promBody struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Values [][]any           `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(promResp.Body).Decode(&promBody))
	_ = promResp.Body.Close()
	assert.Equal(t, "success", promBody.Status)
	assert.Equal(t, "matrix", promBody.Data.ResultType)
	require.NotEmpty(t, promBody.Data.Result)
	assert.NotEmpty(t, promBody.Data.Result[0].Values)

	lokiParams := url.Values{
		"query": {`{service="gameserver",server_id="node-1"} |= "overrun"`},
		"start": {fmt.Sprintf("%d", now.Add(-5*time.Minute).UnixNano())},
		"end":   {fmt.Sprintf("%d", now.Add(time.Minute).UnixNano())},
	}
	lokiReq, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL+"/loki/api/v1/query_range?"+lokiParams.Encode(), nil)
	require.NoError(t, err)
	lokiReq.Header.Set("Authorization", "Bearer "+queryToken)
	lokiResp, err := httpClient.Do(lokiReq)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, lokiResp.StatusCode)
	var lokiBody struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(lokiResp.Body).Decode(&lokiBody))
	_ = lokiResp.Body.Close()
	assert.Equal(t, "success", lokiBody.Status)
	assert.Equal(t, "streams", lokiBody.Data.ResultType)
	require.NotEmpty(t, lokiBody.Data.Result)
	require.NotEmpty(t, lokiBody.Data.Result[0].Values)
	assert.Contains(t, lokiBody.Data.Result[0].Values[0][1], "slow tick overrun detected")

	// 8. Clean graceful shutdown
	shutdownCtx, cancelShutdown := context.WithTimeout(ctx, 5*time.Second)
	defer cancelShutdown()
	require.NoError(t, srv.Shutdown(shutdownCtx))
}

func buildGodotEnvelope(t *testing.T, eventID string, ts time.Time, bugReport, minidump []byte) []byte {
	t.Helper()

	var buf bytes.Buffer
	writeLine := func(v any) {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		buf.Write(raw)
		buf.WriteByte('\n')
	}

	writeLine(map[string]any{
		"event_id": eventID,
		"sent_at":  ts.Format(time.RFC3339Nano),
	})

	eventPayload, err := json.Marshal(map[string]any{
		"event_id":    eventID,
		"timestamp":   ts.Format(time.RFC3339Nano),
		"level":       "error",
		"release":     "game-client@0.9.0",
		"environment": "production",
		"message":     "Godot renderer crash",
		"user": map[string]any{
			"username":   "Kael",
			"ip_address": "203.0.113.15",
		},
	})
	require.NoError(t, err)
	writeLine(map[string]any{"type": "event", "length": len(eventPayload)})
	buf.Write(eventPayload)
	buf.WriteByte('\n')

	writeLine(map[string]any{
		"type":            "attachment",
		"filename":        "bug_report.json",
		"content_type":    "application/json",
		"attachment_type": "event.attachment",
		"length":          len(bugReport),
	})
	buf.Write(bugReport)
	buf.WriteByte('\n')

	writeLine(map[string]any{
		"type":            "attachment",
		"filename":        "event.minidump",
		"content_type":    "application/octet-stream",
		"attachment_type": "event.minidump",
		"length":          len(minidump),
	})
	buf.Write(minidump)
	buf.WriteByte('\n')

	feedbackPayload, err := json.Marshal(map[string]any{
		"event_id":    "cccccccccccccccccccccccccccccccc",
		"timestamp":   ts.Format(time.RFC3339Nano),
		"release":     "game-client@0.9.0",
		"environment": "production",
		"contexts": map[string]any{
			"feedback": map[string]any{
				"associated_event_id": eventID,
				"name":                "Kael",
				"message":             "My character got stuck behind the fountain in Town Square.",
			},
		},
	})
	require.NoError(t, err)
	writeLine(map[string]any{"type": "feedback", "length": len(feedbackPayload)})
	buf.Write(feedbackPayload)
	buf.WriteByte('\n')

	sessionPayload, err := json.Marshal(map[string]any{
		"started":   ts.Format(time.RFC3339Nano),
		"timestamp": ts.Format(time.RFC3339Nano),
		"status":    "ok",
		"attrs": map[string]any{
			"release":     "game-client@0.9.0",
			"environment": "production",
		},
	})
	require.NoError(t, err)
	writeLine(map[string]any{"type": "session", "length": len(sessionPayload)})
	buf.Write(sessionPayload)
	buf.WriteByte('\n')

	return buf.Bytes()
}

func buildSessionEnvelope(t *testing.T, ts time.Time, release, env, status string) []byte {
	t.Helper()
	var buf bytes.Buffer
	header, err := json.Marshal(map[string]any{"sent_at": ts.Format(time.RFC3339Nano)})
	require.NoError(t, err)
	payload, err := json.Marshal(map[string]any{
		"started":   ts.Format(time.RFC3339Nano),
		"timestamp": ts.Format(time.RFC3339Nano),
		"status":    status,
		"attrs": map[string]any{
			"release":     release,
			"environment": env,
		},
	})
	require.NoError(t, err)
	itemHeader, err := json.Marshal(map[string]any{"type": "session", "length": len(payload)})
	require.NoError(t, err)
	buf.Write(header)
	buf.WriteByte('\n')
	buf.Write(itemHeader)
	buf.WriteByte('\n')
	buf.Write(payload)
	buf.WriteByte('\n')
	return buf.Bytes()
}
