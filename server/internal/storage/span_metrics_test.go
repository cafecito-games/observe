// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

func TestDeriveSpanMetrics_FailClosedTable(t *testing.T) {
	t.Parallel()

	baseTime := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	fallbackTime := time.Date(2026, 12, 15, 12, 5, 0, 0, time.UTC)

	tests := []struct {
		name            string
		record          model.TransactionRecord
		spanConfig      config.SpanMetricsConfig
		wantSamples     int
		wantOp          string
		wantOutcome     string
		wantRoute       string
		wantServerID    string
		wantTimestamp   time.Time
		wantDurationMs  float64
		wantHasDuration bool
		wantDropReasons []string
	}{
		{
			name: "happy path defaults omit server_id",
			record: model.TransactionRecord{
				EventID:     "evt-1",
				ProjectID:   "1",
				Timestamp:   baseTime,
				Op:          "http.server",
				Status:      "ok",
				DurationMs:  120,
				Service:     "api",
				ServerID:    "node-1",
				Environment: "prod",
				Release:     "1.2.3",
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantServerID:    "",
			wantTimestamp:   baseTime,
			wantDurationMs:  120,
			wantHasDuration: true,
		},
		{
			name: "include_server_id true copies server_id",
			record: model.TransactionRecord{
				EventID:    "evt-2",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 42.5,
				Service:    "api",
				ServerID:   "node-7",
			},
			spanConfig:      config.SpanMetricsConfig{IncludeServerID: true},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantServerID:    "node-7",
			wantTimestamp:   baseTime,
			wantDurationMs:  42.5,
			wantHasDuration: true,
		},
		{
			name: "disabled project derives nothing",
			record: model.TransactionRecord{
				EventID:    "evt-3",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 50,
			},
			spanConfig:  config.SpanMetricsConfig{Enabled: new(false)},
			wantSamples: 0,
		},
		{
			name: "zero duration derives calls only and records no_duration",
			record: model.TransactionRecord{
				EventID:    "evt-4",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 0,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     1,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantHasDuration: false,
			wantDropReasons: []string{SpanMetricDropReasonNoDuration},
		},
		{
			name: "negative duration derives calls only and records invalid_duration",
			record: model.TransactionRecord{
				EventID:    "evt-5",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: -12.5,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     1,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantHasDuration: false,
			wantDropReasons: []string{SpanMetricDropReasonInvalidDuration},
		},
		{
			name: "NaN duration derives calls only and records invalid_duration",
			record: model.TransactionRecord{
				EventID:    "evt-6",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: math.NaN(),
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     1,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantHasDuration: false,
			wantDropReasons: []string{SpanMetricDropReasonInvalidDuration},
		},
		{
			name: "positive Inf duration derives calls only and records invalid_duration",
			record: model.TransactionRecord{
				EventID:    "evt-7",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: math.Inf(1),
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     1,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantHasDuration: false,
			wantDropReasons: []string{SpanMetricDropReasonInvalidDuration},
		},
		{
			name: "negative Inf duration derives calls only and records invalid_duration",
			record: model.TransactionRecord{
				EventID:    "evt-8",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "ok",
				DurationMs: math.Inf(-1),
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     1,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantHasDuration: false,
			wantDropReasons: []string{SpanMetricDropReasonInvalidDuration},
		},
		{
			name: "empty op maps to unknown without drop reason",
			record: model.TransactionRecord{
				EventID:    "evt-9",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "",
				Status:     "ok",
				DurationMs: 10,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          config.SpanOpUnknown,
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantDurationMs:  10,
			wantHasDuration: true,
		},
		{
			name: "whitespace-only op maps to unknown without drop reason",
			record: model.TransactionRecord{
				EventID:    "evt-10",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "   ",
				Status:     "ok",
				DurationMs: 10,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          config.SpanOpUnknown,
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantDurationMs:  10,
			wantHasDuration: true,
		},
		{
			name: "oversized op maps to invalid and records invalid_op",
			record: model.TransactionRecord{
				EventID:    "evt-11",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         strings.Repeat("x", config.SpanOpMaxLength+1),
				Status:     "ok",
				DurationMs: 25,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          config.SpanOpInvalid,
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantDurationMs:  25,
			wantHasDuration: true,
			wantDropReasons: []string{SpanMetricDropReasonInvalidOp},
		},
		{
			name: "op with control characters maps to invalid and records invalid_op",
			record: model.TransactionRecord{
				EventID:    "evt-12",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server\nnewline",
				Status:     "ok",
				DurationMs: 25,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          config.SpanOpInvalid,
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantDurationMs:  25,
			wantHasDuration: true,
			wantDropReasons: []string{SpanMetricDropReasonInvalidOp},
		},
		{
			name: "empty status classifies as ok",
			record: model.TransactionRecord{
				EventID:    "evt-13",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "task.run",
				Status:     "",
				DurationMs: 15,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          "task.run",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   baseTime,
			wantDurationMs:  15,
			wantHasDuration: true,
		},
		{
			name: "error status classifies as error on calls only",
			record: model.TransactionRecord{
				EventID:    "evt-14",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Status:     "internal_error",
				DurationMs: 300,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeError,
			wantTimestamp:   baseTime,
			wantDurationMs:  300,
			wantHasDuration: true,
		},
		{
			name: "zero timestamp uses fallbackTime",
			record: model.TransactionRecord{
				EventID:    "evt-15",
				ProjectID:  "1",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 5,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantTimestamp:   fallbackTime,
			wantDurationMs:  5,
			wantHasDuration: true,
		},
		{
			name: "safe route attaches span.route to both span.calls and span.duration",
			record: model.TransactionRecord{
				EventID:    "evt-16",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Route:      "/orders/{id}",
				Status:     "ok",
				DurationMs: 18,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantRoute:       "/orders/{id}",
			wantTimestamp:   baseTime,
			wantDurationMs:  18,
			wantHasDuration: true,
		},
		{
			name: "max_routes zero omits span.route even when record carries a route",
			record: model.TransactionRecord{
				EventID:    "evt-17",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Route:      "/orders/{id}",
				Status:     "ok",
				DurationMs: 18,
			},
			spanConfig:      config.SpanMetricsConfig{MaxRoutes: new(0)},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantRoute:       "",
			wantTimestamp:   baseTime,
			wantDurationMs:  18,
			wantHasDuration: true,
		},
		{
			name: "max_routes zero omits literal __other__ route",
			record: model.TransactionRecord{
				EventID:    "evt-18",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Route:      config.SpanRouteOverflowValue,
				Status:     "ok",
				DurationMs: 18,
			},
			spanConfig:      config.SpanMetricsConfig{MaxRoutes: new(0)},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantRoute:       "",
			wantTimestamp:   baseTime,
			wantDurationMs:  18,
			wantHasDuration: true,
		},
		{
			name: "literal __other__ route maps directly to overflow without drop reason",
			record: model.TransactionRecord{
				EventID:    "evt-19",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Route:      config.SpanRouteOverflowValue,
				Status:     "ok",
				DurationMs: 18,
			},
			spanConfig:      config.SpanMetricsConfig{MaxRoutes: new(1)},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantRoute:       config.SpanRouteOverflowValue,
			wantTimestamp:   baseTime,
			wantDurationMs:  18,
			wantHasDuration: true,
		},
		{
			name: "direct Go oversized or control-char route is dropped fail-closed",
			record: model.TransactionRecord{
				EventID:    "evt-20",
				ProjectID:  "1",
				Timestamp:  baseTime,
				Op:         "http.server",
				Route:      "/bad\nroute",
				Status:     "ok",
				DurationMs: 18,
			},
			spanConfig:      config.SpanMetricsConfig{},
			wantSamples:     2,
			wantOp:          "http.server",
			wantOutcome:     config.SpanOutcomeOK,
			wantRoute:       "",
			wantTimestamp:   baseTime,
			wantDurationMs:  18,
			wantHasDuration: true,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			result := deriveSpanMetrics(testCase.record, testCase.spanConfig, fallbackTime, nil)
			require.Len(t, result.samples, testCase.wantSamples)
			assert.Equal(t, testCase.wantDropReasons, result.dropReasons)

			if testCase.wantSamples == 0 {
				return
			}

			calls := result.samples[0]
			assert.Equal(t, config.SpanCallsMetricName, calls.Name)
			assert.Equal(t, model.MetricTypeCounter, calls.Type)
			assert.Empty(t, calls.Unit)
			assert.InDelta(t, 1.0, calls.Value, 1e-9)
			assert.Equal(t, testCase.record.ProjectID, calls.ProjectID)
			assert.Equal(t, testCase.record.Service, calls.Service)
			assert.Equal(t, testCase.wantServerID, calls.ServerID)
			assert.Equal(t, testCase.record.Environment, calls.Environment)
			assert.Equal(t, testCase.record.Release, calls.Release)
			assert.Equal(t, testCase.wantTimestamp, calls.Timestamp)
			wantCallsAttrs := map[string]any{
				config.SpanOpAttributeKey:      testCase.wantOp,
				config.SpanOutcomeAttributeKey: testCase.wantOutcome,
			}
			if testCase.wantRoute != "" {
				wantCallsAttrs[config.SpanRouteAttributeKey] = testCase.wantRoute
			}
			assert.Equal(t, wantCallsAttrs, calls.Attributes)
			if testCase.wantRoute == "" {
				_, hasRoute := calls.Attributes[config.SpanRouteAttributeKey]
				assert.False(t, hasRoute, "span.route must be omitted when empty")
			}

			if testCase.wantHasDuration {
				require.Len(t, result.samples, 2)
				duration := result.samples[1]
				assert.Equal(t, config.SpanDurationMetricName, duration.Name)
				assert.Equal(t, model.MetricTypeDistribution, duration.Type)
				assert.Equal(t, config.SpanDurationMetricUnit, duration.Unit)
				assert.InDelta(t, testCase.wantDurationMs, duration.Value, 1e-9)
				assert.Equal(t, testCase.record.ProjectID, duration.ProjectID)
				assert.Equal(t, testCase.record.Service, duration.Service)
				assert.Equal(t, testCase.wantServerID, duration.ServerID)
				assert.Equal(t, testCase.record.Environment, duration.Environment)
				assert.Equal(t, testCase.record.Release, duration.Release)
				assert.Equal(t, testCase.wantTimestamp, duration.Timestamp)
				wantDurationAttrs := map[string]any{
					config.SpanOpAttributeKey: testCase.wantOp,
				}
				if testCase.wantRoute != "" {
					wantDurationAttrs[config.SpanRouteAttributeKey] = testCase.wantRoute
				}
				assert.Equal(t, wantDurationAttrs, duration.Attributes)
				_, hasOutcome := duration.Attributes[config.SpanOutcomeAttributeKey]
				assert.False(t, hasOutcome, "span.duration must not carry span.outcome")
			}
		})
	}
}

func TestDeriveSpanMetrics_OutcomeMatchesIsErrorTransactionStatus(t *testing.T) {
	t.Parallel()

	statuses := []string{
		"", "ok", "OK", " ok ", "unknown", "unset",
		"cancelled", "unknown_error", "invalid_argument", "deadline_exceeded",
		"not_found", "already_exists", "permission_denied", "resource_exhausted",
		"failed_precondition", "aborted", "out_of_range", "unimplemented",
		"internal_error", "unavailable", "data_loss", "unauthenticated",
	}

	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, status := range statuses {
		derivation := deriveSpanMetrics(model.TransactionRecord{
			ProjectID:  "1",
			Timestamp:  now,
			Op:         "http.server",
			Status:     status,
			DurationMs: 10,
		}, config.SpanMetricsConfig{}, now, nil)
		require.Len(t, derivation.samples, 2)
		wantOutcome := config.SpanOutcomeOK
		if isErrorTransactionStatus(status) {
			wantOutcome = config.SpanOutcomeError
		}
		assert.Equal(t, wantOutcome, derivation.samples[0].Attributes[config.SpanOutcomeAttributeKey], "status=%q", status)
	}
}

func TestRecentEventIDSet_FIFOEvictionFixedDigestAndProjectIsolation(t *testing.T) {
	t.Parallel()

	dedupe := newRecentEventIDSet(3)
	assert.False(t, dedupe.add("1", ""), "empty event_id must never be deduplicated")
	assert.False(t, dedupe.add("1", ""), "repeated empty event_id must never be deduplicated")

	assert.False(t, dedupe.add("1", "a"))
	assert.False(t, dedupe.add("1", "b"))
	assert.False(t, dedupe.add("1", "c"))
	assert.True(t, dedupe.add("1", "a"))
	assert.True(t, dedupe.add("1", "b"))
	assert.True(t, dedupe.add("1", "c"))

	// Adding "d" evicts oldest ("a"), keeping "b", "c", "d".
	assert.False(t, dedupe.add("1", "d"))
	assert.True(t, dedupe.add("1", "b"))
	assert.True(t, dedupe.add("1", "c"))
	assert.True(t, dedupe.add("1", "d"))

	// "a" is no longer in the window and is accepted again, evicting "b".
	assert.False(t, dedupe.add("1", "a"))
	assert.False(t, dedupe.add("1", "b"))

	// Cross-project and length-prefix boundary isolation: identical event_id
	// across different projects and shifted boundaries ("1"+"23" vs "12"+"3")
	// must never collide.
	iso := newRecentEventIDSet(8)
	assert.False(t, iso.add("1", "shared-event"))
	assert.False(t, iso.add("2", "shared-event"))
	assert.True(t, iso.add("1", "shared-event"))
	assert.True(t, iso.add("2", "shared-event"))
	assert.False(t, iso.add("1", "23"))
	assert.False(t, iso.add("12", "3"))

	// Large untrusted event_id (64 KiB) is stored strictly as a fixed-size
	// 32-byte SHA-256 digest rather than retaining the raw 64 KiB string.
	largeID := strings.Repeat("z", 64<<10)
	largeSet := newRecentEventIDSet(4)
	assert.False(t, largeSet.add("1", largeID))
	assert.True(t, largeSet.add("1", largeID))
	require.Len(t, largeSet.ring, 1)
	require.Len(t, largeSet.present, 1)
	expectedDigest := hashTransactionEventKey("1", largeID)
	assert.Equal(t, expectedDigest, largeSet.ring[0])
	_, ok := largeSet.present[expectedDigest]
	assert.True(t, ok)
}

func sampleCountMap(samples []selfmetrics.Sample, attrKey string) map[string]int64 {
	counts := make(map[string]int64, len(samples))
	for _, sample := range samples {
		counts[sample.Attributes[attrKey]] = int64(sample.Value)
	}
	return counts
}

func TestStore_SpanMetrics_EndToEndFromRealProtocolEnvelope(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "api-service", PublicKeys: []string{"k1"}},
	}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Real Sentry transaction envelope decoded by protocol.Decode (server/internal/protocol/decode.go:1138).
	startTS := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	endTS := startTS.Add(120 * time.Millisecond)
	rawEnvelope := strings.Join([]string{
		`{"event_id":"11111111111111111111111111111111","sent_at":"2026-12-15T12:00:00.200Z"}`,
		`{"type":"transaction"}`,
		`{"event_id":"11111111111111111111111111111111","type":"transaction","transaction":"GET /checkout","start_timestamp":1797336000.0,"timestamp":1797336000.120,"environment":"prod","release":"2.0.0","tags":{"service":"api","server_id":"node-9"},"contexts":{"trace":{"trace_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","span_id":"bbbbbbbbbbbbbbbb","op":"http.server","status":"ok"}},"spans":[]}`,
		"",
	}, "\n")

	projectCfg := config.ProjectConfig{ID: "1", Slug: "api-service", PublicKeys: []string{"k1"}}
	decoded, err := protocol.DecodeEnvelopeAt(
		projectCfg,
		[]byte(rawEnvelope),
		"",
		config.DefaultMaxEnvelopeBytes,
		config.DefaultMaxAttachmentBytes,
		protocol.EnvelopeLimits{},
		endTS,
	)
	require.NoError(t, err)
	require.Len(t, decoded.Transactions, 1)

	require.NoError(t, store.Ingest(ctx, decoded))
	require.NoError(t, store.Flush(ctx))

	// Acceptance Criterion 1: exactly two derived metric series, and external metricsIngested stays 0.
	assert.Zero(t, store.IngestItemCounts().Metrics, "derived samples must not increment metricsIngested")
	assert.Equal(t, int64(1), store.IngestItemCounts().Transactions)

	names, err := store.ListMetricNames(ctx, "1")
	require.NoError(t, err)
	require.Len(t, names, 2)

	namesByName := make(map[string]model.MetricNameInfo, len(names))
	for _, info := range names {
		namesByName[info.Name] = info
	}

	callsInfo, ok := namesByName[config.SpanCallsMetricName]
	require.True(t, ok)
	assert.Equal(t, model.MetricTypeCounter, callsInfo.Type)
	assert.Empty(t, callsInfo.Unit)
	assert.Equal(t, 1, callsInfo.Series)

	durationInfo, ok := namesByName[config.SpanDurationMetricName]
	require.True(t, ok)
	assert.Equal(t, model.MetricTypeDistribution, durationInfo.Type)
	assert.Equal(t, config.SpanDurationMetricUnit, durationInfo.Unit)
	assert.Equal(t, 1, durationInfo.Series)

	// Verify exact attributes and labels via QueryMetrics.
	callsRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanCallsMetricName,
		From:         startTS.Add(-time.Minute),
		To:           startTS.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum", "count"},
		GroupBy:      []string{"service", "server_id", config.SpanOpAttributeKey, config.SpanOutcomeAttributeKey},
	})
	require.NoError(t, err)
	require.Len(t, callsRes.Series, 1)
	assert.Equal(t, "api", callsRes.Series[0].Labels["service"])
	assert.Empty(t, callsRes.Series[0].Labels["server_id"])
	assert.Equal(t, "http.server", callsRes.Series[0].Labels[config.SpanOpAttributeKey])
	assert.Equal(t, config.SpanOutcomeOK, callsRes.Series[0].Labels[config.SpanOutcomeAttributeKey])
	assert.InDelta(t, 1.0, callsRes.Series[0].Summary["sum"], 1e-9)

	durationRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanDurationMetricName,
		From:         startTS.Add(-time.Minute),
		To:           startTS.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"p95", "count"},
		GroupBy:      []string{config.SpanOpAttributeKey, config.SpanOutcomeAttributeKey},
	})
	require.NoError(t, err)
	require.Len(t, durationRes.Series, 1)
	assert.Equal(t, "http.server", durationRes.Series[0].Labels[config.SpanOpAttributeKey])
	assert.Empty(t, durationRes.Series[0].Labels[config.SpanOutcomeAttributeKey])
	assert.InDelta(t, 1.0, durationRes.Series[0].Summary["count"], 1e-9)
	assert.InEpsilon(t, 120.0, durationRes.Series[0].Summary["p95"], 0.02)

	// Acceptance Criterion 9: re-ingesting identical envelope leaves span.calls count at 1 and increments duplicate drop.
	require.NoError(t, store.Ingest(ctx, decoded))
	require.NoError(t, store.Flush(ctx))

	callsAfterReplay, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanCallsMetricName,
		From:         startTS.Add(-time.Minute),
		To:           startTS.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"count", "sum"},
	})
	require.NoError(t, err)
	require.Len(t, callsAfterReplay.Series, 1)
	assert.InDelta(t, 1.0, callsAfterReplay.Series[0].Summary["count"], 1e-9)
	assert.InDelta(t, 1.0, callsAfterReplay.Series[0].Summary["sum"], 1e-9)

	derivedCounts := sampleCountMap(store.SpanMetricsDerivedSamples(), "metric")
	assert.Equal(t, int64(1), derivedCounts[config.SpanCallsMetricName])
	assert.Equal(t, int64(1), derivedCounts[config.SpanDurationMetricName])

	droppedCounts := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
	assert.Equal(t, int64(1), droppedCounts[SpanMetricDropReasonDuplicate])
}

func TestStore_SpanMetrics_QuantilesErrorRateGroupByAndErrorCountParity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(config.StorageConfig{
		DataDir:       t.TempDir(),
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "api-service", PublicKeys: []string{"k1"}},
	}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	baseTS := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)

	// Ingest 100 http.server transactions with known durations 1..100 ms (true p95 = 95ms).
	// Make 20 of them errors ("internal_error") across a 100s window -> 0.2 errors/sec.
	// Also ingest 10 db.query transactions so group_by=[span.op] yields 2 distinct series.
	txs := make([]model.TransactionRecord, 0, 110)
	for index := 1; index <= 100; index++ {
		status := "ok"
		if index <= 20 {
			status = "internal_error"
		}
		txs = append(txs, model.TransactionRecord{
			EventID:    "http-" + strings.Repeat("0", 4) + string(rune('a'+index/26)) + string(rune('a'+index%26)),
			TraceID:    "trace-http",
			SpanID:     "span-http",
			ProjectID:  "1",
			Timestamp:  baseTS.Add(time.Duration(index-1) * time.Second),
			Name:       "GET /items",
			Op:         "http.server",
			Status:     status,
			DurationMs: float64(index),
			Service:    "api",
			RawPayload: []byte(`{"type":"transaction","spans":[]}`),
		})
	}
	for index := 1; index <= 10; index++ {
		txs = append(txs, model.TransactionRecord{
			EventID:    "db-" + string(rune('a'+index)),
			TraceID:    "trace-db",
			SpanID:     "span-db",
			ProjectID:  "1",
			Timestamp:  baseTS.Add(time.Duration(index) * time.Second),
			Name:       "SELECT items",
			Op:         "db.query",
			Status:     "ok",
			DurationMs: 15,
			Service:    "api",
			RawPayload: []byte(`{"type":"transaction","spans":[]}`),
		})
	}

	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID:    "1",
		SentAt:       baseTS,
		Transactions: txs,
	}))
	require.NoError(t, store.Flush(ctx))

	window := 100 * time.Second
	from := baseTS
	to := baseTS.Add(window)

	// Acceptance Criterion 2: p95 over 100 transactions within DDSketch 1% relative accuracy.
	p95Res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanDurationMetricName,
		From:         from,
		To:           to,
		Step:         window,
		Aggregations: []string{"p95", "count"},
		Where:        map[string]string{config.SpanOpAttributeKey: "http.server"},
	})
	require.NoError(t, err)
	require.Len(t, p95Res.Series, 1)
	assert.InDelta(t, 100.0, p95Res.Series[0].Summary["count"], 1e-9)
	assert.InEpsilon(t, 95.0, p95Res.Series[0].Summary["p95"], 0.015)

	// Acceptance Criterion 3: rate with Step=window and Where={span.outcome: error} returns errors/sec.
	rateRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanCallsMetricName,
		From:         from,
		To:           to,
		Step:         window,
		Aggregations: []string{"rate", "sum"},
		Where:        map[string]string{config.SpanOutcomeAttributeKey: config.SpanOutcomeError},
	})
	require.NoError(t, err)
	require.Len(t, rateRes.Series, 1)
	assert.InDelta(t, 20.0, rateRes.Series[0].Summary["sum"], 1e-9)
	assert.InDelta(t, 20.0/window.Seconds(), rateRes.Series[0].Summary["rate"], 1e-6)

	// Acceptance Criterion 4: group_by=[span.op] returns one series per distinct operation.
	groupedRes, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanCallsMetricName,
		From:         from,
		To:           to,
		Step:         window,
		Aggregations: []string{"sum"},
		GroupBy:      []string{config.SpanOpAttributeKey},
	})
	require.NoError(t, err)
	require.Len(t, groupedRes.Series, 2)
	byOp := make(map[string]float64, 2)
	for _, series := range groupedRes.Series {
		byOp[series.Labels[config.SpanOpAttributeKey]] = series.Summary["sum"]
	}
	assert.InDelta(t, 100.0, byOp["http.server"], 1e-9)
	assert.InDelta(t, 10.0, byOp["db.query"], 1e-9)

	// Acceptance Criterion 5: error classification agrees with stored transaction error_count.
	summaryPage, err := store.QueryTraceSummaries(ctx, model.TraceSummaryQuery{
		Project: "1",
		From:    from.Add(-time.Minute),
		To:      to.Add(time.Minute),
		Limit:   10,
	})
	require.NoError(t, err)
	var httpTraceErrorCount int
	for _, traceSummary := range summaryPage.Traces {
		if traceSummary.TraceID == "trace-http" {
			httpTraceErrorCount = traceSummary.ErrorCount
		}
	}
	assert.Equal(t, 20, httpTraceErrorCount)
}

