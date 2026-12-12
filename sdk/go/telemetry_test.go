// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			require.ErrorIs(t, client.RecordMetric(context.Background(), metric), ErrInvalidTelemetry)
		})
	}

	assert.Zero(t, client.Stats().Enqueued, "invalid telemetry must not change queue state")
	assert.Zero(t, rec.count(), "invalid telemetry must emit no HTTP")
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
		require.NoErrorf(t, client.RecordMetric(context.Background(), metric), "RecordMetric(%s)", metric.Name)
	}
	require.NoError(t, flush(t, client), "Flush")

	envelope := parseEnvelope(t, rec.envelopes()[0])
	entries := envelope.itemsOfType(t, "trace_metric")
	require.Len(t, entries, 3)

	byName := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		byName[name] = entry
	}

	counter := byName["orders.count"]
	assert.Equal(t, "counter", counter["type"], "counter type")
	// A counter must serialize as a JSON integer, never as 3.0.
	assert.Equal(t, "3", string(mustRemarshal(t, counter["value"])), "counter value encoding")
	assert.Equal(t, "2026-03-04T05:06:07Z", counter["timestamp"], "counter timestamp")

	gauge := byName["queue.depth"]
	assert.Equal(t, "item", gauge["unit"], "gauge unit")
	assert.InDelta(t, 12.5, gauge["value"], 0.0001, "gauge value")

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

	require.NoError(t, client.Log(context.Background(), LogRecord{
		Level:      LogWarn,
		Body:       "slow",
		Attributes: Attributes{"service": "override", "environment": "staging"},
	}), "Log")
	require.NoError(t, flush(t, client), "Flush")

	entries := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "log")
	attributes, _ := entries[0]["attributes"].(map[string]any)
	assertTypedAttribute(t, attributes, "service", "string", "override")
	assertTypedAttribute(t, attributes, "environment", "string", "staging")
	assert.NotContains(t, attributes, "sentry.environment",
		"the configured environment was emitted alongside the record's own override")
}

func TestLogRejectsInvalidInputAndEncodesSeverity(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	require.ErrorIs(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "  "}),
		ErrInvalidTelemetry, "an empty body must be rejected")
	require.ErrorIs(t, client.Log(context.Background(), LogRecord{Level: LogLevel("warning"), Body: "x"}),
		ErrInvalidTelemetry, "an unknown level must be rejected")

	wantSeverity := map[LogLevel]float64{
		LogTrace: 1, LogDebug: 5, LogInfo: 9, LogWarn: 13, LogError: 17, LogFatal: 21,
	}
	for level := range wantSeverity {
		require.NoErrorf(t, client.Log(context.Background(), LogRecord{Level: level, Body: string(level)}),
			"Log(%s)", level)
	}
	require.NoError(t, flush(t, client), "Flush")

	entries := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "log")
	require.Len(t, entries, len(wantSeverity))
	for _, entry := range entries {
		level, _ := entry["level"].(string)
		assert.Equalf(t, wantSeverity[LogLevel(level)], entry["severity_number"],
			"level %q severity_number", level)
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
	require.NoError(t, err, "CaptureError")
	require.Lenf(t, eventID, 32, "event ID %q is not 32 hex characters", eventID)
	assert.Equal(t, strings.ToLower(string(eventID)), string(eventID), "the event ID must be lowercase")
	require.NoError(t, flush(t, client), "Flush")

	payload := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "event")[0]
	assert.Equal(t, string(eventID), payload["event_id"], "event_id")
	assert.Equal(t, "fatal", payload["level"], "level")
	assert.Equal(t, "canary", payload["environment"], "the environment tag should override the configured value")
	assert.Equal(t, "v1.2.3", payload["release"], "the configured release should be used")

	user, _ := payload["user"].(map[string]any)
	assert.Equal(t, "user-9", user["id"], "user.id")

	exception := firstException(t, payload)
	assert.Equal(t, "*observe.customError", exception["type"], "exception type")
	assert.Equal(t, cause.message, exception["value"], "exception value")

	frames := exceptionFrames(t, exception)
	require.NotEmpty(t, frames, "no stack frames were captured")
	// The server reads frames bottom-to-top, so the capturing test function is
	// the last frame.
	topFrame, _ := frames[len(frames)-1].(map[string]any)
	function, _ := topFrame["function"].(string)
	assert.Contains(t, function, "TestCaptureErrorEncodesExceptionAndStack",
		"the topmost frame should be the calling test")
	// The SDK's own capture helpers never appear in the stack: the topmost
	// frame is already the caller's.
	for _, frame := range frames {
		asMap, _ := frame.(map[string]any)
		function, _ := asMap["function"].(string)
		assert.NotContainsf(t, function, "captureStack", "an SDK capture frame leaked into the stack: %v", asMap)
		assert.NotContainsf(t, function, "captureEvent", "an SDK capture frame leaked into the stack: %v", asMap)
		assert.NotNilf(t, asMap["filename"], "frame %v has no filename", asMap)
		assert.NotNilf(t, asMap["abs_path"], "frame %v has no abs_path", asMap)
		assert.NotNilf(t, asMap["lineno"], "frame %v has no lineno", asMap)
	}
}

