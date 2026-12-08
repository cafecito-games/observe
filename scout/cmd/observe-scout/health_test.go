// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/promscrape"
	"github.com/cafecito-games/observe/scout/publish"
	"github.com/cafecito-games/observe/scout/tail"
)

func TestSelfObservabilityPermissionsChmod000AndRecovery(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("skipping chmod 000 permission test when running as root")
	}
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	dir := t.TempDir()
	logPath := filepath.Join(dir, "secure.log")
	require.NoError(t, os.WriteFile(logPath, []byte(strings.Repeat("a", 64)+"\n"), 0o600))
	require.NoError(t, os.Chmod(logPath, 0o000))
	t.Cleanup(func() {
		_ = os.Chmod(logPath, 0o600)
	})

	watcher, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{
			{
				Name:  "secure",
				Paths: []string{filepath.Join(dir, "*.log")},
			},
		},
		FingerprintBytes: 16,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     15 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, func(_ context.Context, _ tail.Record) error {
		return nil
	})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- watcher.Run(ctx)
	}()
	defer func() {
		cancel()
		<-watchDone
	}()

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		SourcesMatched: func() map[string]int {
			return watcher.Stats().SourcesMatched
		},
		UnreadableFiles: func() map[string]int {
			return watcher.Stats().UnreadableFilesBySource
		},
	})

	// Wait until the watcher observes the unreadable chmod-000 file.
	require.Eventually(t, func() bool {
		sink := collect.NewRecordingSink()
		require.NoError(t, scout.Collect(context.Background(), sink))
		sample, ok := sink.Find(collect.MetricScoutUnreadableFiles, map[string]string{"source": "secure"})
		return ok && sample.Value == 1
	}, 2*time.Second, 15*time.Millisecond, "expected host.scout.unreadable_files{source=secure} == 1")

	// Also verify `observe-scout health --json` reports the same unreadable count locally.
	cfgPath := writeTempConfig(t, `
observe:
  endpoint: http://127.0.0.1:1
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: [host]
logs:
  checkpoint_path: `+filepath.Join(dir, "offsets.json")+`
  fingerprint_bytes: 16
  sources:
    - name: secure
      paths: [`+filepath.Join(dir, "*.log")+`]
`)
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"health", "--json", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	var healthSnap collect.ScoutHealthSnapshot
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &healthSnap))
	assert.Equal(t, 1, healthSnap.SourcesMatched["secure"])
	assert.Equal(t, 1, healthSnap.UnreadableFiles["secure"])

	// Make the file readable again; unreadable_files must return to 0.
	require.NoError(t, os.Chmod(logPath, 0o644))

	require.Eventually(t, func() bool {
		sink := collect.NewRecordingSink()
		require.NoError(t, scout.Collect(context.Background(), sink))
		sample, ok := sink.Find(collect.MetricScoutUnreadableFiles, map[string]string{"source": "secure"})
		return ok && sample.Value == 0
	}, 2*time.Second, 15*time.Millisecond, "expected host.scout.unreadable_files{source=secure} to return to 0 after chmod")

	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"health", "--json", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &healthSnap))
	assert.Equal(t, 1, healthSnap.SourcesMatched["secure"])
	assert.Equal(t, 0, healthSnap.UnreadableFiles["secure"])
}

type stubLogDeliveryClient struct {
	logFn   func(ctx context.Context, record observe.LogRecord) error
	flushFn func(ctx context.Context) error
}

func (s *stubLogDeliveryClient) Log(ctx context.Context, record observe.LogRecord) error {
	if s.logFn != nil {
		return s.logFn(ctx, record)
	}
	return nil
}

func (s *stubLogDeliveryClient) Flush(ctx context.Context) error {
	if s.flushFn != nil {
		return s.flushFn(ctx)
	}
	return nil
}

