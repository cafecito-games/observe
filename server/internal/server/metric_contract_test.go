// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/storage"
)

func buildTraceMetricEnvelopeRaw(t *testing.T, sentAt string, itemsJSON string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if sentAt != "" {
		header, err := json.Marshal(map[string]any{"sent_at": sentAt})
		require.NoError(t, err)
		buf.Write(header)
	} else {
		buf.WriteString("{}")
	}
	buf.WriteByte('\n')

	itemHeader, err := json.Marshal(map[string]any{
		"type":   "trace_metric",
		"length": len(itemsJSON),
	})
	require.NoError(t, err)
	buf.Write(itemHeader)
	buf.WriteByte('\n')
	buf.WriteString(itemsJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func buildMixedLogAndMetricEnvelope(t *testing.T, sentAt string, logBody string, itemsJSON string) []byte {
	t.Helper()
	var buf bytes.Buffer
	header, err := json.Marshal(map[string]any{"sent_at": sentAt})
	require.NoError(t, err)
	buf.Write(header)
	buf.WriteByte('\n')

	logPayload, err := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"timestamp": sentAt,
				"level":     "info",
				"body":      logBody,
			},
		},
	})
	require.NoError(t, err)
	logHeader, err := json.Marshal(map[string]any{
		"type":   "log",
		"length": len(logPayload),
	})
	require.NoError(t, err)
	buf.Write(logHeader)
	buf.WriteByte('\n')
	buf.Write(logPayload)
	buf.WriteByte('\n')

	metricHeader, err := json.Marshal(map[string]any{
		"type":   "trace_metric",
		"length": len(itemsJSON),
	})
	require.NoError(t, err)
	buf.Write(metricHeader)
	buf.WriteByte('\n')
	buf.WriteString(itemsJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func startMetricContractTestServer(
	t *testing.T,
	contract *config.MetricContractConfig,
	clock func() time.Time,
) (*Server, *storage.Store) {
	t.Helper()

	cfg := newTestConfig(t)
	cfg.Projects[0].MetricContract = contract
	return startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(clock)}, WithMetricContractClock(clock))
}

func TestMetricContractValidKindsMatchModelMetricTypes(t *testing.T) {
	t.Parallel()

	expected := []string{
		string(model.MetricTypeCounter),
		string(model.MetricTypeGauge),
		string(model.MetricTypeDistribution),
	}
	assert.Equal(t, expected, config.ValidMetricKinds)
}

