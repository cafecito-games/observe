// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observerecovery_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/observerecovery"
	"github.com/cafecito-games/observe/sdk/go/observetest"
)

const subprocessEnvURL = "OBSERVE_RECOVERY_SUBPROCESS_URL"

type sampleError struct {
	message string
}

func (e *sampleError) Error() string { return e.message }

type hostileStringer struct {
	secret string
}

func (h hostileStringer) String() string {
	panic("hostile Stringer invoked: " + h.secret)
}

func (h hostileStringer) Error() string {
	panic("hostile Error invoked: " + h.secret)
}

type nonComparableValue struct {
	tokens []string
}

func triggerLinePanic(panicLine *int, value any) {
	_, _, line, _ := runtime.Caller(0)
	*panicLine = line + 2
	panic(value)
}

func TestNormalReturnsDoNotCaptureOrFlush(t *testing.T) {
	t.Parallel()

	var requestCount atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requestCount.Add(1)
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("{}"))
	}))
	t.Cleanup(receiver.Close)

	client, err := observe.New(observe.Config{
		Endpoint:      receiver.URL,
		ProjectID:     "1",
		ProjectKey:    "test-key",
		HTTPClient:    receiver.Client(),
		FlushInterval: time.Hour,
		MaxAttempts:   1,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(shutdownCtx)
	})

	// Enqueue an unrelated log with a long flush interval so we can prove
	// normal returns do not trigger a Flush either.
	require.NoError(t, client.Log(context.Background(), observe.LogRecord{
		Level: observe.LogInfo,
		Body:  "queued-before-normal-return",
	}))

	var onErrorCount atomic.Int32
	options := observerecovery.Options{
		Name:         "normal-worker",
		FlushTimeout: time.Second,
		OnError: func(error) {
			onErrorCount.Add(1)
		},
	}

	func() {
		defer observerecovery.Recover(context.Background(), client, options)
	}()

	done := make(chan struct{})
	observerecovery.Go(context.Background(), client, options, func(context.Context) {
		close(done)
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Go did not complete")
	}

	// Nil function passed to Go is also a no-op.
	observerecovery.Go(context.Background(), client, options, nil)

	assert.EqualValues(t, 1, client.Stats().Enqueued, "normal returns must not enqueue panic events")
	assert.Zero(t, requestCount.Load(), "normal returns must not trigger Flush")
	assert.Zero(t, onErrorCount.Load(), "normal returns must not invoke OnError")
}

func TestRecoverCapturesPanicKindsWithoutLeakingText(t *testing.T) {
	t.Parallel()

	const secret = "sensitive-panic-value-text-42"

	cases := []struct {
		name      string
		trigger   func()
		wantValue string
	}{
		{
			name:      "error",
			trigger:   func() { panic(&sampleError{message: secret}) },
			wantValue: "*observerecovery_test.sampleError",
		},
		{
			name:      "string",
			trigger:   func() { panic(secret) },
			wantValue: "string",
		},
		{
			name:      "non-comparable value",
			trigger:   func() { panic(nonComparableValue{tokens: []string{secret}}) },
			wantValue: "observerecovery_test.nonComparableValue",
		},
		{
			name:      "hostile Stringer",
			trigger:   func() { panic(hostileStringer{secret: secret}) },
			wantValue: "observerecovery_test.hostileStringer",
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

			server := observetest.NewServer(t)
			client := server.Client(t)

			var callbackErrors []error
			func() {
				defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
					Name:     "kind-check",
					Suppress: true,
					OnError: func(err error) {
						callbackErrors = append(callbackErrors, err)
					},
				})
				testCase.trigger()
			}()

			assert.Empty(t, callbackErrors)
			recorded := server.Errors()
			require.Len(t, recorded, 1)
			event := recorded[0]
			assert.Equal(t, "panic", event.Type)
			assert.Equal(t, testCase.wantValue, event.Value)
			assert.NotContains(t, event.Value, secret)
			assert.Equal(t, "kind-check", event.Tags["goroutine"])
			for _, tagValue := range event.Tags {
				assert.NotContains(t, tagValue, secret)
			}
		})
	}
}

