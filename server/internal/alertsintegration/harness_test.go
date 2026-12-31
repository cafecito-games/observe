// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package alertsintegration verifies alert rule submission, evaluation,
// per-destination notification routing, and prune-on-delete resolution end to
// end against a live Observe server using the real observe CLI binary.
//
// Run this suite with `task alerts:integration`.
package alertsintegration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

// integrationEnvVar gates this suite so `task test` and `go test ./...` stay
// fast and hermetic while `task alerts:integration` runs the full black-box
// round trip.
const integrationEnvVar = "OBSERVE_ALERTS_INTEGRATION"

const (
	testProjectID   = "1"
	testProjectSlug = "oakhaven"
	testProjectKey  = "fedcba9876543210fedcba9876543210"
	testQueryToken  = "alerts-integration-query-token"
	testAdminToken  = "alerts-integration-admin-token"

	destGameAlerts    = "game-alerts"
	destInfraCritical = "infra-critical"
)

// recordedDelivery pairs the notifier destination key that handled Notify with
// the delivered Notification payload.
type recordedDelivery struct {
	RoutedDestination string
	Notification      alerts.Notification
}

// recordingNotifierSink captures notifications delivered to each destination.
type recordingNotifierSink struct {
	mu         sync.Mutex
	deliveries map[string][]recordedDelivery
}

func newRecordingNotifierSink(destinations ...string) *recordingNotifierSink {
	deliveries := make(map[string][]recordedDelivery, len(destinations))
	for _, dest := range destinations {
		deliveries[dest] = nil
	}
	return &recordingNotifierSink{
		deliveries: deliveries,
	}
}

func (s *recordingNotifierSink) notifierFor(destination string) alerts.Notifier {
	return &destinationStubNotifier{
		destination: destination,
		sink:        s,
	}
}

func (s *recordingNotifierSink) record(destination string, event alerts.Notification) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliveries[destination] = append(s.deliveries[destination], recordedDelivery{
		RoutedDestination: destination,
		Notification:      event,
	})
}

func (s *recordingNotifierSink) Deliveries(destination string) []recordedDelivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := s.deliveries[destination]
	out := make([]recordedDelivery, len(items))
	copy(out, items)
	return out
}

type destinationStubNotifier struct {
	destination string
	sink        *recordingNotifierSink
}

func (n *destinationStubNotifier) Notify(_ context.Context, event alerts.Notification) error {
	n.sink.record(n.destination, event)
	return nil
}

// testClock provides a thread-safe controllable clock for deterministic
// evaluator passes alongside a live server.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(start time.Time) *testClock {
	return &testClock{now: start.UTC()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(delta time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delta)
	return c.now
}

func (c *testClock) AdvanceTo(target time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	targetUTC := target.UTC()
	if targetUTC.After(c.now) {
		c.now = targetUTC
	}
	return c.now
}

// testServer bundles a live Observe server, its evaluator, stub notifier sink,
// and Query API clients.
type testServer struct {
	server      *server.Server
	store       *storage.Store
	evaluator   *alerts.Evaluator
	sink        *recordingNotifierSink
	clock       *testClock
	queryClient *client.Client
	adminClient *client.Client
	queryURL    string
	ingestURL   string
}