func TestMetricContract_NumericRangeAndStrictDecodeBoundaries(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		Metrics: []config.MetricRuleConfig{
			{
				Name: "client.fps",
				Kind: config.MetricKindDistribution,
				Min:  new(0.0),
				Max:  new(1000.0),
			},
			{
				Name: "client.clicks",
				Kind: config.MetricKindCounter,
				Min:  new(1.0),
				Max:  new(10.0),
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowRFC3339 := fixedNow.Format(time.RFC3339Nano)

	// Exact min (0) and exact max (1000) pass.
	rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowRFC3339,
		`{"items":[{"name":"client.fps","type":"distribution","value":0},{"name":"client.fps","type":"distribution","value":1000}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Sentry "count" alias normalizes to "counter" and matches kind: counter.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowRFC3339,
		`{"items":[{"name":"client.clicks","type":"count","value":1}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Drain accepted requests so every subsequent rejected request can assert
	// zero inflight reservation deterministically.
	require.NoError(t, srv.Flush(context.Background()))

	rejectCases := []struct {
		name      string
		itemsJSON string
	}{
		{
			name:      "below min (min - eps)",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":-0.0001}]}`,
		},
		{
			name:      "above max (max + eps)",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":1000.0001}]}`,
		},
		{
			name:      "string NaN value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"NaN"}]}`,
		},
		{
			name:      "string +Inf value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"Infinity"}]}`,
		},
		{
			name:      "string -Inf value",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":"-Infinity"}]}`,
		},
		{
			name:      "float overflow +Inf",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":1e309}]}`,
		},
		{
			name:      "float overflow -Inf",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":-1e309}]}`,
		},
		{
			name:      "wrong metric kind",
			itemsJSON: `{"items":[{"name":"client.fps","type":"gauge","value":60}]}`,
		},
		{
			name:      "undeclared metric name",
			itemsJSON: `{"items":[{"name":"client.undeclared","type":"gauge","value":1}]}`,
		},
		{
			name:      "unknown JSON field on metric item",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"unexpected":true}]}`,
		},
		{
			name:      "case-different unknown JSON field on metric item",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":9999,"VALUE":60}]}`,
		},
		{
			name:      "malformed timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":"bogus"}]}`,
		},
		{
			name:      "explicit null timestamp",
			itemsJSON: `{"items":[{"name":"client.fps","type":"distribution","value":60,"timestamp":null}]}`,
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowRFC3339, tc.itemsJSON))
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Zero(t, srv.budget.inflightBytes(), "rejected request must release byte reservation")
		})
	}

	// Direct enforcer NaN / +Inf / -Inf checks for programmatic samples.
	for _, badVal := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		violation := srv.metricContracts.validateSchema("1", []model.MetricSample{
			{
				Timestamp: fixedNow,
				ProjectID: "1",
				Name:      "client.fps",
				Type:      model.MetricTypeDistribution,
				Value:     badVal,
			},
		}, fixedNow)
		require.NotNil(t, violation)
		assert.Equal(t, http.StatusBadRequest, violation.statusCode)
		assert.Equal(t, rejectReasonMetricContractViolation, violation.reason)
	}

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, int64(len(rejectCases)), srv.budget.rejectionCounts()[rejectReasonMetricContractViolation])
	assert.Equal(t, int64(3), store.IngestItemCounts().Metrics, "only the 3 valid samples must persist")
}

func TestMetricContract_TimestampSkewDefaultAndPerMetricOverride(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		MaxPastAge:    24 * time.Hour,
		MaxFutureSkew: 5 * time.Minute,
		Metrics: []config.MetricRuleConfig{
			{
				// Inherits contract default: 24h past, 5m future.
				Name: "client.default_skew",
				Kind: config.MetricKindGauge,
			},
			{
				// Overrides both: 1h past, 2m future.
				Name:          "client.override_skew",
				Kind:          config.MetricKindGauge,
				MaxPastAge:    time.Hour,
				MaxFutureSkew: 2 * time.Minute,
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()

	sendAt := func(metricName string, ts time.Time) *httptest.ResponseRecorder {
		payload := fmt.Sprintf(
			`{"items":[{"name":%q,"type":"gauge","value":42,"timestamp":%q}]}`,
			metricName, ts.Format(time.RFC3339Nano),
		)
		return postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, fixedNow.Format(time.RFC3339Nano), payload))
	}

	// Default skew exact boundaries pass.
	assert.Equal(t, http.StatusOK, sendAt("client.default_skew", fixedNow.Add(-24*time.Hour)).Code)
	assert.Equal(t, http.StatusOK, sendAt("client.default_skew", fixedNow.Add(5*time.Minute)).Code)
	// Default skew 1ns outside bounds rejected.
	assert.Equal(t, http.StatusBadRequest, sendAt("client.default_skew", fixedNow.Add(-24*time.Hour-time.Nanosecond)).Code)
	assert.Equal(t, http.StatusBadRequest, sendAt("client.default_skew", fixedNow.Add(5*time.Minute+time.Nanosecond)).Code)

	// Per-metric override exact boundaries pass.
	assert.Equal(t, http.StatusOK, sendAt("client.override_skew", fixedNow.Add(-time.Hour)).Code)
	assert.Equal(t, http.StatusOK, sendAt("client.override_skew", fixedNow.Add(2*time.Minute)).Code)
	// Per-metric override 1ns outside bounds rejected (even though inside contract default).
	assert.Equal(t, http.StatusBadRequest, sendAt("client.override_skew", fixedNow.Add(-time.Hour-time.Nanosecond)).Code)
	assert.Equal(t, http.StatusBadRequest, sendAt("client.override_skew", fixedNow.Add(2*time.Minute+time.Nanosecond)).Code)

	// Omitted item timestamp falls back to envelope sent_at, which is validated.
	staleSentAt := fixedNow.Add(-2 * time.Hour).Format(time.RFC3339Nano)
	rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, staleSentAt,
		`{"items":[{"name":"client.override_skew","type":"gauge","value":42}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Omitted envelope sent_at and item timestamp fall back to injectable clock (fixedNow).
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, "",
		`{"items":[{"name":"client.override_skew","type":"gauge","value":42}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, int64(5), store.IngestItemCounts().Metrics)
	assert.Equal(t, int64(5), srv.budget.rejectionCounts()[rejectReasonMetricContractViolation])
}

func TestMetricContract_TagValidationAndCanonicalOrdering(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:              "client.fps",
				Kind:              config.MetricKindDistribution,
				MaxTags:           2,
				MaxTagValueLength: 6,
				AllowUnknownTags:  false,
				AllowedTags: map[string][]string{
					"platform": {"ios", "web"},
					"release":  {},
				},
				MaxSeries: 1,
			},
			{
				Name:              "client.flex",
				Kind:              config.MetricKindGauge,
				MaxTags:           3,
				MaxTagValueLength: 8,
				AllowUnknownTags:  true,
				AllowedTags: map[string][]string{
					"platform": {"ios", "web"},
				},
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	// Unknown tag rejected when allow_unknown_tags: false.
	rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"region":"us"}}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Disallowed tag value rejected.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"platform":"xbox"}}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Tag value exceeding max_tag_value_length (UTF-8 bytes: "1234567" is 7 > 6; "éééa" is 7 bytes > 6).
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"release":"1234567"}}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"release":"éééa"}}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Exceeding max_tags rejected even when allow_unknown_tags: true.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.flex","type":"gauge","value":1,"attributes":{"platform":"ios","a":"1","b":"2","c":"3"}}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// With allow_unknown_tags: true, unknown keys pass but declared key's allowlist still applies.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.flex","type":"gauge","value":1,"attributes":{"platform":"ios","custom":"ok"}}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.flex","type":"gauge","value":1,"attributes":{"platform":"xbox","custom":"ok"}}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Equivalent tag ordering consumes only ONE series slot (max_series = 1).
	// Order 1: platform then release (exact 6-byte UTF-8 "ééé" = 6 bytes).
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"platform":"ios","release":"ééé"}}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Order 2: release then platform — MUST map to the exact same canonical series and succeed!
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":61,"attributes":{"release":"ééé","platform":"ios"}}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	// A distinct series now hits max_series = 1 -> HTTP 429.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":62,"attributes":{"platform":"web","release":"ééé"}}]}`))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	require.NoError(t, srv.Flush(context.Background()))
	// Exactly 1 series for client.fps + 1 series for client.flex = 2 persistent series in meta.db.
	assert.Equal(t, 2, store.SeriesCount())
}

