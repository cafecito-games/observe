// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
	"github.com/cafecito-games/observe/scout/config"
	"github.com/cafecito-games/observe/scout/publish"
	"github.com/cafecito-games/observe/scout/tail/checkpoint"
)

const testSecretKey = "super-secret-scout-key-do-not-leak-98765"

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "observe-scout.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestValidateValidTestdataExitsZeroAndEmptyStderr(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	validPath := filepath.Join("..", "..", "testdata", "valid.yaml")

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"validate", "--config", validPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Empty(t, stderr.String())
	assert.Contains(t, stdout.String(), "valid")
}

func TestValidateJSONSuccessAndFailure(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	validPath := filepath.Join("..", "..", "testdata", "valid.yaml")
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"validate", "--json", "--config", validPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Empty(t, stderr.String())

	var okPayload validateResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &okPayload), "raw=%q", stdout.String())
	assert.True(t, okPayload.Valid)

	// Failure case: unknown YAML field.
	badPath := writeTempConfig(t, `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  unknown_extra_field: 123
`)
	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"validate", "--json", "--config", badPath}, strings.NewReader(""), &stdout, &stderr)
	require.NotEqual(t, exitCodeOK, code)

	var errPayload validateResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &errPayload), "raw=%q", stdout.String())
	assert.False(t, errPayload.Valid)
	assert.Contains(t, errPayload.Error, "unknown_extra_field")
	assert.Contains(t, stderr.String(), "unknown_extra_field")
}

