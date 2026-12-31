// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sdkintegration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/server"
	"github.com/cafecito-games/observe/server/internal/storage"
)

type logProbeConfig struct {
	QueryURL            string    `json:"query_url"`
	RowBudgetQueryURL   string    `json:"row_budget_query_url"`
	CardBudgetQueryURL  string    `json:"card_budget_query_url"`
	SlowFacetsURL       string    `json:"slow_facets_url"`
	TriggerSSEIngestURL string    `json:"trigger_sse_ingest_url"`
	QueryToken          string    `json:"query_token"`
	QueryDeviceToken    string    `json:"query_device_token"`
	PushOnlyDeviceToken string    `json:"push_only_device_token"`
	ProjectSlug         string    `json:"project_slug"`
	From                time.Time `json:"from"`
	To                  time.Time `json:"to"`
}

func TestGoSDKLogPredicatesAndFacetsEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the SDK log predicates round trip", integrationEnvVar)
	}

	const (
		projectID   = "1"
		projectSlug = "sdk-logs-project"
		projectKey  = "fedcba9876543210fedcba9876543210"
		queryToken  = "sdk-logs-integration-token"
	)

	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Minute)
	windowFrom := base.Add(-time.Minute)
	windowTo := base.Add(5 * time.Minute)

	mainSrv, mainStore := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, nil)

	// Enroll a query-grant device and a push-only device to verify 200 vs 403.
	queryCode, err := mainStore.CreateCode(ctx, "sdk-logs-query-device", []string{model.DeviceGrantQuery}, 5*time.Minute)
	require.NoError(t, err)
	queryDevice, err := mainStore.ClaimCode(ctx, queryCode.Code, "SDK Logs Query Device")
	require.NoError(t, err)

	pushCode, err := mainStore.CreateCode(ctx, "sdk-logs-push-device", []string{model.DeviceGrantAlertPush}, 5*time.Minute)
	require.NoError(t, err)
	pushDevice, err := mainStore.ClaimCode(ctx, pushCode.Code, "SDK Logs Push Device")
	require.NoError(t, err)

	// Seed rich log dataset covering exact queries, wildcards, escaped literals,
	// not/exists predicates, contextual facet narrowing, and post-filtered pagination.
	seedLogs := []model.LogRecord{
		{
			Timestamp:   base.Add(1 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "uzir-api",
			Environment: "prod",
			ServerID:    "node-1",
			Release:     "v1.0.0",
			TraceID:     "trace-exact-1",
			Body:        "uzir-api exact prod",
			Attributes:  map[string]any{"region": "eu-west", "tier": "edge"},
		},
		{
			Timestamp:   base.Add(2 * time.Second),
			ProjectID:   projectID,
			Level:       "warn",
			Service:     "uzir-world",
			Environment: "prod",
			ServerID:    "node-2",
			Release:     "v1.0.1",
			TraceID:     "trace-world-1",
			Body:        "uzir-world us-east",
			Attributes:  map[string]any{"region": "us-east", "tier": "core"},
		},
		{
			Timestamp:   base.Add(3 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "uzir-api",
			Environment: "staging",
			ServerID:    "node-10",
			Release:     "v1.1.0",
			Body:        "uzir-api staging no trace",
			Attributes:  map[string]any{"region": "eu-central"},
		},
		{
			Timestamp:   base.Add(4 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "my-uzir-api",
			Environment: "prod",
			ServerID:    "node-3",
			Body:        "prefixed service must not match uzir-*",
			Attributes:  map[string]any{"region": "eu-west"},
		},
		{
			Timestamp:   base.Add(5 * time.Second),
			ProjectID:   projectID,
			Level:       "error",
			Service:     "billing-api",
			Environment: "prod",
			ServerID:    "node-4",
			Body:        "billing without release",
			Attributes:  map[string]any{"region": "ap-south", "currency": "EUR"},
		},
		{
			Timestamp:   base.Add(6 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "svc*literal",
			Environment: "prod",
			Body:        "escaped star literal",
		},
		{
			Timestamp:   base.Add(7 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "svcXliteral",
			Environment: "prod",
			Body:        "non-literal star decoy",
		},
		{
			Timestamp:   base.Add(8 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "svc?one",
			Environment: "prod",
			Body:        "escaped question literal",
		},
		{
			Timestamp:   base.Add(9 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "svcXone",
			Environment: "prod",
			Body:        "non-literal question decoy",
		},
		{
			Timestamp:   base.Add(10 * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     "escape-attr-svc",
			Environment: "prod",
			Body:        "escaped backslash literal",
			Attributes:  map[string]any{"path": `dir\file`},
		},
	}

	// Interleave 5 matching and 5 non-matching records for post-filtered pagination.
	for i := range 10 {
		keepVal := "no-drop"
		if i%2 == 0 {
			keepVal = fmt.Sprintf("yes-%d", i)
		}
		seedLogs = append(seedLogs, model.LogRecord{
			Timestamp:   base.Add(time.Duration(20+i) * time.Second),
			ProjectID:   projectID,
			Level:       "info",
			Service:     fmt.Sprintf("page-svc-%d", i),
			Environment: "prod",
			Body:        fmt.Sprintf("page-record-%d", i),
			Attributes:  map[string]any{"keep": keepVal},
		})
	}

	require.NoError(t, mainStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Logs:      seedLogs,
	}))
	require.NoError(t, mainStore.Flush(ctx))

	// Trigger endpoint used by `sdk/go/internal/tools log` after connecting to GET /v1/logs/tail.
	triggerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		now := time.Now().UTC()
		liveRecords := []model.LogRecord{
			{
				Timestamp:  now.Add(1 * time.Millisecond),
				ProjectID:  projectID,
				Level:      "info",
				Service:    "sse-uzir-alpha",
				Body:       "sse match alpha",
				Attributes: map[string]any{"region": "eu-west", "live_tag": "a"},
			},
			{
				Timestamp:  now.Add(2 * time.Millisecond),
				ProjectID:  projectID,
				Level:      "info",
				Service:    "sse-uzir-excluded-region",
				Body:       "sse excluded by not region",
				Attributes: map[string]any{"region": "us-east", "live_tag": "b"},
			},
			{
				Timestamp:  now.Add(3 * time.Millisecond),
				ProjectID:  projectID,
				Level:      "info",
				Service:    "sse-uzir-missing-tag",
				Body:       "sse excluded by missing exists",
				Attributes: map[string]any{"region": "eu-west"},
			},
			{
				Timestamp:  now.Add(4 * time.Millisecond),
				ProjectID:  projectID,
				Level:      "warn",
				Service:    "sse-uzir-beta",
				Body:       "sse match beta",
				Attributes: map[string]any{"region": "ap-south", "live_tag": "c"},
			},
		}
		if ingestErr := mainStore.Ingest(r.Context(), &model.DecodedEnvelope{
			ProjectID: projectID,
			Logs:      liveRecords,
		}); ingestErr != nil {
			http.Error(w, ingestErr.Error(), http.StatusInternalServerError)
			return
		}
		if flushErr := mainStore.Flush(r.Context()); flushErr != nil {
			http.Error(w, flushErr.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(triggerSrv.Close)

	// Tight row-scan budget server.
	rowBudgetSrv, rowBudgetStore := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, func(cfg *config.Config) {
		cfg.Storage.MaxLogFacetScanRows = 2
		cfg.Storage.MaxLogFacetDistinctValues = 100
	})
	require.NoError(t, rowBudgetStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Logs: []model.LogRecord{
			{Timestamp: base.Add(1 * time.Second), ProjectID: projectID, Level: "info", Service: "s1", Body: "r1"},
			{Timestamp: base.Add(2 * time.Second), ProjectID: projectID, Level: "info", Service: "s2", Body: "r2"},
			{Timestamp: base.Add(3 * time.Second), ProjectID: projectID, Level: "info", Service: "s3", Body: "r3"},
		},
	}))
	require.NoError(t, rowBudgetStore.Flush(ctx))

	// Tight distinct-value cardinality budget server.
	cardBudgetSrv, cardBudgetStore := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, func(cfg *config.Config) {
		cfg.Storage.MaxLogFacetScanRows = 100
		cfg.Storage.MaxLogFacetDistinctValues = 2
	})
	require.NoError(t, cardBudgetStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Logs: []model.LogRecord{
			{
				Timestamp:  base.Add(1 * time.Second),
				ProjectID:  projectID,
				Level:      "info",
				Service:    "svc",
				Body:       "high-card",
				Attributes: map[string]any{"k1": "v1", "k2": "v2", "k3": "v3"},
			},
		},
	}))
	require.NoError(t, cardBudgetStore.Flush(ctx))

	// Slow endpoint to verify prompt client context cancellation on QueryLogFacets.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(slowSrv.Close)

	// Verify server-side duplicate/conflicting URL query parameters return 400 on live server.
	t.Run("duplicate and conflicting URL parameters return 400", func(t *testing.T) {
		httpClient := &http.Client{Timeout: 5 * time.Second}
		badPaths := []string{
			"/v1/logs?env=prod&environment=staging",
			"/v1/logs?service=a&service=b",
			"/v1/logs?attr.region=eu-west",
			"/v1/logs/facets?env=prod&environment=staging",
			"/v1/logs/facets?service=a&not=" + url.QueryEscape("service=b"),
			"/v1/logs/facets?attr.region=eu-west",
		}
		for _, path := range badPaths {
			req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+mainSrv.QueryAddr()+path, nil)
			require.NoError(t, reqErr)
			req.Header.Set("Authorization", "Bearer "+queryToken)
			resp, doErr := httpClient.Do(req)
			require.NoError(t, doErr)
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			require.NoError(t, readErr)
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "path %s body %s", path, string(body))
			assert.NotContains(t, string(body), `"fields":`)
		}
	})

	// Run the GOWORK=off SDK client probe against all live servers.
	t.Run("sdk client probe", func(t *testing.T) {
		runLogProbe(t, logProbeConfig{
			QueryURL:            "http://" + mainSrv.QueryAddr(),
			RowBudgetQueryURL:   "http://" + rowBudgetSrv.QueryAddr(),
			CardBudgetQueryURL:  "http://" + cardBudgetSrv.QueryAddr(),
			SlowFacetsURL:       slowSrv.URL,
			TriggerSSEIngestURL: triggerSrv.URL,
			QueryToken:          queryToken,
			QueryDeviceToken:    queryDevice.Token,
			PushOnlyDeviceToken: pushDevice.Token,
			ProjectSlug:         projectSlug,
			From:                windowFrom,
			To:                  windowTo,
		})
	})
}

