// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package scoutintegration verifies observe-scout end to end as a separate OS
// process against a live Observe server, reading every metric and log record
// back through the Query API.
//
// The observe-scout binary is compiled from its own nested module (scout/)
// with GOWORK=off and CGO_ENABLED=0, so the root module and scout remain
// decoupled. Run this suite with `task scout:integration`.
package scoutintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

// integrationEnvVar gates this suite so `task test` and `go test ./...` stay
// fast and hermetic while `task scout:integration` runs the full black-box
// round trip.
const integrationEnvVar = "OBSERVE_SCOUT_INTEGRATION"

const (
	testProjectID   = "1"
	testProjectSlug = "scout-e2e-project"
	testProjectKey  = "0123456789abcdef0123456789abcdef"
	testQueryToken  = "scout-integration-query-token"
	testKeyEnvName  = "OBSERVE_SCOUT_TEST_KEY"
)

// testServer bundles a live Observe server, its storage, and a Query API client.
type testServer struct {
	server *server.Server
	store  *storage.Store
	client *client.Client
}

func startTestServer(t *testing.T) *testServer {
	t.Helper()
	return startTestServerAt(t, "127.0.0.1:0")
}

func startTestServerAt(t *testing.T, ingestAddr string) *testServer {
	t.Helper()

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         ingestAddr,
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         testQueryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          512,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         testProjectID,
			Slug:       testProjectSlug,
			PublicKeys: []string{testProjectKey},
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	srv, err := server.New(cfg, store)
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	return &testServer{
		server: srv,
		store:  store,
		client: client.New("http://"+srv.QueryAddr(), testQueryToken),
	}
}

func (ts *testServer) ingestURL() string {
	return "http://" + ts.server.IngestAddr()
}

// buildScoutBinary compiles scout/cmd/observe-scout with GOWORK=off and
// CGO_ENABLED=0 into a temporary directory owned by t.
func buildScoutBinary(t *testing.T) string {
	t.Helper()

	scoutDir := filepath.Join(repositoryRoot(t), "scout")
	require.DirExists(t, scoutDir)

	binaryPath := filepath.Join(t.TempDir(), "observe-scout")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "build", "-o", binaryPath, "./cmd/observe-scout")
	cmd.Dir = scoutDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")

	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "build observe-scout failed: %s", string(output))
	return binaryPath
}

// repositoryRoot resolves the repository root from this test file's location.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "could not resolve test file path")
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
}

// syncedBuffer is a goroutine-safe bytes.Buffer for capturing child stdout/stderr.
type syncedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// scoutProcess manages a running observe-scout child OS process.
type scoutProcess struct {
	cmd    *exec.Cmd
	stdout *syncedBuffer
	stderr *syncedBuffer

	doneCh  chan struct{}
	waitErr error
}

func startScout(t *testing.T, binaryPath, configPath string, extraEnv ...string) *scoutProcess {
	t.Helper()

	cmd := exec.Command(binaryPath, "run", "--config", configPath, "--shutdown-timeout", "5s")
	env := append([]string(nil), os.Environ()...)
	env = append(env, testKeyEnvName+"="+testProjectKey)
	env = append(env, extraEnv...)
	cmd.Env = env

	stdout := &syncedBuffer{}
	stderr := &syncedBuffer{}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	require.NoError(t, cmd.Start(), "start observe-scout")

	proc := &scoutProcess{
		cmd:    cmd,
		stdout: stdout,
		stderr: stderr,
		doneCh: make(chan struct{}),
	}

	go func() {
		proc.waitErr = cmd.Wait()
		close(proc.doneCh)
	}()

	t.Cleanup(func() {
		select {
		case <-proc.doneCh:
			return
		default:
		}
		_ = proc.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-proc.doneCh:
			return
		case <-time.After(5 * time.Second):
			_ = proc.cmd.Process.Kill()
			<-proc.doneCh
		}
	})

	return proc
}