func TestSelfObservabilityDropReasonsOverLengthValidationAndRotated(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	// First line is valid (longer than fingerprint_bytes=16), second line exceeds maxLineBytes=64.
	validLine := "info normal line long enough for fingerprint\n"
	oversizedLine := strings.Repeat("x", 120) + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(validLine+oversizedLine), 0o600))

	var logCalls atomic.Int32
	client := &stubLogDeliveryClient{
		logFn: func(_ context.Context, record observe.LogRecord) error {
			call := logCalls.Add(1)
			if call == 1 {
				// Reject the valid line with ErrInvalidTelemetry -> validation drop.
				return observe.ErrInvalidTelemetry
			}
			// Simulate queue-full backpressure on the second delivery so we can rotate while paused.
			if call == 2 {
				return observe.ErrQueueFull
			}
			return nil
		},
	}

	pausedOnce := make(chan struct{}, 1)
	resumePause := make(chan struct{})
	publisher, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:           client,
		BatchSize:        10,
		FlushInterval:    time.Hour,
		BackoffInitial:   time.Millisecond,
		BackoffMax:       time.Millisecond,
		FingerprintBytes: 16,
		WarnFunc:         func(string) {},
		Sleep: func(ctx context.Context, _ time.Duration) error {
			select {
			case pausedOnce <- struct{}{}:
			default:
			}
			select {
			case <-resumePause:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	require.NoError(t, err)

	watcher, err := tail.NewWatcher(tail.WatcherConfig{
		Sources: []tail.SourceConfig{
			{
				Name:  "app",
				Paths: []string{logPath},
			},
		},
		FingerprintBytes: 16,
		MaxLineBytes:     64,
		RescanInterval:   20 * time.Millisecond,
		PollInterval:     15 * time.Millisecond,
		WarnFunc:         func(string) {},
	}, publisher.Handle)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	watchDone := make(chan error, 1)
	go func() {
		watchDone <- watcher.Run(ctx)
	}()
	defer func() {
		cancel()
		<-watchDone
	}()

	// Wait for the over-length line and the validation rejection to be recorded.
	require.Eventually(t, func() bool {
		return watcher.Stats().LinesDropped >= 1 && publisher.Stats().LinesDropped >= 1
	}, 2*time.Second, 15*time.Millisecond)

	// Append a third line that triggers ErrQueueFull pause, then rotate the file while paused.
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	_, err = f.WriteString("second line triggers backpressure pause\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	select {
	case <-pausedOnce:
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for publisher backpressure pause")
	}

	// Rotate the file away while paused.
	require.NoError(t, os.Rename(logPath, logPath+".1"))
	require.NoError(t, os.WriteFile(logPath, []byte("brand new rotated file header content\n"), 0o600))
	close(resumePause)

	require.Eventually(t, func() bool {
		return publisher.Stats().RotatedWhilePaused >= 1
	}, 2*time.Second, 15*time.Millisecond)

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		LinesDropped: func() map[collect.DropReason]int64 {
			pubStats := publisher.Stats()
			return map[collect.DropReason]int64{
				collect.DropReasonOverLength:         watcher.Stats().LinesDropped,
				collect.DropReasonValidation:         pubStats.LinesDropped,
				collect.DropReasonRotatedWhilePaused: pubStats.RotatedWhilePaused,
			}
		},
	})

	sink := collect.NewRecordingSink()
	require.NoError(t, scout.Collect(context.Background(), sink))

	dropped := sink.ByName(collect.MetricScoutLinesDropped)
	require.Len(t, dropped, len(collect.ValidDropReasons()))
	for _, sample := range dropped {
		assert.True(t, collect.IsValidDropReason(collect.DropReason(sample.Attributes["reason"])))
	}

	overLen, ok := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(collect.DropReasonOverLength)})
	require.True(t, ok)
	assert.Equal(t, int64(1), overLen.Delta)

	validation, ok := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(collect.DropReasonValidation)})
	require.True(t, ok)
	assert.Equal(t, int64(1), validation.Delta)

	rotated, ok := sink.Find(collect.MetricScoutLinesDropped, map[string]string{"reason": string(collect.DropReasonRotatedWhilePaused)})
	require.True(t, ok)
	assert.Equal(t, int64(1), rotated.Delta)
}

