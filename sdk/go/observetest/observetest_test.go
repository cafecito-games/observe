// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observetest_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

func TestServerRecordsAllTelemetryWithTraceCorrelation(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	config := server.Config("checkout-prod", "proj-secret")
	config.Service = "checkout"
	config.ServerID = "node-1"
	config.Environment = "production"
	config.Release = "v2.0.0"

	client, err := observe.New(config)
	require.NoError(t, err)
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, client.Shutdown(shutdownCtx))
	})

	ctx := context.Background()
	recordedAt := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	rootCtx, rootSpan, err := client.StartSpan(ctx, observe.SpanOptions{
		Name:      "POST /orders",
		Operation: "http.server",
		StartTime: recordedAt,
		Attributes: observe.Attributes{
			"http.method": "POST",
			"http.status": 201,
		},
	})
	require.NoError(t, err)

	childCtx, childSpan, err := client.StartSpan(rootCtx, observe.SpanOptions{
		Name:      "INSERT orders",
		Operation: "db.query",
		StartTime: recordedAt.Add(5 * time.Millisecond),
		Attributes: observe.Attributes{
			"db.rows":   1,
			"db.cached": false,
		},
	})
	require.NoError(t, err)

	require.NoError(t, client.RecordMetric(childCtx, observe.Metric{
		Name:      "orders.created",
		Type:      observe.MetricCounter,
		Value:     2,
		Unit:      "item",
		Timestamp: recordedAt.Add(10 * time.Millisecond),
		Attributes: observe.Attributes{
			"region":  "us-east",
			"retries": 3,
			"ratio":   0.5,
			"express": true,
		},
	}))

	require.NoError(t, client.Log(childCtx, observe.LogRecord{
		Timestamp: recordedAt.Add(15 * time.Millisecond),
		Level:     observe.LogWarn,
		Body:      "inventory low\nrestock soon",
		Attributes: observe.Attributes{
			"sku":       "coffee-1",
			"remaining": 4,
		},
	}))

	eventID, err := client.CaptureError(childCtx, errors.New("payment gateway timeout"), observe.EventOptions{
		Timestamp: recordedAt.Add(20 * time.Millisecond),
		Level:     observe.LogError,
		Tags:      map[string]string{"gateway": "stripe"},
		UserID:    "user-42",
	})
	require.NoError(t, err)
	require.NotEmpty(t, eventID)

	require.NoError(t, childSpan.End(observe.SpanStatusOK))
	require.NoError(t, rootSpan.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(ctx))

	metrics := server.Metrics()
	require.Len(t, metrics, 1)
	metric := metrics[0]
	assert.Equal(t, "checkout-prod", metric.ProjectID)
	assert.Equal(t, "orders.created", metric.Name)
	assert.Equal(t, observe.MetricCounter, metric.Type)
	assert.Equal(t, float64(2), metric.Value)
	assert.Equal(t, "item", metric.Unit)
	assert.Equal(t, recordedAt.Add(10*time.Millisecond), metric.Timestamp)
	assert.Equal(t, rootSpan.TraceID(), metric.TraceID)
	assert.Equal(t, childSpan.SpanID(), metric.SpanID)
	assert.Equal(t, "us-east", metric.Attributes["region"])
	assert.Equal(t, int64(3), metric.Attributes["retries"])
	assert.Equal(t, 0.5, metric.Attributes["ratio"])
	assert.Equal(t, true, metric.Attributes["express"])
	assert.Equal(t, "checkout", metric.Attributes["service"])

	logs := server.Logs()
	require.Len(t, logs, 1)
	logRecord := logs[0]
	assert.Equal(t, "checkout-prod", logRecord.ProjectID)
	assert.Equal(t, recordedAt.Add(15*time.Millisecond), logRecord.Timestamp)
	assert.Equal(t, observe.LogWarn, logRecord.Level)
	assert.Equal(t, "inventory low\nrestock soon", logRecord.Message)
	assert.Equal(t, rootSpan.TraceID(), logRecord.TraceID)
	assert.Equal(t, childSpan.SpanID(), logRecord.SpanID)
	assert.Equal(t, "coffee-1", logRecord.Attributes["sku"])
	assert.Equal(t, int64(4), logRecord.Attributes["remaining"])

	recordedErrors := server.Errors()
	require.Len(t, recordedErrors, 1)
	recordedErr := recordedErrors[0]
	assert.Equal(t, "checkout-prod", recordedErr.ProjectID)
	assert.Equal(t, eventID, recordedErr.EventID)
	assert.Equal(t, recordedAt.Add(20*time.Millisecond), recordedErr.Timestamp)
	assert.Equal(t, observe.LogError, recordedErr.Level)
	assert.Equal(t, "*errors.errorString", recordedErr.Type)
	assert.Equal(t, "payment gateway timeout", recordedErr.Value)
	assert.Equal(t, "user-42", recordedErr.UserID)
	assert.Equal(t, "stripe", recordedErr.Tags["gateway"])
	assert.Equal(t, "checkout", recordedErr.Tags["service"])
	assert.Equal(t, rootSpan.TraceID(), recordedErr.TraceID)
	assert.Equal(t, childSpan.SpanID(), recordedErr.SpanID)
	assert.NotEmpty(t, recordedErr.Frames)

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	transaction := transactions[0]
	assert.Equal(t, "checkout-prod", transaction.ProjectID)
	assert.NotEmpty(t, transaction.EventID)
	assert.Equal(t, "POST /orders", transaction.Name)
	assert.Equal(t, "http.server", transaction.Operation)
	assert.Equal(t, observe.SpanStatusOK, transaction.Status)
	assert.Equal(t, rootSpan.TraceID(), transaction.TraceID)
	assert.Equal(t, rootSpan.SpanID(), transaction.SpanID)
	assert.Empty(t, transaction.ParentSpanID)
	assert.WithinDuration(t, recordedAt, transaction.StartTime, time.Millisecond)
	assert.False(t, transaction.EndTime.IsZero())
	assert.Equal(t, "POST", transaction.Attributes["http.method"])
	assert.Equal(t, int64(201), transaction.Attributes["http.status"])
	assert.Equal(t, "checkout", transaction.Tags["service"])

	require.Len(t, transaction.Spans, 1)
	span := transaction.Spans[0]
	assert.Equal(t, childSpan.SpanID(), span.SpanID)
	assert.Equal(t, rootSpan.SpanID(), span.ParentSpanID)
	assert.Equal(t, "INSERT orders", span.Name)
	assert.Equal(t, "db.query", span.Operation)
	assert.Equal(t, observe.SpanStatusOK, span.Status)
	assert.WithinDuration(t, recordedAt.Add(5*time.Millisecond), span.StartTime, time.Millisecond)
	assert.False(t, span.EndTime.IsZero())
	assert.Equal(t, int64(1), span.Attributes["db.rows"])
	assert.Equal(t, false, span.Attributes["db.cached"])
}

