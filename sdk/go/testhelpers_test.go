// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mustRemarshal re-encodes a decoded JSON value so a test can assert on its
// exact textual form, such as an integer that must not become 3.0.
func mustRemarshal(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoErrorf(t, err, "remarshal %v", value)
	return encoded
}

// assertTypedAttribute checks one typed attribute's declared type and value.
func assertTypedAttribute(t *testing.T, attributes map[string]any, key, wantType string, wantValue any) {
	t.Helper()
	if !assert.Containsf(t, attributes, key, "attribute %q is missing", key) {
		return
	}
	raw := attributes[key]
	typed, ok := raw.(map[string]any)
	if !assert.Truef(t, ok, "attribute %q is not a typed object: %v", key, raw) {
		return
	}
	assert.Equalf(t, wantType, typed["type"], "attribute %q type", key)
	assert.Equalf(t, wantValue, typed["value"], "attribute %q value", key)
}

// firstException returns the first entry of an event payload's exception
// chain.
func firstException(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	exception, ok := payload["exception"].(map[string]any)
	require.Truef(t, ok, "payload has no exception object: %v", payload)
	values, ok := exception["values"].([]any)
	require.Truef(t, ok, "exception has no values: %v", exception)
	require.NotEmptyf(t, values, "exception has no values: %v", exception)
	entry, ok := values[0].(map[string]any)
	require.Truef(t, ok, "exception value is not an object: %v", values[0])
	return entry
}

// exceptionFrames returns an exception's stack frames in wire order.
func exceptionFrames(t *testing.T, exception map[string]any) []any {
	t.Helper()
	stacktrace, ok := exception["stacktrace"].(map[string]any)
	require.Truef(t, ok, "exception has no stacktrace: %v", exception)
	frames, ok := stacktrace["frames"].([]any)
	require.Truef(t, ok, "stacktrace has no frames: %v", stacktrace)
	return frames
}

// traceContext returns an event or transaction payload's trace context.
func traceContext(t *testing.T, payload map[string]any) map[string]any {
	t.Helper()
	contexts, ok := payload["contexts"].(map[string]any)
	require.Truef(t, ok, "payload has no contexts: %v", payload)
	trace, ok := contexts["trace"].(map[string]any)
	require.Truef(t, ok, "contexts has no trace: %v", contexts)
	return trace
}