// stopSIGTERM sends SIGTERM and requires observe-scout to exit cleanly with code 0.
func (p *scoutProcess) stopSIGTERM(t *testing.T) {
	t.Helper()
	require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM))
	select {
	case <-p.doneCh:
	case <-time.After(10 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.doneCh
		t.Fatalf("observe-scout did not exit cleanly after SIGTERM; stderr:\n%s", p.stderr.String())
	}
	require.NoError(t, p.waitErr, "observe-scout exited non-zero after SIGTERM; stderr:\n%s", p.stderr.String())
}

// killSIGKILL terminates observe-scout abruptly with SIGKILL and waits for exit.
func (p *scoutProcess) killSIGKILL(t *testing.T) {
	t.Helper()
	require.NoError(t, p.cmd.Process.Kill())
	select {
	case <-p.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("observe-scout did not exit after SIGKILL")
	}
}

// writeConfig writes YAML config content into a temp file and returns its path.
func writeConfig(t *testing.T, dir, name, yamlContent string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(yamlContent), 0o600))
	return path
}

// requireEventually polls check until it returns nil or timeout elapses.
func requireEventually(t *testing.T, ctx context.Context, timeout time.Duration, what string, check func() error) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		lastErr = check()
		if lastErr == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	require.NoError(t, lastErr, "%s did not succeed within %s", what, timeout)
}

// procFixture manages a synthetic HOST_PROC directory tree that can be
// atomically updated between scout ticks.
type procFixture struct {
	dir      string
	mountDir string
}

type cpuStatValues struct {
	user    uint64
	nice    uint64
	system  uint64
	idle    uint64
	iowait  uint64
	irq     uint64
	softirq uint64
	steal   uint64
}

type diskIOValues struct {
	device       string
	readSectors  uint64
	writeSectors uint64
}

type netDevValues struct {
	iface   string
	rxBytes uint64
	rxErrs  uint64
	rxDrops uint64
	txBytes uint64
	txErrs  uint64
	txDrops uint64
}

func newProcFixture(t *testing.T) *procFixture {
	t.Helper()
	dir := t.TempDir()
	mountDir := t.TempDir()
	fixture := &procFixture{
		dir:      dir,
		mountDir: mountDir,
	}

	// Numeric PID directories for host.process.count (= 3).
	for _, pid := range []string{"1", "42", "100"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, pid), 0o755))
	}

	fixture.writeAtomic(t, "uptime", "86400.50 172801.00\n")
	fixture.writeAtomic(t, "sys/fs/file-nr", "1024\t0\t1048576\n")
	fixture.writeAtomic(t, "loadavg", "0.75 0.50 0.25 1/128 456\n")
	fixture.writeAtomic(t, "meminfo", strings.Join([]string{
		"MemTotal:        8388608 kB",
		"MemFree:         2097152 kB",
		"MemAvailable:    4194304 kB",
		"Buffers:          262144 kB",
		"Cached:          1835008 kB",
		"SwapTotal:       2097152 kB",
		"SwapFree:        1572864 kB",
		"",
	}, "\n"))
	fixture.writeAtomic(t, "filesystems", strings.Join([]string{
		"ext4",
		"nodev\ttmpfs",
		"nodev\tdevtmpfs",
		"nodev\toverlay",
		"squashfs",
		"",
	}, "\n"))
	fixture.writeAtomic(t, "1/mounts", strings.Join([]string{
		fmt.Sprintf("/dev/sda1 %s ext4 rw,relatime 0 0", mountDir),
		"tmpfs /run tmpfs rw,nosuid,nodev 0 0",
		"udev /dev devtmpfs rw,nosuid 0 0",
		"overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0",
		"/dev/loop0 /snap/core/1 squashfs ro 0 0",
		"",
	}, "\n"))

	fixture.setCPU(t, cpuStatValues{
		user: 1000, nice: 0, system: 500, idle: 8000, iowait: 200, irq: 0, softirq: 0, steal: 100,
	})
	fixture.setDiskStats(t, []diskIOValues{
		{device: "sda", readSectors: 10000, writeSectors: 20000},
	})
	fixture.setNetDev(t, []netDevValues{
		{iface: "lo", rxBytes: 50000, txBytes: 50000},
		{iface: "veth0", rxBytes: 10000, txBytes: 10000},
		{iface: "docker0", rxBytes: 20000, txBytes: 20000},
		{iface: "eth0", rxBytes: 1000000, rxErrs: 10, rxDrops: 5, txBytes: 2000000, txErrs: 2, txDrops: 1},
	})

	return fixture
}

