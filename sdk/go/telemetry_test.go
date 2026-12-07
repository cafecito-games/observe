// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestRecordMetricRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	cases := map[string]Metric{
		"empty name":           {Name: "   ", Type: MetricGauge},
		"unknown type":         {Name: "requests", Type: MetricType("histogram")},
		"missing type":         {Name: "requests"},
		"NaN value":            {Name: "requests", Type: MetricGauge, Value: math.NaN()},
		"infinite value":       {Name: "requests", Type: MetricGauge, Value: math.Inf(1)},
		"fractional counter":   {Name: "requests", Type: MetricCounter, Value: 1.5},
		"blank attribute key":  {Name: "requests", Type: MetricGauge, Attributes: Attributes{"  ": "x"}},
		"structured attribute": {Name: "requests", Type: MetricGauge, Attributes: Attributes{"a": []string{"x"}}},
		"overflowing unsigned": {Name: "requests", Type: MetricGauge, Attributes: Attributes{"a": uint64(math.MaxUint64)}},
		"NaN attribute":        {Name: "requests", Type: MetricGauge, Attributes: Attributes{"a": math.NaN()}},
		"infinite attribute":   {Name: "requests", Type: MetricGauge, Attributes: Attributes{"a": math.Inf(-1)}},
	}

	for name, metric := range cases {
		t.Run(name, func(t *testing.T) {
			err := client.RecordMetric(context.Background(), metric)
			if !errors.Is(err, ErrInvalidTelemetry) {
				t.Fatalf("error = %v, want an ErrInvalidTelemetry wrapper", err)
			}
		})
	}

	if got := client.Stats().Enqueued; got != 0 {
		t.Errorf("Enqueued = %d, want 0: invalid telemetry must not change queue state", got)
	}
	if rec.count() != 0 {
		t.Errorf("invalid telemetry produced %d HTTP requests", rec.count())
	}
}

func TestRecordMetricEncodesEveryType(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	timestamp := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	metrics := []Metric{
		{Name: "orders.count", Type: MetricCounter, Value: 3, Timestamp: timestamp},
		{Name: "queue.depth", Type: MetricGauge, Value: 12.5, Unit: "item", Timestamp: timestamp},
		{Name: "tick.duration", Type: MetricDistribution, Value: 41.25, Unit: "millisecond", Timestamp: timestamp,
			Attributes: Attributes{"shard": int32(4), "warm": true, "ratio": float32(0.5)}},
	}
	for _, metric := range metrics {
		if err := client.RecordMetric(context.Background(), metric); err != nil {
			t.Fatalf("RecordMetric(%s): %v", metric.Name, err)
		}
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	envelope := parseEnvelope(t, rec.envelopes()[0])
	entries := envelope.itemsOfType(t, "trace_metric")
	if len(entries) != 3 {
		t.Fatalf("got %d metric entries, want 3", len(entries))
	}

	byName := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		byName[name] = entry
	}

	counter := byName["orders.count"]
	if counter["type"] != "counter" {
		t.Errorf("counter type = %v", counter["type"])
	}
	// A counter must serialize as a JSON integer, never as 3.0.
	if raw := string(mustRemarshal(t, counter["value"])); raw != "3" {
		t.Errorf("counter value encoded as %s, want 3", raw)
	}
	if counter["timestamp"] != "2026-03-04T05:06:07Z" {
		t.Errorf("counter timestamp = %v", counter["timestamp"])
	}

	gauge := byName["queue.depth"]
	if gauge["unit"] != "item" || gauge["value"] != 12.5 {
		t.Errorf("gauge = %v", gauge)
	}

	distribution := byName["tick.duration"]
	attributes, _ := distribution["attributes"].(map[string]any)
	assertTypedAttribute(t, attributes, "shard", "integer", float64(4))
	assertTypedAttribute(t, attributes, "warm", "boolean", true)
	assertTypedAttribute(t, attributes, "ratio", "double", 0.5)
	// The configured common values land in the semantic fields the server
	// promotes to columns.
	assertTypedAttribute(t, attributes, "service", "string", "checkout")
	assertTypedAttribute(t, attributes, "server_id", "string", "node-1")
	assertTypedAttribute(t, attributes, "sentry.environment", "string", "test")
	assertTypedAttribute(t, attributes, "sentry.release", "string", "v1.2.3")
}