func TestCapturePanicNilIsNoop(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	eventID, err := client.CapturePanic(context.Background(), nil, EventOptions{
		Level: LogLevel("invalid"),
		Tags:  map[string]string{"  ": "ignored"},
	})
	require.NoError(t, err)
	assert.Empty(t, eventID)
	assert.Zero(t, client.Stats().Enqueued, "nil recovered value must not enqueue anything")
	assert.Zero(t, rec.count(), "nil recovered value must emit no HTTP")
}

func TestCapturePanicEncodesCategoryTypeAndPreservesPanicFrame(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.FlushInterval = time.Hour
	})

	const secretText = "super-secret-panic-payload-991827"
	var (
		capturedID  EventID
		captureErr  error
		panicLine   int
		triggerFunc = func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					capturedID, captureErr = client.CapturePanic(context.Background(), recovered, EventOptions{
						Level:  LogFatal,
						Tags:   map[string]string{"worker": "writer", "environment": "canary"},
						UserID: "user-12",
					})
				}
			}()
			triggerTestPanic(&panicLine, secretText)
		}
	)

	triggerFunc()
	require.NoError(t, captureErr, "CapturePanic")
	require.Lenf(t, capturedID, 32, "event ID %q is not 32 hex characters", capturedID)
	assert.Equal(t, strings.ToLower(string(capturedID)), string(capturedID), "event ID must be lowercase")
	// CapturePanic only enqueues; with FlushInterval=1h and batch size > 1,
	// nothing has been sent before Flush.
	assert.EqualValues(t, 1, client.Stats().Enqueued)
	assert.Zero(t, rec.count(), "CapturePanic must only enqueue and never flush on its own")

	require.NoError(t, flush(t, client), "Flush")
	rawEnvelopes := rec.envelopes()
	require.Len(t, rawEnvelopes, 1)
	assert.NotContains(t, string(rawEnvelopes[0]), secretText, "panic value text must never leak into wire payload")

	payload := parseEnvelope(t, rawEnvelopes[0]).itemsOfType(t, "event")[0]
	assert.Equal(t, string(capturedID), payload["event_id"], "event_id")
	assert.Equal(t, "fatal", payload["level"], "level")
	assert.Equal(t, "canary", payload["environment"], "environment tag override")
	assert.Equal(t, "v1.2.3", payload["release"], "configured release")

	user, _ := payload["user"].(map[string]any)
	assert.Equal(t, "user-12", user["id"], "user.id")
	tags, _ := payload["tags"].(map[string]any)
	assert.Equal(t, "writer", tags["worker"], "worker tag")

	exception := firstException(t, payload)
	assert.Equal(t, "panic", exception["type"], "stable panic category")
	assert.Equal(t, "string", exception["value"], "concrete panic type")

	frames := exceptionFrames(t, exception)
	require.NotEmpty(t, frames, "no stack frames were captured")

	foundPanicSite := false
	for _, frame := range frames {
		asMap, _ := frame.(map[string]any)
		function, _ := asMap["function"].(string)
		assert.NotContainsf(t, function, "captureStack", "SDK capture frame leaked: %v", asMap)
		assert.NotContainsf(t, function, "captureEvent", "SDK capture frame leaked: %v", asMap)
		assert.NotEqualf(t, "(*Client).CapturePanic", function, "SDK CapturePanic frame leaked: %v", asMap)
		if strings.Contains(function, "triggerTestPanic") {
			foundPanicSite = true
			assert.EqualValues(t, panicLine, asMap["lineno"], "panicking frame line number")
		}
	}
	assert.True(t, foundPanicSite, "captured stack must include panicking function triggerTestPanic")
}

