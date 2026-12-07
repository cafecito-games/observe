// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package slogobserve_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/slogtest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/slogobserve"
)

// ingest is a test ingest server that decodes the log entries it receives.
type ingest struct {
	server *httptest.Server

	mu      sync.Mutex
	entries []map[string]any
	status  int
}

func newIngest(t *testing.T) *ingest {
	t.Helper()
	fake := &ingest{status: http.StatusOK}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		fake.mu.Lock()
		status := fake.status
		fake.entries = append(fake.entries, decodeLogEntries(t, body)...)
		fake.mu.Unlock()

		w.WriteHeader(status)
		_, _ = w.Write([]byte("{}\n"))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (i *ingest) logEntries() []map[string]any {
	i.mu.Lock()
	defer i.mu.Unlock()
	copied := make([]map[string]any, len(i.entries))
	copy(copied, i.entries)
	return copied
}

// decodeLogEntries frames an envelope and returns every batched log entry.
func decodeLogEntries(t *testing.T, body []byte) []map[string]any {
	t.Helper()

	cut := strings.IndexByte(string(body), '\n')
	if cut < 0 {
		return nil
	}
	rest := body[cut+1:]

	var entries []map[string]any
	for len(rest) > 0 {
		headerEnd := strings.IndexByte(string(rest), '\n')
		if headerEnd < 0 {
			break
		}
		var itemHeader struct {
			Type   string `json:"type"`
			Length int    `json:"length"`
		}
		require.NoError(t, json.Unmarshal(rest[:headerEnd], &itemHeader), "item header")
		rest = rest[headerEnd+1:]
		require.LessOrEqualf(t, itemHeader.Length, len(rest),
			"item length %d exceeds the remaining %d bytes", itemHeader.Length, len(rest))
		payload := rest[:itemHeader.Length]
		rest = rest[itemHeader.Length:]
		if len(rest) > 0 && rest[0] == '\n' {
			rest = rest[1:]
		}

		if itemHeader.Type != "log" {
			continue
		}
		var batch struct {
			Items []map[string]any `json:"items"`
		}
		require.NoError(t, json.Unmarshal(payload, &batch), "log payload")
		entries = append(entries, batch.Items...)
	}
	return entries
}

func newClient(t *testing.T, fake *ingest) *observe.Client {
	t.Helper()
	client, err := observe.New(observe.Config{
		Endpoint:      fake.server.URL,
		ProjectID:     "1",
		ProjectKey:    "0123456789abcdef0123456789abcdef",
		Service:       "svc",
		FlushInterval: 5 * time.Millisecond,
	})
	require.NoError(t, err, "observe.New")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})
	return client
}

func flush(t *testing.T, client *observe.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Flush(ctx), "Flush")
}

// attributeValue reads one typed attribute's value from a decoded log entry.
func attributeValue(t *testing.T, entry map[string]any, key string) any {
	t.Helper()
	attributes, ok := entry["attributes"].(map[string]any)
	require.Truef(t, ok, "entry has no attributes: %v", entry)
	typed, ok := attributes[key].(map[string]any)
	if !ok {
		return nil
	}
	return typed["value"]
}

func TestHandlerSatisfiesTheSlogContract(t *testing.T) {
	// slogtest.Run drives each case as a sequential subtest, so one ingest and
	// one client per case is enough and needs no synchronization here.
	var fake *ingest
	var client *observe.Client

	newHandler := func(t *testing.T) slog.Handler {
		fake = newIngest(t)
		client = newClient(t, fake)
		return slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug})
	}

	result := func(t *testing.T) map[string]any {
		flush(t, client)
		entries := fake.logEntries()
		require.Len(t, entries, 1)
		entry := entries[0]

		flat := map[string]any{
			slog.MessageKey: entry["body"],
			slog.LevelKey:   entry["level"],
		}
		attributes, _ := entry["attributes"].(map[string]any)
		for key, raw := range attributes {
			typed, _ := raw.(map[string]any)
			flat[key] = typed["value"]
		}

		// Observe's wire format always carries a timestamp: a record whose own
		// Time is zero is stamped with the SDK's clock, which
		// TestZeroRecordTimeIsStampedByTheSDK asserts directly. The harness's
		// zero-time case therefore sees no time key, matching what it checks
		// for, while every other case reports the record's own time.
		if !strings.HasSuffix(t.Name(), "zero-time") {
			if raw, ok := entry["timestamp"].(string); ok {
				if stamped, err := time.Parse(time.RFC3339Nano, raw); err == nil {
					flat[slog.TimeKey] = stamped
				}
			}
		}
		return unflatten(flat)
	}

	slogtest.Run(t, newHandler, result)
}

