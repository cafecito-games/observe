// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe_test

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/slogobserve"
)

func TestNoopAndNilClientMethods(t *testing.T) {
	t.Parallel()

	type contextKey struct{}

	cases := []struct {
		name      string
		newClient func() *observe.Client
		expectNil bool
	}{
		{
			name:      "nil client",
			newClient: func() *observe.Client { return nil },
			expectNil: true,
		},
		{
			name:      "NewNoop client",
			newClient: observe.NewNoop,
			expectNil: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			client := testCase.newClient()
			if testCase.expectNil {
				assert.Nil(t, client)
			} else {
				assert.NotNil(t, client)
			}

			baseCtx := context.WithValue(context.Background(), contextKey{}, "preserved")
			canceledCtx, cancel := context.WithCancel(context.Background())
			cancel()

			// StartSpan preserves non-nil context and returns nil span and nil error.
			spanCtx, span, err := client.StartSpan(baseCtx, observe.SpanOptions{
				Name:      "http.request",
				Operation: "http.server",
			})
			require.NoError(t, err)
			assert.Nil(t, span)
			assert.Equal(t, "preserved", spanCtx.Value(contextKey{}))
			_, hasSpan := observe.SpanFromContext(spanCtx)
			assert.False(t, hasSpan)

			// StartSpan with nil context and invalid options still succeeds safely.
			var nilCtx context.Context
			normalizedCtx, emptySpan, err := client.StartSpan(nilCtx, observe.SpanOptions{})
			require.NoError(t, err)
			assert.NotNil(t, normalizedCtx)
			assert.Nil(t, emptySpan)

			// RecordMetric succeeds for both valid and invalid inputs.
			assert.NoError(t, client.RecordMetric(baseCtx, observe.Metric{
				Name:  "requests.total",
				Type:  observe.MetricCounter,
				Value: 1,
			}))
			assert.NoError(t, client.RecordMetric(nilCtx, observe.Metric{
				Name:  "",
				Type:  observe.MetricType("invalid"),
				Value: math.NaN(),
			}))

			// Log succeeds for both valid and invalid inputs.
			assert.NoError(t, client.Log(baseCtx, observe.LogRecord{
				Level: observe.LogInfo,
				Body:  "hello",
			}))
			assert.NoError(t, client.Log(nilCtx, observe.LogRecord{}))

			// CaptureError returns empty EventID and nil error for valid and nil errors.
			eventID, err := client.CaptureError(baseCtx, errors.New("boom"), observe.EventOptions{
				Level: observe.LogError,
			})
			assert.NoError(t, err)
			assert.Empty(t, eventID)

			nilEventID, err := client.CaptureError(nilCtx, nil, observe.EventOptions{
				Level: observe.LogLevel("invalid"),
			})
			assert.NoError(t, err)
			assert.Empty(t, nilEventID)

			// CapturePanic returns empty EventID and nil error for non-nil and nil values.
			panicEventID, err := client.CapturePanic(baseCtx, "boom", observe.EventOptions{
				Level: observe.LogFatal,
			})
			assert.NoError(t, err)
			assert.Empty(t, panicEventID)

			nilPanicEventID, err := client.CapturePanic(nilCtx, nil, observe.EventOptions{
				Level: observe.LogLevel("invalid"),
			})
			assert.NoError(t, err)
			assert.Empty(t, nilPanicEventID)

			// Flush, FlushWithResult, Sequence, and Shutdown succeed even with
			// nil or canceled contexts, invalid flush options, and when repeated.
			assert.Zero(t, client.Sequence())
			assert.NoError(t, client.Flush(baseCtx))
			assert.NoError(t, client.Flush(canceledCtx))
			assert.NoError(t, client.Flush(nilCtx))

			result, err := client.FlushWithResult(baseCtx, observe.FlushOptions{})
			assert.NoError(t, err)
			assert.Equal(t, observe.FlushResult{}, result)

			result, err = client.FlushWithResult(canceledCtx, observe.FlushOptions{AfterSequence: 5, Watermark: 2})
			assert.NoError(t, err)
			assert.Equal(t, observe.FlushResult{}, result)

			result, err = client.FlushWithResult(nilCtx, observe.FlushOptions{AfterSequence: 10})
			assert.NoError(t, err)
			assert.Equal(t, observe.FlushResult{}, result)

			assert.NoError(t, client.Shutdown(baseCtx))
			assert.NoError(t, client.Shutdown(canceledCtx))
			assert.NoError(t, client.Shutdown(nilCtx))

			result, err = client.FlushWithResult(baseCtx, observe.FlushOptions{})
			assert.NoError(t, err)
			assert.Equal(t, observe.FlushResult{}, result)
			assert.Zero(t, client.Sequence())

			// Producer calls after Shutdown remain no-ops rather than returning ErrClosed.
			assert.NoError(t, client.RecordMetric(baseCtx, observe.Metric{
				Name:  "after.shutdown",
				Type:  observe.MetricGauge,
				Value: 42,
			}))
			assert.NoError(t, client.Log(baseCtx, observe.LogRecord{
				Level: observe.LogWarn,
				Body:  "after shutdown",
			}))
			_, err = client.CaptureError(baseCtx, errors.New("after shutdown"), observe.EventOptions{})
			assert.NoError(t, err)
			_, err = client.CapturePanic(baseCtx, "after shutdown", observe.EventOptions{})
			assert.NoError(t, err)

			// Stats always returns zero values.
			assert.Equal(t, observe.Stats{}, client.Stats())
		})
	}
}

