// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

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
	"syscall"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/getsentry/sentry-go/attribute"
	sentryzap "github.com/getsentry/sentry-go/zap"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const (
	gameServerKey     = "11111111111111111111111111111111"
	gameClientKey     = "22222222222222222222222222222222"
	populatedToken    = "ios-fixture-query-token"
	populatedAdmin    = "ios-fixture-admin-token"
	emptyQueryToken   = "ios-fixture-empty-query-token"
	emptyAdminToken   = "ios-fixture-empty-admin-token"
	godotEventID      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	simpleEventID     = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	feedbackEventID   = "cccccccccccccccccccccccccccccccc"
	emptyTraceID      = "00000000000000000000000000000000"
	defaultFixtureDir = "app/Sources/ObserveTestKit/Fixtures"
)

func newCaptureIOSFixturesCommand(stdout io.Writer) *cobra.Command {
	var (
		outDir       string
		onlyMidnight bool
	)

	cmd := &cobra.Command{
		Use:   "capture-ios-fixtures",
		Short: "Capture populated, cross-midnight, and empty JSON contract fixtures from a live observe-server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			baseCtx := cmd.Context()
			if baseCtx == nil {
				baseCtx = context.Background()
			}
			ctx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
			defer cancel()

			return runCaptureIOSFixtures(ctx, outDir, onlyMidnight, stdout)
		},
	}

	cmd.Flags().StringVar(&outDir, "out", defaultFixtureDir, "Directory where populated and empty JSON fixtures are written")
	cmd.Flags().BoolVar(&onlyMidnight, "only-midnight", false, "Capture only the deterministic UTC-midnight cross-partition log fixtures")
	return cmd
}

func runCaptureIOSFixtures(ctx context.Context, outDir string, onlyMidnight bool, stdout io.Writer) error {
	workDir, err := os.MkdirTemp("", "observe-ios-fixtures-*")
	if err != nil {
		return fmt.Errorf("create temp workspace: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	populatedDir := filepath.Join(outDir, "populated")
	if err := os.MkdirAll(populatedDir, 0o755); err != nil {
		return fmt.Errorf("create populated fixture dir: %w", err)
	}

	if onlyMidnight {
		httpClient := &http.Client{Timeout: 10 * time.Second}
		if err := captureMidnightLogFixtures(ctx, httpClient, filepath.Join(workDir, "midnight-data"), populatedDir); err != nil {
			return fmt.Errorf("capture midnight log fixtures: %w", err)
		}
		_, _ = fmt.Fprintf(stdout, "Captured live observe serve midnight log fixtures into %s\n", populatedDir)
		return nil
	}

	binaryPath := filepath.Join(workDir, "observe")
	if err := buildObserveBinary(ctx, binaryPath); err != nil {
		return err
	}

	emptyDir := filepath.Join(outDir, "empty")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		return fmt.Errorf("create empty fixture dir: %w", err)
	}

	if err := capturePopulatedFixtures(ctx, binaryPath, workDir, populatedDir); err != nil {
		return fmt.Errorf("capture populated fixtures: %w", err)
	}
	if err := captureEmptyFixtures(ctx, binaryPath, workDir, emptyDir); err != nil {
		return fmt.Errorf("capture empty fixtures: %w", err)
	}

	_, _ = fmt.Fprintf(stdout, "Captured live observe serve contract fixtures into %s\n", outDir)
	return nil
}

func buildObserveBinary(ctx context.Context, outputPath string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-o", outputPath, "./cmd/observe-server")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("build observe binary: %w\n%s", err, string(output))
	}
	return nil
}

type runningProcess struct {
	cmd    *exec.Cmd
	logs   *bytes.Buffer
	doneCh chan error
}

func startObserveServe(ctx context.Context, binaryPath, configPath, queryBaseURL string) (*runningProcess, error) {
	var logs bytes.Buffer
	cmd := exec.CommandContext(ctx, binaryPath, "serve", "--config", configPath)
	cmd.Dir = filepath.Dir(configPath)
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start observe serve: %w", err)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	proc := &runningProcess{
		cmd:    cmd,
		logs:   &logs,
		doneCh: doneCh,
	}

	httpClient := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case waitErr := <-doneCh:
			return nil, fmt.Errorf("observe serve exited before ready (%v):\n%s", waitErr, logs.String())
		default:
		}

		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, queryBaseURL+"/v1/readyz", nil)
		if reqErr == nil {
			resp, doErr := httpClient.Do(req)
			if doErr == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return proc, nil
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	proc.stop()
	return nil, fmt.Errorf("timed out waiting for observe serve readiness:\n%s", logs.String())
}

func (p *runningProcess) stop() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.doneCh:
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.doneCh
	}
}

func reserveLocalAddr() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("reserve local port: %w", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return "", fmt.Errorf("release reserved port: %w", err)
	}
	return addr, nil
}