func TestSelfObservabilityLogsShippedFlushFailuresAndScrapeErrors(t *testing.T) {
	var flushCalls atomic.Int32
	logClient := &stubLogDeliveryClient{
		flushFn: func(_ context.Context) error {
			if flushCalls.Add(1) == 1 {
				return errors.New("upstream 503")
			}
			return nil
		},
	}

	publisher, err := publish.NewLogPublisher(publish.LogPublisherConfig{
		Client:         logClient,
		BatchSize:      2,
		FlushInterval:  time.Hour,
		BackoffInitial: time.Millisecond,
		BackoffMax:     time.Millisecond,
		WarnFunc:       func(string) {},
		Sleep:          func(context.Context, time.Duration) error { return nil },
	})
	require.NoError(t, err)

	require.NoError(t, publisher.Handle(context.Background(), tail.Record{Source: "app", Body: "line 1", Severity: "info"}))
	require.NoError(t, publisher.Handle(context.Background(), tail.Record{Source: "app", Body: "line 2", Severity: "info"}))

	failingServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failingServer.Close()

	scraper, err := promscrape.New(promscrape.Config{
		Name:       "postgres",
		URL:        failingServer.URL,
		Allow:      []string{"pg_up"},
		HTTPClient: failingServer.Client(),
	})
	require.NoError(t, err)

	scrapeSink := collect.NewRecordingSink()
	require.Error(t, scraper.Collect(context.Background(), scrapeSink))

	scout := collect.NewScoutCollector(collect.ScoutConfig{
		LogsShipped: func() int64 { return publisher.Stats().LogsShipped },
		FlushFailures: func() int64 {
			return publisher.Stats().FlushFailures
		},
		ScrapeErrors: func() map[string]int64 {
			return map[string]int64{scraper.TargetName(): scraper.Stats().ScrapeErrors}
		},
	})

	sink := collect.NewRecordingSink()
	require.NoError(t, scout.Collect(context.Background(), sink))

	shipped, ok := sink.Find(collect.MetricScoutLogsShipped, nil)
	require.True(t, ok)
	assert.Equal(t, int64(2), shipped.Delta)

	flushFail, ok := sink.Find(collect.MetricScoutFlushFailures, nil)
	require.True(t, ok)
	assert.Equal(t, int64(1), flushFail.Delta)

	scrapeErr, ok := sink.Find(collect.MetricScoutScrapeErrors, map[string]string{"target": "postgres"})
	require.True(t, ok)
	assert.Equal(t, int64(1), scrapeErr.Delta)

	// Second tick with another scrape failure: delta must be 1 (not 2) and logs_shipped delta must be 0.
	require.Error(t, scraper.Collect(context.Background(), scrapeSink))
	sink.Reset()
	require.NoError(t, scout.Collect(context.Background(), sink))

	scrapeErr, ok = sink.Find(collect.MetricScoutScrapeErrors, map[string]string{"target": "postgres"})
	require.True(t, ok)
	assert.Equal(t, int64(1), scrapeErr.Delta)

	shipped, ok = sink.Find(collect.MetricScoutLogsShipped, nil)
	require.True(t, ok)
	assert.Equal(t, int64(0), shipped.Delta)
}

type orderedMetricCall struct {
	name  string
	value float64
	delta int64
}

type queuePressureSDKClient struct {
	mu       sync.Mutex
	calls    []orderedMetricCall
	stats    observe.Stats
	dropSelf bool
}

func (c *queuePressureSDKClient) RecordGauge(_ context.Context, name string, value float64, _ string, _ observe.Attributes) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, orderedMetricCall{name: name, value: value})
	if c.dropSelf && strings.HasPrefix(name, "host.scout.") {
		return observe.ErrQueueFull
	}
	return nil
}

func (c *queuePressureSDKClient) RecordCounter(_ context.Context, name string, value int64, _ observe.Attributes) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, orderedMetricCall{name: name, delta: value})
	if c.dropSelf && strings.HasPrefix(name, "host.scout.") {
		return observe.ErrQueueFull
	}
	return nil
}

func (c *queuePressureSDKClient) Log(context.Context, observe.LogRecord) error {
	return nil
}

func (c *queuePressureSDKClient) Flush(context.Context) error {
	return nil
}

func (c *queuePressureSDKClient) Stats() observe.Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

func (c *queuePressureSDKClient) Shutdown(context.Context) error {
	return nil
}

func (c *queuePressureSDKClient) snapshotCalls() []orderedMetricCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]orderedMetricCall, len(c.calls))
	copy(out, c.calls)
	return out
}

