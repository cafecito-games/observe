// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package publish_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/publish"
)

type stubRecorder struct {
	mu           sync.Mutex
	gaugeCalls   []gaugeCall
	counterCalls []counterCall
	gaugeErr     error
	counterErr   error
}

type gaugeCall struct {
	name  string
	value float64
	unit  string
	attrs observe.Attributes
}

type counterCall struct {
	name  string
	value int64
	attrs observe.Attributes
}

func (s *stubRecorder) RecordGauge(_ context.Context, name string, value float64, unit string, attributes observe.Attributes) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gaugeCalls = append(s.gaugeCalls, gaugeCall{name: name, value: value, unit: unit, attrs: attributes})
	return s.gaugeErr
}

func (s *stubRecorder) RecordCounter(_ context.Context, name string, value int64, attributes observe.Attributes) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counterCalls = append(s.counterCalls, counterCall{name: name, value: value, attrs: attributes})
	return s.counterErr
}

func TestUnitConstantsMatchSDK(t *testing.T) {
	if publish.UnitMillisecond != observe.UnitMillisecond {
		t.Errorf("UnitMillisecond = %q, want %q", publish.UnitMillisecond, observe.UnitMillisecond)
	}
	if publish.UnitSecond != observe.UnitSecond {
		t.Errorf("UnitSecond = %q, want %q", publish.UnitSecond, observe.UnitSecond)
	}
	if publish.UnitByte != observe.UnitByte {
		t.Errorf("UnitByte = %q, want %q", publish.UnitByte, observe.UnitByte)
	}
	if publish.UnitPercent != observe.UnitPercent {
		t.Errorf("UnitPercent = %q, want %q", publish.UnitPercent, observe.UnitPercent)
	}
}

func TestNewAdapterNilClientFails(t *testing.T) {
	if _, err := publish.NewAdapter(nil); err == nil {
		t.Fatal("expected NewAdapter(nil) to return error")
	}
}