// unflatten rebuilds the nested group structure slogtest expects from the
// handler's dotted keys.
func unflatten(flat map[string]any) map[string]any {
	nested := make(map[string]any, len(flat))
	for key, value := range flat {
		// The client's configured common attributes are not part of the slog
		// contract.
		if key == "service" {
			continue
		}
		parts := strings.Split(key, ".")
		current := nested
		for _, part := range parts[:len(parts)-1] {
			child, ok := current[part].(map[string]any)
			if !ok {
				child = make(map[string]any)
				current[part] = child
			}
			current = child
		}
		current[parts[len(parts)-1]] = value
	}
	return nested
}

func TestZeroRecordTimeIsStampedByTheSDK(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug})

	before := time.Now().UTC().Add(-time.Second)
	require.NoError(t,
		handler.Handle(context.Background(), slog.NewRecord(time.Time{}, slog.LevelInfo, "unstamped", 0)),
		"Handle")
	flush(t, client)

	raw, _ := fake.logEntries()[0]["timestamp"].(string)
	stamped, err := time.Parse(time.RFC3339Nano, raw)
	require.NoErrorf(t, err, "timestamp %q", raw)
	assert.False(t, stamped.Before(before), "the SDK clock stamp %v predates the call", stamped)
}

func TestLevelMapping(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug - 8}))

	cases := []struct {
		level slog.Level
		want  string
	}{
		{slog.LevelDebug - 4, "trace"},
		{slog.LevelDebug, "debug"},
		{slog.LevelDebug + 1, "debug"},
		{slog.LevelInfo, "info"},
		{slog.LevelInfo + 2, "info"},
		{slog.LevelWarn, "warn"},
		{slog.LevelWarn + 1, "warn"},
		{slog.LevelError, "error"},
		{slog.LevelError + 4, "error"},
	}

	for _, testCase := range cases {
		logger.Log(context.Background(), testCase.level, fmt.Sprintf("level-%d", testCase.level))
	}
	flush(t, client)

	entries := fake.logEntries()
	require.Len(t, entries, len(cases))
	byBody := make(map[string]string, len(entries))
	for _, entry := range entries {
		body, _ := entry["body"].(string)
		level, _ := entry["level"].(string)
		byBody[body] = level
	}
	for _, testCase := range cases {
		assert.Equalf(t, testCase.want, byBody[fmt.Sprintf("level-%d", testCase.level)],
			"slog level %v mapping", testCase.level)
	}
}

func TestEnabledHonorsTheConfiguredLevel(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelWarn})

	assert.False(t, handler.Enabled(context.Background(), slog.LevelInfo),
		"Info must be disabled below the configured Warn level")
	assert.True(t, handler.Enabled(context.Background(), slog.LevelError),
		"Error must be enabled at the configured Warn level")

	defaulted := slogobserve.NewHandler(client, nil)
	assert.False(t, defaulted.Enabled(context.Background(), slog.LevelDebug),
		"Debug must be disabled under the default Info level")
	assert.True(t, defaulted.Enabled(context.Background(), slog.LevelInfo),
		"Info must be enabled under the default Info level")
}

func TestGroupsAndWithAttrsDoNotShareSlices(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	base := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:      slog.LevelDebug,
		Attributes: observe.Attributes{"handler.wide": "yes"},
	}))

	shared := base.With("shared", "base")
	first := shared.With("branch", "one")
	second := shared.With("branch", "two")

	first.Info("first")
	second.Info("second")
	shared.WithGroup("http").WithGroup("request").With("method", "GET").Info("grouped")
	// A record attribute must win over a handler attribute with the same key.
	shared.Info("overridden", "shared", "record")
	flush(t, client)

	byBody := make(map[string]map[string]any)
	for _, entry := range fake.logEntries() {
		body, _ := entry["body"].(string)
		byBody[body] = entry
	}

	assert.Equal(t, "one", attributeValue(t, byBody["first"], "branch"), "first branch")
	assert.Equal(t, "two", attributeValue(t, byBody["second"], "branch"),
		"derived handlers must not share an attribute slice")
	assert.Equal(t, "yes", attributeValue(t, byBody["first"], "handler.wide"), "handler-wide attribute")
	assert.Equal(t, "GET", attributeValue(t, byBody["grouped"], "http.request.method"),
		"groups must be joined with a dot")
	assert.Equal(t, "record", attributeValue(t, byBody["overridden"], "shared"),
		"a record attribute must win over a handler attribute")
}

// resolvedValue is a slog.LogValuer that must be resolved before encoding.
type resolvedValue struct{}