func TestMetricContract_SeriesQuotaExistingPermittedAndWindowRollover(t *testing.T) {
	t.Parallel()

	var clockMu sync.Mutex
	currentTime := time.Date(2026, 6, 1, 12, 10, 0, 0, time.UTC) // 50 minutes until 13:00 rollover
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	}

	contract := &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   2,
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, clock)
	handler := srv.ingestHandler()

	sendBucket := func(bucket string, val float64) *httptest.ResponseRecorder {
		ts := clock().Format(time.RFC3339Nano)
		payload := fmt.Sprintf(
			`{"items":[{"name":"client.fps","type":"distribution","value":%g,"attributes":{"bucket":%q}}]}`,
			val, bucket,
		)
		return postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, ts, payload))
	}

	// Fill quota with 2 distinct series and drain so inflight bytes return to 0.
	assert.Equal(t, http.StatusOK, sendBucket("s1", 60).Code)
	assert.Equal(t, http.StatusOK, sendBucket("s2", 61).Code)
	require.NoError(t, srv.Flush(context.Background()))

	// New series s3 is rejected with HTTP 429 + Retry-After + X-Sentry-Rate-Limits.
	rec := sendBucket("s3", 62)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	retryAfter, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	require.NoError(t, err)
	assert.Equal(t, 50*60, retryAfter, "Retry-After must match seconds until next aligned window rollover")
	assert.Equal(t, fmt.Sprintf("%d:metric_bucket:project", retryAfter), rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Zero(t, srv.budget.inflightBytes())

	// Existing series s1 and s2 MUST remain permitted while quota is full!
	assert.Equal(t, http.StatusOK, sendBucket("s1", 63).Code)
	assert.Equal(t, http.StatusOK, sendBucket("s2", 64).Code)

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, 2, store.SeriesCount(), "rejected s3 must not allocate a persistent series row")
	assert.Equal(t, int64(4), store.IngestItemCounts().Metrics)

	// Advance fake clock across the 13:00 window boundary.
	clockMu.Lock()
	currentTime = time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC)
	clockMu.Unlock()

	// New series s3 and s4 are now permitted in the fresh window.
	assert.Equal(t, http.StatusOK, sendBucket("s3", 65).Code)
	assert.Equal(t, http.StatusOK, sendBucket("s4", 66).Code)
	// And s5 exceeds the new window's cap of 2.
	assert.Equal(t, http.StatusTooManyRequests, sendBucket("s5", 67).Code)

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, 4, store.SeriesCount())
	assert.Equal(t, int64(2), srv.budget.rejectionCounts()[rejectReasonMetricSeriesQuota])
}