func (f *procFixture) setCPU(t *testing.T, v cpuStatValues) {
	t.Helper()
	content := fmt.Sprintf("cpu  %d %d %d %d %d %d %d %d 0 0\ncpu0 %d %d %d %d %d %d %d %d 0 0\n",
		v.user, v.nice, v.system, v.idle, v.iowait, v.irq, v.softirq, v.steal,
		v.user, v.nice, v.system, v.idle, v.iowait, v.irq, v.softirq, v.steal,
	)
	f.writeAtomic(t, "stat", content)
}

func (f *procFixture) setDiskStats(t *testing.T, devices []diskIOValues) {
	t.Helper()
	var builder strings.Builder
	for i, d := range devices {
		fmt.Fprintf(&builder, "%4d %7d %s 10 0 %d 5 20 0 %d 8 0 12 20\n",
			8, i*16, d.device, d.readSectors, d.writeSectors)
	}
	f.writeAtomic(t, "diskstats", builder.String())
}

func (f *procFixture) setNetDev(t *testing.T, ifaces []netDevValues) {
	t.Helper()
	var builder strings.Builder
	builder.WriteString("Inter-|   Receive                                                |  Transmit\n")
	builder.WriteString(" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n")
	for _, n := range ifaces {
		fmt.Fprintf(&builder, "%6s: %d 100 %d %d 0 0 0 0 %d 200 %d %d 0 0 0 0\n",
			n.iface, n.rxBytes, n.rxErrs, n.rxDrops, n.txBytes, n.txErrs, n.txDrops)
	}
	f.writeAtomic(t, "net/dev", builder.String())
}

// writeAtomic replaces relPath via temp-file + rename so observe-scout never
// observes a truncated or half-written proc file.
func (f *procFixture) writeAtomic(t *testing.T, relPath, content string) {
	t.Helper()
	target := filepath.Join(f.dir, relPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))

	tmp, err := os.CreateTemp(filepath.Dir(target), ".tmp-*")
	require.NoError(t, err)
	tmpName := tmp.Name()
	_, writeErr := tmp.WriteString(content)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmpName)
		require.NoError(t, errors.Join(writeErr, closeErr))
	}
	require.NoError(t, os.Rename(tmpName, target))
}

// reserveLocalAddr finds an unused 127.0.0.1 TCP port and closes the listener
// immediately so a server can bind to it later (used to simulate startup outage).
func reserveLocalAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	return addr
}

// queryAllLogs fetches all stored logs matching query across pages via GET /v1/logs.
func queryAllLogs(ctx context.Context, ts *testServer, query model.LogQuery) ([]model.LogRecord, error) {
	if query.Limit <= 0 {
		query.Limit = 200
	}
	httpClient := &http.Client{Timeout: 10 * time.Second}
	queryURL := "http://" + ts.server.QueryAddr() + "/v1/logs"
	var all []model.LogRecord
	for {
		params := url.Values{}
		if query.Project != "" {
			params.Set("project", query.Project)
		}
		if query.Service != "" {
			params.Set("service", query.Service)
		}
		if !query.From.IsZero() {
			params.Set("from", query.From.UTC().Format(time.RFC3339Nano))
		}
		if !query.To.IsZero() {
			params.Set("to", query.To.UTC().Format(time.RFC3339Nano))
		}
		params.Set("limit", strconv.Itoa(query.Limit))
		if query.Cursor != "" {
			params.Set("cursor", query.Cursor)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL+"?"+params.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+testQueryToken)
		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET /v1/logs returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var page model.LogPage
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Logs...)
		if !page.HasMore || page.NextCursor == "" {
			break
		}
		query.Cursor = page.NextCursor
	}
	return all, nil
}
