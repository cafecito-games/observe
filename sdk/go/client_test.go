// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testProjectID  = "7"
	testProjectKey = "0123456789abcdef0123456789abcdef"
)

// deterministicReader yields a reproducible, non-zero byte stream so that
// identifier generation is stable across runs.
type deterministicReader struct {
	mu   sync.Mutex
	next byte
}

func (r *deterministicReader) Read(buffer []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for index := range buffer {
		r.next++
		if r.next == 0 {
			r.next = 1
		}
		buffer[index] = r.next
	}
	return len(buffer), nil
}

// failingReader always fails, standing in for an exhausted random source.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

// recorder is a test ingest server capturing every envelope it receives.
type recorder struct {
	server *httptest.Server

	mu       sync.Mutex
	bodies   [][]byte
	headers  []http.Header
	requests int

	respond func(w http.ResponseWriter, r *http.Request, attempt int)
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	rec := &recorder{}
	rec.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.requests++
		attempt := rec.requests
		rec.bodies = append(rec.bodies, body)
		rec.headers = append(rec.headers, r.Header.Clone())
		respond := rec.respond
		rec.mu.Unlock()

		if respond != nil {
			respond(w, r, attempt)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}\n"))
	}))
	t.Cleanup(rec.server.Close)
	return rec
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requests
}

func (r *recorder) envelopes() [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make([][]byte, len(r.bodies))
	copy(copied, r.bodies)
	return copied
}

func (r *recorder) lastHeader() http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.headers) == 0 {
		return nil
	}
	return r.headers[len(r.headers)-1]
}

// newTestClient builds a client pointed at rec with deterministic hooks and a
// registered shutdown.
func newTestClient(t *testing.T, rec *recorder, mutate func(*Config)) *Client {
	t.Helper()
	config := Config{
		Endpoint:      rec.server.URL,
		ProjectID:     testProjectID,
		ProjectKey:    testProjectKey,
		Service:       "checkout",
		ServerID:      "node-1",
		Environment:   "test",
		Release:       "v1.2.3",
		FlushInterval: 5 * time.Millisecond,
		randReader:    &deterministicReader{},
		sleep:         func(context.Context, time.Duration) error { return nil },
		random:        func() float64 { return 0.5 },
	}
	if mutate != nil {
		mutate(&config)
	}

	client, err := New(config)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})
	return client
}

func flush(t *testing.T, client *Client) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return client.Flush(ctx)
}

// decodedEnvelope is a parsed envelope: its header plus each item's header and
// payload.
type decodedEnvelope struct {
	header map[string]any
	items  []decodedItem
}

type decodedItem struct {
	header  map[string]any
	payload map[string]any
}

// parseEnvelope frames an envelope body the way the ingest server does, using
// each item header's explicit length.
func parseEnvelope(t *testing.T, body []byte) decodedEnvelope {
	t.Helper()

	newline := strings.IndexByte(string(body), '\n')
	if newline < 0 {
		t.Fatalf("envelope has no header line: %q", body)
	}
	var header map[string]any
	if err := json.Unmarshal(body[:newline], &header); err != nil {
		t.Fatalf("envelope header: %v", err)
	}

	parsed := decodedEnvelope{header: header}
	rest := body[newline+1:]
	for len(rest) > 0 {
		cut := strings.IndexByte(string(rest), '\n')
		if cut < 0 {
			break
		}
		var itemHeader map[string]any
		if err := json.Unmarshal(rest[:cut], &itemHeader); err != nil {
			t.Fatalf("item header: %v", err)
		}
		rest = rest[cut+1:]

		length, ok := itemHeader["length"].(float64)
		if !ok {
			t.Fatalf("item header %v has no length", itemHeader)
		}
		if int(length) > len(rest) {
			t.Fatalf("item length %v exceeds remaining %d bytes", length, len(rest))
		}
		var payload map[string]any
		if err := json.Unmarshal(rest[:int(length)], &payload); err != nil {
			t.Fatalf("item payload: %v", err)
		}
		parsed.items = append(parsed.items, decodedItem{header: itemHeader, payload: payload})

		rest = rest[int(length):]
		if len(rest) > 0 && rest[0] == '\n' {
			rest = rest[1:]
		}
	}
	return parsed
}