func TestCLIFailClosedCases(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	cases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name:      "malformed yaml",
			yaml:      "observe:\n  endpoint: [\n",
			wantField: "line",
		},
		{
			name: "unknown field",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  extra_bogus: yes
`,
			wantField: "extra_bogus",
		},
		{
			name: "empty endpoint",
			yaml: `
observe:
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`,
			wantField: "observe.endpoint",
		},
		{
			name: "empty project_id",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`,
			wantField: "observe.project_id",
		},
		{
			name: "empty project_key_env",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
`,
			wantField: "observe.project_key_env",
		},
		{
			name: "interval zero",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  interval: 0s
`,
			wantField: "metrics.interval",
		},
		{
			name: "unknown collector",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: [bogus_collector]
`,
			wantField: "metrics.collectors",
		},
		{
			name: "nothing to publish",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  collectors: []
`,
			wantField: "metrics.collectors",
		},
		{
			name: "scrape missing allow",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  scrape:
    - name: postgres
      url: http://127.0.0.1:9187/metrics
`,
			wantField: "allow",
		},
		{
			name: "duplicate log source name",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: dup
      paths: [/tmp/a.log]
    - name: dup
      paths: [/tmp/b.log]
`,
			wantField: "logs.sources",
		},
		{
			name: "log source empty paths",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: app
      paths: []
`,
			wantField: "paths",
		},
		{
			name: "log source bad format",
			yaml: `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  sources:
    - name: app
      paths: [/tmp/a.log]
      format: csv
`,
			wantField: "format",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := writeTempConfig(t, tc.yaml)
			for _, subcmd := range []string{"validate", "run"} {
				var stdout, stderr bytes.Buffer
				code := runCLI(context.Background(), []string{subcmd, "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
				assert.NotEqual(t, exitCodeOK, code, "%s exited 0 for %q", subcmd, tc.name)
				assert.Contains(t, stderr.String(), tc.wantField, "%s stderr", subcmd)
				assert.Empty(t, stdout.String(), "%s wrote unexpected stdout on plain error", subcmd)
			}
		})
	}
}

// TestRegressionIssue8_CLIUnsetProjectKeyEnvFailsClosed verifies that neither
// validate nor run starts when observe.project_key_env names an unset variable.
func TestRegressionIssue8_CLIUnsetProjectKeyEnvFailsClosed(t *testing.T) {
	cfgPath := writeTempConfig(t, `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_UNSET_REGRESSION_8
`)

	for _, subcmd := range []string{"validate", "run"} {
		var stdout, stderr bytes.Buffer
		code := runCLI(context.Background(), []string{subcmd, "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
		require.NotEqual(t, exitCodeOK, code, "%s exited 0 with unset project_key_env", subcmd)
		assert.Contains(t, stderr.String(), "OBSERVE_SCOUT_UNSET_REGRESSION_8", "%s stderr", subcmd)
	}
}

func TestCheckpointDirNotWritableWarnOnValidateFailOnRun(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	logDir := t.TempDir()
	logFile := filepath.Join(logDir, "app.log")
	require.NoError(t, os.WriteFile(logFile, []byte("hello\n"), 0o600))

	cfgPath := writeTempConfig(t, `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  checkpoint_path: `+filepath.Join(missingDir, "offsets.json")+`
  sources:
    - name: app
      paths: [`+logFile+`]
`)

	// validate warns on stderr and exits 0 without creating missingDir.
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"validate", "--json", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Contains(t, stderr.String(), "logs.checkpoint_path")
	_, err := os.Stat(missingDir)
	require.ErrorIs(t, err, os.ErrNotExist, "validate must be read-only and not create %q", missingDir)

	// run fails closed (exits non-zero) and does not create missingDir.
	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"run", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
	require.NotEqual(t, exitCodeOK, code)
	assert.Contains(t, stderr.String(), "logs.checkpoint_path")
}

func TestZeroGlobMatchesWarnsNotError(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	checkpointDir := t.TempDir()
	emptyLogDir := t.TempDir()
	cfgPath := writeTempConfig(t, `
observe:
  endpoint: https://observe.internal:8080
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
logs:
  checkpoint_path: `+filepath.Join(checkpointDir, "offsets.json")+`
  sources:
    - name: pending-app
      paths: [`+filepath.Join(emptyLogDir, "*.log")+`]
`)

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"validate", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	assert.Contains(t, stderr.String(), "zero files")
}

func TestSecretNeverAppearsInAnyCommandOutput(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	validPath := filepath.Join("..", "..", "testdata", "valid.yaml")
	invalidPath := writeTempConfig(t, `
observe:
  endpoint: not-a-valid-url
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`)

	invocations := [][]string{
		{"version"},
		{"version", "--json"},
		{"validate", "--config", validPath},
		{"validate", "--json", "--config", validPath},
		{"validate", "--config", invalidPath},
		{"validate", "--json", "--config", invalidPath},
		{"run", "--config", invalidPath},
		{"run", "--json", "--config", invalidPath},
		{"run", "--config", validPath},
		{"run", "--json", "--config", validPath},
	}

	for _, args := range invocations {
		ctx, cancel := context.WithCancel(context.Background())
		if args[0] == "run" {
			cancel()
		}
		var stdout, stderr bytes.Buffer
		_ = runCLI(ctx, args, strings.NewReader(""), &stdout, &stderr)
		cancel()

		assert.NotContains(t, stdout.String(), testSecretKey, "command %v leaked secret on stdout", args)
		assert.NotContains(t, stderr.String(), testSecretKey, "command %v leaked secret on stderr", args)
	}
}

func TestVersionCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"version"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code)
	assert.Empty(t, stderr.String())
	assert.Contains(t, stdout.String(), "observe-scout")

	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"version", "--json"}, strings.NewReader(""), &stdout, &stderr)
	require.Equal(t, exitCodeOK, code)

	var info versionInfo
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &info))
	assert.NotEmpty(t, info.GoVersion)
}

func TestRunShutdownOnSIGTERMAndIdempotentSecondShutdown(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	// Point at a guaranteed-unreachable local endpoint.
	cfgPath := writeTempConfig(t, `
observe:
  endpoint: http://127.0.0.1:1
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
`)

	// Part 1: verify in-process that Shutdown is called once and a second Shutdown is a no-op.
	var createdClient *observe.Client
	var shutdownCount atomic.Int32
	var stdout, stderr bytes.Buffer
	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.newClient = func(cfg observe.Config) (sdkClient, error) {
		c, err := observe.New(cfg)
		if err != nil {
			return nil, err
		}
		createdClient = c
		return &countingClient{inner: c, shutdownCount: &shutdownCount}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.execute(ctx, []string{"run", "--config", cfgPath, "--shutdown-timeout", "2s"})
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case code := <-done:
		require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	case <-time.After(3 * time.Second):
		require.Fail(t, "run did not shut down within timeout")
	}

	assert.Equal(t, int32(1), shutdownCount.Load())
	require.NotNil(t, createdClient)
	// Second Shutdown directly on the SDK client must be a no-op returning nil.
	assert.NoError(t, createdClient.Shutdown(context.Background()))

	// Part 2: build the real binary and send an actual SIGTERM to verify OS signal handling.
	binPath := filepath.Join(t.TempDir(), "observe-scout")
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	out, err := buildCmd.CombinedOutput()
	require.NoError(t, err, "build observe-scout binary:\n%s", out)

	proc := exec.Command(binPath, "run", "--config", cfgPath, "--shutdown-timeout", "2s")
	proc.Env = append(os.Environ(), "OBSERVE_SCOUT_PROJECT_KEY="+testSecretKey)
	var procOut bytes.Buffer
	// SIGTERM delivered before main's signal.NotifyContext registers it kills
	// the child by default disposition, which would read as a shutdown-handling
	// regression rather than a race. Wait for run's startup line instead of
	// sleeping: it is written after the handler is installed, so observing it
	// proves the child is ready to be signalled.
	procErr := newOutputWatcher("observe-scout running:")
	proc.Stdout = &procOut
	proc.Stderr = procErr

	require.NoError(t, proc.Start())

	select {
	case <-procErr.Matched():
	case <-time.After(30 * time.Second):
		_ = proc.Process.Kill()
		require.FailNow(t, "observe-scout never reported that it was running",
			"stderr=%q", procErr.String())
	}

	require.NoError(t, proc.Process.Signal(syscall.SIGTERM))

	waitCh := make(chan error, 1)
	go func() { waitCh <- proc.Wait() }()

	select {
	case err := <-waitCh:
		require.NoError(t, err, "observe-scout did not exit 0 on SIGTERM (stderr=%q)", procErr.String())
	case <-time.After(5 * time.Second):
		_ = proc.Process.Kill()
		require.Fail(t, "observe-scout did not exit within timeout after SIGTERM")
	}
}

// outputWatcher is a concurrency-safe io.Writer for an exec.Cmd output stream
// that records everything written and closes Matched once a substring appears.
// exec.Cmd writes to a non-*os.File stream from its own goroutine, so the
// buffer cannot be read directly while the child runs.
type outputWatcher struct {
	substring string
	matched   chan struct{}

	mu       sync.Mutex
	buffer   bytes.Buffer
	reported bool
}

func newOutputWatcher(substring string) *outputWatcher {
	return &outputWatcher{substring: substring, matched: make(chan struct{})}
}

func (w *outputWatcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buffer.Write(p)
	if !w.reported && strings.Contains(w.buffer.String(), w.substring) {
		w.reported = true
		close(w.matched)
	}
	return n, err
}

// Matched is closed once the watched substring has been written.
func (w *outputWatcher) Matched() <-chan struct{} {
	return w.matched
}

func (w *outputWatcher) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.String()
}

type countingClient struct {
	inner         *observe.Client
	shutdownCount *atomic.Int32
}

func (c *countingClient) RecordGauge(ctx context.Context, name string, value float64, unit string, attributes observe.Attributes) error {
	return c.inner.RecordGauge(ctx, name, value, unit, attributes)
}

func (c *countingClient) RecordCounter(ctx context.Context, name string, value int64, attributes observe.Attributes) error {
	return c.inner.RecordCounter(ctx, name, value, attributes)
}

func (c *countingClient) Log(ctx context.Context, record observe.LogRecord) error {
	return c.inner.Log(ctx, record)
}

func (c *countingClient) Flush(ctx context.Context) error {
	return c.inner.Flush(ctx)
}

func (c *countingClient) Stats() observe.Stats {
	return c.inner.Stats()
}

func (c *countingClient) Shutdown(ctx context.Context) error {
	c.shutdownCount.Add(1)
	return c.inner.Shutdown(ctx)
}

type testMetricCollector struct {
	name string
	runs *atomic.Int32
}

func (c testMetricCollector) Name() string { return c.name }

func (c testMetricCollector) Collect(_ context.Context, sink collect.Sink) error {
	c.runs.Add(1)
	sink.Gauge("host.cpu.utilization", 33.5, publish.UnitPercent, map[string]string{"mode": "user"})
	sink.Counter("host.network.rx_bytes", 100, map[string]string{"interface": "eth0"})
	return nil
}

func TestRunExecutesRegisteredCollectorsAndStopsCleanly(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	var envelopesReceived atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		envelopesReceived.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	cfgPath := writeTempConfig(t, `
observe:
  endpoint: `+server.URL+`
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
metrics:
  interval: 20ms
  collectors: [cpu]
`)

	var (
		runs          atomic.Int32
		gaugeCalls    atomic.Int32
		counterCalls  atomic.Int32
		shutdownCount atomic.Int32
		stdout        bytes.Buffer
		stderr        bytes.Buffer
	)

	registry := collect.NewRegistry()
	require.NoError(t, registry.Register(testMetricCollector{name: "cpu", runs: &runs}))

	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.registry = registry
	app.newClient = func(cfg observe.Config) (sdkClient, error) {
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
	for runs.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()

	select {
	case code := <-done:
		require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	case <-time.After(3 * time.Second):
		require.Fail(t, "run did not exit after cancellation")
	}

	assert.GreaterOrEqual(t, runs.Load(), int32(2))
	assert.GreaterOrEqual(t, gaugeCalls.Load(), int32(2))
	assert.GreaterOrEqual(t, counterCalls.Load(), int32(2))
	assert.Equal(t, int32(1), shutdownCount.Load())
	assert.GreaterOrEqual(t, envelopesReceived.Load(), int32(1))
}

type recordingSDKClient struct {
	inner         *observe.Client
	gaugeCalls    *atomic.Int32
	counterCalls  *atomic.Int32
	shutdownCount *atomic.Int32
}

func (c *recordingSDKClient) RecordGauge(ctx context.Context, name string, value float64, unit string, attributes observe.Attributes) error {
	c.gaugeCalls.Add(1)
	return c.inner.RecordGauge(ctx, name, value, unit, attributes)
}

func (c *recordingSDKClient) RecordCounter(ctx context.Context, name string, value int64, attributes observe.Attributes) error {
	c.counterCalls.Add(1)
	return c.inner.RecordCounter(ctx, name, value, attributes)
}

func (c *recordingSDKClient) Log(ctx context.Context, record observe.LogRecord) error {
	return c.inner.Log(ctx, record)
}

func (c *recordingSDKClient) Flush(ctx context.Context) error {
	return c.inner.Flush(ctx)
}

func (c *recordingSDKClient) Stats() observe.Stats {
	return c.inner.Stats()
}

func (c *recordingSDKClient) Shutdown(ctx context.Context) error {
	c.shutdownCount.Add(1)
	return c.inner.Shutdown(ctx)
}

func TestBuildCollectorRegistryRegistersDiskAndNetwork(t *testing.T) {
	cfg := config.DefaultConfig()
	tracker := delta.New()

	registry, err := buildCollectorRegistry(&cfg, tracker)
	require.NoError(t, err)

	built, err := registry.Build([]string{"disk", "network"})
	require.NoError(t, err)
	require.Len(t, built, 2)
	assert.Equal(t, "disk", built[0].Name())
	assert.Equal(t, "network", built[1].Name())
}

func TestRunWiresLogSourcesPerServiceAndCheckpointsAfterFlush(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	var envelopesReceived atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		envelopesReceived.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	dir := t.TempDir()
	logPath := filepath.Join(dir, "nginx.log")
	cpPath := filepath.Join(dir, "offsets.json")
	content := "nginx access log line 1 with padding to exceed fingerprint bytes\n" +
		"nginx access log line 2 with padding to exceed fingerprint bytes\n"
	require.NoError(t, os.WriteFile(logPath, []byte(content), 0o600))

	cfgPath := writeTempConfig(t, `
observe:
  endpoint: `+server.URL+`
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  service: host
metrics:
  interval: 10s
  collectors: []
logs:
  checkpoint_path: `+cpPath+`
  fingerprint_bytes: 32
  batch_size: 2
  flush_interval: 50ms
  sources:
    - name: nginx
      paths: [`+logPath+`]
      service: nginx
      format: plain
      default_severity: info
`)

	var (
		mu             sync.Mutex
		servicesSeen   []string
		stdout, stderr bytes.Buffer
	)

	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.newClient = func(cfg observe.Config) (sdkClient, error) {
		mu.Lock()
		servicesSeen = append(servicesSeen, cfg.Service)
		mu.Unlock()
		return observe.New(cfg)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.execute(ctx, []string{"run", "--config", cfgPath, "--shutdown-timeout", "2s"})
	}()

	id, ok, err := checkpoint.Identify(logPath, 32)
	require.NoError(t, err)
	require.True(t, ok)

	require.Eventually(t, func() bool {
		store, openErr := checkpoint.Open(cpPath, 32)
		if openErr != nil {
			return false
		}
		offset, found := store.Offset(id)
		return found && offset == int64(len(content))
	}, 3*time.Second, 20*time.Millisecond)

	cancel()
	select {
	case code := <-done:
		require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	case <-time.After(3 * time.Second):
		require.Fail(t, "run did not exit cleanly after cancel")
	}

	assert.Contains(t, servicesSeen, "host")
	assert.Contains(t, servicesSeen, "nginx")
	assert.GreaterOrEqual(t, envelopesReceived.Load(), int32(1))
}

func TestRunShutdownWithUnreachableServerExitsZeroWithinBudgetWithoutCheckpointing(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	block := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer func() {
		close(block)
		server.Close()
	}()

	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	cpPath := filepath.Join(dir, "offsets.json")
	content := "unflushed line 1 with padding to exceed fingerprint bytes\n"
	require.NoError(t, os.WriteFile(logPath, []byte(content), 0o600))

	cfgPath := writeTempConfig(t, `
observe:
  endpoint: `+server.URL+`
  project_id: "2"
  project_key_env: OBSERVE_SCOUT_PROJECT_KEY
  service: host
metrics:
  interval: 10s
  collectors: []
logs:
  checkpoint_path: `+cpPath+`
  fingerprint_bytes: 32
  batch_size: 10
  flush_interval: 1h
  sources:
    - name: app
      paths: [`+logPath+`]
      service: app
`)

	var (
		logEnqueued    atomic.Int32
		stdout, stderr bytes.Buffer
	)

	app := newCLIApp(strings.NewReader(""), &stdout, &stderr)
	app.newClient = func(cfg observe.Config) (sdkClient, error) {
		c, err := observe.New(cfg)
		if err != nil {
			return nil, err
		}
		return &logCountingClient{inner: c, logCalls: &logEnqueued}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		done <- app.execute(ctx, []string{"run", "--config", cfgPath, "--shutdown-timeout", "150ms"})
	}()

	require.Eventually(t, func() bool {
		return logEnqueued.Load() >= 1
	}, 2*time.Second, 10*time.Millisecond)

	start := time.Now()
	cancel()

	select {
	case code := <-done:
		require.Equal(t, exitCodeOK, code, "stderr=%q", stderr.String())
	case <-time.After(2 * time.Second):
		require.Fail(t, "run did not exit within shutdown budget")
	}
	assert.Less(t, time.Since(start), time.Second)
	assert.Contains(t, stderr.String(), "1 log record(s) left unflushed")

	_, statErr := os.Stat(cpPath)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "checkpoint must not be written for unflushed records")
}

type logCountingClient struct {
	inner    *observe.Client
	logCalls *atomic.Int32
}

func (c *logCountingClient) RecordGauge(ctx context.Context, name string, value float64, unit string, attributes observe.Attributes) error {
	return c.inner.RecordGauge(ctx, name, value, unit, attributes)
}

func (c *logCountingClient) RecordCounter(ctx context.Context, name string, value int64, attributes observe.Attributes) error {
	return c.inner.RecordCounter(ctx, name, value, attributes)
}

func (c *logCountingClient) Log(ctx context.Context, record observe.LogRecord) error {
	err := c.inner.Log(ctx, record)
	if err == nil {
		c.logCalls.Add(1)
	}
	return err
}

func (c *logCountingClient) Flush(ctx context.Context) error {
	return c.inner.Flush(ctx)
}

func (c *logCountingClient) Stats() observe.Stats {
	return c.inner.Stats()
}

func (c *logCountingClient) Shutdown(ctx context.Context) error {
	return c.inner.Shutdown(ctx)
}

type stubResetSDKClient struct {
	shutdownCalls atomic.Int32
	blockOnce     atomic.Bool
}

func (s *stubResetSDKClient) RecordGauge(context.Context, string, float64, string, observe.Attributes) error {
	return nil
}

func (s *stubResetSDKClient) RecordCounter(context.Context, string, int64, observe.Attributes) error {
	return nil
}

func (s *stubResetSDKClient) Log(context.Context, observe.LogRecord) error {
	return nil
}

func (s *stubResetSDKClient) Flush(context.Context) error {
	return nil
}

func (s *stubResetSDKClient) Stats() observe.Stats {
	return observe.Stats{}
}

func (s *stubResetSDKClient) Shutdown(ctx context.Context) error {
	s.shutdownCalls.Add(1)
	if s.blockOnce.CompareAndSwap(true, false) {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func TestManagedClientResetRetainsInterruptedRetiredClientForShutdown(t *testing.T) {
	first := &stubResetSDKClient{}
	first.blockOnce.Store(true)
	second := &stubResetSDKClient{}

	var created atomic.Int32
	mc, err := newManagedClient(func() (sdkClient, error) {
		if created.Add(1) == 1 {
			return first, nil
		}
		return second, nil
	})
	require.NoError(t, err)

	// Cancel reset context while first.Shutdown is blocked; first must be
	// retained and shut down when mc.Shutdown runs.
	resetCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = mc.Reset(resetCtx)
	require.NoError(t, err)
	assert.Equal(t, int32(1), first.shutdownCalls.Load())
	assert.Equal(t, int32(0), second.shutdownCalls.Load())

	require.NoError(t, mc.Shutdown(context.Background()))
	assert.Equal(t, int32(2), first.shutdownCalls.Load(), "interrupted retired client must be shut down during managedClient.Shutdown")
	assert.Equal(t, int32(1), second.shutdownCalls.Load(), "active replacement client must be shut down")
}