func TestMetricContract_ConcurrentSeriesCreationNeverExceedsCap(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	const maxSeries = 5
	const workers = 32

	contract := &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				AllowedTags: map[string][]string{"worker": {}},
				MaxSeries:   maxSeries,
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	startGate := make(chan struct{})
	var accepted atomic.Int64
	var quotaRejected atomic.Int64
	var wg sync.WaitGroup

	bodies := make([][]byte, workers)
	for workerID := range workers {
		payload := fmt.Sprintf(
			`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"worker":"w-%d"}}]}`,
			workerID,
		)
		bodies[workerID] = buildTraceMetricEnvelopeRaw(t, nowStr, payload)
	}

	for workerID := range workers {
		wg.Add(1)
		go func(id int, body []byte) {
			defer wg.Done()
			<-startGate
			rec := postEnvelope(t, handler, body)
			switch rec.Code {
			case http.StatusOK:
				accepted.Add(1)
			case http.StatusTooManyRequests:
				quotaRejected.Add(1)
			default:
				t.Errorf("unexpected status %d for worker %d: %s", rec.Code, id, rec.Body.String())
			}
		}(workerID, bodies[workerID])
	}

	close(startGate)
	wg.Wait()

	assert.Equal(t, int64(maxSeries), accepted.Load(), "concurrent creation must admit exactly max_series distinct series")
	assert.Equal(t, int64(workers-maxSeries), quotaRejected.Load())

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, maxSeries, store.SeriesCount(), "meta.db must never exceed max_series persistent rows")
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestMetricContract_MixedBatchAtomicityNoPartialWritesOrLeakedSlots(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				Min:         new(0.0),
				Max:         new(1000.0),
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
			{
				Name:        "client.latency",
				Kind:        config.MetricKindGauge,
				Min:         new(0.0),
				Max:         new(5000.0),
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	// 1. Mixed batch: valid log + valid client.fps (new series) + out-of-range client.fps -> HTTP 400.
	// Neither the log nor the first metric may persist, and client.fps's 1 series slot must remain unused.
	rec := postEnvelope(t, handler, buildMixedLogAndMetricEnvelope(
		t, nowStr, "must-not-persist",
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"leaked-check-1"}},{"name":"client.fps","type":"distribution","value":9999,"attributes":{"bucket":"bad"}}]}`,
	))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 2. Mixed batch: valid client.fps (new series) + unknown JSON field on second item -> HTTP 400 in strict decode.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(
		t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"leaked-check-2"}},{"name":"client.fps","type":"distribution","value":60,"bogus":1}]}`,
	))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 3. Mixed batch trying to create 2 distinct series on client.fps (max_series = 1) -> HTTP 429.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(
		t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"a"}},{"name":"client.fps","type":"distribution","value":61,"attributes":{"bucket":"b"}}]}`,
	))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Verify zero records and zero persistent series exist so far.
	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, 0, store.SeriesCount())
	assert.Equal(t, int64(0), store.IngestItemCounts().Metrics)
	assert.Equal(t, int64(0), store.IngestItemCounts().Logs)

	// 4. Fill client.latency's 1 slot, leaving client.fps at 0 slots.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(
		t, nowStr,
		`{"items":[{"name":"client.latency","type":"gauge","value":20,"attributes":{"bucket":"lat-1"}}]}`,
	))
	assert.Equal(t, http.StatusOK, rec.Code)

	// 5. Cross-metric mixed batch: valid new series for client.fps (would fit!) + new series for client.latency (exceeds cap!) -> HTTP 429.
	// client.fps must NOT leak its slot from this rejected batch.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(
		t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"fps-must-not-leak"}},{"name":"client.latency","type":"gauge","value":25,"attributes":{"bucket":"lat-2"}}]}`,
	))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)

	// Prove client.fps still has its 1 slot available by admitting a brand-new series now.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(
		t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"fps-real"}}]}`,
	))
	assert.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, 2, store.SeriesCount(), "only lat-1 and fps-real should exist in meta.db")
	assert.Equal(t, int64(2), store.IngestItemCounts().Metrics)
	assert.Equal(t, int64(0), store.IngestItemCounts().Logs)
	assert.Zero(t, srv.budget.inflightBytes())
}

func TestMetricContract_QueueFullDoesNotLeakSeriesSlot(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
		},
	}

	enforcer, err := newMetricContractEnforcer([]config.ProjectConfig{
		{ID: "1", MetricContract: contract},
	}, 50000, func() time.Time { return fixedNow })
	require.NoError(t, err)

	sampleA := []model.MetricSample{{
		Timestamp:  fixedNow,
		ProjectID:  "1",
		Name:       "client.fps",
		Type:       model.MetricTypeDistribution,
		Value:      60,
		Attributes: map[string]any{"bucket": "a"},
	}}
	sampleB := []model.MetricSample{{
		Timestamp:  fixedNow,
		ProjectID:  "1",
		Name:       "client.fps",
		Type:       model.MetricTypeDistribution,
		Value:      60,
		Attributes: map[string]any{"bucket": "b"},
	}}

	// Simulate queue-full commit returning false for sampleA.
	violation := enforcer.admitSeries("1", sampleA, func() bool { return false })
	assert.Nil(t, violation)

	// Because commit returned false, sampleB must still fit in the 1-series budget.
	violation = enforcer.admitSeries("1", sampleB, func() bool { return true })
	assert.Nil(t, violation)

	// Now sampleA must be refused since sampleB legitimately owns the single slot.
	violation = enforcer.admitSeries("1", sampleA, func() bool { return true })
	require.NotNil(t, violation)
	assert.Equal(t, http.StatusTooManyRequests, violation.statusCode)
	assert.Equal(t, rejectReasonMetricSeriesQuota, violation.reason)
}

func TestMetricContract_RetryAfterReflectsActiveWindowUnderClockJitter(t *testing.T) {
	t.Parallel()

	var clockMu sync.Mutex
	currentTime := time.Date(2026, 6, 1, 12, 1, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	}

	contract := &config.MetricContractConfig{
		SeriesWindow: time.Minute,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
		},
	}

	enforcer, err := newMetricContractEnforcer([]config.ProjectConfig{
		{ID: "1", MetricContract: contract},
	}, 50000, clock)
	require.NoError(t, err)

	// Fill the 12:01 window at 12:01:00.
	sampleB := []model.MetricSample{{
		Timestamp:  currentTime,
		ProjectID:  "1",
		Name:       "client.fps",
		Type:       model.MetricTypeDistribution,
		Value:      60,
		Attributes: map[string]any{"bucket": "b"},
	}}
	assert.Nil(t, enforcer.admitSeries("1", sampleB, nil))

	// Even if a backward NTP clock step reports 12:00:59 while the 12:01 window
	// is already active, Retry-After must count until 12:02:00 (61s), not 1s.
	clockMu.Lock()
	currentTime = time.Date(2026, 6, 1, 12, 0, 59, 0, time.UTC)
	clockMu.Unlock()

	sampleA := []model.MetricSample{{
		Timestamp:  currentTime,
		ProjectID:  "1",
		Name:       "client.fps",
		Type:       model.MetricTypeDistribution,
		Value:      60,
		Attributes: map[string]any{"bucket": "a"},
	}}
	violation := enforcer.admitSeries("1", sampleA, nil)
	require.NotNil(t, violation)
	assert.Equal(t, http.StatusTooManyRequests, violation.statusCode)
	assert.Equal(t, rejectReasonMetricSeriesQuota, violation.reason)
	assert.Equal(t, 61, violation.retryAfter)
}

func TestMetricContract_NonStrictModeAllowsUndeclaredWhileEnforcingDeclared(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		Strict: new(false),
		Metrics: []config.MetricRuleConfig{
			{
				Name: "client.fps",
				Kind: config.MetricKindDistribution,
				Min:  new(0.0),
				Max:  new(120.0),
			},
		},
	}

	srv, store := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	// Undeclared metric passes through unmodified.
	rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.other","type":"gauge","value":9999,"attributes":{"any":"tag"}}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	// Declared metric still enforced against its range rule.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":500}]}`))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, int64(1), store.IngestItemCounts().Metrics)
}