func TestStore_SpanMetrics_NegativeCasesAndFailureIsolation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC)

	t.Run("missing start_timestamp (zero duration) derives calls only and increments no_duration", func(t *testing.T) {
		t.Parallel()
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{
			{ID: "1", Slug: "api", PublicKeys: []string{"k1"}},
		}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Real Sentry transaction envelope without start_timestamp -> DurationMs == 0.
		rawEnvelope := strings.Join([]string{
			`{"event_id":"22222222222222222222222222222222"}`,
			`{"type":"transaction"}`,
			`{"event_id":"22222222222222222222222222222222","type":"transaction","transaction":"GET /ping","timestamp":1797343200.0,"tags":{"service":"api"},"contexts":{"trace":{"trace_id":"t1","span_id":"s1","op":"http.server","status":"ok"}}}`,
			"",
		}, "\n")
		projectCfg := config.ProjectConfig{ID: "1", Slug: "api", PublicKeys: []string{"k1"}}
		decoded, err := protocol.DecodeEnvelopeAt(
			projectCfg,
			[]byte(rawEnvelope),
			"",
			config.DefaultMaxEnvelopeBytes,
			config.DefaultMaxAttachmentBytes,
			protocol.EnvelopeLimits{},
			now,
		)
		require.NoError(t, err)
		require.Len(t, decoded.Transactions, 1)
		assert.Zero(t, decoded.Transactions[0].DurationMs)

		require.NoError(t, store.Ingest(ctx, decoded))
		require.NoError(t, store.Flush(ctx))

		names, err := store.ListMetricNames(ctx, "1")
		require.NoError(t, err)
		require.Len(t, names, 1)
		assert.Equal(t, config.SpanCallsMetricName, names[0].Name)

		dropped := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
		assert.Equal(t, int64(1), dropped[SpanMetricDropReasonNoDuration])
	})

	t.Run("disabled project derives zero series while storing transaction", func(t *testing.T) {
		t.Parallel()
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{
			{
				ID:          "1",
				Slug:        "api",
				PublicKeys:  []string{"k1"},
				SpanMetrics: config.SpanMetricsConfig{Enabled: new(false)},
			},
		}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{{
				EventID:    "tx-disabled",
				TraceID:    "trace-disabled",
				SpanID:     "span-disabled",
				Timestamp:  now,
				Name:       "GET /disabled",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 42,
				Service:    "api",
				RawPayload: []byte(`{"type":"transaction"}`),
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		names, err := store.ListMetricNames(ctx, "1")
		require.NoError(t, err)
		assert.Empty(t, names)

		txs, err := store.QueryTransactions(ctx, model.TransactionQuery{
			Project: "1",
			From:    now.Add(-time.Minute),
			To:      now.Add(time.Minute),
			Limit:   10,
		})
		require.NoError(t, err)
		require.Len(t, txs, 1)
		assert.Equal(t, "tx-disabled", txs[0].EventID)
	})

	t.Run("series budget exhaustion drops novel derived series and still persists transaction", func(t *testing.T) {
		t.Parallel()
		store, err := Open(config.StorageConfig{
			DataDir:             t.TempDir(),
			FlushInterval:       20 * time.Millisecond,
			MaxSeriesPerProject: 1,
		}, []config.ProjectConfig{
			{ID: "1", Slug: "api", PublicKeys: []string{"k1"}},
		}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Fill the single series slot with an explicit metric first.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Metrics: []model.MetricSample{{
				Timestamp: now,
				ProjectID: "1",
				Name:      "existing.metric",
				Type:      model.MetricTypeCounter,
				Value:     1,
			}},
		}))
		require.NoError(t, store.Flush(ctx))
		assert.Equal(t, 1, store.SeriesCount())

		// Ingest a transaction with a novel op: both derived series exceed budget,
		// but the transaction row MUST still be persisted.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{{
				EventID:    "tx-budget",
				TraceID:    "trace-budget",
				SpanID:     "span-budget",
				Timestamp:  now,
				Name:       "GET /budget",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 75,
				Service:    "api",
				RawPayload: []byte(`{"type":"transaction"}`),
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		txs, err := store.QueryTransactions(ctx, model.TransactionQuery{
			Project: "1",
			From:    now.Add(-time.Minute),
			To:      now.Add(time.Minute),
			Limit:   10,
		})
		require.NoError(t, err)
		require.Len(t, txs, 1)
		assert.Equal(t, "tx-budget", txs[0].EventID)

		dropped := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
		assert.Equal(t, int64(2), dropped[SpanMetricDropReasonSeriesBudget])
		assert.Equal(t, int64(2), store.DroppedOnBackpressure())
		assert.Empty(t, store.SpanMetricsDerivedSamples())
	})

	t.Run("resolveOrCreateSeries error skips derived samples and still persists transaction", func(t *testing.T) {
		t.Parallel()
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{
			{ID: "1", Slug: "api", PublicKeys: []string{"k1"}},
		}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Force resolveOrCreateSeries to return a database error by dropping
		// metric_series from meta.db while partition writes remain healthy.
		store.metaWriteMu.Lock()
		_, dropErr := store.metaWriteDB.Exec(`DROP TABLE metric_series`)
		store.metaWriteMu.Unlock()
		require.NoError(t, dropErr)

		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{{
				EventID:    "tx-resolve-err",
				TraceID:    "trace-resolve-err",
				SpanID:     "span-resolve-err",
				Timestamp:  now,
				Name:       "GET /resolve-err",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 40,
				Service:    "api",
				RawPayload: []byte(`{"type":"transaction"}`),
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		txs, err := store.QueryTransactions(ctx, model.TransactionQuery{
			Project: "1",
			From:    now.Add(-time.Minute),
			To:      now.Add(time.Minute),
			Limit:   10,
		})
		require.NoError(t, err)
		require.Len(t, txs, 1)
		assert.Equal(t, "tx-resolve-err", txs[0].EventID)

		dropped := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
		assert.Equal(t, int64(2), dropped[SpanMetricDropReasonSeriesBudget])
		assert.Equal(t, int64(2), store.DroppedOnBackpressure())
		assert.Empty(t, store.SpanMetricsDerivedSamples())
	})

	t.Run("self-telemetry envelope skips derivation and empty record ProjectID uses authenticated env.ProjectID", func(t *testing.T) {
		t.Parallel()
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{
			{ID: "1", Slug: "api", PublicKeys: []string{"k1"}},
			config.SystemSelfTelemetryProject(),
		}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Self-telemetry envelope must never derive span metrics.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID:     config.SelfTelemetryProjectID,
			SentAt:        now,
			SelfTelemetry: true,
			Transactions: []model.TransactionRecord{{
				EventID:    "tx-self",
				TraceID:    "trace-self",
				SpanID:     "span-self",
				Timestamp:  now,
				Name:       "internal",
				Op:         "internal.op",
				DurationMs: 10,
				RawPayload: []byte(`{"type":"transaction"}`),
			}},
		}))

		// Envelope with empty record ProjectID must backfill from authenticated env.ProjectID ("1").
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{{
				EventID:    "tx-backfill",
				TraceID:    "trace-backfill",
				SpanID:     "span-backfill",
				ProjectID:  "",
				Timestamp:  now,
				Name:       "GET /backfill",
				Op:         "http.server",
				Status:     "ok",
				DurationMs: 20,
				RawPayload: []byte(`{"type":"transaction"}`),
			}},
		}))
		require.NoError(t, store.Flush(ctx))

		selfNames, err := store.ListMetricNames(ctx, config.SelfTelemetryProjectID)
		require.NoError(t, err)
		assert.Empty(t, selfNames)

		proj1Names, err := store.ListMetricNames(ctx, "1")
		require.NoError(t, err)
		require.Len(t, proj1Names, 2)
	})

	t.Run("cross-project identical event_id does not collide in replay dedupe", func(t *testing.T) {
		t.Parallel()
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{
			{ID: "1", Slug: "proj-a", PublicKeys: []string{"k1"}},
			{ID: "2", Slug: "proj-b", PublicKeys: []string{"k2"}},
		}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		for _, projectID := range []string{"1", "2"} {
			require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
				ProjectID: projectID,
				SentAt:    now,
				Transactions: []model.TransactionRecord{{
					EventID:    "same-event-id",
					TraceID:    "trace-" + projectID,
					SpanID:     "span-" + projectID,
					Timestamp:  now,
					Name:       "GET /shared",
					Op:         "http.server",
					Status:     "ok",
					DurationMs: 25,
					RawPayload: []byte(`{"type":"transaction"}`),
				}},
			}))
		}
		require.NoError(t, store.Flush(ctx))

		for _, projectID := range []string{"1", "2"} {
			res, queryErr := store.QueryMetrics(ctx, model.MetricQuery{
				Project:      projectID,
				Name:         config.SpanCallsMetricName,
				From:         now.Add(-time.Minute),
				To:           now.Add(time.Minute),
				Step:         time.Minute,
				Aggregations: []string{"sum"},
			})
			require.NoError(t, queryErr)
			require.Len(t, res.Series, 1, "project %s must derive its own span.calls", projectID)
			assert.InDelta(t, 1.0, res.Series[0].Summary["sum"], 1e-9)
		}
		assert.Empty(t, store.SpanMetricsDroppedSamples())
	})
}

