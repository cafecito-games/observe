// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observeworker_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observetest"
	"github.com/cafecito-games/observe/sdk/go/observeworker"
)

type contextKey string

func TestRun_IndependentInvocationsYieldDistinctTransactions(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	for iteration := range 3 {
		require.False(t, hasSpan(context.Background()))

		err := observeworker.Run(context.Background(), client, "billing.invoice_sync", func(ctx context.Context) error {
			span, ok := observe.SpanFromContext(ctx)
			require.True(t, ok)
			require.NotEmpty(t, span.TraceID())
			require.NotEmpty(t, span.SpanID())

			require.NoError(t, client.Log(ctx, observe.LogRecord{
				Level: observe.LogInfo,
				Body:  fmt.Sprintf("processing batch %d", iteration),
			}))

			queryCtx, querySpan, err := client.StartSpan(ctx, observe.SpanOptions{
				Name:      "SELECT invoices",
				Operation: "db.query",
			})
			require.NoError(t, err)
			require.NoError(t, client.Log(queryCtx, observe.LogRecord{
				Level: observe.LogDebug,
				Body:  "query executed",
			}))
			require.NoError(t, querySpan.End(observe.SpanStatusOK))
			return nil
		})
		require.NoError(t, err)
		require.False(t, hasSpan(context.Background()))
	}

	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 3)

	seenTraces := make(map[string]struct{}, len(transactions))
	for _, transaction := range transactions {
		assert.Equal(t, "billing.invoice_sync", transaction.Name)
		assert.Equal(t, "worker.run", transaction.Operation)
		assert.Equal(t, observe.SpanStatusOK, transaction.Status)
		assert.Empty(t, transaction.ParentSpanID)
		assert.False(t, transaction.StartTime.IsZero())
		assert.False(t, transaction.EndTime.Before(transaction.StartTime))
		seenTraces[transaction.TraceID] = struct{}{}

		require.Len(t, transaction.Spans, 1)
		child := transaction.Spans[0]
		assert.Equal(t, "SELECT invoices", child.Name)
		assert.Equal(t, "db.query", child.Operation)
		assert.Equal(t, observe.SpanStatusOK, child.Status)
		assert.Equal(t, transaction.SpanID, child.ParentSpanID)
	}
	assert.Len(t, seenTraces, 3)

	logs := server.Logs()
	require.Len(t, logs, 6)
	for _, record := range logs {
		_, ok := seenTraces[record.TraceID]
		assert.True(t, ok, "log trace ID %q should match a worker transaction", record.TraceID)
		assert.NotEmpty(t, record.SpanID)
	}
	assert.Empty(t, server.Errors())
}

func TestRun_NestedRunsAndInheritedParent(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	parentCtx, parentSpan, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "scheduler.tick",
		Operation: "scheduler.loop",
	})
	require.NoError(t, err)

	err = observeworker.Run(parentCtx, client, "notifications.dispatch", func(outerCtx context.Context) error {
		outerSpan, ok := observe.SpanFromContext(outerCtx)
		require.True(t, ok)
		assert.Equal(t, parentSpan.TraceID(), outerSpan.TraceID())

		return observeworker.Run(outerCtx, client, "notifications.deliver_one", func(innerCtx context.Context) error {
			innerSpan, ok := observe.SpanFromContext(innerCtx)
			require.True(t, ok)
			assert.Equal(t, parentSpan.TraceID(), innerSpan.TraceID())
			assert.NotEqual(t, outerSpan.SpanID(), innerSpan.SpanID())

			return client.Log(innerCtx, observe.LogRecord{
				Level: observe.LogInfo,
				Body:  "delivered notification",
			})
		})
	})
	require.NoError(t, err)

	// Parent End must succeed with no ErrOpenSpans after nested runs return.
	require.NoError(t, parentSpan.End(observe.SpanStatusOK))
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	root := transactions[0]
	assert.Equal(t, "scheduler.tick", root.Name)
	assert.Equal(t, observe.SpanStatusOK, root.Status)
	require.Len(t, root.Spans, 2)

	spansByName := make(map[string]observetest.RecordedSpan, len(root.Spans))
	for _, span := range root.Spans {
		spansByName[span.Name] = span
	}
	outerRecorded, ok := spansByName["notifications.dispatch"]
	require.True(t, ok)
	assert.Equal(t, "worker.run", outerRecorded.Operation)
	assert.Equal(t, root.SpanID, outerRecorded.ParentSpanID)

	innerRecorded, ok := spansByName["notifications.deliver_one"]
	require.True(t, ok)
	assert.Equal(t, "worker.run", innerRecorded.Operation)
	assert.Equal(t, outerRecorded.SpanID, innerRecorded.ParentSpanID)

	logs := server.Logs()
	require.Len(t, logs, 1)
	assert.Equal(t, root.TraceID, logs[0].TraceID)
	assert.Equal(t, innerRecorded.SpanID, logs[0].SpanID)
}