func TestMetricContract_LegacyUnconfiguredProjectUnchanged(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	srv, store := startTestServer(t, cfg)
	handler := srv.ingestHandler()

	// Unconfigured project accepts arbitrary metrics, ignores unknown fields, and
	// silently skips invalid NaN/empty-name items without rejecting valid ones.
	rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, time.Now().UTC().Format(time.RFC3339Nano),
		`{"items":[{"name":"anything.goes","type":"gauge","value":999999,"extra_field":"ignored","attributes":{"unconstrained":"value"}},{"name":"","type":"gauge","value":1},{"name":"bad","type":"gauge","value":1e309}]}`))
	assert.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, srv.Flush(context.Background()))
	assert.Equal(t, int64(1), store.IngestItemCounts().Metrics)
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonMetricContractViolation])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonMetricSeriesQuota])
}

func TestMetricContract_RejectionReasonsReportedInStatsAndSelfMetrics(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	contract := &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				Min:         new(0.0),
				Max:         new(120.0),
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
		},
	}

	srv, _ := startMetricContractTestServer(t, contract, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	// 1 valid series to fill quota.
	assert.Equal(t, http.StatusOK, postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"a"}}]}`)).Code)
	// 1 schema violation (400).
	assert.Equal(t, http.StatusBadRequest, postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":999}]}`)).Code)
	// 1 series quota violation (429).
	assert.Equal(t, http.StatusTooManyRequests, postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"b"}}]}`)).Code)

	stats := fetchServerStats(t, srv)
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonMetricContractViolation])
	assert.Equal(t, int64(1), stats.IngestRejections[rejectReasonMetricSeriesQuota])

	// Verify self-metrics expose both reasons explicitly (not folded into "other").
	assert.Equal(t, rejectReasonMetricContractViolation, normalizeRejectionReason(rejectReasonMetricContractViolation))
	assert.Equal(t, rejectReasonMetricSeriesQuota, normalizeRejectionReason(rejectReasonMetricSeriesQuota))
}

func TestMetricContract_SeriesQuotaRejectionDoesNotConsumeRateLimitTokens(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cfg := newTestConfig(t)
	// MetricsPerSec=1 gives burst capacity of 10 metrics.
	cfg.Projects[0].RateLimits = config.RateLimitConfig{MetricsPerSec: 1}
	cfg.Projects[0].MetricContract = &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
		},
	}

	srv, _ := startTestServer(t, cfg, WithMetricContractClock(func() time.Time { return fixedNow }))
	// Freeze the rate limiter clock too so no tokens refill during the test.
	srv.limiter = newRateLimiter(cfg.Projects, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	send := func(bucket string) *httptest.ResponseRecorder {
		payload := fmt.Sprintf(
			`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":%q}}]}`,
			bucket,
		)
		return postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr, payload))
	}

	// Consume 9 of the 10 burst tokens on active series "a", leaving 1 token.
	for range 9 {
		assert.Equal(t, http.StatusOK, send("a").Code)
	}

	// Rejected new-series requests must NOT consume that remaining rate-limit token.
	for range 5 {
		rec := send("b")
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	}
	assert.Equal(t, int64(5), srv.budget.rejectionCounts()[rejectReasonMetricSeriesQuota])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonRateLimit])

	// An existing-series request must still succeed using the untouched 10th token.
	assert.Equal(t, http.StatusOK, send("a").Code)

	// One more existing-series request now exhausts the rate limit.
	assert.Equal(t, http.StatusTooManyRequests, send("a").Code)
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonRateLimit])
}