func TestPerRecordAttributeOverridesCommonValue(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	if err := client.Log(context.Background(), LogRecord{
		Level:      LogWarn,
		Body:       "slow",
		Attributes: Attributes{"service": "override", "environment": "staging"},
	}); err != nil {
		t.Fatalf("Log: %v", err)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	entries := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "log")
	attributes, _ := entries[0]["attributes"].(map[string]any)
	assertTypedAttribute(t, attributes, "service", "string", "override")
	assertTypedAttribute(t, attributes, "environment", "string", "staging")
	if _, present := attributes["sentry.environment"]; present {
		t.Error("the configured environment was emitted alongside the record's own override")
	}
}

func TestLogRejectsInvalidInputAndEncodesSeverity(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "  "}); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("empty body error = %v", err)
	}
	if err := client.Log(context.Background(), LogRecord{Level: LogLevel("warning"), Body: "x"}); !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("unknown level error = %v", err)
	}

	wantSeverity := map[LogLevel]float64{
		LogTrace: 1, LogDebug: 5, LogInfo: 9, LogWarn: 13, LogError: 17, LogFatal: 21,
	}
	for level := range wantSeverity {
		if err := client.Log(context.Background(), LogRecord{Level: level, Body: string(level)}); err != nil {
			t.Fatalf("Log(%s): %v", level, err)
		}
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	entries := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "log")
	if len(entries) != len(wantSeverity) {
		t.Fatalf("got %d log entries, want %d", len(entries), len(wantSeverity))
	}
	for _, entry := range entries {
		level, _ := entry["level"].(string)
		if got := entry["severity_number"]; got != wantSeverity[LogLevel(level)] {
			t.Errorf("level %q severity_number = %v, want %v", level, got, wantSeverity[LogLevel(level)])
		}
	}
}

func TestCaptureErrorEncodesExceptionAndStack(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	cause := &customError{message: "pebble batch commit timed out"}
	eventID, err := client.CaptureError(context.Background(), cause, EventOptions{
		Level:  LogFatal,
		Tags:   map[string]string{"shard": "4", "environment": "canary"},
		UserID: "user-9",
	})
	if err != nil {
		t.Fatalf("CaptureError: %v", err)
	}
	if len(eventID) != 32 {
		t.Fatalf("event ID %q is not 32 hex characters", eventID)
	}
	if strings.ToLower(string(eventID)) != string(eventID) {
		t.Errorf("event ID %q is not lowercase", eventID)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "event")[0]
	if payload["event_id"] != string(eventID) {
		t.Errorf("event_id = %v, want %v", payload["event_id"], eventID)
	}
	if payload["level"] != "fatal" {
		t.Errorf("level = %v, want fatal", payload["level"])
	}
	if payload["environment"] != "canary" {
		t.Errorf("environment = %v, want the tag override canary", payload["environment"])
	}
	if payload["release"] != "v1.2.3" {
		t.Errorf("release = %v, want the configured v1.2.3", payload["release"])
	}

	user, _ := payload["user"].(map[string]any)
	if user["id"] != "user-9" {
		t.Errorf("user.id = %v", user["id"])
	}

	exception := firstException(t, payload)
	if exception["type"] != "*observe.customError" {
		t.Errorf("exception type = %v", exception["type"])
	}
	if exception["value"] != cause.message {
		t.Errorf("exception value = %v", exception["value"])
	}

	frames := exceptionFrames(t, exception)
	if len(frames) == 0 {
		t.Fatal("no stack frames were captured")
	}
	// The server reads frames bottom-to-top, so the capturing test function is
	// the last frame and the SDK's own frames are absent.
	topFrame, _ := frames[len(frames)-1].(map[string]any)
	function, _ := topFrame["function"].(string)
	if !strings.Contains(function, "TestCaptureErrorEncodesExceptionAndStack") {
		t.Errorf("topmost frame function = %q, want the calling test", function)
	}
	// The SDK's own capture helpers never appear in the stack: the topmost
	// frame is already the caller's.
	for _, frame := range frames {
		asMap, _ := frame.(map[string]any)
		if function, _ := asMap["function"].(string); strings.Contains(function, "captureStack") {
			t.Errorf("an SDK capture frame leaked into the stack: %v", asMap)
		}
		if asMap["filename"] == nil || asMap["abs_path"] == nil || asMap["lineno"] == nil {
			t.Errorf("frame %v is missing source location fields", asMap)
		}
	}
}

