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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, err, "New")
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
	require.GreaterOrEqualf(t, newline, 0, "envelope has no header line: %q", body)
	var header map[string]any
	require.NoError(t, json.Unmarshal(body[:newline], &header), "envelope header")

	parsed := decodedEnvelope{header: header}
	rest := body[newline+1:]
	for len(rest) > 0 {
		cut := strings.IndexByte(string(rest), '\n')
		if cut < 0 {
			break
		}
		var itemHeader map[string]any
		require.NoError(t, json.Unmarshal(rest[:cut], &itemHeader), "item header")
		rest = rest[cut+1:]

		length, ok := itemHeader["length"].(float64)
		require.Truef(t, ok, "item header %v has no length", itemHeader)
		require.LessOrEqualf(t, int(length), len(rest),
			"item length %v exceeds the remaining %d bytes", length, len(rest))
		var payload map[string]any
		require.NoError(t, json.Unmarshal(rest[:int(length)], &payload), "item payload")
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
			require.Truef(t, ok, "item %q has no items array", itemType)
			for _, entry := range entries {
				asMap, isMap := entry.(map[string]any)
				require.Truef(t, isMap, "item %q entry is not an object", itemType)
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
			require.Error(t, err)
			require.ErrorIsf(t, err, ErrInvalidConfig, "error %v does not wrap ErrInvalidConfig", err)
			require.Nil(t, client, "New returned a client for an invalid config")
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
	require.NoError(t, err, "resolveConfig")

	assert.Equal(t, DefaultQueueSize, resolved.queueSize, "queueSize")
	assert.Equal(t, DefaultBatchSize, resolved.batchSize, "batchSize")
	assert.Equal(t, DefaultFlushInterval, resolved.flushInterval, "flushInterval")
	assert.Equal(t, DefaultRequestTimeout, resolved.requestTimeout, "requestTimeout")
	assert.Equal(t, DefaultMaxAttempts, resolved.maxAttempts, "maxAttempts")
	assert.Equal(t, "https://observe.example.com/api/42/envelope/", resolved.envelopeURL, "envelopeURL")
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
		require.NoErrorf(t, err, "envelopeURL(%q, %q)", testCase.endpoint, testCase.projectID)
		assert.Equalf(t, testCase.want, got, "envelopeURL(%q, %q)", testCase.endpoint, testCase.projectID)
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

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "hello"}), "Log")
	require.Error(t, flush(t, client), "the redirect should have failed the flush")

	assert.Nil(t, callerClient.CheckRedirect, "the caller's http.Client was mutated")
	select {
	case <-redirected:
		require.Fail(t, "the redirect was followed and the project key may have leaked")
	default:
	}
	assert.Equal(t, 1, rec.count(), "a permanent 3xx was retried")
	failure := awaitError(t, failures)
	assert.NotContains(t, failure.Error(), testProjectKey, "the project key leaked into the reported error")
}

// awaitError waits for an OnError callback. The callback runs after the
// covering Flush has already returned, so a test must wait for it rather than
// read it straight after Flush.
func awaitError(t *testing.T, failures <-chan error) error {
	t.Helper()
	select {
	case failure := <-failures:
		require.Error(t, failure, "OnError received a nil error")
		return failure
	case <-time.After(5 * time.Second):
		require.FailNow(t, "OnError was never invoked")
		return nil
	}
}

func TestAuthHeadersAndContentTypeNeverExposeTheKey(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "hello"}), "Log")
	require.NoError(t, flush(t, client), "Flush")

	header := rec.lastHeader()
	assert.Equal(t, "application/x-sentry-envelope", header.Get("Content-Type"), "Content-Type")
	auth := header.Get("X-Sentry-Auth")
	for _, part := range []string{"sentry_version=7", "observe-go", "sentry_key=" + testProjectKey} {
		assert.Containsf(t, auth, part, "auth header %q is missing %q", auth, part)
	}

	assert.NotContains(t, fmt.Sprintf("%+v", client.Stats()), testProjectKey,
		"the project key appears in Stats")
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

	require.Error(t, queueFullErr, "expected ErrQueueFull once the queue filled")
	require.ErrorIs(t, queueFullErr, ErrQueueFull)
	stats := client.Stats()
	assert.NotZero(t, stats.QueueFull, "the QueueFull counter was not incremented")
	assert.Equal(t, uint64(accepted), stats.Enqueued, "Enqueued should equal the accepted records")
}

func TestInFlightRecordsStillOccupyTheQueueBound(t *testing.T) {
	t.Parallel()

	const queueSize = 3

	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	rec := newRecorder(t)
	rec.respond = func(w http.ResponseWriter, _ *http.Request, _ int) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusOK)
	}

	client := newTestClient(t, rec, func(config *Config) {
		config.QueueSize = queueSize
		config.BatchSize = 1
		config.FlushInterval = time.Hour
	})
	defer close(release)

	// Wait until the worker is blocked mid-delivery, so this record has left
	// the pending queue but is not yet terminal.
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "in flight"}))
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker never started delivering the first record")
	}

	accepted := 0
	var queueFullErr error
	for index := range queueSize + 5 {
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

	require.ErrorIs(t, queueFullErr, ErrQueueFull)
	// Freeing the in-flight record's slot the moment delivery starts would let
	// QueueSize+1 accepted records await delivery at once.
	assert.Equal(t, queueSize-1, accepted,
		"the record being delivered must keep occupying its slot until it is terminal")
}