// itemsOfType returns every batched entry of a coalesced item type.
func (e decodedEnvelope) itemsOfType(t *testing.T, itemType string) []map[string]any {
	t.Helper()
	var collected []map[string]any
	for _, item := range e.items {
		if item.header["type"] != itemType {
			continue
		}
		switch itemType {
		case "trace_metric", "log":
			entries, ok := item.payload["items"].([]any)
			if !ok {
				t.Fatalf("item %q has no items array", itemType)
			}
			for _, entry := range entries {
				asMap, isMap := entry.(map[string]any)
				if !isMap {
					t.Fatalf("item %q entry is not an object", itemType)
				}
				collected = append(collected, asMap)
			}
		default:
			collected = append(collected, item.payload)
		}
	}
	return collected
}

func TestNewStartsNoWorkerOnInvalidConfig(t *testing.T) {
	t.Parallel()

	cases := map[string]Config{
		"empty endpoint":    {ProjectID: "1", ProjectKey: "key"},
		"relative endpoint": {Endpoint: "/relative", ProjectID: "1", ProjectKey: "key"},
		"bad scheme":        {Endpoint: "ftp://host", ProjectID: "1", ProjectKey: "key"},
		"no host":           {Endpoint: "http://", ProjectID: "1", ProjectKey: "key"},
		"userinfo":          {Endpoint: "http://user:pass@host", ProjectID: "1", ProjectKey: "key"},
		"query":             {Endpoint: "http://host?a=b", ProjectID: "1", ProjectKey: "key"},
		"fragment":          {Endpoint: "http://host#frag", ProjectID: "1", ProjectKey: "key"},
		"empty project":     {Endpoint: "http://host", ProjectKey: "key"},
		"project slash":     {Endpoint: "http://host", ProjectID: "a/b", ProjectKey: "key"},
		"project backslash": {Endpoint: "http://host", ProjectID: `a\b`, ProjectKey: "key"},
		"project control":   {Endpoint: "http://host", ProjectID: "a\nb", ProjectKey: "key"},
		"project dot":       {Endpoint: "http://host", ProjectID: ".", ProjectKey: "key"},
		"project dotdot":    {Endpoint: "http://host", ProjectID: "..", ProjectKey: "key"},
		"empty key":         {Endpoint: "http://host", ProjectID: "1"},
		"control key":       {Endpoint: "http://host", ProjectID: "1", ProjectKey: "ke\ny"},
		"negative queue":    {Endpoint: "http://host", ProjectID: "1", ProjectKey: "key", QueueSize: -1},
		"negative batch":    {Endpoint: "http://host", ProjectID: "1", ProjectKey: "key", BatchSize: -1},
		"negative interval": {Endpoint: "http://host", ProjectID: "1", ProjectKey: "key", FlushInterval: -time.Second},
		"negative timeout":  {Endpoint: "http://host", ProjectID: "1", ProjectKey: "key", RequestTimeout: -time.Second},
		"negative attempts": {Endpoint: "http://host", ProjectID: "1", ProjectKey: "key", MaxAttempts: -1},
	}

	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, err := New(config)
			if err == nil {
				t.Fatalf("expected an error")
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("error %v does not wrap ErrInvalidConfig", err)
			}
			if client != nil {
				t.Fatalf("expected no client")
			}
		})
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	t.Parallel()

	resolved, err := resolveConfig(Config{
		Endpoint:   "https://observe.example.com/",
		ProjectID:  "42",
		ProjectKey: testProjectKey,
	})
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}

	if resolved.queueSize != DefaultQueueSize {
		t.Errorf("queueSize = %d, want %d", resolved.queueSize, DefaultQueueSize)
	}
	if resolved.batchSize != DefaultBatchSize {
		t.Errorf("batchSize = %d, want %d", resolved.batchSize, DefaultBatchSize)
	}
	if resolved.flushInterval != DefaultFlushInterval {
		t.Errorf("flushInterval = %v, want %v", resolved.flushInterval, DefaultFlushInterval)
	}
	if resolved.requestTimeout != DefaultRequestTimeout {
		t.Errorf("requestTimeout = %v, want %v", resolved.requestTimeout, DefaultRequestTimeout)
	}
	if resolved.maxAttempts != DefaultMaxAttempts {
		t.Errorf("maxAttempts = %d, want %d", resolved.maxAttempts, DefaultMaxAttempts)
	}
	if want := "https://observe.example.com/api/42/envelope/"; resolved.envelopeURL != want {
		t.Errorf("envelopeURL = %q, want %q", resolved.envelopeURL, want)
	}
}