func TestClientHelperAndReset(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	ctx := context.Background()

	require.NoError(t, client.RecordMetric(ctx, observe.Metric{
		Name:  "queue.depth",
		Type:  observe.MetricGauge,
		Value: 7.5,
	}))
	require.NoError(t, client.Log(ctx, observe.LogRecord{
		Level: observe.LogInfo,
		Body:  "worker started",
	}))
	_, err := client.CaptureError(ctx, errors.New("transient error"), observe.EventOptions{})
	require.NoError(t, err)
	_, span, err := client.StartSpan(ctx, observe.SpanOptions{Name: "job"})
	require.NoError(t, err)
	require.NoError(t, span.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(ctx))

	require.Len(t, server.Metrics(), 1)
	assert.Equal(t, "1", server.Metrics()[0].ProjectID)
	require.Len(t, server.Logs(), 1)
	require.Len(t, server.Errors(), 1)
	require.Len(t, server.Transactions(), 1)

	server.Reset()
	assert.Empty(t, server.Metrics())
	assert.Empty(t, server.Logs())
	assert.Empty(t, server.Errors())
	assert.Empty(t, server.Transactions())
}

func TestNewRecorderManualLifecycle(t *testing.T) {
	t.Parallel()

	recorder := observetest.NewRecorder()
	defer recorder.Close()

	assert.NotEmpty(t, recorder.URL())
	config := recorder.Config("", "")
	assert.Equal(t, recorder.URL(), config.Endpoint)
	assert.NotEmpty(t, config.ProjectID)
	assert.NotEmpty(t, config.ProjectKey)

	client, err := observe.New(config)
	require.NoError(t, err)

	ctx := context.Background()
	require.NoError(t, client.Log(ctx, observe.LogRecord{
		Level: observe.LogDebug,
		Body:  "manual recorder",
	}))
	require.NoError(t, client.Shutdown(ctx))

	logs := recorder.Logs()
	require.Len(t, logs, 1)
	assert.Equal(t, "manual recorder", logs[0].Message)

	// Repeated Close calls must not panic.
	recorder.Close()
	recorder.Close()
}