func TestCapturePanicValueKindsWithoutLeakingText(t *testing.T) {
	t.Parallel()

	const secret = "top-secret-value-do-not-leak"

	type nonComparablePanic struct {
		items []string
	}

	var typedNilErr *customError

	cases := []struct {
		name      string
		trigger   func()
		wantValue string
	}{
		{
			name:      "error value",
			trigger:   func() { panic(&customError{message: secret}) },
			wantValue: "*observe.customError",
		},
		{
			name:      "string value",
			trigger:   func() { panic(secret) },
			wantValue: "string",
		},
		{
			name:      "non-comparable slice",
			trigger:   func() { panic([]string{secret}) },
			wantValue: "[]string",
		},
		{
			name:      "non-comparable struct",
			trigger:   func() { panic(nonComparablePanic{items: []string{secret}}) },
			wantValue: "observe.nonComparablePanic",
		},
		{
			name:      "hostile stringer and error",
			trigger:   func() { panic(hostilePanicValue{secret: secret}) },
			wantValue: "observe.hostilePanicValue",
		},
		{
			name:      "typed nil pointer",
			trigger:   func() { panic(typedNilErr) },
			wantValue: "*observe.customError",
		},
		{
			name:      "panic(nil) under standard Go semantics",
			trigger:   func() { panic(nil) },
			wantValue: "*runtime.PanicNilError",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder(t)
			client := newTestClient(t, rec, nil)

			var (
				eventID EventID
				err     error
			)
			func() {
				defer func() {
					eventID, err = client.CapturePanic(context.Background(), recover(), EventOptions{})
				}()
				testCase.trigger()
			}()

			require.NoError(t, err, "CapturePanic")
			require.Len(t, eventID, 32)
			require.NoError(t, flush(t, client), "Flush")

			rawEnvelopes := rec.envelopes()
			require.Len(t, rawEnvelopes, 1)
			assert.NotContains(t, string(rawEnvelopes[0]), secret, "panic value text must never leak")

			payload := parseEnvelope(t, rawEnvelopes[0]).itemsOfType(t, "event")[0]
			assert.Equal(t, "error", payload["level"], "default level")
			exception := firstException(t, payload)
			assert.Equal(t, "panic", exception["type"], "stable panic category")
			assert.Equal(t, testCase.wantValue, exception["value"], "concrete panic type")
		})
	}
}

func TestCapturePanicRejectsInvalidOptionsAndQueueErrors(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	eventID, err := client.CapturePanic(context.Background(), "boom", EventOptions{
		Level: LogLevel("unknown"),
	})
	require.ErrorIs(t, err, ErrInvalidTelemetry)
	assert.Empty(t, eventID)

	eventID, err = client.CapturePanic(context.Background(), "boom", EventOptions{
		Tags: map[string]string{"   ": "bad"},
	})
	require.ErrorIs(t, err, ErrInvalidTelemetry)
	assert.Empty(t, eventID)

	broken := newTestClient(t, rec, func(config *Config) { config.randReader = failingReader{} })
	eventID, err = broken.CapturePanic(context.Background(), "boom", EventOptions{})
	require.Error(t, err)
	assert.Empty(t, eventID)
	assert.Zero(t, broken.Stats().Enqueued)

	require.NoError(t, client.Shutdown(context.Background()))
	eventID, err = client.CapturePanic(context.Background(), "boom", EventOptions{})
	require.ErrorIs(t, err, ErrClosed)
	assert.Empty(t, eventID)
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
		assert.Equalf(t, testCase.want, isApplicationFrame(testCase.module, testCase.function),
			"isApplicationFrame(%q, %q)", testCase.module, testCase.function)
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
		assert.Equalf(t, testCase.module, module, "splitFunction(%q) module", testCase.qualified)
		assert.Equalf(t, testCase.function, function, "splitFunction(%q) function", testCase.qualified)
	}
}