func TestRun_PreservesContextValuesDeadlineCancellationAndRemoteParent(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	const (
		remoteTraceID = "0123456789abcdef0123456789abcdef"
		remoteSpanID  = "0123456789abcdef"
	)
	header := make(http.Header)
	header.Set("traceparent", "00-"+remoteTraceID+"-"+remoteSpanID+"-01")

	baseCtx, err := observe.ExtractHTTP(context.Background(), header)
	require.NoError(t, err)
	baseCtx = context.WithValue(baseCtx, contextKey("tenant"), "acme")

	deadline := time.Now().Add(5 * time.Second)
	timedCtx, cancel := context.WithDeadline(baseCtx, deadline)
	defer cancel()

	err = observeworker.Run(timedCtx, client, "queue.consume", func(ctx context.Context) error {
		assert.Equal(t, "acme", ctx.Value(contextKey("tenant")))
		gotDeadline, hasDeadline := ctx.Deadline()
		require.True(t, hasDeadline)
		assert.Equal(t, deadline, gotDeadline)
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	assert.Equal(t, remoteTraceID, transactions[0].TraceID)
	assert.Equal(t, remoteSpanID, transactions[0].ParentSpanID)
}

func TestRun_ErrorIdentityStatusMappingAndDefaultNoCapture(t *testing.T) {
	sentinel := errors.New("upstream unavailable")
	wrappedCanceled := fmt.Errorf("fetch batch: %w", context.Canceled)
	wrappedDeadline := fmt.Errorf("commit batch: %w", context.DeadlineExceeded)

	cases := []struct {
		name           string
		returnedErr    error
		expectedStatus observe.SpanStatus
	}{
		{
			name:           "sentinel error",
			returnedErr:    sentinel,
			expectedStatus: observe.SpanStatusInternalError,
		},
		{
			name:           "wrapped canceled",
			returnedErr:    wrappedCanceled,
			expectedStatus: observe.SpanStatusCanceled,
		},
		{
			name:           "wrapped deadline exceeded",
			returnedErr:    wrappedDeadline,
			expectedStatus: observe.SpanStatusDeadlineExceeded,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := observetest.NewServer(t)
			client := server.Client(t)

			var sdkErrors []error
			gotErr := observeworker.RunWithOptions(
				context.Background(),
				client,
				"jobs.process",
				observeworker.Options{
					OnError: func(err error) { sdkErrors = append(sdkErrors, err) },
				},
				func(context.Context) error {
					return testCase.returnedErr
				},
			)
			assert.Equal(t, testCase.returnedErr, gotErr)
			assert.True(t, errors.Is(gotErr, testCase.returnedErr))
			assert.Empty(t, sdkErrors)

			require.NoError(t, client.Flush(context.Background()))
			transactions := server.Transactions()
			require.Len(t, transactions, 1)
			assert.Equal(t, testCase.expectedStatus, transactions[0].Status)
			assert.Empty(t, server.Errors(), "default options must not create error events")
		})
	}
}

func TestRun_TimedCancellation(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	gotErr := observeworker.Run(ctx, client, "jobs.timed", func(workCtx context.Context) error {
		<-workCtx.Done()
		return workCtx.Err()
	})
	require.ErrorIs(t, gotErr, context.DeadlineExceeded)

	require.NoError(t, client.Flush(context.Background()))
	transactions := server.Transactions()
	require.Len(t, transactions, 1)
	assert.Equal(t, observe.SpanStatusDeadlineExceeded, transactions[0].Status)
	assert.Empty(t, server.Errors())
}

func TestRunWithOptions_CaptureErrors(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	sentinel := errors.New("database write failed")
	opts := observeworker.Options{CaptureErrors: true}

	// Internal failure is captured once inside the active span.
	gotErr := observeworker.RunWithOptions(context.Background(), client, "jobs.write", opts, func(context.Context) error {
		return sentinel
	})
	assert.Equal(t, sentinel, gotErr)

	// Wrapped cancellation and deadline errors are NOT captured as error events.
	canceledErr := fmt.Errorf("aborted: %w", context.Canceled)
	assert.Equal(t, canceledErr, observeworker.RunWithOptions(context.Background(), client, "jobs.canceled", opts, func(context.Context) error {
		return canceledErr
	}))

	deadlineErr := fmt.Errorf("timed out: %w", context.DeadlineExceeded)
	assert.Equal(t, deadlineErr, observeworker.RunWithOptions(context.Background(), client, "jobs.deadline", opts, func(context.Context) error {
		return deadlineErr
	}))

	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, 3)

	captured := server.Errors()
	require.Len(t, captured, 1)
	assert.Equal(t, transactions[0].TraceID, captured[0].TraceID)
	assert.Equal(t, transactions[0].SpanID, captured[0].SpanID)
	assert.Equal(t, sentinel.Error(), captured[0].Value)
}

