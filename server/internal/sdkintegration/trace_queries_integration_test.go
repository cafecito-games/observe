// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package sdkintegration

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

type traceProbeConfig struct {
	QueryURL            string    `json:"query_url"`
	EmptyQueryURL       string    `json:"empty_query_url"`
	RowBudgetQueryURL   string    `json:"row_budget_query_url"`
	CardBudgetQueryURL  string    `json:"card_budget_query_url"`
	SlowURL             string    `json:"slow_url"`
	QueryToken          string    `json:"query_token"`
	QueryDeviceToken    string    `json:"query_device_token"`
	PushOnlyDeviceToken string    `json:"push_only_device_token"`
	ProjectSlug         string    `json:"project_slug"`
	CrossTraceID        string    `json:"cross_trace_id"`
	MiddleTraceID       string    `json:"middle_trace_id"`
	OldestTraceID       string    `json:"oldest_trace_id"`
	From                time.Time `json:"from"`
	To                  time.Time `json:"to"`
}

func makeIntegrationTransaction(
	eventID, traceID, spanID string,
	endTime time.Time,
	durationMs float64,
	projectID, name, op, status, service, serverID, environment, release string,
	tags map[string]string,
	childSpans []map[string]any,
) model.TransactionRecord {
	startTime := endTime.Add(-time.Duration(durationMs * float64(time.Millisecond)))
	payloadMap := map[string]any{
		"event_id":        eventID,
		"type":            "transaction",
		"transaction":     name,
		"start_timestamp": float64(startTime.UnixNano()) / 1e9,
		"timestamp":       float64(endTime.UnixNano()) / 1e9,
		"contexts": map[string]any{
			"trace": map[string]any{
				"trace_id": traceID,
				"span_id":  spanID,
				"op":       op,
				"status":   status,
			},
		},
		"tags":  tags,
		"spans": childSpans,
	}
	rawPayload, _ := json.Marshal(payloadMap)
	return model.TransactionRecord{
		EventID:     eventID,
		TraceID:     traceID,
		SpanID:      spanID,
		Timestamp:   endTime,
		ProjectID:   projectID,
		Name:        name,
		Op:          op,
		Status:      status,
		DurationMs:  durationMs,
		Service:     service,
		ServerID:    serverID,
		Environment: environment,
		Release:     release,
		SpanCount:   len(childSpans) + 1,
		Tags:        tags,
		RawPayload:  rawPayload,
	}
}

