// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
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
	if err != nil {
		t.Fatalf("StartSpan: %v", err)
	}
	if len(root.TraceID()) != 32 || len(root.SpanID()) != 16 {
		t.Fatalf("root IDs = %q/%q, want 32/16 hex characters", root.TraceID(), root.SpanID())
	}

	childCtx, child, err := client.StartSpan(rootCtx, SpanOptions{Name: "scan mobs", Operation: "ecs.ai"})
	if err != nil {
		t.Fatalf("StartSpan(child): %v", err)
	}
	if child.TraceID() != root.TraceID() {
		t.Errorf("child trace = %s, want the root's %s", child.TraceID(), root.TraceID())
	}

	_, grandchild, err := client.StartSpan(childCtx, SpanOptions{Name: "load chunk", Operation: "io.read"})
	if err != nil {
		t.Fatalf("StartSpan(grandchild): %v", err)
	}

	// Ending the root while a child is open must be refused.
	if err := root.End(SpanStatusOK); !errors.Is(err, ErrOpenSpans) {
		t.Fatalf("End(root) with open children = %v, want ErrOpenSpans", err)
	}

	if err := grandchild.End(SpanStatusOK); err != nil {
		t.Fatalf("End(grandchild): %v", err)
	}
	if err := child.End(SpanStatusOK); err != nil {
		t.Fatalf("End(child): %v", err)
	}
	if err := root.End(SpanStatusDeadlineExceeded); err != nil {
		t.Fatalf("End(root): %v", err)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	if payload["transaction"] != "world.tick.step" {
		t.Errorf("transaction name = %v", payload["transaction"])
	}
	if payload["type"] != "transaction" {
		t.Errorf("transaction type = %v", payload["type"])
	}
	trace := traceContext(t, payload)
	if trace["trace_id"] != root.TraceID() || trace["span_id"] != root.SpanID() {
		t.Errorf("trace context = %v", trace)
	}
	if trace["op"] != "game.tick" || trace["status"] != "deadline_exceeded" {
		t.Errorf("op/status = %v/%v", trace["op"], trace["status"])
	}
	if startTimestamp, _ := payload["start_timestamp"].(float64); startTimestamp != float64(start.UnixNano())/1e9 {
		t.Errorf("start_timestamp = %v", payload["start_timestamp"])
	}
	if endTimestamp, _ := payload["timestamp"].(float64); endTimestamp <= 0 {
		t.Errorf("timestamp = %v", payload["timestamp"])
	}

	spans, _ := payload["spans"].([]any)
	if len(spans) != 2 {
		t.Fatalf("got %d child spans, want 2", len(spans))
	}
	byName := make(map[string]map[string]any, len(spans))
	for _, entry := range spans {
		asMap, _ := entry.(map[string]any)
		name, _ := asMap["description"].(string)
		byName[name] = asMap
	}
	if byName["scan mobs"]["parent_span_id"] != root.SpanID() {
		t.Errorf("child parent = %v, want %s", byName["scan mobs"]["parent_span_id"], root.SpanID())
	}
	if byName["load chunk"]["parent_span_id"] != child.SpanID() {
		t.Errorf("grandchild parent = %v, want %s", byName["load chunk"]["parent_span_id"], child.SpanID())
	}

	data, _ := trace["data"].(map[string]any)
	if data["shard"] != float64(4) {
		t.Errorf("root span data = %v", data)
	}
}

func TestSpanEndIsIdempotentForTheSameStatus(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	_, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "once"})
	if err != nil {
		t.Fatalf("StartSpan: %v", err)
	}
	if err := span.End(SpanStatusOK); err != nil {
		t.Fatalf("End: %v", err)
	}
	if err := span.End(SpanStatusOK); err != nil {
		t.Fatalf("repeated End with the same status = %v, want nil", err)
	}
	if err := span.End(SpanStatusInternalError); !errors.Is(err, ErrSpanEnded) {
		t.Fatalf("End with a different status = %v, want ErrSpanEnded", err)
	}
	if err := span.SetAttribute("late", "value"); !errors.Is(err, ErrSpanEnded) {
		t.Fatalf("SetAttribute after End = %v, want ErrSpanEnded", err)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	transactions := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")
	if len(transactions) != 1 {
		t.Fatalf("got %d transactions, want exactly 1", len(transactions))
	}
}