func TestRunWithOptions_PanicsPreserveIdentityAndOptInCapture(t *testing.T) {
	type uncomparablePanic struct {
		values []string
	}

	t.Run("default does not capture panic", func(t *testing.T) {
		server := observetest.NewServer(t)
		client := server.Client(t)

		panicValue := &uncomparablePanic{values: []string{"boom"}}
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = observeworker.Run(context.Background(), client, "jobs.panic_default", func(context.Context) error {
				panic(panicValue)
			})
		}()

		assert.Same(t, panicValue, recovered)

		require.NoError(t, client.Flush(context.Background()))
		transactions := server.Transactions()
		require.Len(t, transactions, 1)
		assert.Equal(t, observe.SpanStatusInternalError, transactions[0].Status)
		assert.Empty(t, server.Errors())
	})

	t.Run("CapturePanics captures synchronously inside active span", func(t *testing.T) {
		server := observetest.NewServer(t)
		client := server.Client(t)

		panicSentinel := errors.New("unexpected invariant violation")
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			_ = observeworker.RunWithOptions(
				context.Background(),
				client,
				"jobs.panic_captured",
				observeworker.Options{CapturePanics: true},
				func(context.Context) error {
					panic(panicSentinel)
				},
			)
		}()

		assert.Equal(t, panicSentinel, recovered)

		require.NoError(t, client.Flush(context.Background()))
		transactions := server.Transactions()
		require.Len(t, transactions, 1)
		assert.Equal(t, observe.SpanStatusInternalError, transactions[0].Status)

		captured := server.Errors()
		require.Len(t, captured, 1)
		assert.Equal(t, transactions[0].TraceID, captured[0].TraceID)
		assert.Equal(t, transactions[0].SpanID, captured[0].SpanID)
		assert.Equal(t, "panic", captured[0].Type)
		assert.Equal(t, "*errors.errorString", captured[0].Value)
		assert.NotContains(t, captured[0].Value, panicSentinel.Error())
		assert.NotEmpty(t, captured[0].Frames)
	})
}

func TestRunWithOptions_NilCallbackNilAndNoopClients(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	// Nil callback returns error without starting a span or calling OnError.
	var sdkErrors []error
	err := observeworker.RunWithOptions(
		context.Background(),
		client,
		"jobs.nil_fn",
		observeworker.Options{OnError: func(err error) { sdkErrors = append(sdkErrors, err) }},
		nil,
	)
	require.Error(t, err)
	assert.Empty(t, sdkErrors)
	require.Error(t, observeworker.Run(context.Background(), nil, "jobs.nil_fn", nil))

	// Nil client passes through once and preserves return error.
	sentinel := errors.New("work failed")
	calls := 0
	gotErr := observeworker.Run(context.Background(), nil, "jobs.nil_client", func(ctx context.Context) error {
		calls++
		assert.NotNil(t, ctx)
		assert.False(t, hasSpan(ctx))
		return sentinel
	})
	assert.Equal(t, 1, calls)
	assert.Equal(t, sentinel, gotErr)

	// Noop client passes through once even with blank name and no OnError calls.
	calls = 0
	gotErr = observeworker.RunWithOptions(
		context.Background(),
		observe.NewNoop(),
		"",
		observeworker.Options{
			CaptureErrors: true,
			CapturePanics: true,
			OnError:       func(err error) { sdkErrors = append(sdkErrors, err) },
		},
		func(ctx context.Context) error {
			calls++
			assert.False(t, hasSpan(ctx))
			return sentinel
		},
	)
	assert.Equal(t, 1, calls)
	assert.Equal(t, sentinel, gotErr)
	assert.Empty(t, sdkErrors)

	// Nil context is normalized to a non-nil context.
	//nolint:staticcheck // intentionally exercising nil context handling
	err = observeworker.Run(nil, client, "jobs.nil_ctx", func(ctx context.Context) error {
		require.NotNil(t, ctx)
		return nil
	})
	require.NoError(t, err)

	require.NoError(t, client.Flush(context.Background()))
	assert.Len(t, server.Transactions(), 1)
}

