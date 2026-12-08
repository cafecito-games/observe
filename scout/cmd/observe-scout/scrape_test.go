// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect/promscrape"
)

func TestScrapeDryRunCLIPlainAndJSON(t *testing.T) {
	exporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(
			"# TYPE pg_up gauge\n" +
				"pg_up 1\n" +
				"# TYPE pg_stat_database_xact_commit counter\n" +
				"pg_stat_database_xact_commit{datname=\"app\",server=\"127.0.0.1:5432\"} 420\n" +
				"# TYPE go_goroutines gauge\n" +
				"go_goroutines 18\n",
		))
	}))
	defer exporter.Close()

	// Verify dry-run never constructs an SDK client.
	var clientCreated atomic.Int32
	newApp := func(stdout, stderr *bytes.Buffer) *cliApp {
		app := newCLIApp(strings.NewReader(""), stdout, stderr)
		app.newClient = func(cfg observe.Config) (sdkClient, error) {
			clientCreated.Add(1)
			return observe.New(cfg)
		}
		return app
	}

	// Plain discovery mode.
	var stdout, stderr bytes.Buffer
	app := newApp(&stdout, &stderr)
	code := app.execute(context.Background(), []string{"scrape", "--url", exporter.URL, "--dry-run"})
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Empty(t, stderr.String())
	assert.Contains(t, stdout.String(), "gauge pg_up 1")
	assert.Contains(t, stdout.String(), "counter pg_stat_database_xact_commit")
	assert.Contains(t, stdout.String(), "prospective: 3, filtered_out: 0")
	assert.Zero(t, clientCreated.Load(), "dry-run must never create an SDK client")

	// JSON filtered mode.
	stdout.Reset()
	stderr.Reset()
	app = newApp(&stdout, &stderr)
	code = app.execute(context.Background(), []string{
		"scrape",
		"--url", exporter.URL,
		"--dry-run",
		"--json",
		"--allow", "pg_up,pg_stat_database_xact_commit",
		"--keep-labels", "datname",
	})
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Empty(t, stderr.String())

	var result promscrape.DryRunResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result))
	assert.Equal(t, exporter.URL, result.URL)
	assert.Equal(t, 3, result.TotalParsed)
	assert.Equal(t, 1, result.FilteredOut)
	require.Len(t, result.Series, 2)
	assert.Equal(t, "pg_up", result.Series[0].Name)
	assert.Equal(t, "pg_stat_database_xact_commit", result.Series[1].Name)
	assert.Equal(t, map[string]string{"datname": "app"}, result.Series[1].Attributes)
	assert.Zero(t, clientCreated.Load())
}

func TestScrapeCLIUsageErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"scrape"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeUsage, code)
	assert.Contains(t, stderr.String(), "--url")

	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"scrape", "--url", "http://127.0.0.1:9187/metrics"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitCodeUsage, code)
	assert.Contains(t, stderr.String(), "--dry-run")
}

func TestRunWiresScrapeTargetsWithServiceAndIsolatesFailures(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	ingestServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ingestServer.Close()

	var pgScrapes atomic.Int32
	pgExporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := pgScrapes.Add(1)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte("# TYPE pg_up gauge\npg_up 1\n# TYPE pg_xact counter\npg_xact " +
			string(rune('0'+min(n, 9))) + "0\n"))
	}))
	defer pgExporter.Close()

	failingExporter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failingExporter.Close()

	cfgPath := writeTempConfig(t, `
observe:
  endpoint: `+ingestServer.URL+`
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  service: host
metrics:
  interval: 25ms
  collectors: []
  scrape:
    - name: postgres
      url: `+pgExporter.URL+`
      service: postgres
      interval: 25ms
      allow: [pg_up, pg_xact]
    - name: broken
      url: `+failingExporter.URL+`
      service: broken
      interval: 25ms
      allow: [broken_up]
`)

	var (
		mu             sync.Mutex
		servicesSeen   []string
		gaugeCalls     atomic.Int32
		counterCalls   atomic.Int32
		shutdownCount  atomic.Int32
		stdout, stderr bytes.Buffer
	)

	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.newClient = func(cfg observe.Config) (sdkClient, error) {
		mu.Lock()
		servicesSeen = append(servicesSeen, cfg.Service)
		mu.Unlock()
		c, err := observe.New(cfg)
		if err != nil {
			return nil, err
		}
		return &recordingSDKClient{
			inner:         c,
			gaugeCalls:    &gaugeCalls,
			counterCalls:  &counterCalls,
			shutdownCount: &shutdownCount,
		}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.execute(ctx, []string{"run", "--config", cfgPath, "--shutdown-timeout", "2s"})
	}()

	deadline := time.Now().Add(2 * time.Second)
	for (gaugeCalls.Load() < 2 || counterCalls.Load() < 1) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case code := <-done:
		require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	case <-time.After(3 * time.Second):
		t.Fatal("run did not exit cleanly after cancel")
	}

	assert.GreaterOrEqual(t, gaugeCalls.Load(), int32(2))
	assert.GreaterOrEqual(t, counterCalls.Load(), int32(1))
	assert.Contains(t, servicesSeen, "host")
	assert.Contains(t, servicesSeen, "postgres")
	assert.Contains(t, servicesSeen, "broken")
	assert.Equal(t, int32(len(servicesSeen)), shutdownCount.Load(), "every created SDK client must be shut down")
	assert.Contains(t, stderr.String(), "promscrape:broken", "failing target error should be logged on stderr")
}