func TestStore_SpanMetrics_RetainedBytesAccountingAndFailedCommitRetry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := Open(config.StorageConfig{
		DataDir:       dataDir,
		FlushInterval: 20 * time.Millisecond,
	}, []config.ProjectConfig{
		{ID: "1", Slug: "enabled-proj", PublicKeys: []string{"k1"}},
		{
			ID:          "2",
			Slug:        "disabled-proj",
			PublicKeys:  []string{"k2"},
			SpanMetrics: config.SpanMetricsConfig{Enabled: new(false)},
		},
	}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)

	// Verify exact retained-byte conservation across normal, zero-duration,
	// disabled, and duplicate transaction envelopes.
	cases := []struct {
		name string
		env  *model.DecodedEnvelope
	}{
		{
			name: "normal derived transaction",
			env: &model.DecodedEnvelope{
				ProjectID: "1",
				SentAt:    now,
				Transactions: []model.TransactionRecord{{
					EventID:    "acct-normal",
					TraceID:    "t1",
					SpanID:     "s1",
					Timestamp:  now,
					Name:       "GET /a",
					Op:         "http.server",
					Status:     "ok",
					DurationMs: 50,
					RawPayload: []byte(`{"type":"transaction"}`),
				}},
			},
		},
		{
			name: "duplicate replay of normal transaction",
			env: &model.DecodedEnvelope{
				ProjectID: "1",
				SentAt:    now,
				Transactions: []model.TransactionRecord{{
					EventID:    "acct-normal",
					TraceID:    "t1",
					SpanID:     "s1",
					Timestamp:  now,
					Name:       "GET /a",
					Op:         "http.server",
					Status:     "ok",
					DurationMs: 50,
					RawPayload: []byte(`{"type":"transaction"}`),
				}},
			},
		},
		{
			name: "zero duration transaction",
			env: &model.DecodedEnvelope{
				ProjectID: "1",
				SentAt:    now,
				Transactions: []model.TransactionRecord{{
					EventID:    "acct-zero-dur",
					TraceID:    "t2",
					SpanID:     "s2",
					Timestamp:  now,
					Name:       "GET /b",
					Op:         "http.server",
					Status:     "ok",
					DurationMs: 0,
					RawPayload: []byte(`{"type":"transaction"}`),
				}},
			},
		},
		{
			name: "disabled project transaction",
			env: &model.DecodedEnvelope{
				ProjectID: "2",
				SentAt:    now,
				Transactions: []model.TransactionRecord{{
					EventID:    "acct-disabled",
					TraceID:    "t3",
					SpanID:     "s3",
					Timestamp:  now,
					Name:       "GET /c",
					Op:         "http.server",
					Status:     "ok",
					DurationMs: 80,
					RawPayload: []byte(`{"type":"transaction"}`),
				}},
			},
		},
	}

	for _, testCase := range cases {
		reserved := store.EstimateEnvelopeRetainedBytes(testCase.env)
		batchOnly := EstimateEnvelopeBatchRetainedBytes(testCase.env)
		if testCase.env.ProjectID == "2" {
			assert.Equal(t, batchOnly, reserved, "disabled project must not reserve derived span metric bytes")
		} else {
			assert.Equal(t, batchOnly+maxDerivedSpanMetricBytesPerTransaction, reserved, "enabled project must reserve derived span metric bytes")
		}
		var released atomic.Int64
		var completed atomic.Int32
		require.NoError(t, store.IngestWithCallbacks(ctx, testCase.env, IngestCallbacks{
			OnStorageRelease: func(bytes int64) {
				released.Add(bytes)
			},
			OnComplete: func() {
				completed.Add(1)
			},
		}))
		require.NoError(t, store.Flush(ctx))
		assert.Equal(t, reserved, released.Load(), "case %q: total released storage bytes must exactly equal Store.EstimateEnvelopeRetainedBytes", testCase.name)
		assert.Equal(t, int32(1), completed.Load(), "case %q: OnComplete must fire exactly once", testCase.name)
	}

	// Verify failed metric commit retains derived accumulators and holds OnComplete until retry succeeds.
	retryDay := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	blockedPath := filepath.Join(dataDir, "partitions", "2026-12-16.db")
	require.NoError(t, os.MkdirAll(blockedPath, 0o700))

	var retryCompleted atomic.Int32
	require.NoError(t, store.IngestWithCallbacks(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    retryDay,
		Transactions: []model.TransactionRecord{{
			EventID:    "acct-retry",
			TraceID:    "t-retry",
			SpanID:     "s-retry",
			Timestamp:  retryDay,
			Name:       "GET /retry",
			Op:         "http.server",
			Status:     "ok",
			DurationMs: 33,
			RawPayload: []byte(`{"type":"transaction"}`),
		}},
	}, IngestCallbacks{
		OnComplete: func() {
			retryCompleted.Add(1)
		},
	}))

	// First flush fails because partition path is a directory; derived metric
	// accumulator stays queued so completion must remain pending.
	require.Error(t, store.Flush(ctx))
	assert.Zero(t, retryCompleted.Load(), "failed metric flush must keep derived accumulator and completion held for retry")

	// Unblock partition and flush -> derived metric bucket commits and completion fires.
	require.NoError(t, os.Remove(blockedPath))
	require.NoError(t, store.Flush(ctx))
	assert.Equal(t, int32(1), retryCompleted.Load())

	res, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanCallsMetricName,
		From:         retryDay.Add(-time.Minute),
		To:           retryDay.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
	})
	require.NoError(t, err)
	require.Len(t, res.Series, 1)
	assert.InDelta(t, 1.0, res.Series[0].Summary["sum"], 1e-9)
}

