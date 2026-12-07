// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRootSpanEmitsTransactionWithChildren(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	start := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	rootCtx, root, err := client.StartSpan(context.Background(), SpanOptions{
		Name:       "world.tick.step",
		Operation:  "game.tick",
		StartTime:  start,
		Attributes: Attributes{"shard": 4},
	})
	require.NoError(t, err, "StartSpan")
	require.Lenf(t, root.TraceID(), 32, "root trace ID %q is not 32 hex characters", root.TraceID())
	require.Lenf(t, root.SpanID(), 16, "root span ID %q is not 16 hex characters", root.SpanID())

	childCtx, child, err := client.StartSpan(rootCtx, SpanOptions{Name: "scan mobs", Operation: "ecs.ai"})
	require.NoError(t, err, "StartSpan(child)")
	assert.Equal(t, root.TraceID(), child.TraceID(), "a child must join the root's trace")

	_, grandchild, err := client.StartSpan(childCtx, SpanOptions{Name: "load chunk", Operation: "io.read"})
	require.NoError(t, err, "StartSpan(grandchild)")

	// Ending the root while a child is open must be refused.
	require.ErrorIs(t, root.End(SpanStatusOK), ErrOpenSpans)

	require.NoError(t, grandchild.End(SpanStatusOK), "End(grandchild)")
	require.NoError(t, child.End(SpanStatusOK), "End(child)")
	require.NoError(t, root.End(SpanStatusDeadlineExceeded), "End(root)")
	require.NoError(t, flush(t, client), "Flush")

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	assert.Equal(t, "world.tick.step", payload["transaction"], "transaction name")
	assert.Equal(t, "transaction", payload["type"], "transaction type")
	trace := traceContext(t, payload)
	assert.Equal(t, root.TraceID(), trace["trace_id"], "trace_id")
	assert.Equal(t, root.SpanID(), trace["span_id"], "span_id")
	assert.Equal(t, "game.tick", trace["op"], "op")
	assert.Equal(t, "deadline_exceeded", trace["status"], "status")
	assert.InDelta(t, float64(start.UnixNano())/1e9, payload["start_timestamp"], 0.0001, "start_timestamp")
	endTimestamp, _ := payload["timestamp"].(float64)
	assert.Positive(t, endTimestamp, "timestamp")

	spans, _ := payload["spans"].([]any)
	require.Len(t, spans, 2)
	byName := make(map[string]map[string]any, len(spans))
	for _, entry := range spans {
		asMap, _ := entry.(map[string]any)
		name, _ := asMap["description"].(string)
		byName[name] = asMap
	}
	assert.Equal(t, root.SpanID(), byName["scan mobs"]["parent_span_id"], "child parent_span_id")
	assert.Equal(t, child.SpanID(), byName["load chunk"]["parent_span_id"], "grandchild parent_span_id")

	data, _ := trace["data"].(map[string]any)
	assert.EqualValues(t, 4, data["shard"], "root span data")
}

func TestSpanEndIsIdempotentForTheSameStatus(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	_, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "once"})
	require.NoError(t, err, "StartSpan")
	require.NoError(t, span.End(SpanStatusOK), "End")
	require.NoError(t, span.End(SpanStatusOK), "a repeated End with the same status must be a no-op")
	require.ErrorIs(t, span.End(SpanStatusInternalError), ErrSpanEnded)
	require.ErrorIs(t, span.SetAttribute("late", "value"), ErrSpanEnded)
	require.NoError(t, flush(t, client), "Flush")

	assert.Len(t, parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction"), 1,
		"an idempotent End must enqueue exactly one transaction")
}

func TestSpanValidation(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	_, _, emptyNameErr := client.StartSpan(context.Background(), SpanOptions{Name: "  "})
	require.ErrorIs(t, emptyNameErr, ErrInvalidTelemetry, "an empty span name must be rejected")

	_, _, badAttributeErr := client.StartSpan(context.Background(), SpanOptions{
		Name:       "bad",
		Attributes: Attributes{"a": struct{}{}},
	})
	require.ErrorIs(t, badAttributeErr, ErrInvalidTelemetry, "a structured attribute must be rejected")

	_, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "span"})
	require.NoError(t, err, "StartSpan")
	require.ErrorIs(t, span.SetAttribute(" ", "x"), ErrInvalidTelemetry, "a blank attribute key must be rejected")
	require.ErrorIs(t, span.SetAttribute("a", []int{1}), ErrInvalidTelemetry, "a structured attribute must be rejected")
	require.ErrorIs(t, span.End(SpanStatus("weird")), ErrInvalidTelemetry, "an unknown status must be rejected")
	require.NoError(t, span.End(SpanStatusOK), "End")
}