func startTestServer(t *testing.T) *testServer {
	t.Helper()

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         testQueryToken,
			AdminToken:         testAdminToken,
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
		Alerts: config.AlertsConfig{
			EvalInterval: 50 * time.Millisecond,
			Notifiers: map[string]config.NotifierConfig{
				destGameAlerts: {
					Type:    "vox",
					Mode:    "webhook",
					Default: true,
				},
				destInfraCritical: {
					Type:      "vox",
					Mode:      "bot",
					ChannelID: "1234567890",
				},
			},
		},
	}

	clock := newTestClock(time.Now().UTC())
	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(clock.Now))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	sink := newRecordingNotifierSink(destGameAlerts, destInfraCritical)
	registry, err := alerts.NewStaticNotifierRegistry(destGameAlerts, map[string]alerts.Notifier{
		destGameAlerts:    sink.notifierFor(destGameAlerts),
		destInfraCritical: sink.notifierFor(destInfraCritical),
	})
	require.NoError(t, err)

	evaluator := alerts.NewEvaluator(
		cfg.Alerts,
		store,
		store,
		registry,
		alerts.WithClock(clock.Now),
	)

	srv, err := server.New(cfg, store, server.WithEvaluator(evaluator))
	require.NoError(t, err)
	require.NoError(t, srv.Start(context.Background()))
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})

	queryURL := "http://" + srv.QueryAddr()
	ingestURL := "http://" + srv.IngestAddr()

	return &testServer{
		server:      srv,
		store:       store,
		evaluator:   evaluator,
		sink:        sink,
		clock:       clock,
		queryClient: client.New(queryURL, testQueryToken),
		adminClient: client.New(queryURL, testQueryToken, client.WithAdminToken(testAdminToken)),
		queryURL:    queryURL,
		ingestURL:   ingestURL,
	}
}

// buildObserveBinary compiles cmd/observe with CGO_ENABLED=0 into a temporary
// directory owned by t.
func buildObserveBinary(t *testing.T) string {
	t.Helper()

	repoRoot := repositoryRoot(t)
	binaryPath := filepath.Join(t.TempDir(), "observe")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, "go", "build", "-o", binaryPath, "./cmd/observe")
	cmd.Dir = filepath.Join(repoRoot, "cli")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")

	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "build observe binary failed: %s", string(output))
	return binaryPath
}

// repositoryRoot resolves the repository root from this test file's location.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "could not resolve test file path")
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
}

// runObserveCLI executes the compiled observe binary with an isolated config
// environment so host user profiles never interfere with the test.
func runObserveCLI(t *testing.T, ctx context.Context, binaryPath string, args ...string) (string, string, error) {
	t.Helper()

	homeDir := t.TempDir()
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + homeDir,
		"XDG_CONFIG_HOME=" + filepath.Join(homeDir, ".config"),
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// writeFixture writes a YAML fixture file into dir and returns its path.
func writeFixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// ingestGaugeMetric posts a single Sentry trace_metric gauge item to the live
// ingest server and requires HTTP 200.
func ingestGaugeMetric(
	t *testing.T,
	ctx context.Context,
	ingestURL, projectID, projectKey string,
	timestamp time.Time,
	metricName string,
	value float64,
	service string,
) {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"items": []map[string]any{{
			"timestamp": float64(timestamp.UTC().UnixNano()) / float64(time.Second),
			"name":      metricName,
			"type":      "gauge",
			"value":     value,
			"attributes": map[string]any{
				"service": map[string]any{
					"type":  "string",
					"value": service,
				},
			},
		}},
	})
	require.NoError(t, err)

	var envelope bytes.Buffer
	envelope.WriteString(`{"event_id":"11111111111111111111111111111111"}` + "\n")
	envelope.WriteString(`{"type":"trace_metric","content_type":"application/vnd.sentry.items.trace-metric+json"}` + "\n")
	envelope.Write(payload)
	envelope.WriteByte('\n')

	endpoint := fmt.Sprintf("%s/api/%s/envelope/", ingestURL, projectID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(envelope.Bytes()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+projectKey)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode, "ingest envelope failed: %s", string(body))
}

// requireEventually polls check on a short ticker until it returns nil or
// timeout elapses.
func requireEventually(t *testing.T, ctx context.Context, timeout time.Duration, what string, check func() error) {
	t.Helper()

	if err := check(); err == nil {
		return
	}

	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error
	for {
		select {
		case <-pollCtx.Done():
			if lastErr == nil {
				lastErr = pollCtx.Err()
			}
			require.NoError(t, lastErr, "%s did not succeed within %s", what, timeout)
			return
		case <-ticker.C:
			lastErr = check()
			if lastErr == nil {
				return
			}
		}
	}
}

// errNotYet is a helper for requireEventually conditions.
func errNotYet(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