func TestEndpointKeepsProxyPrefixAndEscapesProjectID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		endpoint  string
		projectID string
		want      string
	}{
		{"http://host:8080", "1", "http://host:8080/api/1/envelope/"},
		{"http://host:8080/", "1", "http://host:8080/api/1/envelope/"},
		{"http://host/telemetry///", "1", "http://host/telemetry/api/1/envelope/"},
		{"https://host/observe", "my project", "https://host/observe/api/my%20project/envelope/"},
	}

	for _, testCase := range cases {
		got, err := envelopeURL(testCase.endpoint, testCase.projectID)
		if err != nil {
			t.Fatalf("envelopeURL(%q, %q): %v", testCase.endpoint, testCase.projectID, err)
		}
		if got != testCase.want {
			t.Errorf("envelopeURL(%q, %q) = %q, want %q", testCase.endpoint, testCase.projectID, got, testCase.want)
		}
	}
}

func TestClonedHTTPClientBlocksRedirectsAndLeavesCallerUntouched(t *testing.T) {
	t.Parallel()

	redirected := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		http.Redirect(w, &http.Request{}, target.URL, http.StatusTemporaryRedirect)
	}

	callerClient := &http.Client{}
	failures := make(chan error, 4)
	client := newTestClient(t, rec, func(config *Config) {
		config.HTTPClient = callerClient
		config.MaxAttempts = 5
		config.OnError = func(err error) { failures <- err }
	})

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "hello"}); err != nil {
		t.Fatalf("Log: %v", err)
	}
	if err := flush(t, client); err == nil {
		t.Fatalf("expected the redirect to fail the flush")
	}

	if callerClient.CheckRedirect != nil {
		t.Error("the caller's http.Client was mutated")
	}
	select {
	case <-redirected:
		t.Fatal("the redirect was followed and the project key may have leaked")
	default:
	}
	if rec.count() != 1 {
		t.Errorf("a permanent 3xx was retried: %d requests", rec.count())
	}
	failure := awaitError(t, failures)
	if strings.Contains(failure.Error(), testProjectKey) {
		t.Error("the project key leaked into the reported error")
	}
}

// awaitError waits for an OnError callback. The callback runs after the
// covering Flush has already returned, so a test must wait for it rather than
// read it straight after Flush.
func awaitError(t *testing.T, failures <-chan error) error {
	t.Helper()
	select {
	case failure := <-failures:
		if failure == nil {
			t.Fatal("OnError received a nil error")
		}
		return failure
	case <-time.After(5 * time.Second):
		t.Fatal("OnError was never invoked")
		return nil
	}
}

func TestAuthHeadersAndContentTypeNeverExposeTheKey(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "hello"}); err != nil {
		t.Fatalf("Log: %v", err)
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	header := rec.lastHeader()
	if got := header.Get("Content-Type"); got != "application/x-sentry-envelope" {
		t.Errorf("Content-Type = %q", got)
	}
	auth := header.Get("X-Sentry-Auth")
	for _, part := range []string{"sentry_version=7", "observe-go", "sentry_key=" + testProjectKey} {
		if !strings.Contains(auth, part) {
			t.Errorf("auth header %q is missing %q", auth, part)
		}
	}

	stats := fmt.Sprintf("%+v", client.Stats())
	if strings.Contains(stats, testProjectKey) {
		t.Error("the project key appears in Stats")
	}
}

func TestQueueFullRejectsWithoutEvicting(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		<-release
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = 2
		config.BatchSize = 1
		config.FlushInterval = time.Hour
	})
	defer close(release)

	// The first record is picked up by the worker, which then blocks in the
	// handler, so the queue fills at exactly QueueSize records.
	accepted := 0
	var queueFullErr error
	for index := range 20 {
		err := client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("record-%d", index),
		})
		if err == nil {
			accepted++
			continue
		}
		queueFullErr = err
		break
	}

	if queueFullErr == nil {
		t.Fatal("expected ErrQueueFull once the queue filled")
	}
	if !errors.Is(queueFullErr, ErrQueueFull) {
		t.Fatalf("error %v does not wrap ErrQueueFull", queueFullErr)
	}
	stats := client.Stats()
	if stats.QueueFull == 0 {
		t.Error("QueueFull counter was not incremented")
	}
	if stats.Enqueued != uint64(accepted) {
		t.Errorf("Enqueued = %d, want %d accepted records", stats.Enqueued, accepted)
	}
}