func TestNilSpanMethods(t *testing.T) {
	t.Parallel()

	var nilSpan *observe.Span

	assert.Empty(t, nilSpan.TraceID())
	assert.Empty(t, nilSpan.SpanID())
	assert.NoError(t, nilSpan.SetAttribute("key", "value"))
	assert.NoError(t, nilSpan.SetAttribute("", struct{}{}))
	assert.NoError(t, nilSpan.End(observe.SpanStatusOK))
	assert.NoError(t, nilSpan.End(observe.SpanStatusInternalError))
	assert.NoError(t, nilSpan.End(observe.SpanStatus("invalid")))

	// Calling methods on the span returned by NewNoop().StartSpan is also safe.
	client := observe.NewNoop()
	_, span, err := client.StartSpan(context.Background(), observe.SpanOptions{Name: "op"})
	require.NoError(t, err)
	assert.Empty(t, span.TraceID())
	assert.Empty(t, span.SpanID())
	assert.NoError(t, span.SetAttribute("k", 123))
	assert.NoError(t, span.End(observe.SpanStatusOK))
}

func TestNoopClientConcurrent(t *testing.T) {
	t.Parallel()

	clients := []*observe.Client{nil, observe.NewNoop()}
	const workers = 16
	const iterations = 100

	var waitGroup sync.WaitGroup
	for _, client := range clients {
		for worker := range workers {
			waitGroup.Add(1)
			go func(target *observe.Client, workerID int) {
				defer waitGroup.Done()
				ctx := context.Background()
				for range iterations {
					spanCtx, span, err := target.StartSpan(ctx, observe.SpanOptions{Name: "work"})
					assert.NoError(t, err)
					assert.NoError(t, span.SetAttribute("worker", workerID))
					assert.Empty(t, span.TraceID())
					assert.Empty(t, span.SpanID())

					assert.NoError(t, target.RecordMetric(spanCtx, observe.Metric{
						Name:  "work.items",
						Type:  observe.MetricCounter,
						Value: 1,
					}))
					assert.NoError(t, target.Log(spanCtx, observe.LogRecord{
						Level: observe.LogInfo,
						Body:  "working",
					}))
					eventID, err := target.CaptureError(spanCtx, errors.New("transient"), observe.EventOptions{})
					assert.NoError(t, err)
					assert.Empty(t, eventID)

					panicID, err := target.CapturePanic(spanCtx, "transient panic", observe.EventOptions{})
					assert.NoError(t, err)
					assert.Empty(t, panicID)

					assert.NoError(t, span.End(observe.SpanStatusOK))
					assert.Zero(t, target.Sequence())
					assert.NoError(t, target.Flush(ctx))
					flushResult, flushErr := target.FlushWithResult(ctx, observe.FlushOptions{})
					assert.NoError(t, flushErr)
					assert.Equal(t, observe.FlushResult{}, flushResult)
					assert.Equal(t, observe.Stats{}, target.Stats())
				}
				assert.NoError(t, target.Shutdown(ctx))
			}(client, worker)
		}
	}
	waitGroup.Wait()
}