func TestMetricContract_SeriesQuotaPrecedesProjectQueueBudget(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 10, 0, 0, time.UTC) // 3000s until 13:00 rollover
	cfg := newTestConfig(t)
	cfg.Projects[0].QueueBudget = config.ProjectQueueBudgetConfig{
		MaxOutstandingEnvelopes: 1,
	}
	cfg.Projects[0].MetricContract = &config.MetricContractConfig{
		SeriesWindow: time.Hour,
		Metrics: []config.MetricRuleConfig{
			{
				Name:        "client.fps",
				Kind:        config.MetricKindDistribution,
				AllowedTags: map[string][]string{"bucket": {}},
				MaxSeries:   1,
			},
		},
	}

	srv, _ := startTestServer(t, cfg, WithMetricContractClock(func() time.Time { return fixedNow }))
	handler := srv.ingestHandler()
	nowStr := fixedNow.Format(time.RFC3339Nano)

	// Fill the 1-series quota and drain so the queue is clear.
	rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"a"}}]}`))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, srv.Flush(context.Background()))

	// Hold the project's sole outstanding-envelope slot so both limits are exhausted.
	held, reason := srv.projectIsolation.reserve("1", 1, 0)
	require.Empty(t, reason)
	defer held.release()

	// A new series must be rejected with metric_series_quota and the 3000s aligned
	// window Retry-After rather than project_queue_envelopes.
	rec = postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		`{"items":[{"name":"client.fps","type":"distribution","value":60,"attributes":{"bucket":"b"}}]}`))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "3000", rec.Header().Get("Retry-After"))
	assert.Equal(t, "3000:metric_bucket:project", rec.Header().Get("X-Sentry-Rate-Limits"))
	assert.Equal(t, int64(1), srv.budget.rejectionCounts()[rejectReasonMetricSeriesQuota])
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonProjectQueueEnvelopes])
}

func TestMetricContract_ServerNewFailsClosedOnInvalidProgrammaticContract(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Projects[0].MetricContract = &config.MetricContractConfig{
		Metrics: []config.MetricRuleConfig{
			{
				Name: "client.fps",
				Kind: config.MetricKindGauge,
				Min:  new(100.0),
				Max:  new(10.0),
			},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.Error(t, err)
	assert.Nil(t, srv)
	assert.Contains(t, err.Error(), "cannot exceed max")
}

func TestMetricContract_ServerNewFailsClosedOnReservedSpanMetricInContract(t *testing.T) {
	t.Parallel()

	cfg := newTestConfig(t)
	cfg.Projects[0].MetricContract = &config.MetricContractConfig{
		Metrics: []config.MetricRuleConfig{
			{
				Name: "span.foo",
				Kind: config.MetricKindCounter,
			},
		},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := New(cfg, store)
	require.Error(t, err)
	assert.Nil(t, srv)
	assert.Contains(t, err.Error(), "projects[0] (1)")
	assert.Contains(t, err.Error(), config.SpanMetricReservedPrefix)
}

func buildMixedTransactionLogAndMetricEnvelope(t *testing.T, sentAt, traceID, eventID, logBody, itemsJSON string) []byte {
	t.Helper()
	var buf bytes.Buffer
	header, err := json.Marshal(map[string]any{"sent_at": sentAt, "event_id": eventID})
	require.NoError(t, err)
	buf.Write(header)
	buf.WriteByte('\n')

	txPayload, err := json.Marshal(map[string]any{
		"event_id":        eventID,
		"type":            "transaction",
		"transaction":     "GET /v1/items",
		"start_timestamp": sentAt,
		"timestamp":       sentAt,
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"span_id":  "1111111111111111",
				"op":       "http.server",
				"status":   "ok",
			},
		},
	})
	require.NoError(t, err)
	txHeader, err := json.Marshal(map[string]any{"type": "transaction", "length": len(txPayload)})
	require.NoError(t, err)
	buf.Write(txHeader)
	buf.WriteByte('\n')
	buf.Write(txPayload)
	buf.WriteByte('\n')

	logPayload, err := json.Marshal(map[string]any{
		"items": []map[string]any{
			{
				"timestamp": sentAt,
				"level":     "info",
				"body":      logBody,
			},
		},
	})
	require.NoError(t, err)
	logHeader, err := json.Marshal(map[string]any{"type": "log", "length": len(logPayload)})
	require.NoError(t, err)
	buf.Write(logHeader)
	buf.WriteByte('\n')
	buf.Write(logPayload)
	buf.WriteByte('\n')

	metricHeader, err := json.Marshal(map[string]any{"type": "trace_metric", "length": len(itemsJSON)})
	require.NoError(t, err)
	buf.Write(metricHeader)
	buf.WriteByte('\n')
	buf.WriteString(itemsJSON)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func buildRootTransactionEnvelope(t *testing.T, startAt, endAt, eventID, traceID, op, txName string) []byte {
	t.Helper()
	var buf bytes.Buffer
	header, err := json.Marshal(map[string]any{"sent_at": endAt, "event_id": eventID})
	require.NoError(t, err)
	buf.Write(header)
	buf.WriteByte('\n')

	txPayload, err := json.Marshal(map[string]any{
		"event_id":        eventID,
		"type":            "transaction",
		"transaction":     txName,
		"start_timestamp": startAt,
		"timestamp":       endAt,
		"tags":            map[string]string{"service": "api"},
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"span_id":  "2222222222222222",
				"op":       op,
				"status":   "ok",
			},
		},
	})
	require.NoError(t, err)
	txHeader, err := json.Marshal(map[string]any{"type": "transaction", "length": len(txPayload)})
	require.NoError(t, err)
	buf.Write(txHeader)
	buf.WriteByte('\n')
	buf.Write(txPayload)
	buf.WriteByte('\n')
	return buf.Bytes()
}

func TestReservedSpanMetricNamespace_IngestRejectionAndAcceptance(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	nowStr := fixedNow.Format(time.RFC3339Nano)

	modes := []struct {
		name     string
		contract *config.MetricContractConfig
	}{
		{
			name:     "no_metric_contract",
			contract: nil,
		},
		{
			name: "non_strict_metric_contract",
			contract: &config.MetricContractConfig{
				Strict: new(false),
				Metrics: []config.MetricRuleConfig{
					{Name: "game.tick.duration_ms", Kind: config.MetricKindDistribution},
				},
			},
		},
		{
			name: "strict_metric_contract",
			contract: &config.MetricContractConfig{
				Strict: new(true),
				Metrics: []config.MetricRuleConfig{
					{Name: "spans.calls", Kind: config.MetricKindCounter},
					{Name: "span_calls", Kind: config.MetricKindCounter},
				},
			},
		},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()

			srv, store := startMetricContractTestServer(t, mode.contract, func() time.Time { return fixedNow })
			handler := srv.ingestHandler()

			// Reserved names must be rejected with 400 JSON error naming both the
			// offending metric and the reserved "span." prefix.
			reservedCases := []struct {
				name       string
				metricName string
				wantName   string
			}{
				{name: "span.calls", metricName: config.SpanCallsMetricName, wantName: "span.calls"},
				{name: "span.duration", metricName: config.SpanDurationMetricName, wantName: "span.duration"},
				{name: "span.future", metricName: "span.future", wantName: "span.future"},
				{name: "bare_prefix", metricName: "span.", wantName: "span."},
				{name: "whitespace_padded", metricName: " span.calls ", wantName: "span.calls"},
			}

			for _, tc := range reservedCases {
				payload := fmt.Sprintf(`{"items":[{"name":%q,"type":"counter","value":1}]}`, tc.metricName)
				rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr, payload))
				assert.Equal(t, http.StatusBadRequest, rec.Code, "case=%s", tc.name)

				var errResp struct {
					Error string `json:"error"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
				assert.Contains(t, errResp.Error, config.SpanMetricReservedPrefix)
				assert.Contains(t, errResp.Error, tc.wantName)
				assert.Zero(t, srv.budget.inflightBytes(), "rejected request must release byte reservation")
			}

			require.NoError(t, srv.Flush(context.Background()))
			assert.Zero(t, store.SeriesCount(), "rejected span.* envelopes must not create any series")
			assert.Zero(t, store.IngestItemCounts().Metrics, "rejected span.* envelopes must not ingest any metrics")

			stats := fetchServerStats(t, srv)
			assert.Equal(t, int64(len(reservedCases)), stats.EnvelopesRejected)
			assert.Equal(t, int64(len(reservedCases)), stats.IngestRejections[rejectReasonMetricContractViolation])
			require.Len(t, stats.IngestProjectRejections, 1)
			assert.Equal(t, "1", stats.IngestProjectRejections[0].ProjectID)
			assert.Equal(t, rejectReasonMetricContractViolation, stats.IngestProjectRejections[0].Reason)
			assert.Equal(t, int64(len(reservedCases)), stats.IngestProjectRejections[0].Count)
			assert.Positive(t, stats.IngestProjectRejections[0].Bytes)

			// Non-reserved span-like names must be accepted.
			for _, allowedName := range []string{"spans.calls", "span_calls"} {
				payload := fmt.Sprintf(`{"items":[{"name":%q,"type":"counter","value":1}]}`, allowedName)
				rec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr, payload))
				assert.Equal(t, http.StatusOK, rec.Code, "allowed metric %q must succeed", allowedName)
			}
			require.NoError(t, srv.Flush(context.Background()))
			assert.Equal(t, int64(2), store.IngestItemCounts().Metrics)
			assert.Equal(t, 2, store.SeriesCount())
		})
	}
}