func TestIsApplicationFrame(t *testing.T) {
	t.Parallel()

	cases := []struct {
		module   string
		function string
		want     bool
	}{
		{"github.com/example/app/internal/store", "(*Store).Write", true},
		{"main", "main", true},
		{"runtime", "gopanic", false},
		{"runtime/debug", "Stack", false},
		{"", "runtime.goexit", false},
		{"testing", "tRunner", false},
		{sdkPackagePrefix, "(*Client).CaptureError", false},
		{sdkPackagePrefix + "/internal/wire", "EncodeEnvelope", false},
	}

	for _, testCase := range cases {
		if got := isApplicationFrame(testCase.module, testCase.function); got != testCase.want {
			t.Errorf("isApplicationFrame(%q, %q) = %v, want %v",
				testCase.module, testCase.function, got, testCase.want)
		}
	}
}

func TestSplitFunction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		qualified string
		module    string
		function  string
	}{
		{"github.com/example/app.Run", "github.com/example/app", "Run"},
		{"github.com/example/app.(*Store).Write", "github.com/example/app", "(*Store).Write"},
		{"main.main", "main", "main"},
		{"runtime.goexit", "runtime", "goexit"},
		{"bare", "", "bare"},
		{"", "", ""},
	}

	for _, testCase := range cases {
		module, function := splitFunction(testCase.qualified)
		if module != testCase.module || function != testCase.function {
			t.Errorf("splitFunction(%q) = (%q, %q), want (%q, %q)",
				testCase.qualified, module, function, testCase.module, testCase.function)
		}
	}
}

func TestCaptureErrorRejectsNilAndRandomnessFailure(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	eventID, err := client.CaptureError(context.Background(), nil, EventOptions{})
	if !errors.Is(err, ErrInvalidTelemetry) {
		t.Fatalf("nil error = %v, want ErrInvalidTelemetry", err)
	}
	if eventID != "" {
		t.Errorf("event ID = %q, want empty", eventID)
	}

	broken := newTestClient(t, rec, func(config *Config) { config.randReader = failingReader{} })
	if _, err := broken.CaptureError(context.Background(), errors.New("boom"), EventOptions{}); err == nil {
		t.Fatal("expected a randomness failure to be returned")
	}
	if _, _, err := broken.StartSpan(context.Background(), SpanOptions{Name: "x"}); err == nil {
		t.Fatal("expected StartSpan to fail when the random source fails")
	}
	if got := broken.Stats().Enqueued; got != 0 {
		t.Errorf("Enqueued = %d, want 0", got)
	}
}

func TestCaptureErrorInheritsSpanCorrelation(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	ctx, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "tick", Operation: "game.tick"})
	if err != nil {
		t.Fatalf("StartSpan: %v", err)
	}
	if err := client.Log(ctx, LogRecord{Level: LogError, Body: "inside"}); err != nil {
		t.Fatalf("Log: %v", err)
	}
	if err := client.RecordMetric(ctx, Metric{Name: "inside", Type: MetricGauge, Value: 1}); err != nil {
		t.Fatalf("RecordMetric: %v", err)
	}
	if _, err := client.CaptureError(ctx, errors.New("inside"), EventOptions{}); err != nil {
		t.Fatalf("CaptureError: %v", err)
	}
	if err := span.End(SpanStatusOK); err != nil {
		t.Fatalf("End: %v", err)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	var envelope decodedEnvelope
	for _, body := range rec.envelopes() {
		envelope = parseEnvelope(t, body)
		break
	}

	logEntry := envelope.itemsOfType(t, "log")[0]
	if logEntry["trace_id"] != span.TraceID() || logEntry["span_id"] != span.SpanID() {
		t.Errorf("log correlation = %v/%v, want %s/%s",
			logEntry["trace_id"], logEntry["span_id"], span.TraceID(), span.SpanID())
	}
	metricEntry := envelope.itemsOfType(t, "trace_metric")[0]
	if metricEntry["trace_id"] != span.TraceID() {
		t.Errorf("metric trace_id = %v, want %s", metricEntry["trace_id"], span.TraceID())
	}
	eventPayload := envelope.itemsOfType(t, "event")[0]
	if got := traceContext(t, eventPayload)["trace_id"]; got != span.TraceID() {
		t.Errorf("event trace_id = %v, want %s", got, span.TraceID())
	}
	transaction := envelope.itemsOfType(t, "transaction")[0]
	if got := traceContext(t, transaction)["trace_id"]; got != span.TraceID() {
		t.Errorf("transaction trace_id = %v, want %s", got, span.TraceID())
	}
}

type customError struct {
	message string
}

func (e *customError) Error() string { return e.message }