func TestBatchingRespectsBatchSize(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 3
		config.FlushInterval = time.Hour
	})

	for index := range 9 {
		if err := client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("record-%d", index),
		}); err != nil {
			t.Fatalf("Log: %v", err)
		}
	}
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	envelopes := rec.envelopes()
	if len(envelopes) != 3 {
		t.Fatalf("got %d envelopes, want 3", len(envelopes))
	}
	for _, body := range envelopes {
		entries := parseEnvelope(t, body).itemsOfType(t, "log")
		if len(entries) != 3 {
			t.Errorf("envelope carried %d log entries, want 3", len(entries))
		}
	}
}

func TestIntervalFlushDeliversPartialBatch(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 100
		config.FlushInterval = 10 * time.Millisecond
	})

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "lonely"}); err != nil {
		t.Fatalf("Log: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for rec.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if rec.count() == 0 {
		t.Fatal("the interval tick never delivered the partial batch")
	}
}

func TestFlushReportsPermanentFailureAndInvokesCallback(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		http.Error(w, "bad request: "+testProjectKey, http.StatusBadRequest)
	}

	failures := make(chan error, 4)
	client := newTestClient(t, rec, func(config *Config) {
		config.OnError = func(err error) { failures <- err }
	})

	if err := client.Log(context.Background(), LogRecord{Level: LogError, Body: "boom"}); err != nil {
		t.Fatalf("Log: %v", err)
	}

	flushErr := flush(t, client)
	if flushErr == nil {
		t.Fatal("expected Flush to report the permanent failure")
	}
	if strings.Contains(flushErr.Error(), testProjectKey) {
		t.Error("the project key leaked into the flush error")
	}
	if rec.count() != 1 {
		t.Errorf("a 400 response was retried: %d requests", rec.count())
	}
	if got := client.Stats().Failed; got != 1 {
		t.Errorf("Failed = %d, want 1", got)
	}

	reported := awaitError(t, failures)
	if strings.Contains(reported.Error(), testProjectKey) {
		t.Error("the project key leaked into the callback error")
	}

	// A later Flush still reports the failure for its covered range and does
	// not resend the record.
	if err := flush(t, client); err == nil {
		t.Error("a later Flush lost the permanent failure")
	}
	if rec.count() != 1 {
		t.Errorf("a failed record was resent: %d requests", rec.count())
	}
}

func TestCallbackPanicDoesNotKillTheWorker(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, attempt int) {
		if attempt == 1 {
			http.Error(w, "nope", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.OnError = func(error) { panic("callback exploded") }
	})

	if err := client.Log(context.Background(), LogRecord{Level: LogError, Body: "first"}); err != nil {
		t.Fatalf("Log: %v", err)
	}
	if err := flush(t, client); err == nil {
		t.Fatal("expected the first flush to fail")
	}

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "second"}); err != nil {
		t.Fatalf("Log after callback panic: %v", err)
	}
	// The second flush must succeed, which proves the worker survived.
	client.mu.Lock()
	client.failures = nil
	client.droppedFails = 0
	client.mu.Unlock()
	if err := flush(t, client); err != nil {
		t.Fatalf("Flush after callback panic: %v", err)
	}
	if rec.count() != 2 {
		t.Errorf("got %d requests, want 2", rec.count())
	}
}

func TestFlushTimeoutKeepsPendingWork(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		<-release
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.FlushInterval = time.Hour
	})

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "slow"}); err != nil {
		t.Fatalf("Log: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := client.Flush(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Flush error = %v, want context.DeadlineExceeded", err)
	}

	close(release)
	if err := flush(t, client); err != nil {
		t.Fatalf("the second Flush lost the pending record: %v", err)
	}
	if got := client.Stats().Sent; got != 1 {
		t.Errorf("Sent = %d, want 1", got)
	}
}