func TestInjectAndExtractRoundTrip(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	ctx, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "outbound"})
	require.NoError(t, err, "StartSpan")
	defer func() { _ = span.End(SpanStatusOK) }()

	header := http.Header{}
	header.Set(traceparentHeader, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	require.NoError(t, InjectHTTP(ctx, header), "InjectHTTP")
	require.Equal(t, "00-"+span.TraceID()+"-"+span.SpanID()+"-01", header.Get(traceparentHeader),
		"an existing traceparent must be replaced")

	downstreamCtx, err := ExtractHTTP(context.Background(), header)
	require.NoError(t, err, "ExtractHTTP")
	traceID, spanID := spanIDsFromContext(downstreamCtx)
	require.Equal(t, span.TraceID(), traceID, "extracted trace ID")
	require.Equal(t, span.SpanID(), spanID, "extracted span ID")

	_, remoteChild, err := client.StartSpan(downstreamCtx, SpanOptions{Name: "inbound"})
	require.NoError(t, err, "StartSpan(remote)")
	assert.Equal(t, span.TraceID(), remoteChild.TraceID(), "a remote child must join the extracted trace")
	require.NoError(t, remoteChild.End(SpanStatusOK), "End(remote child)")
	require.NoError(t, flush(t, client), "Flush")

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	trace := traceContext(t, payload)
	assert.Equal(t, span.SpanID(), trace["parent_span_id"], "remote root parent_span_id")
}

func TestInjectHTTPWithoutSpan(t *testing.T) {
	t.Parallel()

	header := http.Header{}
	header.Set(traceparentHeader, "untouched")
	require.ErrorIs(t, InjectHTTP(context.Background(), header), ErrNoSpan)
	assert.Equal(t, "untouched", header.Get(traceparentHeader), "the header must be left unchanged")
	require.ErrorIs(t, InjectHTTP(context.Background(), nil), ErrInvalidTelemetry)
}

func TestExtractHTTPRejectsMalformedTraceparent(t *testing.T) {
	t.Parallel()

	const (
		validTrace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		validSpan  = "bbbbbbbbbbbbbbbb"
	)

	cases := map[string]string{
		"too few fields":    "00-" + validTrace + "-" + validSpan,
		"too many fields":   "00-" + validTrace + "-" + validSpan + "-01-extra",
		"unknown version":   "01-" + validTrace + "-" + validSpan + "-01",
		"short trace":       "00-aaaa-" + validSpan + "-01",
		"short span":        "00-" + validTrace + "-bbbb-01",
		"uppercase trace":   "00-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA-" + validSpan + "-01",
		"uppercase span":    "00-" + validTrace + "-BBBBBBBBBBBBBBBB-01",
		"zero trace":        "00-00000000000000000000000000000000-" + validSpan + "-01",
		"zero span":         "00-" + validTrace + "-0000000000000000-01",
		"bad flags":         "00-" + validTrace + "-" + validSpan + "-zz",
		"long flags":        "00-" + validTrace + "-" + validSpan + "-001",
		"non hex trace":     "00-gggggggggggggggggggggggggggggggg-" + validSpan + "-01",
		"folded two values": "00-" + validTrace + "-" + validSpan + "-01,00-" + validTrace + "-" + validSpan + "-01",
		"empty":             "",
	}

	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			header := http.Header{}
			header.Set(traceparentHeader, value)
			ctx, err := ExtractHTTP(context.Background(), header)
			require.ErrorIsf(t, err, ErrInvalidTraceparent, "ExtractHTTP(%q)", value)
			traceID, _ := spanIDsFromContext(ctx)
			assert.Empty(t, traceID, "a rejected traceparent was attached to the context")
		})
	}
}

func TestExtractHTTPRejectsRepeatedHeaders(t *testing.T) {
	t.Parallel()

	header := http.Header{}
	header.Add(traceparentHeader, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	header.Add(traceparentHeader, "00-cccccccccccccccccccccccccccccccc-dddddddddddddddd-01")

	_, err := ExtractHTTP(context.Background(), header)
	require.ErrorIs(t, err, ErrInvalidTraceparent, "two traceparent values are ambiguous")
}

func TestExtractHTTPWithoutHeaderIsNotAnError(t *testing.T) {
	t.Parallel()

	ctx, err := ExtractHTTP(context.Background(), http.Header{})
	require.NoError(t, err, "an absent header is not an error")
	traceID, _ := spanIDsFromContext(ctx)
	assert.Empty(t, traceID, "an absent header produced a trace context")
}