type gzipRoundTripper struct {
	base http.RoundTripper
}

func (g gzipRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	rawBody, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	_ = request.Body.Close()

	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write(rawBody); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}

	cloned := request.Clone(request.Context())
	cloned.Body = io.NopCloser(bytes.NewReader(compressed.Bytes()))
	cloned.ContentLength = int64(compressed.Len())
	cloned.Header.Set("Content-Encoding", "gzip")
	return g.base.RoundTrip(cloned)
}

func TestServerAcceptsGzipCompressedEnvelopes(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	config := server.Config("42", "gzip-key")
	config.HTTPClient = &http.Client{
		Transport: gzipRoundTripper{base: http.DefaultTransport},
	}

	client, err := observe.New(config)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = client.Shutdown(context.Background())
	})

	ctx := context.Background()
	require.NoError(t, client.RecordMetric(ctx, observe.Metric{
		Name:  "latency",
		Type:  observe.MetricDistribution,
		Value: 18.25,
		Unit:  "millisecond",
	}))
	require.NoError(t, client.Flush(ctx))

	metrics := server.Metrics()
	require.Len(t, metrics, 1)
	assert.Equal(t, "42", metrics[0].ProjectID)
	assert.Equal(t, "latency", metrics[0].Name)
	assert.Equal(t, 18.25, metrics[0].Value)
}

func TestServerRejectsInvalidRequests(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	httpClient := &http.Client{Timeout: 5 * time.Second}

	cases := []struct {
		name       string
		method     string
		path       string
		authHeader string
		encoding   string
		body       string
		wantStatus int
	}{
		{
			name:       "method not allowed",
			method:     http.MethodGet,
			path:       "/api/1/envelope/",
			authHeader: "Sentry sentry_key=test-key",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "invalid path",
			method:     http.MethodPost,
			path:       "/not-an-envelope",
			authHeader: "Sentry sentry_key=test-key",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "missing auth header",
			method:     http.MethodPost,
			path:       "/api/1/envelope/",
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "unsupported encoding",
			method:     http.MethodPost,
			path:       "/api/1/envelope/",
			authHeader: "Sentry sentry_key=test-key",
			encoding:   "br",
			body:       "{}\n",
			wantStatus: http.StatusUnsupportedMediaType,
		},
		{
			name:       "invalid gzip",
			method:     http.MethodPost,
			path:       "/api/1/envelope/",
			authHeader: "Sentry sentry_key=test-key",
			encoding:   "gzip",
			body:       "not-gzip-data",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed envelope",
			method:     http.MethodPost,
			path:       "/api/1/envelope/",
			authHeader: "Sentry sentry_key=test-key",
			body:       "not-json",
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			request, err := http.NewRequestWithContext(
				context.Background(),
				testCase.method,
				server.URL()+testCase.path,
				bytes.NewBufferString(testCase.body),
			)
			require.NoError(t, err)
			if testCase.authHeader != "" {
				request.Header.Set("X-Sentry-Auth", testCase.authHeader)
			}
			if testCase.encoding != "" {
				request.Header.Set("Content-Encoding", testCase.encoding)
			}

			response, err := httpClient.Do(request)
			require.NoError(t, err)
			defer func() { _ = response.Body.Close() }()
			assert.Equal(t, testCase.wantStatus, response.StatusCode)
		})
	}
}