func TestReservedSpanMetricNamespace_WholeEnvelopeAtomicAndNoSideEffects(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	nowStr := fixedNow.Format(time.RFC3339Nano)

	cfg := newTestConfig(t)
	cfg.Projects[0].RateLimits = config.RateLimitConfig{MetricsPerSec: 1}
	srv, store := startTestServerWithStoreOpts(t, cfg, []storage.Option{storage.WithClock(func() time.Time { return fixedNow })}, WithMetricContractClock(func() time.Time { return fixedNow }))
	srv.limiter = newRateLimiter(cfg.Projects, func() time.Time { return fixedNow })
	handler := srv.ingestHandler()

	// Derive a real span.calls and span.duration series from an HTTP root transaction first.
	startStr := fixedNow.Format(time.RFC3339Nano)
	endStr := fixedNow.Add(25 * time.Millisecond).Format(time.RFC3339Nano)
	txRec := postEnvelope(t, handler, buildRootTransactionEnvelope(
		t, startStr, endStr, "tx-derived-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "http.server", "GET /v1/health",
	))
	require.Equal(t, http.StatusOK, txRec.Code)
	require.NoError(t, srv.Flush(ctx))

	seriesBefore := store.SeriesCount()
	require.Equal(t, 2, seriesBefore, "root transaction must derive span.calls and span.duration")
	require.NoError(t, store.WaitForProjectUsageWarmup(ctx))
	usageBefore, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	countsBefore := store.IngestItemCounts()

	// Post a mixed envelope containing a valid transaction, a valid log, a valid
	// metric, AND a reserved span.calls metric. Re-submit twice to prove idempotency.
	mixedBody := buildMixedTransactionLogAndMetricEnvelope(
		t,
		nowStr,
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"tx-mixed-rejected-1",
		"log-must-not-persist",
		`{"items":[{"name":"game.valid.counter","type":"counter","value":1},{"name":"span.calls","type":"counter","value":99}]}`,
	)
	for attempt := range 2 {
		rec := postEnvelope(t, handler, mixedBody)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "attempt=%d", attempt)
		assert.Contains(t, rec.Body.String(), config.SpanMetricReservedPrefix)
		assert.Contains(t, rec.Body.String(), config.SpanCallsMetricName)
		assert.Zero(t, srv.budget.inflightBytes())
	}

	require.NoError(t, srv.Flush(ctx))

	// Series count, storage usage, and item counts must remain completely unchanged.
	assert.Equal(t, seriesBefore, store.SeriesCount())
	usageAfter, err := store.ProjectRetainedBytes("1")
	require.NoError(t, err)
	assert.Equal(t, usageBefore, usageAfter)
	assert.Equal(t, countsBefore, store.IngestItemCounts())

	// The existing derived span.calls series must still have sum == 1 (not 100 or 199).
	callsResult, err := store.QueryMetrics(ctx, model.MetricQuery{
		Project:      "1",
		Name:         config.SpanCallsMetricName,
		From:         fixedNow.Add(-time.Minute),
		To:           fixedNow.Add(time.Minute),
		Step:         time.Minute,
		Aggregations: []string{"sum"},
	})
	require.NoError(t, err)
	require.Len(t, callsResult.Series, 1)
	assert.InDelta(t, 1.0, callsResult.Series[0].Summary["sum"], 1e-9)

	// Rejected envelopes must not have consumed the project's metric rate-limit tokens.
	assert.Zero(t, srv.budget.rejectionCounts()[rejectReasonRateLimit])
	metricsText := scrapeMetricsText(t, srv, cfg.Server.QueryToken)
	assert.Contains(t, metricsText, `observe_ingest_rejections{reason="metric_contract_violation"} 2`+"\n")
	assert.Contains(t, metricsText, `observe_ingest_project_rejections{project_id="1",reason="metric_contract_violation"} 2`+"\n")

	// Overlong untrusted reserved metric names are truncated cleanly on UTF-8 boundaries.
	longName := "span." + strings.Repeat("a", 300)
	longRec := postEnvelope(t, handler, buildTraceMetricEnvelopeRaw(t, nowStr,
		fmt.Sprintf(`{"items":[{"name":%q,"type":"counter","value":1}]}`, longName)))
	assert.Equal(t, http.StatusBadRequest, longRec.Code)
	assert.Contains(t, longRec.Body.String(), "...")
	assert.Contains(t, longRec.Body.String(), config.SpanMetricReservedPrefix)
}