func TestRunWithOptions_SDKFailuresAndPanickingOnErrorDoNotSkipOrDuplicateWork(t *testing.T) {
	t.Run("blank name reports StartSpan error and runs callback once with original ctx", func(t *testing.T) {
		server := observetest.NewServer(t)
		client := server.Client(t)

		baseCtx := context.WithValue(context.Background(), contextKey("id"), "orig")
		sentinel := errors.New("app error")
		var sdkErrors []error
		calls := 0

		gotErr := observeworker.RunWithOptions(
			baseCtx,
			client,
			"   ",
			observeworker.Options{
				OnError: func(err error) {
					sdkErrors = append(sdkErrors, err)
					panic("onError failure must not disrupt work")
				},
			},
			func(ctx context.Context) error {
				calls++
				assert.Equal(t, "orig", ctx.Value(contextKey("id")))
				assert.False(t, hasSpan(ctx))
				return sentinel
			},
		)
		assert.Equal(t, 1, calls)
		assert.Equal(t, sentinel, gotErr)
		require.Len(t, sdkErrors, 1)
		assert.ErrorIs(t, sdkErrors[0], observe.ErrInvalidTelemetry)
	})

	t.Run("closed client reports ErrClosed and preserves application result", func(t *testing.T) {
		server := observetest.NewServer(t)
		client := server.Client(t)
		require.NoError(t, client.Shutdown(context.Background()))

		sentinel := errors.New("job failed while client closed")
		var sdkErrors []error
		calls := 0

		gotErr := observeworker.RunWithOptions(
			context.Background(),
			client,
			"jobs.closed",
			observeworker.Options{
				CaptureErrors: true,
				OnError:       func(err error) { sdkErrors = append(sdkErrors, err) },
			},
			func(context.Context) error {
				calls++
				return sentinel
			},
		)
		assert.Equal(t, 1, calls)
		assert.Equal(t, sentinel, gotErr)
		require.Len(t, sdkErrors, 2)
		assert.ErrorIs(t, sdkErrors[0], observe.ErrClosed)
		assert.ErrorIs(t, sdkErrors[1], observe.ErrClosed)
	})

	t.Run("outstanding child span reports ErrOpenSpans without force-closing child", func(t *testing.T) {
		server := observetest.NewServer(t)
		client := server.Client(t)

		var leakedChild *observe.Span
		var sdkErrors []error
		calls := 0

		gotErr := observeworker.RunWithOptions(
			context.Background(),
			client,
			"jobs.leaked_child",
			observeworker.Options{
				OnError: func(err error) {
					sdkErrors = append(sdkErrors, err)
					panic("diagnostic callback panic")
				},
			},
			func(ctx context.Context) error {
				calls++
				_, child, err := client.StartSpan(ctx, observe.SpanOptions{
					Name:      "SELECT leaked",
					Operation: "db.query",
				})
				require.NoError(t, err)
				leakedChild = child
				return nil
			},
		)
		assert.Equal(t, 1, calls)
		assert.NoError(t, gotErr)
		require.Len(t, sdkErrors, 1)
		assert.ErrorIs(t, sdkErrors[0], observe.ErrOpenSpans)
		// Child span was not force-closed by observeworker; ending it with a different status still succeeds.
		require.NoError(t, leakedChild.End(observe.SpanStatusCanceled))
	})

	t.Run("queue full reports ErrQueueFull and preserves panic value even when OnError panics", func(t *testing.T) {
		blocked := make(chan struct{}, 1)
		release := make(chan struct{})
		blockingServer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			select {
			case blocked <- struct{}{}:
			default:
			}
			<-release
			writer.WriteHeader(http.StatusOK)
		}))
		defer blockingServer.Close()

		client, err := observe.New(observe.Config{
			Endpoint:       blockingServer.URL,
			ProjectID:      "1",
			ProjectKey:     "test-key",
			HTTPClient:     blockingServer.Client(),
			QueueSize:      1,
			BatchSize:      1,
			FlushInterval:  time.Hour,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		require.NoError(t, err)
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = client.Shutdown(shutdownCtx)
		}()
		defer close(release)

		// Fill the single queue slot and wait for the worker to pick it up, then fill again if needed.
		require.NoError(t, client.Log(context.Background(), observe.LogRecord{
			Level: observe.LogInfo,
			Body:  "occupy queue",
		}))
		select {
		case <-blocked:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for in-flight batch")
		}

		panicValue := "preserve-original-panic"
		var sdkErrors []error
		calls := 0
		var recovered any

		func() {
			defer func() { recovered = recover() }()
			_ = observeworker.RunWithOptions(
				context.Background(),
				client,
				"jobs.queue_full",
				observeworker.Options{
					CapturePanics: true,
					OnError: func(err error) {
						sdkErrors = append(sdkErrors, err)
						panic("onError panic must never mask worker panic")
					},
				},
				func(context.Context) error {
					calls++
					panic(panicValue)
				},
			)
		}()

		assert.Equal(t, 1, calls)
		assert.Equal(t, panicValue, recovered)
		require.NotEmpty(t, sdkErrors)
		for _, sdkErr := range sdkErrors {
			assert.ErrorIs(t, sdkErr, observe.ErrQueueFull)
		}
	})
}