func TestStore_SpanMetrics_VocabularyClosure(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)

	store, err := Open(config.StorageConfig{
		DataDir:             t.TempDir(),
		FlushInterval:       20 * time.Millisecond,
		MaxSeriesPerProject: 6,
	}, []config.ProjectConfig{
		{
			ID:          "1",
			Slug:        "vocab",
			PublicKeys:  []string{"k1"},
			SpanMetrics: config.SpanMetricsConfig{MaxRoutes: new(1)},
		},
	}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Trigger every single derived metric name and drop reason:
	// 1) Normal tx on /a -> span.calls + span.duration (2 series used, 1/1 route slot used).
	// 2) Duplicate replay -> reason=duplicate.
	// 3) Zero duration on /a -> reason=no_duration.
	// 4) Second distinct route /b -> collapses to __other__ -> reason=route_budget (2 more series -> 4/6 used).
	// 5) Control-char op -> reason=invalid_op (uses 2 more series -> 6/6 budget full).
	// 6) Novel op after budget full -> reason=series_budget.
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Transactions: []model.TransactionRecord{
			{EventID: "v-1", TraceID: "t", SpanID: "s1", Timestamp: now, Op: "http.server", Route: "/a", Status: "ok", DurationMs: 10, RawPayload: []byte(`{}`)},
			{EventID: "v-1", TraceID: "t", SpanID: "s1", Timestamp: now, Op: "http.server", Route: "/a", Status: "ok", DurationMs: 10, RawPayload: []byte(`{}`)},
			{EventID: "v-2", TraceID: "t", SpanID: "s2", Timestamp: now, Op: "http.server", Route: "/a", Status: "ok", DurationMs: 0, RawPayload: []byte(`{}`)},
			{EventID: "v-route-over", TraceID: "t", SpanID: "s2b", Timestamp: now, Op: "http.server", Route: "/b", Status: "ok", DurationMs: 10, RawPayload: []byte(`{}`)},
			{EventID: "v-4", TraceID: "t", SpanID: "s4", Timestamp: now, Op: "bad\nop", Status: "ok", DurationMs: 5, RawPayload: []byte(`{}`)},
			{EventID: "v-5", TraceID: "t", SpanID: "s5", Timestamp: now, Op: "grpc.server", Status: "ok", DurationMs: 5, RawPayload: []byte(`{}`)},
		},
	}))
	require.NoError(t, store.Flush(ctx))

	// 7) Negative duration -> reason=invalid_duration (derives span.calls into the
	// existing http.server /a series even though writeDayItems rejects the corrupt
	// negative-duration transaction row).
	require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		SentAt:    now,
		Transactions: []model.TransactionRecord{
			{EventID: "v-3", TraceID: "t", SpanID: "s3", Timestamp: now, Op: "http.server", Route: "/a", Status: "ok", DurationMs: -1, RawPayload: []byte(`{}`)},
		},
	}))
	require.Error(t, store.Flush(ctx))

	derivedCounts := sampleCountMap(store.SpanMetricsDerivedSamples(), "metric")
	for _, metricName := range SpanDerivedMetricNames {
		assert.Positive(t, derivedCounts[metricName], "expected derived counter for metric=%q", metricName)
	}
	assert.Len(t, derivedCounts, len(SpanDerivedMetricNames), "unexpected metric label emitted")

	droppedCounts := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
	for _, reason := range SpanMetricDropReasons {
		assert.Positive(t, droppedCounts[reason], "expected dropped counter for reason=%q", reason)
	}
	assert.Len(t, droppedCounts, len(SpanMetricDropReasons), "unexpected drop reason emitted")
}

