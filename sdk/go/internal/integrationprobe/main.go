// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command integrationprobe is the producer half of the SDK's black-box
// compatibility test. It emits one correlated set of telemetry through the
// public SDK API against a live Observe server and prints what it sent as JSON
// on stdout, so that a verifier in another module can read the same records
// back through the Query API.
//
// It is deliberately a separate process in the SDK's own module: the test it
// serves must not link the SDK against the server's internal packages.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"
	"github.com/cafecito-games/observe/sdk/go/slogobserve"
)

// probeError is the error type the probe captures, so the verifier can assert
// on an exact exception type.
type probeError struct {
	message string
}

func (e *probeError) Error() string { return e.message }

// report is the probe's stdout contract with its verifier.
type report struct {
	TraceID         string `json:"trace_id"`
	RootSpanID      string `json:"root_span_id"`
	ChildSpanID     string `json:"child_span_id"`
	EventID         string `json:"event_id"`
	Service         string `json:"service"`
	ServerID        string `json:"server_id"`
	Environment     string `json:"environment"`
	Release         string `json:"release"`
	CounterName     string `json:"counter_name"`
	GaugeName       string `json:"gauge_name"`
	DistName        string `json:"distribution_name"`
	LogBody         string `json:"log_body"`
	TransactionName string `json:"transaction_name"`
	Enqueued        uint64 `json:"enqueued"`
	Sent            uint64 `json:"sent"`
	Failed          uint64 `json:"failed"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "integrationprobe:", err)
		os.Exit(1)
	}
}

func run() error {
	const (
		service     = "sdk-probe"
		serverID    = "probe-node-1"
		environment = "integration"
		release     = "probe-v0.1.0"

		counterName     = "probe.orders.count"
		gaugeName       = "probe.queue.depth"
		distName        = "probe.tick.duration"
		logBody         = "probe slog record"
		transactionName = "probe.transaction"
	)

	client, err := observe.New(observe.Config{
		Endpoint:    os.Getenv("OBSERVE_PROBE_ENDPOINT"),
		ProjectID:   os.Getenv("OBSERVE_PROBE_PROJECT_ID"),
		ProjectKey:  os.Getenv("OBSERVE_PROBE_PROJECT_KEY"),
		Service:     service,
		ServerID:    serverID,
		Environment: environment,
		Release:     release,
		OnError:     func(err error) { fmt.Fprintln(os.Stderr, "integrationprobe delivery failure:", err) },
	})
	if err != nil {
		return err
	}

	logger := slog.New(slogobserve.NewHandler(client, &slogobserve.HandlerOptions{
		Level:     slog.LevelDebug,
		AddSource: true,
	}))

	rootCtx, root, err := client.StartSpan(context.Background(), observe.SpanOptions{
		Name:       transactionName,
		Operation:  "probe.root",
		Attributes: observe.Attributes{"probe.kind": "root"},
	})
	if err != nil {
		return err
	}

	childCtx, child, err := client.StartSpan(rootCtx, observe.SpanOptions{
		Name:      "probe.child",
		Operation: "probe.child.op",
	})
	if err != nil {
		return err
	}
	if err := child.SetAttribute("probe.kind", "child"); err != nil {
		return err
	}

	metrics := []observe.Metric{
		{Name: counterName, Type: observe.MetricCounter, Value: 3, Attributes: observe.Attributes{"shard": 4}},
		{Name: gaugeName, Type: observe.MetricGauge, Value: 12.5, Unit: "item", Attributes: observe.Attributes{"shard": 4}},
		{Name: distName, Type: observe.MetricDistribution, Value: 41.25, Unit: "millisecond", Attributes: observe.Attributes{"shard": 4}},
	}
	for _, metric := range metrics {
		if err := client.RecordMetric(childCtx, metric); err != nil {
			return err
		}
	}

	logger.WarnContext(childCtx, logBody, slog.Group("probe", slog.Int("shard", 4)))

	eventID, err := client.CaptureError(childCtx, &probeError{message: "probe write conflict"}, observe.EventOptions{
		Level:  observe.LogError,
		Tags:   map[string]string{"probe.kind": "event"},
		UserID: "probe-user",
	})
	if err != nil {
		return err
	}

	if err := child.End(observe.SpanStatusOK); err != nil {
		return err
	}
	// A measurable duration keeps the verifier's duration assertion meaningful.
	time.Sleep(5 * time.Millisecond)
	if err := root.End(observe.SpanStatusOK); err != nil {
		return err
	}

	flushCtx, cancelFlush := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelFlush()
	if err := client.Flush(flushCtx); err != nil {
		return fmt.Errorf("flush: %w", err)
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelShutdown()
	if err := client.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	stats := client.Stats()
	if stats.Failed != 0 || stats.Sent != stats.Enqueued {
		return fmt.Errorf("delivery incomplete: %+v", stats)
	}
	if err := client.Log(context.Background(), observe.LogRecord{Level: observe.LogInfo, Body: "after shutdown"}); !errors.Is(err, observe.ErrClosed) {
		return fmt.Errorf("producer call after Shutdown returned %v, want ErrClosed", err)
	}

	return json.NewEncoder(os.Stdout).Encode(report{
		TraceID:         root.TraceID(),
		RootSpanID:      root.SpanID(),
		ChildSpanID:     child.SpanID(),
		EventID:         string(eventID),
		Service:         service,
		ServerID:        serverID,
		Environment:     environment,
		Release:         release,
		CounterName:     counterName,
		GaugeName:       gaugeName,
		DistName:        distName,
		LogBody:         logBody,
		TransactionName: transactionName,
		Enqueued:        stats.Enqueued,
		Sent:            stats.Sent,
		Failed:          stats.Failed,
	})
}
