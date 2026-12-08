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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	assert.Equal(t, observe.UnitMillisecond, publish.UnitMillisecond)
	assert.Equal(t, observe.UnitSecond, publish.UnitSecond)
	assert.Equal(t, observe.UnitByte, publish.UnitByte)
	assert.Equal(t, observe.UnitPercent, publish.UnitPercent)
}

func TestNewAdapterNilClientFails(t *testing.T) {
	_, err := publish.NewAdapter(nil)
	require.Error(t, err)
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
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})

	var reportedErrors []error
	adapter, err := publish.NewAdapter(client, publish.WithErrorHandler(func(err error) {
		reportedErrors = append(reportedErrors, err)
	}))
	require.NoError(t, err)

	adapter.Gauge("host.cpu.utilization", 61.5, publish.UnitPercent, map[string]string{"mode": "user"})
	adapter.Gauge("host.memory.used_bytes", 4096, publish.UnitByte, nil)
	adapter.Gauge("host.uptime_seconds", 86400, publish.UnitSecond, nil)
	adapter.Counter("host.network.rx_bytes", 1500, map[string]string{"interface": "eth0"})

	flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, client.Flush(flushCtx))

	require.Empty(t, reportedErrors)
	require.Equal(t, publish.Stats{}, adapter.Stats())

	mu.Lock()
	rawEnvelopes := append([][]byte(nil), envelopes...)
	mu.Unlock()

	metricsByName := parseTraceMetrics(t, rawEnvelopes)
	require.Len(t, metricsByName, 4)

	cpu := metricsByName["host.cpu.utilization"]
	assert.Equal(t, "gauge", cpu["type"])
	assert.Equal(t, observe.UnitPercent, cpu["unit"])
	assert.Equal(t, 61.5, cpu["value"])
	attrs, ok := cpu["attributes"].(map[string]any)
	if assert.True(t, ok, "expected attributes map on cpu metric, got %+v", cpu["attributes"]) {
		assert.NotNil(t, attrs["mode"])
	}

	mem := metricsByName["host.memory.used_bytes"]
	assert.Equal(t, "gauge", mem["type"])
	assert.Equal(t, observe.UnitByte, mem["unit"])
	assert.Equal(t, 4096.0, mem["value"])

	uptime := metricsByName["host.uptime_seconds"]
	assert.Equal(t, "gauge", uptime["type"])
	assert.Equal(t, observe.UnitSecond, uptime["unit"])

	rx := metricsByName["host.network.rx_bytes"]
	assert.Equal(t, "counter", rx["type"])
	assert.Equal(t, 1500.0, rx["value"])
	assert.NotContains(t, rx, "unit", "counter must not include a unit field")
}

func TestAdapterRejectsReservedSemanticAttributes(t *testing.T) {
	for _, reservedKey := range collect.ReservedSemanticAttributes() {
		t.Run("gauge_"+reservedKey, func(t *testing.T) {
			stub := &stubRecorder{}
			var gotErr error
			adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(err error) {
				gotErr = err
			}))
			require.NoError(t, err)

			adapter.Gauge("host.cpu.utilization", 10, publish.UnitPercent, map[string]string{
				"mode":      "user",
				reservedKey: "override",
			})

			require.Empty(t, stub.gaugeCalls, "expected reserved attribute sample to be rejected")
			require.ErrorIs(t, gotErr, publish.ErrReservedAttribute)
			assert.Equal(t, int64(1), adapter.Stats().ReservedAttrDrops)
		})

		t.Run("counter_"+reservedKey, func(t *testing.T) {
			stub := &stubRecorder{}
			var gotErr error
			adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(err error) {
				gotErr = err
			}))
			require.NoError(t, err)

			adapter.Counter("host.network.rx_bytes", 100, map[string]string{
				reservedKey: "override",
			})

			require.Empty(t, stub.counterCalls, "expected reserved attribute sample to be rejected")
			require.ErrorIs(t, gotErr, publish.ErrReservedAttribute)
			assert.Equal(t, int64(1), adapter.Stats().ReservedAttrDrops)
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
	require.NoError(t, err)

	adapter.Gauge("host.cpu.utilization", 50, publish.UnitPercent, nil)
	adapter.Counter("host.network.rx_bytes", 42, nil)

	assert.Equal(t, int64(2), adapter.QueueFullDrops())
	assert.Equal(t, int64(2), adapter.Stats().QueueFullDrops)
	assert.False(t, errorCallbackCalled, "ErrQueueFull must not invoke onError callback")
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
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})

	adapter, err := publish.NewAdapter(client)
	require.NoError(t, err)

	// Enqueue enough samples to overflow QueueSize=1 while the worker is blocked on the HTTP handler.
	for i := range 20 {
		adapter.Gauge("host.load.1m", float64(i), "", nil)
		adapter.Counter("host.network.rx_bytes", int64(i), nil)
	}

	require.Positive(t, adapter.QueueFullDrops(), "expected QueueFullDrops > 0 when SDK queue is saturated")
}

func TestAdapterErrorClassificationAndConcurrency(t *testing.T) {
	t.Run("closed", func(t *testing.T) {
		stub := &stubRecorder{gaugeErr: observe.ErrClosed, counterErr: observe.ErrClosed}
		var callbackCount int
		adapter, err := publish.NewAdapter(stub, publish.WithErrorHandler(func(error) { callbackCount++ }))
		require.NoError(t, err)
		adapter.Gauge("m", 1, "", nil)
		adapter.Counter("c", 1, nil)
		assert.Equal(t, int64(2), adapter.Stats().ClosedDrops)
		assert.Zero(t, callbackCount, "ErrClosed should not invoke onError")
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
		require.NoError(t, err)
		adapter.Gauge("m", 1, "", nil)
		adapter.Counter("c", 1, nil)

		stats := adapter.Stats()
		assert.Equal(t, int64(1), stats.InvalidDrops)
		assert.Equal(t, int64(1), stats.OtherErrors)
		assert.Len(t, errs, 2)
	})

	t.Run("concurrent publishes under race", func(t *testing.T) {
		stub := &stubRecorder{gaugeErr: observe.ErrQueueFull}
		adapter, err := publish.NewAdapter(stub)
		require.NoError(t, err)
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

		assert.Equal(t, int64(200), adapter.QueueFullDrops())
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
			require.NoError(t, json.Unmarshal(headerLine, &itemHeader), "unmarshal item header %q", headerLine)
			require.True(t, scanner.Scan(), "missing payload line for item %q", itemHeader.Type)
			payloadLine := scanner.Bytes()
			if itemHeader.Type != "trace_metric" {
				continue
			}
			var container struct {
				Items []map[string]any `json:"items"`
			}
			require.NoError(t, json.Unmarshal(payloadLine, &container), "unmarshal trace_metric payload")
			for _, item := range container.Items {
				name, _ := item["name"].(string)
				byName[name] = item
			}
		}
	}
	return byName
}