func TestSpanRouteTracker_PerProjectOpBudgetLiteralOtherAndMemoryBounds(t *testing.T) {
	t.Parallel()

	tracker := newSpanRouteTracker(5)

	// max_routes == 0 disables route dimension and tracks nothing.
	route, collapsed := tracker.resolve("1", "http.server", "/orders/{id}", 0)
	assert.Empty(t, route)
	assert.False(t, collapsed)
	assert.Empty(t, tracker.snapshotProjectCounts())

	// Literal __other__ maps directly to overflow without consuming a slot or collapsing.
	route, collapsed = tracker.resolve("1", "http.server", config.SpanRouteOverflowValue, 2)
	assert.Equal(t, config.SpanRouteOverflowValue, route)
	assert.False(t, collapsed)
	assert.Empty(t, tracker.snapshotProjectCounts())

	// First two real routes are admitted for ("1", "http.server"); re-seeing them is idempotent.
	route, collapsed = tracker.resolve("1", "http.server", "/orders/{id}", 2)
	assert.Equal(t, "/orders/{id}", route)
	assert.False(t, collapsed)

	route, collapsed = tracker.resolve("1", "http.server", "/health", 2)
	assert.Equal(t, "/health", route)
	assert.False(t, collapsed)

	route, collapsed = tracker.resolve("1", "http.server", "/orders/{id}", 2)
	assert.Equal(t, "/orders/{id}", route)
	assert.False(t, collapsed)

	// Third distinct route for ("1", "http.server") collapses to __other__.
	route, collapsed = tracker.resolve("1", "http.server", "/checkout", 2)
	assert.Equal(t, config.SpanRouteOverflowValue, route)
	assert.True(t, collapsed)
	assert.Equal(t, 2, tracker.snapshotProjectCounts()["1"])

	// Shared route "/health" admitted under a different op ("http.client") uses
	// http.client's independent budget and counts toward projectEntries, but
	// must NOT double-count distinct routes in snapshotProjectCounts.
	route, collapsed = tracker.resolve("1", "http.client", "/health", 2)
	assert.Equal(t, "/health", route)
	assert.False(t, collapsed)
	assert.Equal(t, 3, tracker.projectEntries["1"])
	assert.Equal(t, 2, tracker.snapshotProjectCounts()["1"], "shared route across ops must not double-count project distinct routes")

	// Second distinct route under http.client increments distinct routes to 3.
	route, collapsed = tracker.resolve("1", "http.client", "/upstream/{id}", 2)
	assert.Equal(t, "/upstream/{id}", route)
	assert.False(t, collapsed)
	assert.Equal(t, 4, tracker.projectEntries["1"])
	assert.Equal(t, 3, tracker.snapshotProjectCounts()["1"])

	// Different project has an isolated budget.
	route, collapsed = tracker.resolve("2", "http.server", "/orders/{id}", 1)
	assert.Equal(t, "/orders/{id}", route)
	assert.False(t, collapsed)
	assert.Equal(t, 1, tracker.snapshotProjectCounts()["2"])

	// Per-project entry cap (5) bounds memory across arbitrary distinct ops without allocating empty buckets.
	_, collapsed = tracker.resolve("1", "op-a", "/r1", 2)
	assert.False(t, collapsed)
	assert.Equal(t, 5, tracker.projectEntries["1"])
	assert.Equal(t, 4, tracker.snapshotProjectCounts()["1"])

	bucketsBefore := len(tracker.byBucket)
	route, collapsed = tracker.resolve("1", "untrusted-random-op", "/r2", 2)
	assert.Equal(t, config.SpanRouteOverflowValue, route)
	assert.True(t, collapsed)
	assert.Len(t, tracker.byBucket, bucketsBefore, "rejected untrusted op must not allocate a bucket")
	assert.Equal(t, 5, tracker.projectEntries["1"])
	assert.Equal(t, 4, tracker.snapshotProjectCounts()["1"])

	// Backing-buffer detachment: sliced substrings from large padded buffers
	// must be cloned before retention in tracker maps or returned op/route values.
	paddedRouteSrc := strings.Repeat(" ", 64<<10) + "/detached/{id}" + strings.Repeat(" ", 64<<10)
	trimmedRouteSlice := strings.TrimSpace(paddedRouteSrc)
	paddedOpSrc := strings.Repeat(" ", 64<<10) + "http.server" + strings.Repeat(" ", 64<<10)
	trimmedOpSlice := strings.TrimSpace(paddedOpSrc)
	paddedProjSrc := strings.Repeat(" ", 64<<10) + "proj-clone" + strings.Repeat(" ", 64<<10)
	trimmedProjSlice := strings.TrimSpace(paddedProjSrc)

	normOp, invalidOp := normalizeSpanOp(trimmedOpSlice)
	assert.False(t, invalidOp)
	assert.Equal(t, "http.server", normOp)
	assert.NotSame(t, unsafe.StringData(trimmedOpSlice), unsafe.StringData(normOp), "normalizeSpanOp must detach backing buffer")

	cloneTracker := newSpanRouteTracker(8)
	resolved, collapsed := cloneTracker.resolve(trimmedProjSlice, trimmedOpSlice, trimmedRouteSlice, 4)
	assert.False(t, collapsed)
	assert.Equal(t, "/detached/{id}", resolved)
	assert.NotSame(t, unsafe.StringData(trimmedRouteSlice), unsafe.StringData(resolved), "resolve must detach returned route")

	for bucketKey, routeSet := range cloneTracker.byBucket {
		assert.NotSame(t, unsafe.StringData(trimmedProjSlice), unsafe.StringData(bucketKey.projectID), "bucket projectID must be detached")
		assert.NotSame(t, unsafe.StringData(trimmedOpSlice), unsafe.StringData(bucketKey.op), "bucket op must be detached")
		for storedRoute := range routeSet {
			assert.NotSame(t, unsafe.StringData(trimmedRouteSlice), unsafe.StringData(storedRoute), "bucket route must be detached")
		}
	}
	for storedProj, routeSet := range cloneTracker.projectRoutes {
		assert.NotSame(t, unsafe.StringData(trimmedProjSlice), unsafe.StringData(storedProj), "projectRoutes key must be detached")
		for storedRoute := range routeSet {
			assert.NotSame(t, unsafe.StringData(trimmedRouteSlice), unsafe.StringData(storedRoute), "projectRoutes entry must be detached")
		}
	}

	// Concurrent snapshot reads remain race-free while writerLoop resolves routes.
	raceTracker := newSpanRouteTracker(64)
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 50 {
			_ = raceTracker.snapshotProjectCounts()
		}
	})
	for index := range 32 {
		_, _ = raceTracker.resolve("p", "http.server", "/r/"+strings.Repeat("a", index+1), 16)
	}
	wg.Wait()
	assert.Equal(t, 16, raceTracker.snapshotProjectCounts()["p"])
}