func TestRecoverPreservesOriginatingFrameTagsAndSpanCorrelation(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "background.flush",
		Operation: "worker.tick",
	})
	require.NoError(t, err)

	var panicLine int
	func() {
		defer observerecovery.Recover(ctx, client, observerecovery.Options{
			Name:     "checkpoint-writer",
			Suppress: true,
		})
		triggerLinePanic(&panicLine, "secret-checkpoint-failure")
	}()
	require.NoError(t, span.End(observe.SpanStatusInternalError))

	recorded := server.Errors()
	require.Len(t, recorded, 1)
	event := recorded[0]

	assert.Equal(t, "panic", event.Type)
	assert.Equal(t, "string", event.Value)
	assert.Equal(t, "checkpoint-writer", event.Tags["goroutine"])
	assert.Equal(t, span.TraceID(), event.TraceID, "panic event must inherit active trace ID")
	assert.Equal(t, span.SpanID(), event.SpanID, "panic event must inherit active span ID")

	foundOrigin := false
	for _, frame := range event.Frames {
		if frame.Function == "triggerLinePanic" {
			foundOrigin = true
			assert.Equal(t, panicLine, frame.Line, "originating panic line number")
		}
	}
	assert.True(t, foundOrigin, "stack frames must include originating function triggerLinePanic")
}

func TestGoConcurrentIndependentNames(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	names := []string{"writer-alpha", "writer-beta", "writer-gamma", "writer-delta"}
	var waitGroup sync.WaitGroup
	waitGroup.Add(len(names))

	for _, workerName := range names {
		observerecovery.Go(context.Background(), client, observerecovery.Options{
			Name:     workerName,
			Suppress: true,
		}, func(context.Context) {
			defer waitGroup.Done()
			panic("boom-" + workerName)
		})
	}

	done := make(chan struct{})
	go func() {
		waitGroup.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent Go workers did not finish")
	}

	require.Eventually(t, func() bool {
		return len(server.Errors()) == len(names)
	}, 5*time.Second, 10*time.Millisecond, "all concurrent Go panics must be captured and flushed")

	recorded := server.Errors()
	require.Len(t, recorded, len(names))

	seenNames := make(map[string]int, len(names))
	for _, event := range recorded {
		assert.Equal(t, "panic", event.Type)
		assert.Equal(t, "string", event.Value)
		seenNames[event.Tags["goroutine"]]++
	}
	for _, workerName := range names {
		assert.Equalf(t, 1, seenNames[workerName], "expected exactly one panic event for %q", workerName)
	}
}

func TestRecoverDefaultPropagationPreservesOriginalIdentity(t *testing.T) {
	t.Parallel()

	t.Run("error pointer identity", func(t *testing.T) {
		t.Parallel()

		server := observetest.NewServer(t)
		client := server.Client(t)
		sentinel := &sampleError{message: "exact-pointer-error"}

		var repanicked any
		func() {
			defer func() {
				repanicked = recover()
			}()
			defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
				Name: "propagator",
			})
			panic(sentinel)
		}()

		assert.Same(t, sentinel, repanicked, "re-panicked value must preserve original pointer identity")
		require.Len(t, server.Errors(), 1)
	})

	t.Run("non-comparable slice identity", func(t *testing.T) {
		t.Parallel()

		server := observetest.NewServer(t)
		client := server.Client(t)
		original := []string{"a", "b"}

		var repanicked any
		func() {
			defer func() {
				repanicked = recover()
			}()
			defer observerecovery.Recover(context.Background(), client, observerecovery.Options{})
			panic(original)
		}()

		recoveredSlice, ok := repanicked.([]string)
		require.True(t, ok, "re-panicked value must preserve original slice type")
		require.Len(t, recoveredSlice, 2)
		assert.Same(t, &original[0], &recoveredSlice[0], "re-panicked slice must share original backing array")
		require.Len(t, server.Errors(), 1)
	})
}

func TestGoExplicitSuppressionTerminatesWithoutRestart(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	var invocations atomic.Int32
	finished := make(chan struct{})

	observerecovery.Go(context.Background(), client, observerecovery.Options{
		Name:     "noncritical-writer",
		Suppress: true,
	}, func(context.Context) {
		defer close(finished)
		invocations.Add(1)
		panic("noncritical-writer-failure")
	})

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("suppressed goroutine did not exit")
	}

	require.Eventually(t, func() bool {
		return len(server.Errors()) == 1
	}, 5*time.Second, 10*time.Millisecond, "suppressed Go panic must be captured and flushed")

	assert.EqualValues(t, 1, invocations.Load(), "Go must invoke fn once and never restart it")
	recorded := server.Errors()
	require.Len(t, recorded, 1)
	assert.Equal(t, "noncritical-writer", recorded[0].Tags["goroutine"])
}