func TestRun_ConcurrentInvocationsAreIsolated(t *testing.T) {
	server := observetest.NewServer(t)
	client := server.Client(t)

	const workerCount = 16
	var waitGroup sync.WaitGroup
	var completed atomic.Int32

	for workerIndex := range workerCount {
		waitGroup.Add(1)
		go func(index int) {
			defer waitGroup.Done()
			jobName := fmt.Sprintf("worker.batch_%d", index%4)
			err := observeworker.Run(context.Background(), client, jobName, func(ctx context.Context) error {
				_, child, err := client.StartSpan(ctx, observe.SpanOptions{
					Name:      "SELECT work",
					Operation: "db.query",
				})
				if err != nil {
					return err
				}
				if err := client.Log(ctx, observe.LogRecord{
					Level:      observe.LogInfo,
					Body:       "working",
					Attributes: observe.Attributes{"worker": index},
				}); err != nil {
					_ = child.End(observe.SpanStatusInternalError)
					return err
				}
				if err := child.End(observe.SpanStatusOK); err != nil {
					return err
				}
				completed.Add(1)
				return nil
			})
			assert.NoError(t, err)
		}(workerIndex)
	}
	waitGroup.Wait()

	assert.Equal(t, int32(workerCount), completed.Load())
	require.NoError(t, client.Flush(context.Background()))

	transactions := server.Transactions()
	require.Len(t, transactions, workerCount)

	traceIDs := make(map[string]observetest.RecordedTransaction, workerCount)
	for _, transaction := range transactions {
		assert.Equal(t, "worker.run", transaction.Operation)
		assert.Equal(t, observe.SpanStatusOK, transaction.Status)
		require.Len(t, transaction.Spans, 1)
		assert.Equal(t, transaction.SpanID, transaction.Spans[0].ParentSpanID)
		traceIDs[transaction.TraceID] = transaction
	}
	assert.Len(t, traceIDs, workerCount)

	logs := server.Logs()
	require.Len(t, logs, workerCount)
	for _, record := range logs {
		transaction, ok := traceIDs[record.TraceID]
		require.True(t, ok)
		assert.Equal(t, transaction.SpanID, record.SpanID)
	}
}

func hasSpan(ctx context.Context) bool {
	_, ok := observe.SpanFromContext(ctx)
	return ok
}