func TestBatchingRespectsBatchSize(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 3
		config.FlushInterval = time.Hour
	})

	for index := range 9 {
		require.NoError(t, client.Log(context.Background(), LogRecord{
			Level: LogInfo,
			Body:  fmt.Sprintf("record-%d", index),
		}), "Log")
	}
	require.NoError(t, flush(t, client), "Flush")

	envelopes := rec.envelopes()
	require.Len(t, envelopes, 3)
	for _, body := range envelopes {
		assert.Len(t, parseEnvelope(t, body).itemsOfType(t, "log"), 3,
			"each envelope should carry exactly BatchSize log entries")
	}
}

func TestIntervalFlushDeliversPartialBatch(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, func(config *Config) {
		config.BatchSize = 100
		config.FlushInterval = 10 * time.Millisecond
	})

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "lonely"}), "Log")

	require.Eventually(t, func() bool { return rec.count() > 0 }, 5*time.Second, time.Millisecond,
		"the interval tick never delivered the partial batch")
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

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogError, Body: "boom"}), "Log")

	flushErr := flush(t, client)
	require.Error(t, flushErr, "Flush should report the permanent failure")
	assert.NotContains(t, flushErr.Error(), testProjectKey, "the project key leaked into the flush error")
	assert.Equal(t, 1, rec.count(), "a 400 response was retried")
	assert.Equal(t, uint64(1), client.Stats().Failed, "Failed")

	reported := awaitError(t, failures)
	assert.NotContains(t, reported.Error(), testProjectKey, "the project key leaked into the callback error")

	// A later Flush still reports the failure for its covered range and does
	// not resend the record.
	assert.Error(t, flush(t, client), "a later Flush lost the permanent failure")
	assert.Equal(t, 1, rec.count(), "a failed record was resent")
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

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogError, Body: "first"}), "Log")
	require.Error(t, flush(t, client), "the first flush should have failed")

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "second"}),
		"Log after a callback panic")
	// The second flush must succeed, which proves the worker survived.
	client.mu.Lock()
	client.failures = nil
	client.droppedFails = 0
	client.mu.Unlock()
	require.NoError(t, flush(t, client), "Flush after a callback panic")
	assert.Equal(t, 2, rec.count())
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

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "slow"}), "Log")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, client.Flush(ctx), context.DeadlineExceeded)

	close(release)
	require.NoError(t, flush(t, client), "the second Flush lost the pending record")
	assert.Equal(t, uint64(1), client.Stats().Sent, "Sent")
}

func TestShutdownIsIdempotentAndRejectsLaterProducers(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "last"}), "Log")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Shutdown(ctx), "Shutdown")
	require.NoError(t, client.Shutdown(ctx), "repeated Shutdown")

	assert.ErrorIs(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "too late"}), ErrClosed,
		"Log after Shutdown")
	assert.ErrorIs(t, client.RecordMetric(context.Background(), Metric{Name: "x", Type: MetricGauge}), ErrClosed,
		"RecordMetric after Shutdown")
	_, captureErr := client.CaptureError(context.Background(), errors.New("x"), EventOptions{})
	assert.ErrorIs(t, captureErr, ErrClosed, "CaptureError after Shutdown")
	assert.Equal(t, uint64(1), client.Stats().Sent, "Sent")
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
	require.NoError(t, client.Log(context.Background(), LogRecord{Level: LogInfo, Body: "slow"}), "Log")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, client.Shutdown(ctx), context.DeadlineExceeded)

	close(release)
	completeCtx, completeCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer completeCancel()
	require.NoError(t, client.Shutdown(completeCtx), "the completing Shutdown failed")
	assert.Equal(t, uint64(1), client.Stats().Sent, "Sent")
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
					assert.NoError(t, err, "unexpected Log error")
				}
			}
		}(worker)
	}
	for range 4 {
		waiting.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			assert.NoError(t, client.Flush(ctx), "concurrent Flush")
		})
	}
	waiting.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, client.Shutdown(ctx), "Shutdown")

	stats := client.Stats()
	assert.Equal(t, accepted.Load(), stats.Sent, "every accepted record should have been sent")
	assert.Zero(t, stats.Failed, "Failed")
}

func TestRecordsAreCopiedBeforeEnqueue(t *testing.T) {
	t.Parallel()

	rec := newRecorder(t)
	client := newTestClient(t, rec, nil)

	attributes := Attributes{"tenant": "acme"}
	require.NoError(t, client.RecordMetric(context.Background(), Metric{
		Name:       "requests",
		Type:       MetricCounter,
		Value:      1,
		Attributes: attributes,
	}), "RecordMetric")
	// Mutating the caller's map after acceptance must not change what is sent.
	attributes["tenant"] = "mutated"
	attributes["added"] = "late"

	require.NoError(t, flush(t, client), "Flush")

	entries := parseEnvelope(t, rec.envelopes()[0]).itemsOfType(t, "trace_metric")
	require.Len(t, entries, 1)
	sent, _ := entries[0]["attributes"].(map[string]any)
	tenant, _ := sent["tenant"].(map[string]any)
	assert.Equal(t, "acme", tenant["value"], "tenant attribute")
	assert.NotContains(t, sent, "added", "an attribute added after enqueue was serialized")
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

	require.Error(t, reported, "no failures were reported for the covered range")
	message := reported.Error()
	for _, want := range []string{"fully covered", "spans the watermark"} {
		assert.Containsf(t, message, want, "reported failures %q are missing %q", message, want)
	}
	assert.NotContains(t, message, "entirely after the watermark",
		"a failure outside the covered range was reported")
}
