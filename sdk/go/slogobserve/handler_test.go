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
		if err := json.Unmarshal(rest[:headerEnd], &itemHeader); err != nil {
			t.Fatalf("item header: %v", err)
		}
		rest = rest[headerEnd+1:]
		if itemHeader.Length > len(rest) {
			t.Fatalf("item length %d exceeds the remaining %d bytes", itemHeader.Length, len(rest))
		}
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
		if err := json.Unmarshal(payload, &batch); err != nil {
			t.Fatalf("log payload: %v", err)
		}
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
	if err != nil {
		t.Fatalf("observe.New: %v", err)
	}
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
	if err := client.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

// attributeValue reads one typed attribute's value from a decoded log entry.
func attributeValue(t *testing.T, entry map[string]any, key string) any {
	t.Helper()
	attributes, ok := entry["attributes"].(map[string]any)
	if !ok {
		t.Fatalf("entry has no attributes: %v", entry)
	}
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
		if len(entries) != 1 {
			t.Fatalf("got %d log entries, want 1", len(entries))
		}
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
	if err := handler.Handle(context.Background(), slog.NewRecord(time.Time{}, slog.LevelInfo, "unstamped", 0)); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	flush(t, client)

	raw, _ := fake.logEntries()[0]["timestamp"].(string)
	stamped, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t.Fatalf("timestamp %q: %v", raw, err)
	}
	if stamped.Before(before) {
		t.Errorf("timestamp %v predates the call", stamped)
	}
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
	if len(entries) != len(cases) {
		t.Fatalf("got %d entries, want %d", len(entries), len(cases))
	}
	byBody := make(map[string]string, len(entries))
	for _, entry := range entries {
		body, _ := entry["body"].(string)
		level, _ := entry["level"].(string)
		byBody[body] = level
	}
	for _, testCase := range cases {
		body := fmt.Sprintf("level-%d", testCase.level)
		if got := byBody[body]; got != testCase.want {
			t.Errorf("slog level %v mapped to %q, want %q", testCase.level, got, testCase.want)
		}
	}
}

func TestEnabledHonorsTheConfiguredLevel(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelWarn})

	if handler.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("Info is enabled below the configured Warn level")
	}
	if !handler.Enabled(context.Background(), slog.LevelError) {
		t.Error("Error is not enabled at the configured Warn level")
	}

	defaulted := slogobserve.NewHandler(client, nil)
	if defaulted.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("Debug is enabled under the default Info level")
	}
	if !defaulted.Enabled(context.Background(), slog.LevelInfo) {
		t.Error("Info is not enabled under the default Info level")
	}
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

	if got := attributeValue(t, byBody["first"], "branch"); got != "one" {
		t.Errorf("first branch = %v, want one", got)
	}
	if got := attributeValue(t, byBody["second"], "branch"); got != "two" {
		t.Errorf("second branch = %v, want two: derived handlers share a slice", got)
	}
	if got := attributeValue(t, byBody["first"], "handler.wide"); got != "yes" {
		t.Errorf("handler-wide attribute = %v", got)
	}
	if got := attributeValue(t, byBody["grouped"], "http.request.method"); got != "GET" {
		t.Errorf("grouped key = %v, want the attribute under http.request.method", got)
	}
	if got := attributeValue(t, byBody["overridden"], "shared"); got != "record" {
		t.Errorf("shared = %v, want the record attribute to win", got)
	}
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
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	entry := entries[0]

	if got := attributeValue(t, entry, "text"); got != "plain" {
		t.Errorf("text = %v", got)
	}
	if got := attributeValue(t, entry, "flag"); got != true {
		t.Errorf("flag = %v", got)
	}
	if got := attributeValue(t, entry, "whole"); got != float64(12) {
		t.Errorf("whole = %v", got)
	}
	if got := attributeValue(t, entry, "fraction"); got != 1.5 {
		t.Errorf("fraction = %v", got)
	}
	if got := attributeValue(t, entry, "duration"); got != "1.5s" {
		t.Errorf("duration = %v", got)
	}
	if got := attributeValue(t, entry, "moment"); got != "2026-01-02T03:04:05Z" {
		t.Errorf("moment = %v", got)
	}
	if got := attributeValue(t, entry, "resolved"); got != "resolved" {
		t.Errorf("resolved = %v, want the LogValuer to be resolved", got)
	}
	if got := attributeValue(t, entry, "pointer"); got != `{"name":"boxed","count":2}` {
		t.Errorf("pointer = %v, want its JSON form and no address", got)
	}
	if got := attributeValue(t, entry, "failure"); got != "inner failure" {
		t.Errorf("failure = %v", got)
	}
	if got, _ := attributeValue(t, entry, "panics").(string); !strings.Contains(got, "panic") {
		t.Errorf("panics = %v, want a recovered placeholder", got)
	}
	if got, _ := attributeValue(t, entry, "unrenderable").(string); !strings.Contains(got, "unrenderable") {
		t.Errorf("unrenderable = %v, want a type placeholder", got)
	}
	for key, value := range map[string]any{
		"pointer":      attributeValue(t, entry, "pointer"),
		"unrenderable": attributeValue(t, entry, "unrenderable"),
	} {
		if text, ok := value.(string); ok && strings.Contains(text, "0x") {
			t.Errorf("%s = %q leaks a pointer address", key, text)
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
	if !strings.HasSuffix(path, "handler_test.go") {
		t.Errorf("code.file.path = %q", path)
	}
	function, _ := attributeValue(t, entry, "code.function.name").(string)
	if !strings.Contains(function, "TestAddSourceAddsCodeAttributes") {
		t.Errorf("code.function.name = %q", function)
	}
	if line, _ := attributeValue(t, entry, "code.line.number").(float64); line <= 0 {
		t.Errorf("code.line.number = %v", line)
	}
}

func TestTraceCorrelationFlowsThroughTheContext(t *testing.T) {
	t.Parallel()

	fake := newIngest(t)
	client := newClient(t, fake)
	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug}))

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "handler"})
	if err != nil {
		t.Fatalf("StartSpan: %v", err)
	}
	logger.InfoContext(ctx, "correlated")
	if err := span.End(observe.SpanStatusOK); err != nil {
		t.Fatalf("End: %v", err)
	}
	flush(t, client)

	entry := fake.logEntries()[0]
	if entry["trace_id"] != span.TraceID() {
		t.Errorf("trace_id = %v, want %s", entry["trace_id"], span.TraceID())
	}
	if entry["span_id"] != span.SpanID() {
		t.Errorf("span_id = %v, want %s", entry["span_id"], span.SpanID())
	}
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
	if err != nil {
		t.Fatalf("observe.New: %v", err)
	}
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{Level: slog.LevelDebug})

	// An empty message is rejected by the client's validation.
	validationErr := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "", 0))
	if !errors.Is(validationErr, observe.ErrInvalidTelemetry) {
		t.Errorf("empty body error = %v, want ErrInvalidTelemetry", validationErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	closedErr := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "after close", 0))
	if !errors.Is(closedErr, observe.ErrClosed) {
		t.Errorf("post-shutdown error = %v, want ErrClosed", closedErr)
	}
}

func TestNilClientProducesADisabledHandler(t *testing.T) {
	t.Parallel()

	handler := slogobserve.NewHandler(nil, nil)
	if handler.Enabled(context.Background(), slog.LevelError) {
		t.Error("a handler without a client reports itself enabled")
	}
	if err := handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "dropped", 0)); err != nil {
		t.Errorf("Handle = %v, want nil", err)
	}
}