func capturePopulatedFixtures(ctx context.Context, binaryPath, workDir, outDir string) error {
	ingestAddr, err := reserveLocalAddr()
	if err != nil {
		return err
	}
	queryAddr, err := reserveLocalAddr()
	if err != nil {
		return err
	}

	dataDir := "./populated-data"
	configPath := filepath.Join(workDir, "observe-populated.yaml")
	configYAML := fmt.Sprintf(`server:
  ingest_addr: %q
  query_addr: %q
  query_token: %q
  admin_token: %q
  advertise_url: "https://observe.fixture.internal:8443"
  queue_size: 256
storage:
  data_dir: %q
  retention_days: 14
  max_series_per_project: 5000
  flush_interval: 50ms
projects:
  - id: "1"
    slug: "game-server"
    public_keys:
      - %q
    allowed_origins:
      - "https://example.com"
  - id: "2"
    slug: "game-client"
    public_keys:
      - %q
alerts:
  eval_interval: 100ms
  notifier:
    type: "noop"
  rules:
    - id: "slow-tick-p99"
      type: "metric_threshold"
      severity: "critical"
      project: "game-server"
      metric: "game.tick.duration_ms"
      agg: "p99"
      window: 5m
      where:
        service: "gameserver"
      group_by:
        - "server_id"
      op: ">"
      threshold: 40
      for: 0s
      repeat_interval: 1h
      notify_resolved: true
    - id: "healthy-players-ok"
      type: "metric_threshold"
      severity: "warning"
      project: "game-server"
      metric: "game.players"
      agg: "avg"
      window: 5m
      op: "<"
      threshold: 1
      for: 0s
      repeat_interval: 1h
`, ingestAddr, queryAddr, populatedToken, populatedAdmin, dataDir, gameServerKey, gameClientKey)

	if err := os.WriteFile(configPath, []byte(configYAML), 0o600); err != nil {
		return fmt.Errorf("write populated config: %w", err)
	}

	queryBaseURL := "http://" + queryAddr
	ingestBaseURL := "http://" + ingestAddr
	proc, err := startObserveServe(ctx, binaryPath, configPath, queryBaseURL)
	if err != nil {
		return err
	}
	defer proc.stop()

	httpClient := &http.Client{Timeout: 10 * time.Second}
	apiClient := client.New(queryBaseURL, populatedToken)
	adminClient := client.New(queryBaseURL, populatedToken, client.WithAdminToken(populatedAdmin))

	traceID, gameEventID, err := seedPopulatedTelemetry(ctx, httpClient, ingestAddr, ingestBaseURL)
	if err != nil {
		return err
	}

	if err := waitForPopulatedState(ctx, apiClient); err != nil {
		return err
	}

	issues, err := apiClient.ListIssues(ctx, client.IssueQuery{Project: "game-server"})
	if err != nil {
		return fmt.Errorf("list seeded issues: %w", err)
	}
	if len(issues) == 0 {
		return errors.New("expected at least one seeded issue")
	}
	targetGroupID := issues[0].GroupID
	for _, issue := range issues {
		if issue.LastEventID == gameEventID {
			targetGroupID = issue.GroupID
			break
		}
	}

	queryNow := time.Now().UTC()
	windowFrom := queryNow.Add(-15 * time.Minute).Format(time.RFC3339)
	windowTo := queryNow.Add(5 * time.Minute).Format(time.RFC3339)

	populatedBatchBody, err := json.Marshal(map[string]any{
		"from":            windowFrom,
		"to":              windowTo,
		"step":            "1m",
		"include_queries": true,
		"queries": []map[string]any{
			{
				"name":    "errors",
				"source":  "logs",
				"project": "game-server",
				"levels":  []string{"error"},
				"where":   map[string]string{"service": "gameserver"},
			},
			{
				"name":    "players",
				"project": "game-server",
				"metric":  "game.players",
				"agg":     "avg",
				"where":   map[string]string{"service": "gameserver"},
			},
		},
		"formulas": []map[string]any{
			{
				"name":       "errors_per_player",
				"expression": "errors / players * 100",
			},
			{
				"name":       "error_ratio",
				"expression": "errors / players * 100",
				"output":     "scalar",
				"agg":        "sum",
				"agg_order":  "before",
				"compare":    "previous_window",
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal populated metrics_batch request: %w", err)
	}
	populatedBatchGroupedBody, err := json.Marshal(map[string]any{
		"from": windowFrom,
		"to":   windowTo,
		"step": "1m",
		"queries": []map[string]any{
			{
				"name":     "system_ms",
				"project":  "game-server",
				"metric":   "game.tick.system_ms",
				"agg":      "avg",
				"group_by": []string{"service", "system"},
			},
			{
				"name":    "total_ms",
				"project": "game-server",
				"metric":  "game.tick.duration_ms",
				"agg":     "avg",
				"where":   map[string]string{"service": "gameserver"},
			},
		},
		"formulas": []map[string]any{
			{
				"name":       "system_share",
				"expression": "system_ms / total_ms * 100",
				"top":        2,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal populated metrics_batch_grouped request: %w", err)
	}

	type endpointCapture struct {
		fileName    string
		method      string
		pathAndArgs string
		token       string
		body        []byte
	}

	captures := []endpointCapture{
		{
			fileName:    "healthz.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/healthz",
		},
		{
			fileName:    "readyz.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/readyz",
		},
		{
			fileName:    "stats.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/stats",
			token:       populatedToken,
		},
		{
			fileName:    "projects.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/projects",
			token:       populatedToken,
		},
		{
			fileName:    "metric_names.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/metrics/names?project=game-server",
			token:       populatedToken,
		},
		{
			fileName: "metrics_query.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/metrics/query?project=game-server&name=game.tick.duration_ms" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&step=1m0s&agg=p50,p95,p99" +
				"&where=" + url.QueryEscape("service=gameserver") +
				"&where=" + url.QueryEscape("server_id=node-1"),
			token: populatedToken,
		},
		{
			fileName: "metrics_query_grouped.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/metrics/query?project=game-server&name=game.tick.system_ms" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&step=1m0s&agg=p99,count&group_by=service,system&top=2",
			token: populatedToken,
		},
		{
			fileName: "metrics_distribution.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/metrics/distribution?project=game-server&name=game.tick.duration_ms" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&where=" + url.QueryEscape("service=gameserver") +
				"&where=" + url.QueryEscape("server_id=node-1"),
			token: populatedToken,
		},
		{
			fileName: "metrics_distribution_grouped.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/metrics/distribution?project=game-server&name=game.tick.system_ms" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&group_by=service,system&top=2",
			token: populatedToken,
		},
		{
			fileName:    "metrics_batch.json",
			method:      http.MethodPost,
			pathAndArgs: "/v1/metrics/batch",
			token:       populatedToken,
			body:        populatedBatchBody,
		},
		{
			fileName:    "metrics_batch_grouped.json",
			method:      http.MethodPost,
			pathAndArgs: "/v1/metrics/batch",
			token:       populatedToken,
			body:        populatedBatchGroupedBody,
		},
		{
			fileName: "logs.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/logs?project=game-server" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&level=warn,error" +
				"&attr=" + url.QueryEscape("env=prod") +
				"&attr=" + url.QueryEscape("region=eu"),
			token: populatedToken,
		},
		{
			fileName: "logs_paged.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/logs?project=game-server" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&level=warn,error&limit=1",
			token: populatedToken,
		},
		{
			fileName: "log_facets.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/logs/facets?project=game-server" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&level=warn,error" +
				"&attr=" + url.QueryEscape("env=prod") +
				"&attr=" + url.QueryEscape("region=eu"),
			token: populatedToken,
		},
		{
			fileName:    "issues.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/issues?project=game-server&status=unresolved&level=error&service=gameserver&limit=10",
			token:       populatedToken,
		},
		{
			fileName:    "issue_detail.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/issues/" + url.PathEscape(targetGroupID) + "?limit=10",
			token:       populatedToken,
		},
		{
			fileName:    "issue_patch.json",
			method:      http.MethodPatch,
			pathAndArgs: "/v1/issues/" + url.PathEscape(targetGroupID),
			token:       populatedToken,
			body:        []byte(`{"status":"resolved"}`),
		},
		{
			fileName:    "event.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/events/" + url.PathEscape(godotEventID),
			token:       populatedToken,
		},
		{
			fileName:    "event_simple.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/events/" + url.PathEscape(simpleEventID),
			token:       populatedToken,
		},
		{
			fileName: "feedback.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/feedback?project=game-client" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&q=fountain&limit=10",
			token: populatedToken,
		},
		{
			fileName: "transactions.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/transactions?project=game-server" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&op=game.tick&service=gameserver&server_id=node-1&min_ms=0&limit=10",
			token: populatedToken,
		},
		{
			fileName: "traces.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/traces?project=game-server" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&limit=10",
			token: populatedToken,
		},
		{
			fileName: "trace_facets.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/traces/facets?project=game-server" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&field_limit=16&value_limit=10",
			token: populatedToken,
		},
		{
			fileName:    "trace.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/traces/" + url.PathEscape(traceID),
			token:       populatedToken,
		},
		{
			fileName: "sessions.json",
			method:   http.MethodGet,
			pathAndArgs: "/v1/sessions?project=game-client" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&release=game-client@0.9.0&env=production",
			token: populatedToken,
		},
		{
			fileName:    "alerts.json",
			method:      http.MethodGet,
			pathAndArgs: "/v1/alerts?limit=10",
			token:       populatedToken,
		},
	}

	for _, item := range captures {
		raw, captureErr := fetchJSON(ctx, httpClient, item.method, queryBaseURL+item.pathAndArgs, item.token, item.body)
		if captureErr != nil {
			return fmt.Errorf("%s (%s %s): %w", item.fileName, item.method, item.pathAndArgs, captureErr)
		}
		if err := writeIndentedJSON(filepath.Join(outDir, item.fileName), raw); err != nil {
			return err
		}
	}

	enrollCode, err := adminClient.CreateEnrollCode(ctx, "ios-contract-fixtures")
	if err != nil {
		return fmt.Errorf("create enrollment code: %w", err)
	}
	claimRequestBody, err := json.Marshal(map[string]string{
		"code":         enrollCode.Code,
		"display_name": "On-Call iPhone",
	})
	if err != nil {
		return fmt.Errorf("marshal enrollment claim request: %w", err)
	}
	claimRaw, err := fetchJSON(ctx, httpClient, http.MethodPost, queryBaseURL+"/v1/enroll/claim", "", claimRequestBody)
	if err != nil {
		return fmt.Errorf("enrollment_claim.json (POST /v1/enroll/claim): %w", err)
	}
	if err := writeIndentedJSON(filepath.Join(outDir, "enrollment_claim.json"), claimRaw); err != nil {
		return err
	}

	devicesRaw, err := fetchJSON(ctx, httpClient, http.MethodGet, queryBaseURL+"/v1/devices", populatedAdmin, nil)
	if err != nil {
		return fmt.Errorf("devices.json (GET /v1/devices): %w", err)
	}
	if err := writeIndentedJSON(filepath.Join(outDir, "devices.json"), devicesRaw); err != nil {
		return err
	}

	if err := captureMidnightLogFixtures(ctx, httpClient, filepath.Join(workDir, "midnight-data"), outDir); err != nil {
		return err
	}

	return nil
}

func captureEmptyFixtures(ctx context.Context, binaryPath, workDir, outDir string) error {
	ingestAddr, err := reserveLocalAddr()
	if err != nil {
		return err
	}
	queryAddr, err := reserveLocalAddr()
	if err != nil {
		return err
	}

	dataDir := "./empty-data"
	configPath := filepath.Join(workDir, "observe-empty.yaml")
	configYAML := fmt.Sprintf(`server:
  ingest_addr: %q
  query_addr: %q
  query_token: %q
  admin_token: %q
  queue_size: 64
storage:
  data_dir: %q
  retention_days: 14
  max_series_per_project: 1000
  flush_interval: 50ms
projects:
  - id: "1"
    slug: "empty-project"
    public_keys:
      - %q
alerts:
  eval_interval: 1h
  notifier:
    type: "noop"
`, ingestAddr, queryAddr, emptyQueryToken, emptyAdminToken, dataDir, gameServerKey)

	if err := os.WriteFile(configPath, []byte(configYAML), 0o600); err != nil {
		return fmt.Errorf("write empty config: %w", err)
	}

	queryBaseURL := "http://" + queryAddr
	proc, err := startObserveServe(ctx, binaryPath, configPath, queryBaseURL)
	if err != nil {
		return err
	}
	defer proc.stop()

	httpClient := &http.Client{Timeout: 10 * time.Second}
	queryNow := time.Now().UTC()
	windowFrom := queryNow.Add(-15 * time.Minute).Format(time.RFC3339)
	windowTo := queryNow.Add(5 * time.Minute).Format(time.RFC3339)

	emptyBatchBody, err := json.Marshal(map[string]any{
		"from": windowFrom,
		"to":   windowTo,
		"step": "1m",
		"queries": []map[string]any{
			{
				"name":   "total",
				"metric": "game.tick.duration_ms",
				"agg":    "sum",
			},
		},
		"formulas": []map[string]any{
			{
				"name":       "doubled",
				"expression": "total * 2",
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal empty metrics_batch request: %w", err)
	}

	type endpointCapture struct {
		fileName    string
		method      string
		pathAndArgs string
		token       string
		body        []byte
	}

	captures := []endpointCapture{
		{fileName: "healthz.json", pathAndArgs: "/v1/healthz"},
		{fileName: "readyz.json", pathAndArgs: "/v1/readyz"},
		{fileName: "stats.json", pathAndArgs: "/v1/stats", token: emptyQueryToken},
		{fileName: "metric_names.json", pathAndArgs: "/v1/metrics/names", token: emptyQueryToken},
		{
			fileName: "metrics_query.json",
			pathAndArgs: "/v1/metrics/query?name=game.tick.duration_ms" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo) +
				"&step=1m0s",
			token: emptyQueryToken,
		},
		{
			fileName: "metrics_distribution.json",
			pathAndArgs: "/v1/metrics/distribution?name=game.tick.duration_ms" +
				"&from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo),
			token: emptyQueryToken,
		},
		{
			fileName:    "metrics_batch.json",
			method:      http.MethodPost,
			pathAndArgs: "/v1/metrics/batch",
			token:       emptyQueryToken,
			body:        emptyBatchBody,
		},
		{
			fileName: "logs.json",
			pathAndArgs: "/v1/logs?from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo),
			token: emptyQueryToken,
		},
		{
			fileName: "log_facets.json",
			pathAndArgs: "/v1/logs/facets?from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo),
			token: emptyQueryToken,
		},
		{fileName: "issues.json", pathAndArgs: "/v1/issues", token: emptyQueryToken},
		{fileName: "feedback.json", pathAndArgs: "/v1/feedback", token: emptyQueryToken},
		{fileName: "transactions.json", pathAndArgs: "/v1/transactions", token: emptyQueryToken},
		{
			fileName: "traces.json",
			pathAndArgs: "/v1/traces?from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo),
			token: emptyQueryToken,
		},
		{
			fileName: "trace_facets.json",
			pathAndArgs: "/v1/traces/facets?from=" + url.QueryEscape(windowFrom) +
				"&to=" + url.QueryEscape(windowTo),
			token: emptyQueryToken,
		},
		{fileName: "sessions.json", pathAndArgs: "/v1/sessions", token: emptyQueryToken},
		{fileName: "alerts.json", pathAndArgs: "/v1/alerts", token: emptyQueryToken},
		{fileName: "devices.json", pathAndArgs: "/v1/devices", token: emptyAdminToken},
	}

	for _, item := range captures {
		method := item.method
		if method == "" {
			method = http.MethodGet
		}
		raw, captureErr := fetchJSON(ctx, httpClient, method, queryBaseURL+item.pathAndArgs, item.token, item.body)
		if captureErr != nil {
			return fmt.Errorf("%s (%s %s): %w", item.fileName, method, item.pathAndArgs, captureErr)
		}
		if err := writeIndentedJSON(filepath.Join(outDir, item.fileName), raw); err != nil {
			return err
		}
	}

	// Verify by-ID trace lookup returns 404 on an empty server (matching issues and events).
	if err := assertStatusCode(ctx, httpClient, http.MethodGet, queryBaseURL+"/v1/traces/"+emptyTraceID, emptyQueryToken, http.StatusNotFound); err != nil {
		return fmt.Errorf("verify missing trace 404: %w", err)
	}

	// Capture an empty /v1/projects response from a live zero-project server instance
	// (observe.yaml validation requires at least one project, while server.New allows zero projects).
	if err := captureEmptyProjectsFixture(ctx, httpClient, filepath.Join(workDir, "zero-projects-data"), filepath.Join(outDir, "projects.json")); err != nil {
		return err
	}

	return nil
}

func captureEmptyProjectsFixture(ctx context.Context, httpClient *http.Client, dataDir, outputPath string) error {
	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         emptyQueryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          64,
		},
		Storage: config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       50 * time.Millisecond,
		},
		Projects: nil,
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects)
	if err != nil {
		return fmt.Errorf("open zero-project storage: %w", err)
	}
	defer func() { _ = store.Close() }()

	srv, err := server.New(cfg, store)
	if err != nil {
		return fmt.Errorf("initialize zero-project server: %w", err)
	}
	if err := srv.Start(ctx); err != nil {
		return fmt.Errorf("start zero-project server: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	raw, err := fetchJSON(ctx, httpClient, http.MethodGet, "http://"+srv.QueryAddr()+"/v1/projects", emptyQueryToken, nil)
	if err != nil {
		return fmt.Errorf("projects.json (GET /v1/projects): %w", err)
	}
	return writeIndentedJSON(outputPath, raw)
}

// captureMidnightLogFixtures starts a live Observe server with deterministic
// logs spanning consecutive UTC daily partitions (2026-12-08 and 2026-12-09) so
// both partitions assign row id=1, and captures both a single cross-midnight
// response and a two-page opaque-cursor continuation sequence.
func captureMidnightLogFixtures(ctx context.Context, httpClient *http.Client, dataDir, outDir string) error {
	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         populatedToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          64,
		},
		Storage: config.StorageConfig{
			DataDir:             dataDir,
			RetentionDays:       14,
			MaxSeriesPerProject: 1000,
			FlushInterval:       25 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         "1",
			Slug:       "game-server",
			PublicKeys: []string{gameServerKey},
		}},
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects, storage.WithClock(func() time.Time {
		return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	}))
	if err != nil {
		return fmt.Errorf("open midnight fixture storage: %w", err)
	}
	defer func() { _ = store.Close() }()

	srv, err := server.New(cfg, store)
	if err != nil {
		return fmt.Errorf("initialize midnight fixture server: %w", err)
	}
	if err := srv.Start(ctx); err != nil {
		return fmt.Errorf("start midnight fixture server: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	day1End := time.Date(2026, 12, 8, 23, 59, 59, 0, time.UTC)
	day2Midnight := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

	seedLogs := []model.LogRecord{
		{
			Timestamp:   day1End,
			ProjectID:   "1",
			Level:       "warn",
			Severity:    13,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "game-server@1.4.2",
			Body:        "midnight boundary day 1 row 1",
			Attributes: map[string]any{
				"env":           "prod",
				"partition_day": "2026-12-08",
				"seq":           1,
			},
		},
		{
			Timestamp:   day2Midnight,
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "game-server@1.4.2",
			Body:        "midnight boundary day 2 row 1",
			Attributes: map[string]any{
				"env":           "prod",
				"partition_day": "2026-12-09",
				"seq":           1,
			},
		},
		{
			Timestamp:   day2Midnight,
			ProjectID:   "1",
			Level:       "error",
			Severity:    17,
			Service:     "gameserver",
			ServerID:    "node-1",
			Environment: "production",
			Release:     "game-server@1.4.2",
			Body:        "midnight boundary day 2 row 2",
			Attributes: map[string]any{
				"env":           "prod",
				"partition_day": "2026-12-09",
				"seq":           2,
			},
		},
	}

	if err := store.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: "1",
		Logs:      seedLogs,
	}); err != nil {
		return fmt.Errorf("ingest midnight fixture logs: %w", err)
	}
	if err := store.Flush(ctx); err != nil {
		return fmt.Errorf("flush midnight fixture logs: %w", err)
	}

	baseURL := "http://" + srv.QueryAddr()
	fromParam := url.QueryEscape(day1End.Add(-time.Minute).Format(time.RFC3339))
	toParam := url.QueryEscape(day2Midnight.Add(time.Minute).Format(time.RFC3339))
	commonQuery := "/v1/logs?project=game-server&from=" + fromParam + "&to=" + toParam

	allRaw, err := fetchJSON(ctx, httpClient, http.MethodGet, baseURL+commonQuery+"&limit=10", populatedToken, nil)
	if err != nil {
		return fmt.Errorf("logs_midnight.json: %w", err)
	}
	if err := writeIndentedJSON(filepath.Join(outDir, "logs_midnight.json"), allRaw); err != nil {
		return err
	}

	page1Raw, err := fetchJSON(ctx, httpClient, http.MethodGet, baseURL+commonQuery+"&limit=2", populatedToken, nil)
	if err != nil {
		return fmt.Errorf("logs_midnight_page_1.json: %w", err)
	}
	if err := writeIndentedJSON(filepath.Join(outDir, "logs_midnight_page_1.json"), page1Raw); err != nil {
		return err
	}

	var page1 model.LogPage
	if err := json.Unmarshal(page1Raw, &page1); err != nil {
		return fmt.Errorf("decode logs_midnight_page_1.json: %w", err)
	}
	if !page1.HasMore || page1.NextCursor == "" {
		return fmt.Errorf("logs_midnight_page_1.json expected has_more=true and opaque next_cursor, got has_more=%v next_cursor=%q", page1.HasMore, page1.NextCursor)
	}

	page2URL := baseURL + commonQuery + "&limit=2&cursor=" + url.QueryEscape(page1.NextCursor)
	page2Raw, err := fetchJSON(ctx, httpClient, http.MethodGet, page2URL, populatedToken, nil)
	if err != nil {
		return fmt.Errorf("logs_midnight_page_2.json: %w", err)
	}
	if err := writeIndentedJSON(filepath.Join(outDir, "logs_midnight_page_2.json"), page2Raw); err != nil {
		return err
	}

	return nil
}

func seedPopulatedTelemetry(
	ctx context.Context,
	httpClient *http.Client,
	ingestAddr string,
	ingestBaseURL string,
) (string, string, error) {
	gameDSN := fmt.Sprintf("http://%s@%s/1", gameServerKey, ingestAddr)
	sentryClient, err := sentry.NewClient(sentry.ClientOptions{
		Dsn:              gameDSN,
		Environment:      "production",
		Release:          "game-server@1.4.2",
		ServerName:       "node-1-node",
		EnableLogs:       true,
		EnableTracing:    true,
		TracesSampleRate: 1.0,
		Tags: map[string]string{
			"service":   "gameserver",
			"server_id": "node-1",
		},
	})
	if err != nil {
		return "", "", fmt.Errorf("create sentry client: %w", err)
	}

	scope := sentry.NewScope()
	scope.SetTag("service", "gameserver")
	scope.SetTag("server_id", "node-1")
	hub := sentry.NewHub(sentryClient, scope)
	sentryCtx := sentry.SetHubOnContext(ctx, hub)

	meter := sentry.NewMeter(sentryCtx)
	meter.SetAttributes(
		attribute.String("service", "gameserver"),
		attribute.String("server_id", "node-1"),
	)
	meter.Count("game.chat.messages", 12, sentry.WithAttributes(attribute.String("channel", "global")))
	meter.Gauge("game.players", 142, sentry.WithAttributes(attribute.String("region", "us-ord")))
	for index := 1; index <= 100; index++ {
		sampleValue := float64(index) * 0.5
		meter.Distribution(
			"game.tick.duration_ms",
			sampleValue,
			sentry.WithUnit(sentry.UnitMillisecond),
		)
	}
	meter.Distribution("game.tick.system_ms", 18.0, sentry.WithAttributes(attribute.String("system", "physics")))
	meter.Distribution("game.tick.system_ms", 9.0, sentry.WithAttributes(attribute.String("system", "ai")))
	meter.Distribution("game.tick.system_ms", 2.0, sentry.WithAttributes(attribute.String("system", "weather")))

	transaction := sentry.StartTransaction(sentryCtx, "world.tick", sentry.WithOpName("game.tick"))
	transaction.SetTag("service", "gameserver")
	transaction.SetTag("server_id", "node-1")
	transactionCtx := transaction.Context()
	traceID := transaction.TraceID.String()

	childSpan := transaction.StartChild("ecs.physics")
	time.Sleep(5 * time.Millisecond)
	childSpan.Finish()

	zapCore := sentryzap.NewSentryCore(transactionCtx, sentryzap.Option{
		Level: []zapcore.Level{zapcore.WarnLevel, zapcore.ErrorLevel},
	})
	zapLogger := zap.New(zapCore).With(
		zap.String("service", "gameserver"),
		zap.String("server_id", "node-1"),
	)
	zapLogger.Warn(
		"slow tick overrun detected",
		zap.String("env", "prod"),
		zap.String("region", "eu"),
		zap.Int("tick", 9001),
		zap.Float64("duration_ms", 51.4),
	)
	time.Sleep(2 * time.Millisecond)
	zapLogger.Error(
		"tick watchdog threshold exceeded",
		zap.String("env", "prod"),
		zap.String("region", "eu"),
		zap.Int("tick", 9002),
	)

	transactionHub := sentry.GetHubFromContext(transactionCtx)
	if transactionHub == nil {
		return "", "", errors.New("missing sentry hub on transaction context")
	}
	var gameEventID string
	transactionHub.WithScope(func(eventScope *sentry.Scope) {
		eventScope.SetTag("service", "gameserver")
		eventScope.SetTag("server_id", "node-1")
		eventScope.AddAttachment(&sentry.Attachment{
			Filename:    "telemetry.json",
			ContentType: "application/json",
			Payload:     []byte(`{"tick":9001,"players":142}`),
		})
		id := transactionHub.CaptureException(errors.New("physics broadphase overflow"))
		if id != nil {
			gameEventID = string(*id)
		}
	})
	if gameEventID == "" {
		return "", "", errors.New("failed to capture exception event")
	}

	transaction.Status = sentry.SpanStatusOK
	transaction.Finish()
	if !sentryClient.Flush(5 * time.Second) {
		return "", "", errors.New("timed out flushing sentry client")
	}

	seededNow := time.Now().UTC()
	bugReportBytes := []byte(`{"scene":"Town Square","fps":59.8,"player":"Kael"}`)
	minidumpBytes := []byte{0x4d, 0x44, 0x4d, 0x50, 0x00, 0x0a, 0xff, 0xfe, 0x10, 0x20, '\n', 0x7f, 0x80}

	godotEnvelope, err := buildGodotEnvelope(godotEventID, seededNow, bugReportBytes, minidumpBytes)
	if err != nil {
		return "", "", err
	}
	if err := postEnvelope(ctx, httpClient, ingestBaseURL+"/api/2/envelope/", gameClientKey, godotEnvelope); err != nil {
		return "", "", fmt.Errorf("post godot envelope: %w", err)
	}

	for _, status := range []string{"ok", "ok", "crashed"} {
		sessionEnvelope, buildErr := buildSessionEnvelope(seededNow, "game-client@0.9.0", "production", status)
		if buildErr != nil {
			return "", "", buildErr
		}
		if err := postEnvelope(ctx, httpClient, ingestBaseURL+"/api/2/envelope/", gameClientKey, sessionEnvelope); err != nil {
			return "", "", fmt.Errorf("post session envelope: %w", err)
		}
	}

	simpleEnvelope, err := buildSimpleEventEnvelope(simpleEventID, "TypeError: Cannot read properties of undefined")
	if err != nil {
		return "", "", err
	}
	if err := postEnvelope(ctx, httpClient, ingestBaseURL+"/api/1/envelope/", gameServerKey, simpleEnvelope); err != nil {
		return "", "", fmt.Errorf("post simple event envelope: %w", err)
	}

	clientReportEnvelope, err := buildClientReportEnvelope(seededNow)
	if err != nil {
		return "", "", err
	}
	if err := postEnvelope(ctx, httpClient, ingestBaseURL+"/api/2/envelope/", gameClientKey, clientReportEnvelope); err != nil {
		return "", "", fmt.Errorf("post client report envelope: %w", err)
	}

	return traceID, gameEventID, nil
}

func waitForPopulatedState(ctx context.Context, apiClient *client.Client) error {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		stats, statsErr := apiClient.Stats(ctx)
		if statsErr == nil &&
			stats.MetricsIngested >= 105 &&
			stats.LogsIngested >= 2 &&
			stats.EventsIngested >= 3 &&
			stats.AttachmentsStored >= 3 &&
			stats.FeedbackIngested >= 1 &&
			stats.TransactionsStored >= 1 &&
			stats.SessionsIngested >= 4 &&
			stats.SDKDiscardedEvents >= 4 {
			alertsSnapshot, alertsErr := apiClient.GetAlerts(ctx, 10)
			if alertsErr == nil && alertsSnapshot != nil && len(alertsSnapshot.States) >= 2 && len(alertsSnapshot.History) >= 1 {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("timed out waiting for populated telemetry and alert evaluation")
}

func postEnvelope(ctx context.Context, httpClient *http.Client, endpoint, sentryKey string, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+sentryKey)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

func fetchJSON(
	ctx context.Context,
	httpClient *http.Client,
	method string,
	targetURL string,
	token string,
	requestBody []byte,
) ([]byte, error) {
	var bodyReader io.Reader
	if requestBody != nil {
		bodyReader = bytes.NewReader(requestBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if requestBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("expected status 200, got %d: %s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

func assertStatusCode(
	ctx context.Context,
	httpClient *http.Client,
	method string,
	targetURL string,
	token string,
	expectedStatus int,
) error {
	req, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != expectedStatus {
		return fmt.Errorf("expected status %d, got %d: %s", expectedStatus, resp.StatusCode, string(raw))
	}
	return nil
}

func writeIndentedJSON(path string, raw []byte) error {
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, raw, "", "  "); err != nil {
		return fmt.Errorf("format JSON for %s: %w", path, err)
	}
	formatted.WriteByte('\n')
	if err := os.WriteFile(path, formatted.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write fixture %s: %w", path, err)
	}
	return nil
}

func buildGodotEnvelope(eventID string, ts time.Time, bugReport, minidump []byte) ([]byte, error) {
	var buf bytes.Buffer
	writeLine := func(v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(raw)
		buf.WriteByte('\n')
		return nil
	}

	if err := writeLine(map[string]any{
		"event_id": eventID,
		"sent_at":  ts.Format(time.RFC3339Nano),
	}); err != nil {
		return nil, err
	}

	eventPayload, err := json.Marshal(map[string]any{
		"event_id":    eventID,
		"timestamp":   ts.Format(time.RFC3339Nano),
		"level":       "error",
		"release":     "game-client@0.9.0",
		"environment": "production",
		"message":     "Godot renderer crash",
		"user": map[string]any{
			"username":   "Kael",
			"ip_address": "203.0.113.15",
		},
	})
	if err != nil {
		return nil, err
	}
	if err := writeLine(map[string]any{"type": "event", "length": len(eventPayload)}); err != nil {
		return nil, err
	}
	buf.Write(eventPayload)
	buf.WriteByte('\n')

	if err := writeLine(map[string]any{
		"type":            "attachment",
		"filename":        "bug_report.json",
		"content_type":    "application/json",
		"attachment_type": "event.attachment",
		"length":          len(bugReport),
	}); err != nil {
		return nil, err
	}
	buf.Write(bugReport)
	buf.WriteByte('\n')

	if err := writeLine(map[string]any{
		"type":            "attachment",
		"filename":        "event.minidump",
		"content_type":    "application/octet-stream",
		"attachment_type": "event.minidump",
		"length":          len(minidump),
	}); err != nil {
		return nil, err
	}
	buf.Write(minidump)
	buf.WriteByte('\n')

	feedbackPayload, err := json.Marshal(map[string]any{
		"event_id":    feedbackEventID,
		"timestamp":   ts.Format(time.RFC3339Nano),
		"release":     "game-client@0.9.0",
		"environment": "production",
		"contexts": map[string]any{
			"feedback": map[string]any{
				"associated_event_id": eventID,
				"name":                "Kael",
				"message":             "My character got stuck behind the fountain in Town Square.",
			},
		},
	})
	if err != nil {
		return nil, err
	}
	if err := writeLine(map[string]any{"type": "feedback", "length": len(feedbackPayload)}); err != nil {
		return nil, err
	}
	buf.Write(feedbackPayload)
	buf.WriteByte('\n')

	sessionPayload, err := json.Marshal(map[string]any{
		"started":   ts.Format(time.RFC3339Nano),
		"timestamp": ts.Format(time.RFC3339Nano),
		"status":    "ok",
		"attrs": map[string]any{
			"release":     "game-client@0.9.0",
			"environment": "production",
		},
	})
	if err != nil {
		return nil, err
	}
	if err := writeLine(map[string]any{"type": "session", "length": len(sessionPayload)}); err != nil {
		return nil, err
	}
	buf.Write(sessionPayload)
	buf.WriteByte('\n')

	return buf.Bytes(), nil
}

func buildSessionEnvelope(ts time.Time, release, env, status string) ([]byte, error) {
	header, err := json.Marshal(map[string]any{"sent_at": ts.Format(time.RFC3339Nano)})
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"started":   ts.Format(time.RFC3339Nano),
		"timestamp": ts.Format(time.RFC3339Nano),
		"status":    status,
		"attrs": map[string]any{
			"release":     release,
			"environment": env,
		},
	})
	if err != nil {
		return nil, err
	}
	itemHeader, err := json.Marshal(map[string]any{"type": "session", "length": len(payload)})
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.Write(header)
	buf.WriteByte('\n')
	buf.Write(itemHeader)
	buf.WriteByte('\n')
	buf.Write(payload)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func buildSimpleEventEnvelope(eventID, message string) ([]byte, error) {
	headerJSON, err := json.Marshal(map[string]any{"event_id": eventID})
	if err != nil {
		return nil, err
	}
	payloadJSON, err := json.Marshal(map[string]any{
		"event_id": eventID,
		"level":    "error",
		"message":  message,
		"user": map[string]any{
			"id":         "u-1",
			"ip_address": "198.51.100.42",
		},
	})
	if err != nil {
		return nil, err
	}
	itemHeaderJSON, err := json.Marshal(map[string]any{
		"type":   "event",
		"length": len(payloadJSON),
	})
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.Write(headerJSON)
	buf.WriteByte('\n')
	buf.Write(itemHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payloadJSON)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func buildClientReportEnvelope(ts time.Time) ([]byte, error) {
	headerJSON, err := json.Marshal(map[string]any{"sent_at": ts.Format(time.RFC3339Nano)})
	if err != nil {
		return nil, err
	}
	payloadJSON, err := json.Marshal(map[string]any{
		"timestamp": ts.Format(time.RFC3339Nano),
		"discarded_events": []map[string]any{
			{"reason": "sample_rate", "category": "transaction", "quantity": 1},
			{"reason": "sample_rate", "category": "span", "quantity": 2},
			{"reason": "ratelimit_backoff", "category": "error", "quantity": 1},
		},
	})
	if err != nil {
		return nil, err
	}
	itemHeaderJSON, err := json.Marshal(map[string]any{
		"type":   "client_report",
		"length": len(payloadJSON),
	})
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	buf.Write(headerJSON)
	buf.WriteByte('\n')
	buf.Write(itemHeaderJSON)
	buf.WriteByte('\n')
	buf.Write(payloadJSON)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}
