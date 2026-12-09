// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package protocol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/getsentry/sentry-go/attribute"
	sentryzap "github.com/getsentry/sentry-go/zap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type capturedRequest struct {
	URL             string
	AuthHeader      string
	ContentEncoding string
	Body            []byte
}

func TestSentryGoRealWireFormat(t *testing.T) {
	t.Parallel()

	for _, disableTelemetryBuffer := range []bool{false, true} {
		modeName := "telemetry-buffer-explicit-length"
		if disableTelemetryBuffer {
			modeName = "legacy-transport-implicit-newline"
		}

		t.Run(modeName, func(t *testing.T) {
			t.Parallel()
			runSentryGoWireSuite(t, disableTelemetryBuffer)
		})
	}
}

func runSentryGoWireSuite(t *testing.T, disableTelemetryBuffer bool) {
	t.Helper()

	const publicKey = "0123456789abcdef0123456789abcdef"
	project := config.ProjectConfig{
		ID:         "1",
		Slug:       "game-server",
		PublicKeys: []string{publicKey},
	}

	var (
		mu       sync.Mutex
		requests []capturedRequest
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		requests = append(requests, capturedRequest{
			URL:             r.URL.String(),
			AuthHeader:      r.Header.Get("X-Sentry-Auth"),
			ContentEncoding: r.Header.Get("Content-Encoding"),
			Body:            body,
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	dsn := fmt.Sprintf("http://%s@%s/%s", publicKey, strings.TrimPrefix(server.URL, "http://"), project.ID)
	client, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:                    dsn,
		Environment:            "production",
		Release:                "game-server@1.4.2",
		ServerName:             "node-1-node",
		EnableLogs:             true,
		EnableTracing:          true,
		TracesSampleRate:       1.0,
		HTTPClient:             server.Client(),
		DisableTelemetryBuffer: disableTelemetryBuffer,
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
		ID:        "player-7",
		Username:  "Kael",
		IPAddress: "203.0.113.99",
	})
	hub := sentry.NewHub(client, scope)
	ctx := sentry.SetHubOnContext(context.Background(), hub)

	// 1. Real sentry.Meter (Count, Gauge, Distribution)
	meter := sentry.NewMeter(ctx)
	meter.SetAttributes(
		attribute.String("service", "gameserver"),
		attribute.String("server_id", "node-1"),
	)
	meter.Count("game.chat.messages", 5, sentry.WithAttributes(attribute.String("channel", "global")))
	meter.Gauge("game.players", 128, sentry.WithAttributes(attribute.String("region", "us-ord")))
	meter.Distribution(
		"game.tick.duration_ms",
		14.75,
		sentry.WithUnit(sentry.UnitMillisecond),
		sentry.WithAttributes(attribute.String("system", "movement")),
	)

	// 2. Real sentry-go/zap structured logs with IP-bearing attribute to verify scrubbing
	zapCore := sentryzap.NewSentryCore(ctx, sentryzap.Option{
		Level: []zapcore.Level{zapcore.WarnLevel, zapcore.ErrorLevel},
	})
	logger := zap.New(zapCore).With(
		zap.String("service", "gameserver"),
		zap.String("server_id", "node-1"),
	)
	logger.Warn(
		"slow game tick detected",
		zap.Int("tick", 4096),
		zap.Float64("duration_ms", 53.2),
		zap.Bool("overrun", true),
		zap.String("user.ip_address", "198.51.100.77"),
	)

	// 3. Real CaptureException with scoped attachment
	hub.WithScope(func(eventScope *sentry.Scope) {
		eventScope.AddAttachment(&sentry.Attachment{
			Filename:    "telemetry.json",
			ContentType: "application/json",
			Payload:     []byte(`{"tick":4096}`),
		})
		hub.CaptureException(errors.New("database pool exhausted"))
	})

	// 4. Real StartTransaction with a child span
	tx := sentry.StartTransaction(ctx, "world.tick", sentry.WithOpName("game.tick"))
	tx.SetTag("service", "gameserver")
	tx.SetTag("server_id", "node-1")
	child := tx.StartChild("ecs.movement")
	time.Sleep(5 * time.Millisecond)
	child.Finish()
	tx.Status = sentry.SpanStatusOK
	tx.Finish()

	require.True(t, client.Flush(5*time.Second))

	mu.Lock()
	captured := append([]capturedRequest(nil), requests...)
	mu.Unlock()
	require.NotEmpty(t, captured)

	var (
		allMetrics      []model.MetricSample
		allLogs         []model.LogRecord
		allEvents       []model.EventRecord
		allAttachments  []model.AttachmentInput
		allTransactions []model.TransactionRecord
	)

	for _, req := range captured {
		httpReq := httptest.NewRequest(http.MethodPost, req.URL, nil)
		if req.AuthHeader != "" {
			httpReq.Header.Set("X-Sentry-Auth", req.AuthHeader)
		}

		decompressed, err := DecompressBody(req.Body, req.ContentEncoding, config.DefaultMaxEnvelopeBytes)
		require.NoError(t, err)
		key := ExtractPublicKey(httpReq, PeekEnvelopeDSN(decompressed))
		assert.True(t, AuthenticateProject(project, key), "request auth key %q failed", key)

		decoded, err := DecodeEnvelope(project, req.Body, req.ContentEncoding, config.DefaultMaxEnvelopeBytes, config.DefaultMaxAttachmentBytes, DefaultEnvelopeLimits())
		require.NoError(t, err)

		allMetrics = append(allMetrics, decoded.Metrics...)
		allLogs = append(allLogs, decoded.Logs...)
		allEvents = append(allEvents, decoded.Events...)
		allAttachments = append(allAttachments, decoded.Attachments...)
		allTransactions = append(allTransactions, decoded.Transactions...)
	}

	// Verify metrics
	require.Len(t, allMetrics, 3)
	metricsByName := make(map[string]model.MetricSample, len(allMetrics))
	for _, metric := range allMetrics {
		metricsByName[metric.Name] = metric
	}

	counter := metricsByName["game.chat.messages"]
	assert.Equal(t, model.MetricTypeCounter, counter.Type)
	assert.InDelta(t, 5.0, counter.Value, 1e-9)
	assert.Equal(t, "gameserver", counter.Service)
	assert.Equal(t, "node-1", counter.ServerID)
	assert.Equal(t, "production", counter.Environment)
	assert.Equal(t, "game-server@1.4.2", counter.Release)
	assert.Equal(t, "global", counter.Attributes["channel"])

	gauge := metricsByName["game.players"]
	assert.Equal(t, model.MetricTypeGauge, gauge.Type)
	assert.InDelta(t, 128.0, gauge.Value, 1e-9)
	assert.Equal(t, "us-ord", gauge.Attributes["region"])

	dist := metricsByName["game.tick.duration_ms"]
	assert.Equal(t, model.MetricTypeDistribution, dist.Type)
	assert.InDelta(t, 14.75, dist.Value, 1e-9)
	assert.Equal(t, "millisecond", dist.Unit)
	assert.Equal(t, "movement", dist.Attributes["system"])

	// Verify structured log from sentry-go/zap
	require.Len(t, allLogs, 1)
	logRec := allLogs[0]
	assert.Equal(t, "warn", logRec.Level)
	assert.Equal(t, 13, logRec.Severity)
	assert.Equal(t, "slow game tick detected", logRec.Body)
	assert.Equal(t, "gameserver", logRec.Service)
	assert.Equal(t, "node-1", logRec.ServerID)
	assert.Equal(t, "production", logRec.Environment)
	assert.Equal(t, "game-server@1.4.2", logRec.Release)
	assert.Equal(t, int64(4096), logRec.Attributes["tick"])
	assert.InDelta(t, 53.2, logRec.Attributes["duration_ms"], 1e-9)
	assert.Equal(t, true, logRec.Attributes["overrun"])
	assert.NotContains(t, logRec.Attributes, "user.ip_address")

	// Verify exception event and attachment
	require.Len(t, allEvents, 1)
	evt := allEvents[0]
	assert.NotEmpty(t, evt.EventID)
	assert.Len(t, evt.GroupID, 16)
	assert.Equal(t, "error", evt.Level)
	assert.Equal(t, "gameserver", evt.Service)
	assert.Equal(t, "node-1", evt.ServerID)
	assert.Equal(t, "production", evt.Environment)
	assert.Equal(t, "game-server@1.4.2", evt.Release)
	assert.Equal(t, "*errors.errorString", evt.ExceptionType)
	assert.Equal(t, "database pool exhausted", evt.ExceptionValue)
	assert.NotContains(t, string(evt.RawPayload), "203.0.113.99")
	assert.Contains(t, string(evt.RawPayload), "player-7")

	require.Len(t, allAttachments, 1)
	assert.Equal(t, "telemetry.json", allAttachments[0].Filename)
	assert.Equal(t, evt.EventID, allAttachments[0].EventID)
	assert.Equal(t, []byte(`{"tick":4096}`), allAttachments[0].Data)

	// Verify transaction
	require.Len(t, allTransactions, 1)
	txRec := allTransactions[0]
	assert.NotEmpty(t, txRec.EventID)
	assert.NotEmpty(t, txRec.TraceID)
	assert.NotEmpty(t, txRec.SpanID)
	assert.Equal(t, "world.tick", txRec.Name)
	assert.Equal(t, "game.tick", txRec.Op)
	assert.Equal(t, "ok", txRec.Status)
	assert.GreaterOrEqual(t, txRec.DurationMs, 4.0)
	assert.Equal(t, 1, txRec.SpanCount)
	assert.Equal(t, "gameserver", txRec.Service)
	assert.Equal(t, "node-1", txRec.ServerID)
	assert.Equal(t, "production", txRec.Environment)
	assert.Equal(t, "game-server@1.4.2", txRec.Release)
	assert.NotContains(t, string(txRec.RawPayload), "203.0.113.99")
}