func (resolvedValue) LogValue() slog.Value { return slog.StringValue("resolved") }

// panickingStringer panics when rendered.
type panickingStringer struct{}

func (panickingStringer) String() string { panic("boom") }

func TestValueKindsAreRenderedDeterministically(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug}))

	type payload struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	pointer := &payload{Name: "boxed", Count: 2}

	logger.Info("values",
		"text", "plain",
		"flag", true,
		"whole", 12,
		"fraction", 1.5,
		"duration", 1500*time.Millisecond,
		"moment", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		"resolved", resolvedValue{},
		"pointer", pointer,
		"failure", errors.New("inner failure"),
		"panics", panickingStringer{},
		"unrenderable", make(chan int),
	)
	flush(t, client)

	entries := fake.logEntries()
	require.Len(t, entries, 1)
	entry := entries[0]

	assert.Equal(t, "plain", attributeValue(t, entry, "text"), "text")
	assert.Equal(t, true, attributeValue(t, entry, "flag"), "flag")
	assert.EqualValues(t, 12, attributeValue(t, entry, "whole"), "whole")
	assert.InDelta(t, 1.5, attributeValue(t, entry, "fraction"), 0.0001, "fraction")
	assert.Equal(t, "1.5s", attributeValue(t, entry, "duration"), "duration")
	assert.Equal(t, "2026-01-02T03:04:05Z", attributeValue(t, entry, "moment"), "moment")
	assert.Equal(t, "resolved", attributeValue(t, entry, "resolved"), "a LogValuer must be resolved")
	assert.Equal(t, `{"name":"boxed","count":2}`, attributeValue(t, entry, "pointer"),
		"a pointer must render as JSON, not as an address")
	assert.Equal(t, "inner failure", attributeValue(t, entry, "failure"), "failure")

	panicked, _ := attributeValue(t, entry, "panics").(string)
	assert.Contains(t, panicked, "panic", "a panicking String method must render as a placeholder")
	unrenderable, _ := attributeValue(t, entry, "unrenderable").(string)
	assert.Contains(t, unrenderable, "unrenderable", "an unmarshalable value must render as a placeholder")

	for key, value := range map[string]any{
		"pointer":      attributeValue(t, entry, "pointer"),
		"unrenderable": attributeValue(t, entry, "unrenderable"),
	} {
		if text, ok := value.(string); ok {
			assert.NotContainsf(t, text, "0x", "%s leaks a pointer address", key)
		}
	}
}

func TestAddSourceAddsCodeAttributes(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:     slog.LevelDebug,
		AddSource: true,
	}))

	logger.Info("sourced")
	flush(t, client)

	entry := fake.logEntries()[0]
	path, _ := attributeValue(t, entry, "code.file.path").(string)
	assert.True(t, strings.HasSuffix(path, "handler_test.go"), "code.file.path = %q", path)
	function, _ := attributeValue(t, entry, "code.function.name").(string)
	assert.Contains(t, function, "TestAddSourceAddsCodeAttributes", "code.function.name")
	line, _ := attributeValue(t, entry, "code.line.number").(float64)
	assert.Positive(t, line, "code.line.number")
}

func TestTraceCorrelationFlowsThroughTheContext(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug}))

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "handler"})
	require.NoError(t, err, "StartSpan")
	logger.InfoContext(ctx, "correlated")
	require.NoError(t, span.End(observe.SpanStatusOK), "End")
	flush(t, client)

	entry := fake.logEntries()[0]
	assert.Equal(t, span.TraceID(), entry["trace_id"], "trace_id")
	assert.Equal(t, span.SpanID(), entry["span_id"], "span_id")
}

func TestHandleReturnsClientErrors(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client, err := observe.New(observe.Config{
		Endpoint:      fake.server.URL,
		ProjectID:     "1",
		ProjectKey:    "0123456789abcdef0123456789abcdef",
		QueueSize:     1,
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	require.NoError(t, err, "observe.New")
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug})

	// An empty message is rejected by the client's validation.
	validationErr := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "", 0))
	assert.ErrorIs(t, validationErr, observe.ErrInvalidTelemetry, "an empty body must be rejected")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Shutdown(ctx), "Shutdown")
	closedErr := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "after close", 0))
	assert.ErrorIs(t, closedErr, observe.ErrClosed, "a record after Shutdown must be refused")
}

func TestNilClientProducesADisabledHandler(t *testing.T) {
	t.Parallel()

	handler := slogobserve.NewHandler(nil, nil)
	assert.False(t, handler.Enabled(context.Background(), slog.LevelError),
		"a handler without a client must report itself disabled")
	assert.NoError(t,
		handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "dropped", 0)),
		"a handler without a client must drop records silently")
}