func TestGoSDKTraceSummariesAndFacetsEndToEnd(t *testing.T) {
	if os.Getenv(integrationEnvVar) == "" {
		t.Skipf("set %s=1 (or run `task sdk:integration`) to run the SDK trace summaries and facets round trip", integrationEnvVar)
	}

	const (
		projectID     = "1"
		projectSlug   = "sdk-traces-project"
		projectKey    = "0123456789abcdef0123456789abcdef"
		queryToken    = "sdk-traces-integration-token"
		crossTraceID  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		middleTraceID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		oldestTraceID = "cccccccccccccccccccccccccccccccc"
	)

	ctx := context.Background()
	// Place dayBoundary at UTC midnight today so cross-partition transactions stay within retention.
	nowUTC := time.Now().UTC()
	dayBoundary := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	windowFrom := dayBoundary.Add(-2 * time.Minute)
	windowTo := dayBoundary.Add(2 * time.Minute)

	mainSrv, mainStore := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, nil)

	queryCode, err := mainStore.CreateCode(ctx, "sdk-traces-query-device", []string{model.DeviceGrantQuery}, 5*time.Minute)
	require.NoError(t, err)
	queryDevice, err := mainStore.ClaimCode(ctx, queryCode.Code, "SDK Traces Query Device")
	require.NoError(t, err)

	pushCode, err := mainStore.CreateCode(ctx, "sdk-traces-push-device", []string{model.DeviceGrantAlertPush}, 5*time.Minute)
	require.NoError(t, err)
	pushDevice, err := mainStore.ClaimCode(ctx, pushCode.Code, "SDK Traces Push Device")
	require.NoError(t, err)

	require.NoError(t, mainStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Transactions: []model.TransactionRecord{
			makeIntegrationTransaction(
				"11111111111111111111111111111111", crossTraceID, "0000000000000001",
				dayBoundary.Add(-time.Second), 500,
				projectID, "POST /checkout", "http.server", "ok",
				"checkout-api", "node-1", "production", "2026.12.09",
				map[string]string{"region": "eu-west", "tier": "edge"},
				nil,
			),
			makeIntegrationTransaction(
				"22222222222222222222222222222222", crossTraceID, "0000000000000002",
				dayBoundary.Add(time.Second), 200,
				projectID, "stripe.charge", "http.client", "ok",
				"payments-api", "node-2", "production", "2026.12.09",
				map[string]string{"region": "eu-west"},
				[]map[string]any{{
					"span_id": "0000000000000003",
					"op":      "db.query",
					"status":  "internal_error",
					"data":    map[string]any{"service.name": "postgres"},
				}},
			),
			makeIntegrationTransaction(
				"33333333333333333333333333333333", middleTraceID, "0000000000000004",
				dayBoundary.Add(-5*time.Second), 150,
				projectID, "GET /inventory", "http.server", "ok",
				"inventory-api", "node-1", "staging", "2026.12.08",
				map[string]string{"region": "us-east"},
				nil,
			),
			makeIntegrationTransaction(
				"44444444444444444444444444444444", oldestTraceID, "0000000000000005",
				dayBoundary.Add(-10*time.Second), 80,
				projectID, "GET /health", "http.server", "ok",
				"gateway-api", "node-3", "production", "2026.12.08",
				map[string]string{"region": "ap-south"},
				nil,
			),
		},
	}))
	require.NoError(t, mainStore.Flush(ctx))

	emptySrv, _ := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, nil)

	rowBudgetSrv, rowBudgetStore := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, func(cfg *config.Config) {
		cfg.Storage.MaxTraceScanRows = 1
	})
	require.NoError(t, rowBudgetStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Transactions: []model.TransactionRecord{
			makeIntegrationTransaction(
				"55555555555555555555555555555551", "ddddddddddddddddddddddddddddddd1", "0000000000000011",
				dayBoundary.Add(-2*time.Second), 50,
				projectID, "GET /a", "http.server", "ok", "svc-a", "node-1", "prod", "v1", nil, nil,
			),
			makeIntegrationTransaction(
				"55555555555555555555555555555552", "ddddddddddddddddddddddddddddddd2", "0000000000000012",
				dayBoundary.Add(-1*time.Second), 50,
				projectID, "GET /b", "http.server", "ok", "svc-b", "node-1", "prod", "v1", nil, nil,
			),
		},
	}))
	require.NoError(t, rowBudgetStore.Flush(ctx))

	cardBudgetSrv, cardBudgetStore := startLiveLogServer(t, projectID, projectSlug, projectKey, queryToken, func(cfg *config.Config) {
		cfg.Storage.MaxTraceFacetDistinctValues = 2
	})
	require.NoError(t, cardBudgetStore.Ingest(ctx, &model.DecodedEnvelope{
		ProjectID: projectID,
		Transactions: []model.TransactionRecord{
			makeIntegrationTransaction(
				"66666666666666666666666666666661", "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeee1", "0000000000000021",
				dayBoundary.Add(-1*time.Second), 50,
				projectID, "GET /card", "http.server", "ok", "svc-card", "node-1", "prod", "v1",
				map[string]string{"k1": "v1", "k2": "v2", "k3": "v3"}, nil,
			),
		},
	}))
	require.NoError(t, cardBudgetStore.Flush(ctx))

	slowSrv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(slowSrv.Close)

	t.Run("duplicate and conflicting URL parameters return 400", func(t *testing.T) {
		httpClient := &http.Client{Timeout: 5 * time.Second}
		badPaths := []string{
			"/v1/traces?env=prod&environment=staging",
			"/v1/traces?service=",
			"/v1/traces?min_ms=500&max_ms=100",
			"/v1/traces?tag=region=eu&tag=region=us",
			"/v1/traces/facets?env=prod&environment=staging",
			"/v1/traces/facets?errors_only=notabool",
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
			assert.NotContains(t, string(body), `"traces":`)
			assert.NotContains(t, string(body), `"fields":`)
		}
	})

	t.Run("sdk client trace probe", func(t *testing.T) {
		runTraceProbe(t, traceProbeConfig{
			QueryURL:            "http://" + mainSrv.QueryAddr(),
			EmptyQueryURL:       "http://" + emptySrv.QueryAddr(),
			RowBudgetQueryURL:   "http://" + rowBudgetSrv.QueryAddr(),
			CardBudgetQueryURL:  "http://" + cardBudgetSrv.QueryAddr(),
			SlowURL:             slowSrv.URL,
			QueryToken:          queryToken,
			QueryDeviceToken:    queryDevice.Token,
			PushOnlyDeviceToken: pushDevice.Token,
			ProjectSlug:         projectSlug,
			CrossTraceID:        crossTraceID,
			MiddleTraceID:       middleTraceID,
			OldestTraceID:       oldestTraceID,
			From:                windowFrom,
			To:                  windowTo,
		})
	})
}

func runTraceProbe(t *testing.T, probeCfg traceProbeConfig) {
	t.Helper()

	sdkDir := filepath.Join(repositoryRoot(t), "sdk", "go")
	require.DirExists(t, sdkDir)

	encodedCfg, err := json.Marshal(probeCfg)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	command := exec.CommandContext(ctx, "go", "run", "./internal/tools", "trace")
	command.Dir = sdkDir
	command.Env = append(os.Environ(),
		"GOWORK=off",
		"CGO_ENABLED=0",
		"OBSERVE_TRACE_PROBE_CONFIG="+string(encodedCfg),
	)

	var stderr []byte
	stdout, err := command.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr = exitErr.Stderr
	}
	require.NoError(t, err, "sdk tools trace failed:\nstdout: %s\nstderr: %s", stdout, stderr)
}