func TestInspectionMethodsReturnDefensiveCopies(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	ctx := context.Background()

	require.NoError(t, client.RecordMetric(ctx, observe.Metric{
		Name:       "m",
		Type:       observe.MetricCounter,
		Value:      1,
		Attributes: observe.Attributes{"k": "v"},
	}))
	require.NoError(t, client.Log(ctx, observe.LogRecord{
		Level:      observe.LogInfo,
		Body:       "hello",
		Attributes: observe.Attributes{"k": "v"},
	}))
	_, err := client.CaptureError(ctx, errors.New("fail"), observe.EventOptions{
		Tags: map[string]string{"k": "v"},
	})
	require.NoError(t, err)

	rootCtx, root, err := client.StartSpan(ctx, observe.SpanOptions{
		Name:       "root",
		Attributes: observe.Attributes{"k": "v"},
	})
	require.NoError(t, err)
	_, child, err := client.StartSpan(rootCtx, observe.SpanOptions{
		Name:       "child",
		Attributes: observe.Attributes{"k": "v"},
	})
	require.NoError(t, err)
	require.NoError(t, child.End(observe.SpanStatusOK))
	require.NoError(t, root.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(ctx))

	metrics := server.Metrics()
	metrics[0].Attributes["k"] = "mutated"
	assert.Equal(t, "v", server.Metrics()[0].Attributes["k"])

	logs := server.Logs()
	logs[0].Attributes["k"] = "mutated"
	assert.Equal(t, "v", server.Logs()[0].Attributes["k"])

	recordedErrors := server.Errors()
	recordedErrors[0].Tags["k"] = "mutated"
	if len(recordedErrors[0].Frames) > 0 {
		recordedErrors[0].Frames[0].Function = "mutated"
	}
	assert.Equal(t, "v", server.Errors()[0].Tags["k"])
	if len(server.Errors()[0].Frames) > 0 {
		assert.NotEqual(t, "mutated", server.Errors()[0].Frames[0].Function)
	}

	transactions := server.Transactions()
	transactions[0].Attributes["k"] = "mutated"
	transactions[0].Spans[0].Attributes["k"] = "mutated"
	assert.Equal(t, "v", server.Transactions()[0].Attributes["k"])
	assert.Equal(t, "v", server.Transactions()[0].Spans[0].Attributes["k"])
}

func TestServerConcurrency(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	ctx := context.Background()

	const workers = 8
	const iterations = 20

	var waitGroup sync.WaitGroup
	waitGroup.Add(workers)
	for worker := range workers {
		go func(id int) {
			defer waitGroup.Done()
			for step := range iterations {
				_ = client.RecordMetric(ctx, observe.Metric{
					Name:       "concurrent.metric",
					Type:       observe.MetricCounter,
					Value:      1,
					Attributes: observe.Attributes{"worker": id, "step": step},
				})
				_ = client.Log(ctx, observe.LogRecord{
					Level: observe.LogInfo,
					Body:  "concurrent log",
				})
				_, _ = client.CaptureError(ctx, errors.New("concurrent err"), observe.EventOptions{})
				_, span, err := client.StartSpan(ctx, observe.SpanOptions{Name: "concurrent.span"})
				if err == nil {
					_ = span.End(observe.SpanStatusOK)
				}
				_ = server.Metrics()
				_ = server.Logs()
				_ = server.Errors()
				_ = server.Transactions()
			}
		}(worker)
	}

	waitGroup.Wait()
	require.NoError(t, client.Flush(ctx))

	assert.Len(t, server.Metrics(), workers*iterations)
	assert.Len(t, server.Logs(), workers*iterations)
	assert.Len(t, server.Errors(), workers*iterations)
	assert.Len(t, server.Transactions(), workers*iterations)
}