func TestShutdownIsIdempotentAndRejectsLaterProducers(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "last"}); err != nil {
		t.Fatalf("Log: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("repeated Shutdown: %v", err)
	}

	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "too late"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Log after Shutdown = %v, want ErrClosed", err)
	}
	if err := client.RecordMetric(context.Background(), Metric{Name: "x", Type: MetricGauge}); !errors.Is(err, ErrClosed) {
		t.Fatalf("RecordMetric after Shutdown = %v, want ErrClosed", err)
	}
	if _, err := client.CaptureError(context.Background(), errors.New("x"), EventOptions{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("CaptureError after Shutdown = %v, want ErrClosed", err)
	}
	if got := client.Stats().Sent; got != 1 {
		t.Errorf("Sent = %d, want 1", got)
	}
}

func TestShutdownTimeoutDoesNotReportCompletion(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		<-release
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.FlushInterval = time.Hour
	})
	if err := client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "slow"}); err != nil {
		t.Fatalf("Log: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := client.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown error = %v, want context.DeadlineExceeded", err)
	}

	close(release)
	completeCtx, completeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer completeCancel()
	if err := client.Shutdown(completeCtx); err != nil {
		t.Fatalf("the completing Shutdown failed: %v", err)
	}
	if got := client.Stats().Sent; got != 1 {
		t.Errorf("Sent = %d, want 1", got)
	}
}

func TestConcurrentProducersFlushesAndShutdown(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = 4096
		config.BatchSize = 16
	})

	var accepted atomic.Uint64
	var waiting sync.WaitGroup
	for worker := range 8 {
		waiting.Add(1)
		go func(worker int) {
			defer waiting.Done()
			for index := range 50 {
				err := client.Log(context.Background(), LogRecord{
					Level: LogInfo,
					Body:  fmt.Sprintf("worker-%d-%d", worker, index),
				})
				switch {
				case err == nil:
					accepted.Add(1)
				case errors.Is(err, ErrQueueFull), errors.Is(err, ErrClosed):
				default:
					t.Errorf("unexpected Log error: %v", err)
				}
			}
		}(worker)
	}
	for range 4 {
		waiting.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := client.Flush(ctx); err != nil {
				t.Errorf("concurrent Flush: %v", err)
			}
		})
	}
	waiting.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	stats := client.Stats()
	if stats.Sent != accepted.Load() {
		t.Errorf("Sent = %d, want every accepted record (%d)", stats.Sent, accepted.Load())
	}
	if stats.Failed != 0 {
		t.Errorf("Failed = %d, want 0", stats.Failed)
	}
}

func TestRecordsAreCopiedBeforeEnqueue(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	attributes := Attributes{"tenant": "acme"}
	if err := client.RecordMetric(context.Background(), Metric{
		Name:       "requests",
		Type:       MetricCounter,
		Value:      1,
		Attributes: attributes,
	}); err != nil {
		t.Fatalf("RecordMetric: %v", err)
	}
	// Mutating the caller's map after acceptance must not change what is sent.
	attributes["tenant"] = "mutated"
	attributes["added"] = "late"

	if err := flush(t, client); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	entries := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "trace_metric")
	if len(entries) != 1 {
		t.Fatalf("got %d metric entries, want 1", len(entries))
	}
	sent, _ := entries[0]["attributes"].(map[string]any)
	tenant, _ := sent["tenant"].(map[string]any)
	if tenant["value"] != "acme" {
		t.Errorf("tenant attribute = %v, want acme", tenant["value"])
	}
	if _, added := sent["added"]; added {
		t.Error("an attribute added after enqueue was serialized")
	}
}

func TestFailuresCoveringAWatermarkAreReported(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	// A batch can be formed after Flush took its watermark and then span it,
	// because records accepted while the worker was busy join the next batch.
	// Such a failure still covers part of the flushed range and must be
	// reported.
	client.mu.Lock()
	client.failures = []failureRange{
		{lowest: 1, highest: 1, err: errors.New("fully covered")},
		{lowest: 2, highest: 4, err: errors.New("spans the watermark")},
		{lowest: 5, highest: 6, err: errors.New("entirely after the watermark")},
	}
	reported := client.failuresUpToLocked(3)
	client.mu.Unlock()

	if reported == nil {
		t.Fatal("no failures were reported for the covered range")
	}
	message := reported.Error()
	for _, want := range []string{"fully covered", "spans the watermark"} {
		if !strings.Contains(message, want) {
			t.Errorf("reported failures %q are missing %q", message, want)
		}
	}
	if strings.Contains(message, "entirely after the watermark") {
		t.Error("a failure outside the covered range was reported")
	}
}
