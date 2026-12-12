// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package observe_test

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/slogobserve"
)

// Example mirrors the README quickstart so that it is compiled on every run.
func Example() {
	client, err := observe.New(observe.Config{
		Endpoint:    "http://127.0.0.1:8080",
		ProjectID:   "1",
		ProjectKey:  os.Getenv("OBSERVE_PROJECT_KEY"),
		Service:     "game-server",
		ServerID:    "node-1",
		Environment: "production",
		Release:     "game-server@1.4.2",
		OnError:     func(err error) { log.Println("observe:", err) },
	})
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Shutdown(ctx); err != nil {
			log.Println("observe shutdown:", err)
		}
	}()

	ctx := context.Background()

	if err := client.RecordMetric(ctx, observe.Metric{
		Name:       "game.tick.duration_ms",
		Type:       observe.MetricDistribution,
		Value:      18.4,
		Unit:       "millisecond",
		Attributes: observe.Attributes{"shard": 4},
	}); err != nil {
		log.Println("observe:", err)
	}

	if err := client.Log(ctx, observe.LogRecord{
		Level:      observe.LogWarn,
		Body:       "slow tick detected",
		Attributes: observe.Attributes{"tick": 918_244},
	}); err != nil {
		log.Println("observe:", err)
	}

	if _, err := client.CaptureError(ctx, errors.New("pebble batch commit timed out"), observe.EventOptions{}); err != nil {
		log.Println("observe:", err)
	}
}

// ExampleClient_RecordMetric records one sample of each metric type.
func ExampleClient_RecordMetric() {
	client, ctx := exampleClient()

	_ = client.RecordMetric(ctx, observe.Metric{
		Name: "game.chat.messages", Type: observe.MetricCounter, Value: 3,
	})
	_ = client.RecordMetric(ctx, observe.Metric{
		Name: "game.players", Type: observe.MetricGauge, Value: 418,
	})
	_ = client.RecordMetric(ctx, observe.Metric{
		Name: "game.tick.duration_ms", Type: observe.MetricDistribution,
		Value: 18.4, Unit: "millisecond",
	})
}

// ExampleClient_CaptureError captures an error with its call-site stack.
func ExampleClient_CaptureError() {
	client, ctx := exampleClient()

	cause := errors.New("pebble batch commit timed out")
	eventID, err := client.CaptureError(ctx, cause, observe.EventOptions{
		Level:  observe.LogError,
		Tags:   map[string]string{"shard": "4"},
		UserID: "player-4711",
	})
	if err != nil {
		log.Println("observe:", err)
		return
	}
	log.Println("stored as", eventID)
}

// ExampleClient_CapturePanic reports a panic inside an existing recovery block
// without changing how the caller propagates or handles the panic.
func ExampleClient_CapturePanic() {
	client, ctx := exampleClient()

	runWithExistingRecovery := func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				eventID, err := client.CapturePanic(ctx, recovered, observe.EventOptions{
					Tags: map[string]string{"component": "job-runner"},
				})
				if err != nil {
					log.Println("observe panic capture:", err)
				} else if eventID != "" {
					flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					if flushErr := client.Flush(flushCtx); flushErr != nil {
						log.Println("observe panic flush:", flushErr)
					}
				}
				// Re-panic preserves the original panic value and stack.
				panic(recovered)
			}
		}()

		// Work that may panic.
	}

	runWithExistingRecovery()
}

// ExampleClient_StartSpan traces one unit of work with a child span.
func ExampleClient_StartSpan() {
	client, ctx := exampleClient()

	ctx, root, err := client.StartSpan(ctx, observe.SpanOptions{
		Name:      "world.tick.step",
		Operation: "game.tick",
	})
	if err != nil {
		log.Println("observe:", err)
		return
	}

	childCtx, child, err := client.StartSpan(ctx, observe.SpanOptions{
		Name:      "scan mobs",
		Operation: "ecs.ai.perception",
	})
	if err != nil {
		log.Println("observe:", err)
		return
	}
	_ = child.SetAttribute("mobs", 480)
	_ = client.Log(childCtx, observe.LogRecord{Level: observe.LogInfo, Body: "scanning"})

	_ = child.End(observe.SpanStatusOK)
	_ = root.End(observe.SpanStatusOK)
}

// ExampleInjectHTTP propagates the active trace to a downstream service.
func ExampleInjectHTTP() {
	client, ctx := exampleClient()

	ctx, span, err := client.StartSpan(ctx, observe.SpanOptions{Name: "call inventory"})
	if err != nil {
		log.Println("observe:", err)
		return
	}
	defer func() { _ = span.End(observe.SpanStatusOK) }()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://inventory.internal/items", nil)
	if err != nil {
		log.Println(err)
		return
	}
	if err := observe.InjectHTTP(ctx, request.Header); err != nil {
		// ErrNoSpan means nothing was active; the header is untouched.
		log.Println("observe:", err)
	}
}