func TestCaptureErrorRejectsNilAndRandomnessFailure(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	eventID, err := client.CaptureError(context.Background(), nil, EventOptions{})
	require.ErrorIs(t, err, ErrInvalidTelemetry, "a nil error must be rejected")
	assert.Empty(t, eventID, "a rejected capture must return an empty event ID")

	broken := newTestClient(t, rec, func(config *Config) { config.randReader = failingReader{} })
	_, captureErr := broken.CaptureError(context.Background(), errors.New("boom"), EventOptions{})
	require.Error(t, captureErr, "a randomness failure must be returned")
	_, _, spanErr := broken.StartSpan(context.Background(), SpanOptions{Name: "x"})
	require.Error(t, spanErr, "StartSpan must fail when the random source fails")
	assert.Zero(t, broken.Stats().Enqueued, "Enqueued")
}

func TestCaptureErrorInheritsSpanCorrelation(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	ctx, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "tick", Operation: "game.tick"})
	require.NoError(t, err, "StartSpan")
	require.NoError(t, client.Log(ctx, LogRecord{Level: LogError, Body: "inside"}), "Log")
	require.NoError(t, client.RecordMetric(ctx, Metric{Name: "inside", Type: MetricGauge, Value: 1}), "RecordMetric")
	_, captureErr := client.CaptureError(ctx, errors.New("inside"), EventOptions{})
	require.NoError(t, captureErr, "CaptureError")
	require.NoError(t, span.End(SpanStatusOK), "End")
	require.NoError(t, flush(t, client), "Flush")

	var envelope decodedEnvelope
	for _, body := range rec.envelopes() {
		envelope = parseEnvelope(t, body)
		break
	}

	logEntry := envelope.itemsOfType(t, "log")[0]
	assert.Equal(t, span.TraceID(), logEntry["trace_id"], "log trace_id")
	assert.Equal(t, span.SpanID(), logEntry["span_id"], "log span_id")
	metricEntry := envelope.itemsOfType(t, "trace_metric")[0]
	assert.Equal(t, span.TraceID(), metricEntry["trace_id"], "metric trace_id")
	eventPayload := envelope.itemsOfType(t, "event")[0]
	assert.Equal(t, span.TraceID(), traceContext(t, eventPayload)["trace_id"], "event trace_id")
	transaction := envelope.itemsOfType(t, "transaction")[0]
	assert.Equal(t, span.TraceID(), traceContext(t, transaction)["trace_id"], "transaction trace_id")
}

func TestCapturePanicInheritsSpanCorrelation(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	ctx, span, err := client.StartSpan(context.Background(), SpanOptions{Name: "tick", Operation: "game.tick"})
	require.NoError(t, err, "StartSpan")

	var captureErr error
	func() {
		defer func() {
			_, captureErr = client.CapturePanic(ctx, recover(), EventOptions{})
		}()
		panic("boom")
	}()
	require.NoError(t, captureErr, "CapturePanic")
	require.NoError(t, span.End(SpanStatusInternalError), "End")
	require.NoError(t, flush(t, client), "Flush")

	envelope := parseEnvelope(t, rec.envelopes()[0])
	eventPayload := envelope.itemsOfType(t, "event")[0]
	trace := traceContext(t, eventPayload)
	assert.Equal(t, span.TraceID(), trace["trace_id"], "panic event trace_id")
	assert.Equal(t, span.SpanID(), trace["span_id"], "panic event span_id")
}

func triggerTestPanic(panicLine *int, value any) {
	_, _, line, _ := runtime.Caller(0)
	*panicLine = line + 2
	panic(value)
}

type customError struct {
	message string
}

func (e *customError) Error() string { return e.message }

type hostilePanicValue struct {
	secret string
}

func (h hostilePanicValue) String() string {
	panic("String must not be called: " + h.secret)
}

func (h hostilePanicValue) Error() string {
	panic("Error must not be called: " + h.secret)
}