func TestStore_SpanMetrics_RouteBudgetOverflowRawURLRejectionAndMaxRoutesZero(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := time.Date(2026, 12, 15, 17, 0, 0, 0, time.UTC)

	t.Run("raw numeric transaction names omit span.route and produce one series per op", func(t *testing.T) {
		t.Parallel()

		projectCfg := config.ProjectConfig{ID: "1", Slug: "api", PublicKeys: []string{"k1"}}
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{projectCfg}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		for idx, orderID := range []string{"8831", "8832", "8833"} {
			eventID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + string(rune('1'+idx))
			rawEnv := strings.Join([]string{
				`{"event_id":"` + eventID + `"}`,
				`{"type":"transaction"}`,
				`{"event_id":"` + eventID + `","type":"transaction","transaction":"/orders/` + orderID + `","start_timestamp":1797354000.0,"timestamp":1797354000.100,"tags":{"service":"api"},"contexts":{"trace":{"trace_id":"t1","span_id":"s1","op":"http.server","status":"ok"}}}`,
				"",
			}, "\n")
			decoded, decodeErr := protocol.DecodeEnvelopeAt(
				projectCfg,
				[]byte(rawEnv),
				"",
				config.DefaultMaxEnvelopeBytes,
				config.DefaultMaxAttachmentBytes,
				protocol.EnvelopeLimits{},
				now,
			)
			require.NoError(t, decodeErr)
			require.Len(t, decoded.Transactions, 1)
			assert.Empty(t, decoded.Transactions[0].Route)
			require.NoError(t, store.Ingest(ctx, decoded))
		}
		require.NoError(t, store.Flush(ctx))

		names, err := store.ListMetricNames(ctx, "1")
		require.NoError(t, err)
		require.Len(t, names, 2)
		for _, info := range names {
			assert.Equal(t, 1, info.Series, "metric %s must have exactly one series per op, not one per order id", info.Name)
			_, hasRouteAttr := info.Attributes[config.SpanRouteAttributeKey]
			assert.False(t, hasRouteAttr, "metric %s must omit span.route for raw URLs", info.Name)
		}
		assert.Equal(t, int64(0), sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")["1"])
	})

	t.Run("max_routes 2 yields two real routes plus __other__, merges literal __other__, and dedupe preserves budget", func(t *testing.T) {
		t.Parallel()

		projectCfg := config.ProjectConfig{
			ID:          "1",
			Slug:        "api",
			PublicKeys:  []string{"k1"},
			SpanMetrics: config.SpanMetricsConfig{MaxRoutes: new(2)},
		}
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{projectCfg}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		ingestDecoded := func(t *testing.T, txJSON string) {
			t.Helper()
			rawEnv := "{\"sent_at\":\"2026-12-15T17:00:00Z\"}\n{\"type\":\"transaction\"}\n" + txJSON + "\n"
			decoded, decodeErr := protocol.DecodeEnvelopeAt(
				projectCfg,
				[]byte(rawEnv),
				"",
				config.DefaultMaxEnvelopeBytes,
				config.DefaultMaxAttachmentBytes,
				protocol.EnvelopeLimits{},
				now,
			)
			require.NoError(t, decodeErr)

			reserved := store.EstimateEnvelopeRetainedBytes(decoded)
			var released atomic.Int64
			require.NoError(t, store.IngestWithCallbacks(ctx, decoded, IngestCallbacks{
				OnStorageRelease: func(bytes int64) { released.Add(bytes) },
			}))
			require.NoError(t, store.Flush(ctx))
			assert.Equal(t, reserved, released.Load(), "retained-byte reservation must balance exactly")
		}

		// Literal __other__ first: goes straight into overflow bucket without taking a real slot or incrementing route_budget.
		ingestDecoded(t, `{"event_id":"e0","type":"transaction","transaction":"/raw/1","start_timestamp":1797354000.0,"timestamp":1797354000.050,"contexts":{"trace":{"trace_id":"t0","span_id":"s0","op":"http.server","status":"ok","data":{"http.route":"__other__"}}}}`)
		assert.Equal(t, int64(0), sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")[SpanMetricDropReasonRouteBudget])
		assert.Equal(t, int64(0), sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")["1"])

		// Route 1 via http.route (wins over tags.route).
		txRoute1 := `{"event_id":"e1","type":"transaction","transaction":"GET /orders/{id}","start_timestamp":1797354000.0,"timestamp":1797354000.100,"tags":{"route":"/ignored"},"contexts":{"trace":{"trace_id":"t1","span_id":"s1","op":"http.server","status":"ok","data":{"http.route":"/orders/{id}"}}}}`
		ingestDecoded(t, txRoute1)
		// Replay of e1: deduplicated before route tracker; does not consume budget or increment route_budget.
		ingestDecoded(t, txRoute1)

		// Route 2 via tags.route when contexts.trace.data is a JSON string (Acceptance Criteria 6 & 9).
		ingestDecoded(t, `{"event_id":"e2","type":"transaction","transaction":"/raw/2","start_timestamp":1797354000.0,"timestamp":1797354000.080,"tags":{"route":"/checkout"},"contexts":{"trace":{"trace_id":"t2","span_id":"s2","op":"http.server","status":"ok","data":"not-an-object"}}}`)

		// Route 3 exceeds max_routes=2 -> collapses into __other__ and increments route_budget once.
		txRoute3 := `{"event_id":"e3","type":"transaction","transaction":"/raw/3","start_timestamp":1797354000.0,"timestamp":1797354000.090,"contexts":{"trace":{"trace_id":"t3","span_id":"s3","op":"http.server","status":"ok","data":{"http.route":"/users/{id}"}}}}`
		ingestDecoded(t, txRoute3)
		// Replaying e3 is deduplicated and does not double-increment route_budget.
		ingestDecoded(t, txRoute3)

		// UUID in http.route (Acceptance Criterion 7): rejected, not normalized, span.route omitted.
		ingestDecoded(t, `{"event_id":"e4","type":"transaction","transaction":"/orders/550e8400-e29b-41d4-a716-446655440000","start_timestamp":1797354000.0,"timestamp":1797354000.070,"contexts":{"trace":{"trace_id":"t4","span_id":"s4","op":"http.server","status":"ok","data":{"http.route":"/orders/550e8400-e29b-41d4-a716-446655440000"}}}}`)

		callsRes, err := store.QueryMetrics(ctx, model.MetricQuery{
			Project:      "1",
			Name:         config.SpanCallsMetricName,
			From:         now.Add(-time.Minute),
			To:           now.Add(time.Minute),
			Step:         time.Minute,
			Aggregations: []string{"sum"},
			GroupBy:      []string{config.SpanRouteAttributeKey},
		})
		require.NoError(t, err)

		sumByRoute := make(map[string]float64, len(callsRes.Series))
		for _, series := range callsRes.Series {
			sumByRoute[series.Labels[config.SpanRouteAttributeKey]] = series.Summary["sum"]
		}
		assert.InDelta(t, 1.0, sumByRoute["/orders/{id}"], 1e-9)
		assert.InDelta(t, 1.0, sumByRoute["/checkout"], 1e-9)
		// Literal __other__ (e0) and collapsed /users/{id} (e3) share one __other__ series with sum == 2.
		assert.InDelta(t, 2.0, sumByRoute[config.SpanRouteOverflowValue], 1e-9)
		// Rejected UUID route (e4) has no span.route attribute (empty group label).
		assert.InDelta(t, 1.0, sumByRoute[""], 1e-9)
		assert.Len(t, sumByRoute, 4)

		dropped := sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")
		assert.Equal(t, int64(1), dropped[SpanMetricDropReasonRouteBudget])
		assert.Equal(t, int64(2), dropped[SpanMetricDropReasonDuplicate])
		assert.Equal(t, int64(2), sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")["1"])
	})

	t.Run("max_routes 0 omits span.route from every derived series", func(t *testing.T) {
		t.Parallel()

		projectCfg := config.ProjectConfig{
			ID:          "1",
			Slug:        "api",
			PublicKeys:  []string{"k1"},
			SpanMetrics: config.SpanMetricsConfig{MaxRoutes: new(0)},
		}
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{projectCfg}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		env := &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{
				{EventID: "z1", TraceID: "t1", SpanID: "s1", Timestamp: now, Name: "GET /orders/{id}", Route: "/orders/{id}", Op: "http.server", Status: "ok", DurationMs: 25, RawPayload: []byte(`{}`)},
				{EventID: "z2", TraceID: "t2", SpanID: "s2", Timestamp: now, Name: "GET /checkout", Route: "/checkout", Op: "http.server", Status: "ok", DurationMs: 35, RawPayload: []byte(`{}`)},
			},
		}
		reserved := store.EstimateEnvelopeRetainedBytes(env)
		var released atomic.Int64
		require.NoError(t, store.IngestWithCallbacks(ctx, env, IngestCallbacks{
			OnStorageRelease: func(bytes int64) { released.Add(bytes) },
		}))
		require.NoError(t, store.Flush(ctx))
		assert.Equal(t, reserved, released.Load())

		names, err := store.ListMetricNames(ctx, "1")
		require.NoError(t, err)
		require.Len(t, names, 2)
		for _, info := range names {
			assert.Equal(t, 1, info.Series)
			_, hasRoute := info.Attributes[config.SpanRouteAttributeKey]
			assert.False(t, hasRoute, "max_routes=0 must omit span.route from %s", info.Name)
		}
		assert.Equal(t, int64(0), sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")["1"])
		assert.Empty(t, store.SpanMetricsDroppedSamples())
	})

	t.Run("shared route across operations reports one distinct route while keeping independent per-op budgets", func(t *testing.T) {
		t.Parallel()

		projectCfg := config.ProjectConfig{
			ID:          "1",
			Slug:        "api",
			PublicKeys:  []string{"k1"},
			SpanMetrics: config.SpanMetricsConfig{MaxRoutes: new(2)},
		}
		store, err := Open(config.StorageConfig{
			DataDir:       t.TempDir(),
			FlushInterval: 20 * time.Millisecond,
		}, []config.ProjectConfig{projectCfg}, fixedClock(time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		// Ingest /health under both http.server and http.client.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{
				{EventID: "sh-1", TraceID: "t1", SpanID: "s1", Timestamp: now, Name: "GET /health", Route: "/health", Op: "http.server", Status: "ok", DurationMs: 10, RawPayload: []byte(`{}`)},
				{EventID: "sh-2", TraceID: "t2", SpanID: "s2", Timestamp: now, Name: "GET /health", Route: "/health", Op: "http.client", Status: "ok", DurationMs: 12, RawPayload: []byte(`{}`)},
			},
		}))
		require.NoError(t, store.Flush(ctx))

		// Distinct route gauge must report 1 (not 2).
		assert.Equal(t, int64(1), sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")["1"])
		assert.Empty(t, store.SpanMetricsDroppedSamples())

		// Fill http.server's second slot (/orders/{id}) and overflow with /checkout.
		// http.client still has 1 free slot (/upstream/{id}), proving per-op budgets remain independent.
		require.NoError(t, store.Ingest(ctx, &model.DecodedEnvelope{
			ProjectID: "1",
			SentAt:    now,
			Transactions: []model.TransactionRecord{
				{EventID: "sh-3", TraceID: "t3", SpanID: "s3", Timestamp: now, Name: "GET /orders/{id}", Route: "/orders/{id}", Op: "http.server", Status: "ok", DurationMs: 20, RawPayload: []byte(`{}`)},
				{EventID: "sh-4", TraceID: "t4", SpanID: "s4", Timestamp: now, Name: "POST /checkout", Route: "/checkout", Op: "http.server", Status: "ok", DurationMs: 30, RawPayload: []byte(`{}`)},
				{EventID: "sh-5", TraceID: "t5", SpanID: "s5", Timestamp: now, Name: "GET /upstream/{id}", Route: "/upstream/{id}", Op: "http.client", Status: "ok", DurationMs: 15, RawPayload: []byte(`{}`)},
			},
		}))
		require.NoError(t, store.Flush(ctx))

		// Distinct routes: /health, /orders/{id}, /upstream/{id} = 3; /checkout collapsed once on http.server.
		assert.Equal(t, int64(3), sampleCountMap(store.SpanMetricsRoutesSamples(), "project_id")["1"])
		assert.Equal(t, int64(1), sampleCountMap(store.SpanMetricsDroppedSamples(), "reason")[SpanMetricDropReasonRouteBudget])
	})
}
