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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	observe "github.com/cafecito-games/observe/sdk/go"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/publish"
)

const testSecretKey = "super-secret-scout-key-do-not-leak-98765"

func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "observe-scout.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

func TestValidateValidTestdataExitsZeroAndEmptyStderr(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	validPath := filepath.Join("..", "..", "testdata", "valid.yaml")

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"validate", "--config", validPath}, strings.NewReader(""), &stdout, &stderr)
	if code != exitCodeOK {
		t.Fatalf("validate exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("expected empty stderr for valid config, got %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "valid") {
		t.Errorf("expected stdout confirmation, got %q", stdout.String())
	}
}

func TestValidateJSONSuccessAndFailure(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	validPath := filepath.Join("..", "..", "testdata", "valid.yaml")
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"validate", "--json", "--config", validPath}, strings.NewReader(""), &stdout, &stderr)
	if code != exitCodeOK {
		t.Fatalf("validate --json exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("expected empty stderr on valid --json, got %q", stderr.String())
	}
	var okPayload validateResult
	if err := json.Unmarshal(stdout.Bytes(), &okPayload); err != nil {
		t.Fatalf("stdout is not valid JSON: %v (raw=%q)", err, stdout.String())
	}
	if !okPayload.Valid {
		t.Errorf("expected valid=true, got %+v", okPayload)
	}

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
	if code == exitCodeOK {
		t.Fatal("expected non-zero exit code for unknown YAML field")
	}
	var errPayload validateResult
	if err := json.Unmarshal(stdout.Bytes(), &errPayload); err != nil {
		t.Fatalf("failure --json stdout is not valid JSON: %v (raw=%q)", err, stdout.String())
	}
	if errPayload.Valid || !strings.Contains(errPayload.Error, "unknown_extra_field") {
		t.Errorf("unexpected error payload: %+v", errPayload)
	}
	if !strings.Contains(stderr.String(), "unknown_extra_field") {
		t.Errorf("expected diagnostic on stderr naming unknown_extra_field, got %q", stderr.String())
	}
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
				if code == exitCodeOK {
					t.Errorf("%s exited 0 for %q, want non-zero", subcmd, tc.name)
				}
				if !strings.Contains(stderr.String(), tc.wantField) {
					t.Errorf("%s stderr %q missing %q", subcmd, stderr.String(), tc.wantField)
				}
				if stdout.Len() != 0 {
					t.Errorf("%s wrote unexpected stdout on plain error: %q", subcmd, stdout.String())
				}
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
		if code == exitCodeOK {
			t.Fatalf("%s exited 0 with unset project_key_env, want non-zero", subcmd)
		}
		if !strings.Contains(stderr.String(), "OBSERVE_SCOUT_UNSET_REGRESSION_8") {
			t.Errorf("%s stderr %q should name unset env var", subcmd, stderr.String())
		}
	}
}