func TestSlogObserveWithNoopClient(t *testing.T) {
	// Not parallel so goroutine count check is not disturbed by sibling tests.
	before := runtime.NumGoroutine()

	client := observe.NewNoop()
	handler := slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:      slog.LevelDebug,
		AddSource:  true,
		Attributes: observe.Attributes{"service.component": "billing"},
	})

	logger := slog.New(handler).With("tenant", "acme").WithGroup("request")
	logger.DebugContext(context.Background(), "debug event", "id", 1)
	logger.InfoContext(context.Background(), "info event", "id", 2)
	logger.ErrorContext(context.Background(), "error event", "err", errors.New("failure"))

	assert.NoError(t, handler.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "", 0)))
	assert.Equal(t, observe.Stats{}, client.Stats())
	assert.NoError(t, client.Shutdown(context.Background()))

	after := runtime.NumGoroutine()
	assert.LessOrEqual(t, after, before, "NewNoop and slogobserve must not start background goroutines")
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	validBase := observe.Config{
		Endpoint:   "https://observe.example.com",
		ProjectID:  "project-1",
		ProjectKey: "secret-key-value",
	}

	cases := []struct {
		name        string
		config      observe.Config
		wantErr     bool
		errContains string
	}{
		{
			name:    "valid minimal config",
			config:  validBase,
			wantErr: false,
		},
		{
			name: "valid config with path prefix and custom options",
			config: observe.Config{
				Endpoint:       "http://127.0.0.1:8080/telemetry/",
				ProjectID:      "42",
				ProjectKey:     "key-42",
				Service:        "api",
				ServerID:       "srv-1",
				Environment:    "production",
				Release:        "1.2.3",
				HTTPClient:     &http.Client{Timeout: 5 * time.Second},
				QueueSize:      512,
				BatchSize:      50,
				FlushInterval:  2 * time.Second,
				RequestTimeout: 5 * time.Second,
				MaxAttempts:    4,
			},
			wantErr: false,
		},
		{
			name: "empty endpoint",
			config: observe.Config{
				Endpoint:   "   ",
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "Endpoint",
		},
		{
			name: "unsupported scheme",
			config: observe.Config{
				Endpoint:   "ftp://observe.example.com",
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "scheme",
		},
		{
			name: "missing host",
			config: observe.Config{
				Endpoint:   "https:///telemetry",
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "host",
		},
		{
			name: "endpoint with userinfo",
			config: observe.Config{
				Endpoint:   "https://user:pass@observe.example.com",
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "userinfo",
		},
		{
			name: "endpoint with query string",
			config: observe.Config{
				Endpoint:   "https://observe.example.com?foo=bar",
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "query",
		},
		{
			name: "endpoint with fragment",
			config: observe.Config{
				Endpoint:   "https://observe.example.com#section",
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "fragment",
		},
		{
			name: "empty project ID",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  "",
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "ProjectID",
		},
		{
			name: "project ID with whitespace",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  " 1 ",
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "ProjectID",
		},
		{
			name: "project ID with path separator",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  "a/b",
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "ProjectID",
		},
		{
			name: "project ID dot-dot",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  "..",
				ProjectKey: validBase.ProjectKey,
			},
			wantErr:     true,
			errContains: "ProjectID",
		},
		{
			name: "empty project key",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  validBase.ProjectID,
				ProjectKey: "  ",
			},
			wantErr:     true,
			errContains: "ProjectKey",
		},
		{
			name: "project key with control character",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  validBase.ProjectID,
				ProjectKey: "abc\ndef",
			},
			wantErr:     true,
			errContains: "ProjectKey",
		},
		{
			name: "negative QueueSize",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
				QueueSize:  -1,
			},
			wantErr:     true,
			errContains: "QueueSize",
		},
		{
			name: "negative BatchSize",
			config: observe.Config{
				Endpoint:   validBase.Endpoint,
				ProjectID:  validBase.ProjectID,
				ProjectKey: validBase.ProjectKey,
				BatchSize:  -1,
			},
			wantErr:     true,
			errContains: "BatchSize",
		},
		{
			name: "negative FlushInterval",
			config: observe.Config{
				Endpoint:      validBase.Endpoint,
				ProjectID:     validBase.ProjectID,
				ProjectKey:    validBase.ProjectKey,
				FlushInterval: -time.Second,
			},
			wantErr:     true,
			errContains: "FlushInterval",
		},
		{
			name: "negative RequestTimeout",
			config: observe.Config{
				Endpoint:       validBase.Endpoint,
				ProjectID:      validBase.ProjectID,
				ProjectKey:     validBase.ProjectKey,
				RequestTimeout: -time.Second,
			},
			wantErr:     true,
			errContains: "RequestTimeout",
		},
		{
			name: "negative MaxAttempts",
			config: observe.Config{
				Endpoint:    validBase.Endpoint,
				ProjectID:   validBase.ProjectID,
				ProjectKey:  validBase.ProjectKey,
				MaxAttempts: -1,
			},
			wantErr:     true,
			errContains: "MaxAttempts",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			err := testCase.config.Validate()
			if testCase.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, observe.ErrInvalidConfig)
				if testCase.errContains != "" {
					assert.Contains(t, err.Error(), testCase.errContains)
				}
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestConfigValidateStartsNoGoroutinesAndPreservesHTTPClient(t *testing.T) {
	before := runtime.NumGoroutine()

	customClient := &http.Client{Timeout: 3 * time.Second}
	cfg := observe.Config{
		Endpoint:   "https://observe.example.com",
		ProjectID:  "1",
		ProjectKey: "key",
		HTTPClient: customClient,
	}

	require.NoError(t, cfg.Validate())
	assert.Nil(t, customClient.CheckRedirect, "Validate must not mutate caller's HTTPClient")
	assert.LessOrEqual(t, runtime.NumGoroutine(), before, "Validate must not start background goroutines")
}