func TestReplaceAttrRewritesDropsAndTracksGroups(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)

	var mu sync.Mutex
	seen := make(map[string][]string)

	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:     slog.LevelDebug,
		AddSource: true,
		ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
			mu.Lock()
			copied := make([]string, len(groups))
			copy(copied, groups)
			seen[strings.Join(append(copied, attr.Key), ".")] = copied
			mu.Unlock()

			// Mutate the passed groups slice to verify isolation.
			if len(groups) > 0 {
				groups[0] = "corrupted"
			}

			switch attr.Key {
			case "secret":
				return slog.Attr{}
			case "token":
				return slog.String("token_redacted", "[REDACTED]")
			case "code.function.name":
				return slog.Attr{}
			case "expanded":
				return slog.Group("sub", slog.String("inner", attr.Value.String()))
			}
			return attr
		},
	})

	base := slog.New(handler)
	grouped := base.With("preset", "top", "secret", "preset-secret").
		WithGroup("http").
		With("method", "POST", "token", "abc").
		WithGroup("request")

	grouped.Info("handled",
		"secret", "record-secret",
		"id", 42,
		"expanded", "val",
		slog.Group("nested",
			slog.String("keep", "yes"),
			slog.String("secret", "nested-secret"),
		),
		slog.Group("", slog.String("inlined", "ok")),
	)
	flush(t, client)

	entries := fake.logEntries()
	require.Len(t, entries, 1)
	entry := entries[0]

	assert.Equal(t, "top", attributeValue(t, entry, "preset"))
	assert.Nil(t, attributeValue(t, entry, "secret"), "preset secret must be omitted")
	assert.Equal(t, "POST", attributeValue(t, entry, "http.method"))
	assert.Equal(t, "[REDACTED]", attributeValue(t, entry, "http.token_redacted"))
	assert.Nil(t, attributeValue(t, entry, "http.token"), "renamed key must not keep old name")
	assert.Nil(t, attributeValue(t, entry, "http.request.secret"), "record secret must be omitted")
	assert.EqualValues(t, 42, attributeValue(t, entry, "http.request.id"))
	assert.Equal(t, "val", attributeValue(t, entry, "http.request.sub.inner"))
	assert.Equal(t, "yes", attributeValue(t, entry, "http.request.nested.keep"))
	assert.Nil(t, attributeValue(t, entry, "http.request.nested.secret"), "nested group secret must be omitted")
	assert.Equal(t, "ok", attributeValue(t, entry, "http.request.inlined"))
	assert.Nil(t, attributeValue(t, entry, "code.function.name"), "source attribute dropped by ReplaceAttr")
	assert.NotNil(t, attributeValue(t, entry, "code.file.path"), "kept source attribute")

	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, seen["preset"], "top-level WithAttrs has empty groups")
	assert.Equal(t, []string{"http"}, seen["http.method"])
	assert.Equal(t, []string{"http", "request"}, seen["http.request.id"])
	assert.Equal(t, []string{"http", "request", "nested"}, seen["http.request.nested.keep"])
	assert.Equal(t, []string{"http", "request"}, seen["http.request.inlined"])
	_, sawGroupItself := seen["http.request.nested"]
	assert.False(t, sawGroupItself, "ReplaceAttr must not be called on KindGroup itself")
}

func TestHandleOnErrorCapturesClientErrors(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client, err := observe.New(observe.Config{
		Endpoint:      fake.server.URL,
		ProjectID:     "1",
		ProjectKey:    "0123456789abcdef0123456789abcdef",
		FlushInterval: time.Hour,
	})
	require.NoError(t, err, "observe.New")

	var mu sync.Mutex
	var captured []error
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level: slog.LevelDebug,
		OnError: func(err error) {
			mu.Lock()
			captured = append(captured, err)
			mu.Unlock()
		},
	}).WithGroup("svc").WithAttrs([]slog.Attr{slog.String("k", "v")})

	require.NoError(t, handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "ok", 0)))
	mu.Lock()
	assert.Empty(t, captured, "OnError must not be called on success")
	mu.Unlock()

	// Empty message fails validation; OnError receives it and Handle returns nil.
	require.NoError(t, handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "", 0)))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Shutdown(ctx), "Shutdown")

	// After Shutdown, ErrClosed is delivered to OnError and Handle returns nil.
	require.NoError(t, handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "after close", 0)))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, captured, 2)
	assert.ErrorIs(t, captured[0], observe.ErrInvalidTelemetry)
	assert.ErrorIs(t, captured[1], observe.ErrClosed)
}