func TestGoDefaultPropagationSubprocess(t *testing.T) {
	if targetURL := os.Getenv(subprocessEnvURL); targetURL != "" {
		client, err := observe.New(observe.Config{
			Endpoint:       targetURL,
			ProjectID:      "1",
			ProjectKey:     "test-key",
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 5 * time.Second,
			MaxAttempts:    1,
		})
		if err != nil {
			t.Fatalf("observe.New in subprocess: %v", err)
		}

		observerecovery.Go(context.Background(), client, observerecovery.Options{
			Name:         "crashing-worker",
			FlushTimeout: 2 * time.Second,
		}, func(context.Context) {
			panic("unhandled-goroutine-crash")
		})

		// Block so the unhandled panic in the spawned goroutine crashes the
		// subprocess instead of racing with test return.
		select {}
	}

	t.Parallel()

	server := observetest.NewServer(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestGoDefaultPropagationSubprocess$")
	cmd.Env = append(os.Environ(), subprocessEnvURL+"="+server.URL())

	output, err := cmd.CombinedOutput()
	require.Error(t, err, "unhandled goroutine panic must terminate the subprocess")
	assert.Contains(t, string(output), "unhandled-goroutine-crash")

	recorded := server.Errors()
	require.Len(t, recorded, 1, "panic must be captured and flushed before process exits")
	assert.Equal(t, "panic", recorded[0].Type)
	assert.Equal(t, "string", recorded[0].Value)
	assert.Equal(t, "crashing-worker", recorded[0].Tags["goroutine"])
}

func TestRecoverWithNilAndNoopClients(t *testing.T) {
	t.Parallel()

	clients := []struct {
		name   string
		client *observe.Client
	}{
		{name: "nil client", client: nil},
		{name: "noop client", client: observe.NewNoop()},
	}

	for _, testCase := range clients {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			sentinel := &sampleError{message: "noop-panic"}
			var onErrorCalled atomic.Bool

			var repanicked any
			func() {
				defer func() { repanicked = recover() }()
				defer observerecovery.Recover(context.Background(), testCase.client, observerecovery.Options{
					Name:    "noop-worker",
					OnError: func(error) { onErrorCalled.Store(true) },
				})
				panic(sentinel)
			}()
			assert.Same(t, sentinel, repanicked, "default propagation must preserve original panic on nil/noop client")
			assert.False(t, onErrorCalled.Load())

			func() {
				defer observerecovery.Recover(context.Background(), testCase.client, observerecovery.Options{
					Name:     "noop-worker",
					Suppress: true,
					OnError:  func(error) { onErrorCalled.Store(true) },
				})
				panic(sentinel)
			}()
			assert.False(t, onErrorCalled.Load())
		})
	}
}

func TestRecoverWithClosedClientAndCallbackPanicIsolation(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)
	require.NoError(t, client.Shutdown(context.Background()))

	sentinel := &sampleError{message: "closed-client-panic"}
	var receivedErr error
	var repanicked any

	func() {
		defer func() { repanicked = recover() }()
		defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
			Name: "closed-worker",
			OnError: func(err error) {
				receivedErr = err
				panic("callback exploded")
			},
		})
		panic(sentinel)
	}()

	require.ErrorIs(t, receivedErr, observe.ErrClosed)
	assert.Same(t, sentinel, repanicked, "callback panic must not replace original panic")
	assert.Empty(t, server.Errors())

	// Also verify callback panic is isolated when Suppress is true.
	var suppressedErr error
	assert.NotPanics(t, func() {
		defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
			Name:     "closed-suppressed-worker",
			Suppress: true,
			OnError: func(err error) {
				suppressedErr = err
				panic("suppressed callback exploded")
			},
		})
		panic("suppressed-original")
	})
	require.ErrorIs(t, suppressedErr, observe.ErrClosed)
}

func TestRecoverWithFailedEnqueueDoesNotFlush(t *testing.T) {
	t.Parallel()

	firstRequestStarted := make(chan struct{})
	releaseServer := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseServer) }) }

	receiver := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		select {
		case firstRequestStarted <- struct{}{}:
		default:
		}
		<-releaseServer
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("{}"))
	}))
	t.Cleanup(func() {
		release()
		receiver.Close()
	})

	client, err := observe.New(observe.Config{
		Endpoint:       receiver.URL,
		ProjectID:      "1",
		ProjectKey:     "test-key",
		HTTPClient:     receiver.Client(),
		QueueSize:      1,
		BatchSize:      1,
		FlushInterval:  time.Hour,
		RequestTimeout: 5 * time.Second,
		MaxAttempts:    1,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		release()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(shutdownCtx)
	})

	// Occupy the single queue slot and keep it in-flight at the blocked server.
	require.NoError(t, client.Log(context.Background(), observe.LogRecord{
		Level: observe.LogInfo,
		Body:  "occupy-queue",
	}))
	select {
	case <-firstRequestStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight request did not reach server")
	}

	sentinel := &sampleError{message: "queue-full-panic"}
	var receivedErr error
	var repanicked any
	start := time.Now()

	func() {
		defer func() { repanicked = recover() }()
		defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
			Name:         "queue-full-worker",
			FlushTimeout: 5 * time.Second,
			OnError: func(err error) {
				receivedErr = err
			},
		})
		panic(sentinel)
	}()

	elapsed := time.Since(start)
	require.ErrorIs(t, receivedErr, observe.ErrQueueFull)
	assert.Same(t, sentinel, repanicked, "original panic must propagate after ErrQueueFull")
	assert.Less(t, elapsed, 2*time.Second, "Recover must not call Flush when CapturePanic was rejected")
}