func TestReservedSpanMetricNamespace_QueryMetricNamesOriginAndSelfTelemetry(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg, err := config.Parse([]byte(`
server:
  ingest_addr: "127.0.0.1:0"
  query_addr: "127.0.0.1:0"
  query_token: "test-query-token"
storage:
  flush_interval: 20ms
projects:
  - id: "1"
    slug: game-server
    public_keys: ["key-primary"]
`), func(string) string { return "" })
	require.NoError(t, err)
	cfg.Storage.DataDir = t.TempDir()

	srv, store := startTestServer(t, cfg)
	ingest := srv.ingestHandler()
	query := srv.queryHandler()

	now := time.Now().UTC().Truncate(time.Second)
	startStr := now.Format(time.RFC3339Nano)
	endStr := now.Add(15 * time.Millisecond).Format(time.RFC3339Nano)

	// 1. Ingest a root transaction to derive span.calls and span.duration.
	txRec := postEnvelope(t, ingest, buildRootTransactionEnvelope(
		t, startStr, endStr, "tx-q-1", "cccccccccccccccccccccccccccccccc", "http.server", "GET /v1/users",
	))
	require.Equal(t, http.StatusOK, txRec.Code)

	// 2. Ingest an ordinary SDK metric.
	metricRec := postEnvelope(t, ingest, buildTraceMetricEnvelopeRaw(t, startStr,
		`{"items":[{"name":"game.tick.duration_ms","type":"distribution","unit":"millisecond","value":14.2}]}`))
	require.Equal(t, http.StatusOK, metricRec.Code)

	// 3. Emit self-telemetry series (observe.*) under system project "0".
	require.NoError(t, srv.Flush(ctx))
	require.NoError(t, srv.TickSelfMetrics(ctx))
	require.NoError(t, store.Flush(ctx))

	fetchNames := func(projectQuery string) map[string]model.MetricNameInfo {
		target := "/v1/metrics/names"
		if projectQuery != "" {
			target += "?project=" + projectQuery
		}
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+cfg.Server.QueryToken)
		rec := httptest.NewRecorder()
		query.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

		var payload struct {
			Metrics []model.MetricNameInfo `json:"metrics"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		byName := make(map[string]model.MetricNameInfo, len(payload.Metrics))
		for _, item := range payload.Metrics {
			byName[item.Name] = item
		}
		return byName
	}

	gameMetrics := fetchNames("game-server")
	require.Contains(t, gameMetrics, config.SpanCallsMetricName)
	assert.Equal(t, config.MetricOriginDerived, gameMetrics[config.SpanCallsMetricName].Origin)

	require.Contains(t, gameMetrics, config.SpanDurationMetricName)
	assert.Equal(t, config.MetricOriginDerived, gameMetrics[config.SpanDurationMetricName].Origin)

	require.Contains(t, gameMetrics, "game.tick.duration_ms")
	assert.Equal(t, config.MetricOriginIngested, gameMetrics["game.tick.duration_ms"].Origin)

	// Self-telemetry series (observe.*) must be unaffected and report origin: ingested.
	selfMetrics := fetchNames(config.SelfTelemetryProjectSlug)
	require.NotEmpty(t, selfMetrics)
	for name, info := range selfMetrics {
		assert.True(t, strings.HasPrefix(name, "observe."), "unexpected self-telemetry metric %q", name)
		assert.Equal(t, config.MetricOriginIngested, info.Origin, "self-telemetry metric %q must report origin=ingested", name)
	}
}
