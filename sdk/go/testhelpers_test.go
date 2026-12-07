// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"encoding/json"
	"testing"
)

// mustRemarshal re-encodes a decoded JSON value so a test can assert on its
// exact textual form, such as an integer that must not become 3.0.
func mustRemarshal(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("remarshal %v: %v", value, err)
	}
	return encoded
}

// assertTypedAttribute checks one typed attribute's declared type and value.
func assertTypedAttribute(t *testing.T, attributes map[string]any, key, wantType string, wantValue any) {
	t.Helper()
	raw, present := attributes[key]
	if !present {
		t.Errorf("attribute %q is missing", key)
		return
	}
	typed, ok := raw.(map[string]any)
	if !ok {
		t.Errorf("attribute %q is not a typed object: %v", key, raw)
		return
	}
	if typed["type"] != wantType {
		t.Errorf("attribute %q type = %v, want %v", key, typed["type"], wantType)
	}
	if typed["value"] != wantValue {
		t.Errorf("attribute %q value = %v, want %v", key, typed["value"], wantValue)
	}
}

// firstException returns the first entry of an event payload's exception
// chain.
func firstException(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	exception, ok := payload["exception"].(map[string]any)
	if !ok {
		t.Fatalf("payload has no exception object: %v", payload)
	}
	values, ok := exception["values"].([]any)
	if !ok || len(values) == 0 {
		t.Fatalf("exception has no values: %v", exception)
	}
	entry, ok := values[0].(map[string]any)
	if !ok {
		t.Fatalf("exception value is not an object: %v", values[0])
	}
	return entry
}

// exceptionFrames returns an exception's stack frames in wire order.
func exceptionFrames(t *testing.T, exception map[string]any) []any {
	t.Helper()
	stacktrace, ok := exception["stacktrace"].(map[string]any)
	if !ok {
		t.Fatalf("exception has no stacktrace: %v", exception)
	}
	frames, ok := stacktrace["frames"].([]any)
	if !ok {
		t.Fatalf("stacktrace has no frames: %v", stacktrace)
	}
	return frames
}

// traceContext returns an event or transaction payload's trace context.
func traceContext(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	contexts, ok := payload["contexts"].(map[string]any)
	if !ok {
		t.Fatalf("payload has no contexts: %v", payload)
	}
	trace, ok := contexts["trace"].(map[string]any)
	if !ok {
		t.Fatalf("contexts has no trace: %v", contexts)
	}
	return trace
}