func TestRunSelfObservabilityAlwaysRegisteredAndEnqueuedAfterHostUnderQueuePressure(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	// Explicitly configure only [cpu] (omitting scout) to verify scout remains
	// always registered and publishes host.scout.* after host telemetry.
	cfgPath := writeTempConfig(t, `
observe:
  endpoint: http://127.0.0.1:1
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  interval: 25ms
  collectors: [cpu]
`)

	fakeSDK := &queuePressureSDKClient{
		stats: observe.Stats{
			Enqueued: 100,
			Sent:     20,
			Failed:   5,
		},
		dropSelf: true,
	}

	var cpuRuns atomic.Int32
	registry := collect.NewRegistry()
	require.NoError(t, registry.Register(testMetricCollector{name: "cpu", runs: &cpuRuns}))

	var stdout, stderr bytes.Buffer
	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.registry = registry
	app.newClient = func(observe.Config) (sdkClient, error) {
		return fakeSDK, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.execute(ctx, []string{"run", "--json", "--config", cfgPath, "--shutdown-timeout", "2s"})
	}()

	require.Eventually(t, func() bool {
		for _, call := range fakeSDK.snapshotCalls() {
			if call.name == collect.MetricScoutUptimeSeconds {
				return true
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond, "expected scout self-observability metrics to publish even when omitted from metrics.collectors")

	cancel()
	select {
	case code := <-done:
		require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	case <-time.After(3 * time.Second):
		require.Fail(t, "run did not stop in time")
	}

	calls := fakeSDK.snapshotCalls()
	// Verify in the first tick: host.cpu.utilization arrives strictly before the first host.scout.* sample.
	firstHostIdx := -1
	firstScoutIdx := -1
	var observedQueueDepth float64
	foundQueueDepth := false
	for i, call := range calls {
		if call.name == "host.cpu.utilization" && firstHostIdx == -1 {
			firstHostIdx = i
		}
		if strings.HasPrefix(call.name, "host.scout.") && firstScoutIdx == -1 {
			firstScoutIdx = i
		}
		if call.name == collect.MetricScoutQueueDepth {
			observedQueueDepth = call.value
			foundQueueDepth = true
		}
	}
	require.NotEqual(t, -1, firstHostIdx)
	require.NotEqual(t, -1, firstScoutIdx)
	assert.Less(t, firstHostIdx, firstScoutIdx, "host telemetry must be enqueued before self-metrics within a tick")
	require.True(t, foundQueueDepth)
	assert.Equal(t, float64(75), observedQueueDepth, "host.scout.queue_depth must match sdk.Stats() (Enqueued - Sent - Failed)")

	// Verify run --json output contains valid JSON with status and matching health summary.
	var payload runResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &payload), "raw=%q", stdout.String())
	assert.Equal(t, "stopped", payload.Status)
	require.NotNil(t, payload.Health)
	assert.Equal(t, uint64(75), payload.Health.QueueDepth)
	assert.GreaterOrEqual(t, payload.Health.UptimeSeconds, float64(0))
}

type failingTestCollector struct {
	name string
}

func (c failingTestCollector) Name() string { return c.name }
func (c failingTestCollector) Collect(context.Context, collect.Sink) error {
	return errors.New("collector exploded")
}

func TestHealthCommandJSONWhenServerUnreachableAndNoSecretLeak(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	dir := t.TempDir()
	cfgPath := writeTempConfig(t, `
observe:
  endpoint: http://127.0.0.1:1
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: [cpu, memory]
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
      allow: [pg_up]
logs:
  checkpoint_path: `+filepath.Join(dir, "offsets.json")+`
  sources:
    - name: missing
      paths: [`+filepath.Join(dir, "does-not-exist-*.log")+`]
`)

	var cpuRuns atomic.Int32
	registry := collect.NewRegistry()
	require.NoError(t, registry.Register(testMetricCollector{name: "cpu", runs: &cpuRuns}))
	require.NoError(t, registry.Register(failingTestCollector{name: "memory"}))

	var stdout, stderr bytes.Buffer
	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.registry = registry

	code := app.execute(context.Background(), []string{"health", "--json", "--config", cfgPath})
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Empty(t, stderr.String())
	assert.NotContains(t, stdout.String(), testSecretKey)
	assert.NotContains(t, stderr.String(), testSecretKey)

	var snap collect.ScoutHealthSnapshot
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &snap), "raw=%q", stdout.String())
	assert.Equal(t, 0, snap.SourcesMatched["missing"])
	assert.Contains(t, snap.SourcesMatched, "missing")
	assert.Equal(t, 0, snap.UnreadableFiles["missing"])
	assert.Equal(t, int64(1), snap.CollectorErrors["memory"])
	assert.Equal(t, int64(0), snap.ScrapeErrors["postgres"])
	assert.Equal(t, uint64(0), snap.QueueDepth)
	assert.GreaterOrEqual(t, snap.UptimeSeconds, float64(0))
	for _, reason := range collect.ValidDropReasons() {
		assert.Contains(t, snap.LinesDropped, reason)
	}

	// Human-readable output without --json also succeeds cleanly.
	stdout.Reset()
	stderr.Reset()
	code = app.execute(context.Background(), []string{"health", "--config", cfgPath})
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Empty(t, stderr.String())
	assert.Contains(t, stdout.String(), "source missing: matched=0 unreadable=0")
	assert.Contains(t, stdout.String(), "collector_errors memory: 1")
	assert.NotContains(t, stdout.String(), testSecretKey)
}