func TestSpanValidation(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	if _, _, err := client.StartSpan(context.Background(), SpanOptions{Name: "  "}); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("empty name = %v, want ErrInvalidTelemetry", err)
	}
	if _, _, err := client.StartSpan(context.Background(), SpanOptions{
		Name:       "bad",
		Attributes: Attributes{"a": struct{}{}},
	}); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("structured attribute = %v, want ErrInvalidTelemetry", err)
	}

	_, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "span"})
	if err != nil {
		t.Fatalf("StartSpan: %v", err)
	}
	if err := span.SetAttribute(" ", "x"); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("blank attribute key = %v", err)
	}
	if err := span.SetAttribute("a", []int{1}); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("structured attribute = %v", err)
	}
	if err := span.End(SpanStatus("weird")); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("unknown status = %v, want ErrInvalidTelemetry", err)
	}
	if err := span.End(SpanStatusOK); err != nil {
		t.Fatalf("End: %v", err)
	}
}

func TestInjectAndExtractRoundTrip(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	ctx, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "outbound"})
	if err != nil {
		t.Fatalf("StartSpan: %v", err)
	}
	defer func() { _ = span.End(SpanStatusOK) }()

	header := http.Header{}
	header.Set(traceparentHeader, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	if err := InjectHTTP(ctx, header); err != nil {
		t.Fatalf("InjectHTTP: %v", err)
	}
	want := "00-" + span.TraceID() + "-" + span.SpanID() + "-01"
	if got := header.Get(traceparentHeader); got != want {
		t.Fatalf("traceparent = %q, want %q (an existing value must be replaced)", got, want)
	}

	downstreamCtx, err := ExtractHTTP(context.Background(), header)
	if err != nil {
		t.Fatalf("ExtractHTTP: %v", err)
	}
	traceID, spanID := spanIDsFromContext(downstreamCtx)
	if traceID != span.TraceID() || spanID != span.SpanID() {
		t.Fatalf("extracted %s/%s, want %s/%s", traceID, spanID, span.TraceID(), span.SpanID())
	}

	_, remoteChild, err := client.StartSpan(downstreamCtx, SpanOptions{Name: "inbound"})
	if err != nil {
		t.Fatalf("StartSpan(remote): %v", err)
	}
	if remoteChild.TraceID() != span.TraceID() {
		t.Errorf("remote child trace = %s, want %s", remoteChild.TraceID(), span.TraceID())
	}
	if err := remoteChild.End(SpanStatusOK); err != nil {
		t.Fatalf("End(remote child): %v", err)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "transaction")[0]
	trace := traceContext(t, payload)
	if trace["parent_span_id"] != span.SpanID() {
		t.Errorf("remote root parent_span_id = %v, want %s", trace["parent_span_id"], span.SpanID())
	}
}

func TestInjectHTTPWithoutSpan(t *testing.T) {
	t.Parallel()

	header := http.Header{}
	header.Set(traceparentHeader, "untouched")
	if err := InjectHTTP(context.Background(), header); !errors.Is(err, ErrNoSpan) {
		t.Fatalf("InjectHTTP = %v, want ErrNoSpan", err)
	}
	if got := header.Get(traceparentHeader); got != "untouched" {
		t.Errorf("header was modified to %q", got)
	}
	if err := InjectHTTP(context.Background(), nil); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("InjectHTTP(nil header) = %v, want ErrInvalidTelemetry", err)
	}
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
			base := context.Background()
			ctx, err := ExtractHTTP(base, header)
			if !errors.Is(err, ErrInvalidTraceparent) {
				t.Fatalf("ExtractHTTP(%q) = %v, want ErrInvalidTraceparent", value, err)
			}
			if traceID, _ := spanIDsFromContext(ctx); traceID != "" {
				t.Errorf("a rejected traceparent was attached to the context")
			}
		})
	}
}

func TestExtractHTTPRejectsRepeatedHeaders(t *testing.T) {
	t.Parallel()

	header := http.Header{}
	header.Add(traceparentHeader, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	header.Add(traceparentHeader, "00-cccccccccccccccccccccccccccccccc-dddddddddddddddd-01")

	if _, err := ExtractHTTP(context.Background(), header); !errors.Is(err, ErrInvalidTraceparent) {
		t.Fatalf("ExtractHTTP with two values = %v, want ErrInvalidTraceparent", err)
	}
}

func TestExtractHTTPWithoutHeaderIsNotAnError(t *testing.T) {
	t.Parallel()

	ctx, err := ExtractHTTP(context.Background(), http.Header{})
	if err != nil {
		t.Fatalf("ExtractHTTP = %v, want nil", err)
	}
	if traceID, _ := spanIDsFromContext(ctx); traceID != "" {
		t.Error("an absent header produced a trace context")
	}
}