func TestCheckpointDirNotWritableWarnOnValidateFailOnRun(t *testing.T) {
	t.Setenv("OBSERVE_SCOUT_PROJECT_KEY", testSecretKey)

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	logDir := t.TempDir()
	logFile := filepath.Join(logDir, "app.log")
	if err := os.WriteFile(logFile, []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("write log file: %v", err)
	}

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
	if code != exitCodeOK {
		t.Fatalf("validate exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "logs.checkpoint_path") {
		t.Errorf("expected checkpoint warning on stderr, got %q", stderr.String())
	}
	if _, err := os.Stat(missingDir); !os.IsNotExist(err) {
		t.Fatalf("validate must be read-only and not create %q", missingDir)
	}

	// run fails closed (exits non-zero) and does not create missingDir.
	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"run", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
	if code == exitCodeOK {
		t.Fatal("run exited 0 with unwritable checkpoint_path directory, want non-zero")
	}
	if !strings.Contains(stderr.String(), "logs.checkpoint_path") {
		t.Errorf("run stderr %q should name logs.checkpoint_path", stderr.String())
	}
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
	if code != exitCodeOK {
		t.Fatalf("validate exit code = %d, want 0 for zero glob matches (stderr=%q)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "zero files") {
		t.Errorf("expected zero-match warning on stderr, got %q", stderr.String())
	}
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

		if strings.Contains(stdout.String(), testSecretKey) {
			t.Errorf("command %v leaked secret on stdout: %q", args, stdout.String())
		}
		if strings.Contains(stderr.String(), testSecretKey) {
			t.Errorf("command %v leaked secret on stderr: %q", args, stderr.String())
		}
	}
}

func TestVersionCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"version"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitCodeOK {
		t.Fatalf("version exit code = %d, want 0", code)
	}
	if stderr.Len() != 0 {
		t.Errorf("expected empty stderr, got %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "observe-scout") {
		t.Errorf("unexpected version output: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = runCLI(context.Background(), []string{"version", "--json"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitCodeOK {
		t.Fatalf("version --json exit code = %d, want 0", code)
	}
	var info versionInfo
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		t.Fatalf("version --json stdout invalid JSON: %v", err)
	}
	if info.GoVersion == "" {
		t.Errorf("expected non-empty go_version in %+v", info)
	}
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
		if code != exitCodeOK {
			t.Fatalf("run exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not shut down within timeout")
	}

	if shutdownCount.Load() != 1 {
		t.Errorf("Shutdown called %d times, want 1", shutdownCount.Load())
	}
	if createdClient == nil {
		t.Fatal("expected SDK client to be created")
	}
	// Second Shutdown directly on the SDK client must be a no-op returning nil.
	if err := createdClient.Shutdown(context.Background()); err != nil {
		t.Errorf("second Shutdown returned error: %v", err)
	}

	// Part 2: build the real binary and send an actual SIGTERM to verify OS signal handling.
	binPath := filepath.Join(t.TempDir(), "observe-scout")
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build observe-scout binary: %v\n%s", err, out)
	}

	proc := exec.Command(binPath, "run", "--config", cfgPath, "--shutdown-timeout", "2s")
	proc.Env = append(os.Environ(), "OBSERVE_SCOUT_PROJECT_KEY="+testSecretKey)
	var procOut, procErr bytes.Buffer
	proc.Stdout = &procOut
	proc.Stderr = &procErr

	if err := proc.Start(); err != nil {
		t.Fatalf("start observe-scout: %v", err)
	}

	// Give the process a moment to install its signal handler and start running.
	time.Sleep(150 * time.Millisecond)
	if err := proc.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}

	waitCh := make(chan error, 1)
	go func() { waitCh <- proc.Wait() }()

	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("observe-scout did not exit 0 on SIGTERM: %v (stderr=%q)", err, procErr.String())
		}
	case <-time.After(5 * time.Second):
		_ = proc.Process.Kill()
		t.Fatal("observe-scout did not exit within timeout after SIGTERM")
	}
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
	if err := registry.Register(testMetricCollector{name: "cpu", runs: &runs}); err != nil {
		t.Fatalf("register test collector: %v", err)
	}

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
		if code != exitCodeOK {
			t.Fatalf("run exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("run did not exit after cancellation")
	}

	if runs.Load() < 2 {
		t.Errorf("expected at least 2 collector ticks, got %d", runs.Load())
	}
	if gaugeCalls.Load() < 2 || counterCalls.Load() < 2 {
		t.Errorf("expected >= 2 gauge and counter calls, got gauges=%d counters=%d", gaugeCalls.Load(), counterCalls.Load())
	}
	if shutdownCount.Load() != 1 {
		t.Errorf("Shutdown called %d times, want 1", shutdownCount.Load())
	}
	if envelopesReceived.Load() < 1 {
		t.Errorf("expected at least 1 envelope delivered to server on flush/shutdown, got %d", envelopesReceived.Load())
	}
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

func (c *recordingSDKClient) Shutdown(ctx context.Context) error {
	c.shutdownCount.Add(1)
	return c.inner.Shutdown(ctx)
}