func TestAdapterPublishesGaugesAndCountersOverRealSDKClient(t *testing.T) {
	var (
		mu        sync.Mutex
		envelopes [][]byte
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reader io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer func() { _ = gz.Close() }()
			reader = gz
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mu.Lock()
		envelopes = append(envelopes, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client, err := observe.New(observe.Config{
		Endpoint:      server.URL,
		ProjectID:     "2",
		ProjectKey:    "test-key-123",
		Service:       "host",
		ServerID:      "edge-01",
		Environment:   "prod",
		Release:       "1.0.0",
		FlushInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("observe.New failed: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})

	var reportedErrors []error
	adapter, err := publish.NewAdapter(client, publish.WithErrorHandler(func(err error) {
		reportedErrors = append(reportedErrors, err)
	}))
	if err != nil {
		t.Fatalf("NewAdapter failed: %v", err)
	}

	adapter.Gauge("host.cpu.utilization", 61.5, publish.UnitPercent, map[string]string{"mode": "user"})
	adapter.Gauge("host.memory.used_bytes", 4096, publish.UnitByte, nil)
	adapter.Gauge("host.uptime_seconds", 86400, publish.UnitSecond, nil)
	adapter.Counter("host.network.rx_bytes", 1500, map[string]string{"interface": "eth0"})

	flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Flush(flushCtx); err != nil {
		t.Fatalf("client.Flush failed: %v", err)
	}

	if len(reportedErrors) != 0 {
		t.Fatalf("unexpected adapter errors: %v", reportedErrors)
	}
	if stats := adapter.Stats(); stats != (publish.Stats{}) {
		t.Fatalf("expected zero stats, got %+v", stats)
	}

	mu.Lock()
	rawEnvelopes := append([][]byte(nil), envelopes...)
	mu.Unlock()

	metricsByName := parseTraceMetrics(t, rawEnvelopes)
	if len(metricsByName) != 4 {
		t.Fatalf("expected 4 trace_metric items on wire, got %d (%v)", len(metricsByName), metricsByName)
	}

	cpu := metricsByName["host.cpu.utilization"]
	if cpu["type"] != "gauge" || cpu["unit"] != observe.UnitPercent || cpu["value"] != 61.5 {
		t.Errorf("unexpected cpu metric on wire: %+v", cpu)
	}
	if attrs, _ := cpu["attributes"].(map[string]any); attrs["mode"] == nil {
		t.Errorf("expected mode attribute on cpu metric, got %+v", cpu["attributes"])
	}

	mem := metricsByName["host.memory.used_bytes"]
	if mem["type"] != "gauge" || mem["unit"] != observe.UnitByte || mem["value"] != 4096.0 {
		t.Errorf("unexpected memory metric on wire: %+v", mem)
	}

	uptime := metricsByName["host.uptime_seconds"]
	if uptime["type"] != "gauge" || uptime["unit"] != observe.UnitSecond {
		t.Errorf("unexpected uptime metric on wire: %+v", uptime)
	}

	rx := metricsByName["host.network.rx_bytes"]
	if rx["type"] != "counter" || rx["value"] != 1500.0 {
		t.Errorf("unexpected rx_bytes counter on wire: %+v", rx)
	}
	if _, hasUnit := rx["unit"]; hasUnit {
		t.Errorf("counter must not include a unit field, got %+v", rx)
	}
}

func TestAdapterRejectsReservedSemanticAttributes(t *testing.T) {
	for _, reservedKey := range collect.ReservedSemanticAttributes() {
		t.Run("gauge_"+reservedKey, func(t *testing.T) {
			stub := &stubRecorder{}
			var gotErr error
			adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(err error) {
				gotErr = err
			}))
			if err != nil {
				t.Fatalf("NewAdapter: %v", err)
			}

			adapter.Gauge("host.cpu.utilization", 10, publish.UnitPercent, map[string]string{
				"mode":      "user",
				reservedKey: "override",
			})

			if len(stub.gaugeCalls) != 0 {
				t.Fatalf("expected reserved attribute sample to be rejected, but RecordGauge was called")
			}
			if !errors.Is(gotErr, publish.ErrReservedAttribute) {
				t.Fatalf("expected ErrReservedAttribute, got %v", gotErr)
			}
			if adapter.Stats().ReservedAttrDrops != 1 {
				t.Errorf("ReservedAttrDrops = %d, want 1", adapter.Stats().ReservedAttrDrops)
			}
		})

		t.Run("counter_"+reservedKey, func(t *testing.T) {
			stub := &stubRecorder{}
			var gotErr error
			adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(err error) {
				gotErr = err
			}))
			if err != nil {
				t.Fatalf("NewAdapter: %v", err)
			}

			adapter.Counter("host.network.rx_bytes", 100, map[string]string{
				reservedKey: "override",
			})

			if len(stub.counterCalls) != 0 {
				t.Fatalf("expected reserved attribute sample to be rejected, but RecordCounter was called")
			}
			if !errors.Is(gotErr, publish.ErrReservedAttribute) {
				t.Fatalf("expected ErrReservedAttribute, got %v", gotErr)
			}
			if adapter.Stats().ReservedAttrDrops != 1 {
				t.Errorf("ReservedAttrDrops = %d, want 1", adapter.Stats().ReservedAttrDrops)
			}
		})
	}
}

func TestAdapterCountsQueueFullOnGaugeAndCounter(t *testing.T) {
	stub := &stubRecorder{
		gaugeErr:   observe.ErrQueueFull,
		counterErr: observe.ErrQueueFull,
	}
	var errorCallbackCalled bool
	adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(error) {
		errorCallbackCalled = true
	}))
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}

	adapter.Gauge("host.cpu.utilization", 50, publish.UnitPercent, nil)
	adapter.Counter("host.network.rx_bytes", 42, nil)

	if adapter.QueueFullDrops() != 2 {
		t.Errorf("QueueFullDrops() = %d, want 2", adapter.QueueFullDrops())
	}
	if adapter.Stats().QueueFullDrops != 2 {
		t.Errorf("Stats().QueueFullDrops = %d, want 2", adapter.Stats().QueueFullDrops)
	}
	if errorCallbackCalled {
		t.Error("ErrQueueFull must not invoke onError callback")
	}
}