func TestRecoverFlushesWithFreshBackgroundContextWhenCallerCanceled(t *testing.T) {
	t.Parallel()

	server := observetest.NewServer(t)
	client := server.Client(t)

	ctx, span, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:      "canceled-parent",
		Operation: "worker.job",
	})
	require.NoError(t, err)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	var callbackErr error
	func() {
		defer observerecovery.Recover(canceledCtx, client, observerecovery.Options{
			Name:         "canceled-caller-worker",
			Suppress:     true,
			FlushTimeout: 2 * time.Second,
			OnError: func(err error) {
				callbackErr = err
			},
		})
		panic("panic-after-cancel")
	}()
	require.NoError(t, span.End(observe.SpanStatusInternalError))

	assert.NoError(t, callbackErr, "Flush must use a fresh background context rather than canceled caller ctx")
	recorded := server.Errors()
	require.Len(t, recorded, 1)
	assert.Equal(t, span.TraceID(), recorded[0].TraceID)
	assert.Equal(t, span.SpanID(), recorded[0].SpanID)
	assert.Equal(t, "canceled-caller-worker", recorded[0].Tags["goroutine"])
}

func TestRecoverStalledTransportBoundsFlushAndKeepsClientCallerOwned(t *testing.T) {
	t.Parallel()

	requestArrived := make(chan struct{}, 4)
	releaseTransport := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseTransport) }) }

	var receivedRequests atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		select {
		case requestArrived <- struct{}{}:
		default:
		}
		<-releaseTransport
		receivedRequests.Add(1)
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("{}"))
	}))
	t.Cleanup(func() {
		release()
		receiver.Close()
	})

	client, err := observe.New(observe.Config{
		Endpoint:       receiver.URL,
		ProjectID:      "1",
		ProjectKey:     "test-key",
		HTTPClient:     receiver.Client(),
		FlushInterval:  time.Hour,
		RequestTimeout: 5 * time.Second,
		MaxAttempts:    1,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		release()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(shutdownCtx)
	})

	sentinel := &sampleError{message: "stalled-transport-panic"}
	var flushErr error
	var repanicked any
	start := time.Now()

	func() {
		defer func() { repanicked = recover() }()
		defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
			Name:         "stalled-worker",
			FlushTimeout: 80 * time.Millisecond,
			OnError: func(err error) {
				flushErr = err
			},
		})
		panic(sentinel)
	}()

	elapsed := time.Since(start)
	assert.Same(t, sentinel, repanicked, "original panic must still propagate after flush timeout")
	require.ErrorIs(t, flushErr, context.DeadlineExceeded)
	assert.Less(t, elapsed, 2*time.Second, "FlushTimeout must bound recovery wait on stalled transport")

	// Client must remain caller-owned (not shut down): accepting new telemetry
	// and flushing after transport unblocks must succeed.
	require.NoError(t, client.Log(context.Background(), observe.LogRecord{
		Level: observe.LogInfo,
		Body:  "after-stalled-recovery",
	}))
	release()

	flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, client.Flush(flushCtx))
	assert.GreaterOrEqual(t, receivedRequests.Load(), int32(1))
}

func TestRecoverNegativeFlushTimeoutSkipsFlush(t *testing.T) {
	t.Parallel()

	releaseTransport := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseTransport) }) }

	receiver := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		<-releaseTransport
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write([]byte("{}"))
	}))
	t.Cleanup(func() {
		release()
		receiver.Close()
	})

	client, err := observe.New(observe.Config{
		Endpoint:       receiver.URL,
		ProjectID:      "1",
		ProjectKey:     "test-key",
		HTTPClient:     receiver.Client(),
		FlushInterval:  time.Hour,
		RequestTimeout: 5 * time.Second,
		MaxAttempts:    1,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		release()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(shutdownCtx)
	})

	var callbackErr error
	start := time.Now()
	func() {
		defer observerecovery.Recover(context.Background(), client, observerecovery.Options{
			Name:         "no-flush-worker",
			Suppress:     true,
			FlushTimeout: -time.Second,
			OnError: func(err error) {
				callbackErr = err
			},
		})
		panic("skip-flush")
	}()

	assert.NoError(t, callbackErr)
	assert.Less(t, time.Since(start), time.Second, "negative FlushTimeout must skip Flush without waiting")
	assert.EqualValues(t, 1, client.Stats().Enqueued, "panic event must still be enqueued")
}