// ExampleExtractHTTP joins an inbound request's trace, failing closed on
// untrusted input.
func ExampleExtractHTTP() {
	client, _ := exampleClient()

	handler := func(w http.ResponseWriter, r *http.Request) {
		ctx, err := observe.ExtractHTTP(r.Context(), r.Header)
		if err != nil {
			// A malformed header simply starts a new trace.
			ctx = r.Context()
		}
		ctx, span, err := client.StartSpan(ctx, observe.SpanOptions{
			Name:      r.URL.Path,
			Operation: "http.server",
		})
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		defer func() { _ = span.End(observe.SpanStatusOK) }()

		_ = client.Log(ctx, observe.LogRecord{Level: observe.LogInfo, Body: "handled"})
		w.WriteHeader(http.StatusNoContent)
	}
	http.HandleFunc("/items", handler)
}

// ExampleClient_Flush waits for accepted telemetry and reports the counters.
func ExampleClient_Flush() {
	client, ctx := exampleClient()

	if err := client.Flush(ctx); err != nil {
		log.Println("observe flush:", err)
	}

	stats := client.Stats()
	log.Printf("enqueued=%d sent=%d retried=%d queue_full=%d failed=%d",
		stats.Enqueued, stats.Sent, stats.Retried, stats.QueueFull, stats.Failed)
}

// ExampleClient_FlushWithResult distinguishes caller wait expiry from permanent
// delivery failure and confirms recovery after a historical failure without
// recreating the client.
func ExampleClient_FlushWithResult() {
	client, ctx := exampleClient()

	cursor := client.Sequence()
	records := []observe.LogRecord{
		{Level: observe.LogInfo, Body: "batch line 1"},
		{Level: observe.LogInfo, Body: "batch line 2"},
	}

	enqueue := func() error {
		for _, record := range records {
			if err := client.Log(ctx, record); err != nil {
				return err
			}
		}
		return nil
	}

	if err := enqueue(); err != nil {
		log.Println("observe enqueue:", err)
		return
	}

	var waitWatermark uint64
	for {
		flushCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		result, err := client.FlushWithResult(flushCtx, observe.FlushOptions{
			AfterSequence: cursor,
			Watermark:     waitWatermark,
		})
		cancel()

		switch {
		case err == nil:
			// Every record in (cursor, result.Watermark] was confirmed delivered.
			// Pass result.Watermark as AfterSequence for the next batch.
			log.Printf("delivered=%d next_cursor=%d", result.Delivered, result.Watermark)
			return

		case errors.Is(err, observe.ErrFlushIncomplete):
			// Caller stopped waiting while result.Pending records remain queued
			// or in flight. Keep waiting on the same range until Pending reaches
			// 0 before re-enqueuing, even if earlier records already failed.
			if ctx.Err() != nil {
				log.Println("observe flush canceled:", ctx.Err())
				return
			}
			waitWatermark = result.Watermark

		case errors.Is(err, observe.ErrDeliveryFailed):
			// Every record in (cursor, result.Watermark] is now terminal
			// (Pending == 0) and at least one permanently failed (or failure
			// history was truncated). Advance past the failed range, re-enqueue,
			// and retry on the same client.
			if ctx.Err() != nil {
				log.Println("observe flush canceled:", ctx.Err())
				return
			}
			cursor = result.Watermark
			waitWatermark = 0
			if err := enqueue(); err != nil {
				log.Println("observe re-enqueue:", err)
				return
			}

		default:
			log.Println("observe flush:", err)
			return
		}
	}
}

// ExampleNewHandler routes an application's log/slog output to Observe.
func ExampleNewHandler() {
	client, ctx := exampleClient()

	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:      slog.LevelInfo,
		AddSource:  true,
		Attributes: observe.Attributes{"component": "worldsim"},
	}))

	logger.WarnContext(ctx, "slow tick detected",
		slog.Int("tick", 918_244),
		slog.Group("shard", slog.Int("id", 4)),
	)
}

// ExampleErrQueueFull classifies producer errors with errors.Is.
func ExampleErrQueueFull() {
	client, ctx := exampleClient()

	err := client.Log(ctx, observe.LogRecord{Level: observe.LogInfo, Body: "hello"})
	switch {
	case err == nil:
	case errors.Is(err, observe.ErrQueueFull):
		log.Println("observe is behind; this record was not accepted")
	case errors.Is(err, observe.ErrClosed):
		log.Println("observe client is shut down")
	case errors.Is(err, observe.ErrInvalidTelemetry):
		log.Println("observe rejected the record:", err)
	default:
		log.Println("observe:", err)
	}
}

// exampleClient builds a client for the examples above. The examples document
// the API rather than run against a server, so they are compiled but not
// executed.
func exampleClient() (*observe.Client, context.Context) {
	client, err := observe.New(observe.Config{
		Endpoint:   "http://127.0.0.1:8080",
		ProjectID:  "1",
		ProjectKey: os.Getenv("OBSERVE_PROJECT_KEY"),
		Service:    "game-server",
	})
	if err != nil {
		log.Fatal(err)
	}
	return client, context.Background()
}