func startLiveLogServer(
	t *testing.T,
	projectID, projectSlug, projectKey, queryToken string,
	customize func(*config.Config),
	storeOpts ...storage.Option,
) (*server.Server, *storage.Store) {
	t.Helper()

	cfg := &config.Config{
		Server: config.ServerConfig{
			IngestAddr:         "127.0.0.1:0",
			QueryAddr:          "127.0.0.1:0",
			QueryToken:         queryToken,
			MaxEnvelopeBytes:   config.DefaultMaxEnvelopeBytes,
			MaxAttachmentBytes: config.DefaultMaxAttachmentBytes,
			QueueSize:          256,
		},
		Storage: config.StorageConfig{
			DataDir:             t.TempDir(),
			RetentionDays:       14,
			MaxSeriesPerProject: 5000,
			FlushInterval:       25 * time.Millisecond,
		},
		Projects: []config.ProjectConfig{{
			ID:         projectID,
			Slug:       projectSlug,
			PublicKeys: []string{projectKey},
		}},
	}
	if customize != nil {
		customize(cfg)
	}

	store, err := storage.Open(cfg.Storage, cfg.Projects, storeOpts...)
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

	return srv, store
}

func runLogProbe(t *testing.T, probeCfg logProbeConfig) {
	t.Helper()

	sdkDir := filepath.Join(repositoryRoot(t), "sdk", "go")
	require.DirExists(t, sdkDir)

	encodedCfg, err := json.Marshal(probeCfg)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "run", "./internal/tools", "log")
	command.Dir = sdkDir
	command.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"OBSERVE_LOG_PROBE_CONFIG="+string(encodedCfg),
	)

	var stderr []byte
	stdout, err := command.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr = exitErr.Stderr
	}
	require.NoError(t, err, "sdk tools log failed:\nstdout: %s\nstderr: %s", stdout, stderr)
}