func TestAdapterCountsRealSDKQueueFull(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer func() {
		close(release)
		server.Close()
	}()

	client, err := observe.New(observe.Config{
		Endpoint:      server.URL,
		ProjectID:     "2",
		ProjectKey:    "test-key-123",
		QueueSize:     1,
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("observe.New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})

	adapter, err := publish.NewAdapter(client)
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}

	// Enqueue enough samples to overflow QueueSize=1 while the worker is blocked on the HTTP handler.
	for i := range 20 {
		adapter.Gauge("host.load.1m", float64(i), "", nil)
		adapter.Counter("host.network.rx_bytes", int64(i), nil)
	}

	if adapter.QueueFullDrops() == 0 {
		t.Fatal("expected QueueFullDrops > 0 when SDK queue is saturated")
	}
}

func TestAdapterErrorClassificationAndConcurrency(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		stub := &stubRecorder{gaugeErr: observe.ErrClosed, counterErr: observe.ErrClosed}
		var callbackCount int
		adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(error) { callbackCount++ }))
		if err != nil {
			t.Fatalf("NewAdapter: %v", err)
		}
		adapter.Gauge("m", 1, "", nil)
		adapter.Counter("c", 1, nil)
		if adapter.Stats().ClosedDrops != 2 {
			t.Errorf("ClosedDrops = %d, want 2", adapter.Stats().ClosedDrops)
		}
		if callbackCount != 0 {
			t.Errorf("ErrClosed should not invoke onError, got %d calls", callbackCount)
		}
	})

	t.Run("invalid telemetry and other errors", func(t *testing.T) {
		stub := &stubRecorder{
			gaugeErr:   observe.ErrInvalidTelemetry,
			counterErr: errors.New("unexpected sdk failure"),
		}
		var mu sync.Mutex
		var errs []error
		adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(e error) {
			mu.Lock()
			errs = append(errs, e)
			mu.Unlock()
		}))
		if err != nil {
			t.Fatalf("NewAdapter: %v", err)
		}
		adapter.Gauge("m", 1, "", nil)
		adapter.Counter("c", 1, nil)

		stats := adapter.Stats()
		if stats.InvalidDrops != 1 || stats.OtherErrors != 1 {
			t.Errorf("unexpected stats: %+v", stats)
		}
		if len(errs) != 2 {
			t.Errorf("expected 2 onError callbacks, got %d", len(errs))
		}
	})

	t.Run("concurrent publishes under race", func(t *testing.T) {
		stub := &stubRecorder{gaugeErr: observe.ErrQueueFull}
		adapter, err := publish.NewAdapter(stub)
		if err != nil {
			t.Fatalf("NewAdapter: %v", err)
		}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 25 {
					adapter.Gauge("host.cpu.utilization", 10, publish.UnitPercent, map[string]string{"mode": "user"})
					adapter.Counter("host.network.rx_bytes", 5, map[string]string{"interface": "eth0"})
				}
			})
		}
		wg.Wait()

		if adapter.QueueFullDrops() != 200 {
			t.Errorf("QueueFullDrops = %d, want 200", adapter.QueueFullDrops())
		}
	})
}

func parseTraceMetrics(t *testing.T, envelopes [][]byte) map[string]map[string]any {
	t.Helper()
	byName := make(map[string]map[string]any)
	for _, raw := range envelopes {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		// Skip envelope header line.
		if !scanner.Scan() {
			continue
		}
		for scanner.Scan() {
			headerLine := scanner.Bytes()
			var itemHeader struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(headerLine, &itemHeader); err != nil {
				t.Fatalf("unmarshal item header %q: %v", headerLine, err)
			}
			if !scanner.Scan() {
				t.Fatalf("missing payload line for item %q", itemHeader.Type)
			}
			payloadLine := scanner.Bytes()
			if itemHeader.Type != "trace_metric" {
				continue
			}
			var container struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(payloadLine, &container); err != nil {
				t.Fatalf("unmarshal trace_metric payload: %v", err)
			}
			for _, item := range container.Items {
				name, _ := item["name"].(string)
				byName[name] = item
			}
		}
	}
	return byName
}
