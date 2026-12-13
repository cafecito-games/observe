// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

func TestAnnotationLogQueryProjectIsolation(t *testing.T) {
	t.Parallel()

	configuration := newTestConfig(t,
		config.ProjectConfig{
			ID:         "1",
			Slug:       "prod-api",
			PublicKeys: []string{"key-prod"},
		},
		config.ProjectConfig{
			ID:         "2",
			Slug:       "unrelated-billing",
			PublicKeys: []string{"key-billing"},
		},
	)
	srv, store := startTestServer(t, configuration)

	now := time.Now().UTC().Truncate(time.Second)
	from := now.Add(-10 * time.Minute)
	to := now.Add(10 * time.Minute)

	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "1",
		Logs: []model.LogRecord{
			{
				ProjectID:  "1",
				Timestamp:  now.Add(-2 * time.Minute),
				Level:      "info",
				Severity:   9,
				Service:    "api",
				Release:    "v2.4.0",
				Body:       "Deployed prod-api v2.4.0",
				Attributes: map[string]any{"event_type": "deployment"},
			},
		},
	}))
	require.NoError(t, store.Ingest(context.Background(), &model.DecodedEnvelope{
		ProjectID: "2",
		Logs: []model.LogRecord{
			{
				ProjectID:  "2",
				Timestamp:  now.Add(-1 * time.Minute),
				Level:      "error",
				Severity:   17,
				Service:    "billing",
				Release:    "v9.0.0",
				Body:       "Unrelated project incident",
				Attributes: map[string]any{"event_type": "deployment"},
			},
		},
	}))
	require.NoError(t, srv.Flush(context.Background()))

	queryURL := fmt.Sprintf(
		"/v1/logs?project=prod-api&from=%s&to=%s&attr=event_type=deployment&limit=50",
		url.QueryEscape(from.Format(time.RFC3339)),
		url.QueryEscape(to.Format(time.RFC3339)),
	)
	response := doDashboardHTTP(t, srv.queryHandler(), http.MethodGet, queryURL, configuration.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	var page struct {
		Logs []struct {
			ProjectID string `json:"project_id"`
			Body      string `json:"body"`
			Release   string `json:"release"`
		} `json:"logs"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &page))
	require.Len(t, page.Logs, 1)
	assert.Equal(t, "1", page.Logs[0].ProjectID)
	assert.Equal(t, "v2.4.0", page.Logs[0].Release)
	assert.Equal(t, "Deployed prod-api v2.4.0", page.Logs[0].Body)
}

func TestDashboardAnnotationsPublishAndReopen(t *testing.T) {
	t.Parallel()

	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	configuration := newTestConfig(t)
	configuration.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, configuration)
	handler := srv.queryHandler()

	annotatedDoc := `{
		"version": 1,
		"dashboard": "annotated-api",
		"title": "Annotated API",
		"project": "game-server",
		"queries": {
			"latency": {
				"source": "metrics",
				"metric": "http.server.duration",
				"agg": "p99"
			},
			"deploys": {
				"source": "logs",
				"where": {"event_type": "deployment"}
			}
		},
		"sections": [
			{
				"id": "overview",
				"title": "Overview",
				"rows": [
					{
						"height": "medium",
						"widgets": [
							{
								"type": "timeseries",
								"title": "Latency",
								"query": "latency",
								"annotations": [
									{
										"query": "deploys",
										"kind": "deployment",
										"label": "Releases",
										"label_field": "release",
										"limit": 80
									}
								]
							}
						]
					}
				]
			}
		]
	}`

	putRec := doDashboardHTTP(
		t,
		handler,
		http.MethodPut,
		"/v1/dashboards/annotated-api",
		configuration.Server.AdminToken,
		"application/json",
		makeDashboardEnvelope(t, nil, annotatedDoc),
	)
	require.Equal(t, http.StatusOK, putRec.Code, putRec.Body.String())

	getRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/annotated-api", configuration.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, getRec.Code, getRec.Body.String())
	assert.Contains(t, getRec.Body.String(), `"annotations":[`)
	assert.Contains(t, getRec.Body.String(), `"label_field":"release"`)

	invalidDoc := `{
		"version": 1,
		"dashboard": "annotated-bad",
		"title": "Annotated Bad",
		"queries": {
			"latency": {"source": "metrics", "metric": "http.server.duration", "agg": "p99"}
		},
		"sections": [
			{
				"id": "overview",
				"title": "Overview",
				"rows": [
					{
						"height": "medium",
						"widgets": [
							{
								"type": "timeseries",
								"query": "latency",
								"annotations": [
									{"query": "latency", "kind": "deployment"}
								]
							}
						]
					}
				]
			}
		]
	}`
	badRec := doDashboardHTTP(
		t,
		handler,
		http.MethodPut,
		"/v1/dashboards/annotated-bad",
		configuration.Server.AdminToken,
		"application/json",
		makeDashboardEnvelope(t, nil, invalidDoc),
	)
	assert.Equal(t, http.StatusUnprocessableEntity, badRec.Code, badRec.Body.String())

	malformedPayloads := []struct {
		name            string
		annotationsJSON string
	}{
		{
			name:            "explicit null annotation limit",
			annotationsJSON: `[{"query": "deploys", "kind": "deployment", "limit": null}]`,
		},
		{
			name:            "unknown field inside annotation object",
			annotationsJSON: `[{"query": "deploys", "kind": "deployment", "unknown_key": 1}]`,
		},
		{
			name:            "explicit null annotations array",
			annotationsJSON: `null`,
		},
	}

	for _, testCase := range malformedPayloads {
		t.Run(testCase.name, func(t *testing.T) {
			doc := fmt.Sprintf(`{
				"version": 1,
				"dashboard": "annotated-malformed",
				"title": "Annotated Malformed",
				"queries": {
					"latency": {"source": "metrics", "metric": "http.server.duration", "agg": "p99"},
					"deploys": {"source": "logs"}
				},
				"sections": [
					{
						"id": "overview",
						"title": "Overview",
						"rows": [
							{
								"height": "medium",
								"widgets": [
									{
										"type": "timeseries",
										"query": "latency",
										"annotations": %s
									}
								]
							}
						]
					}
				]
			}`, testCase.annotationsJSON)
			response := doDashboardHTTP(
				t,
				handler,
				http.MethodPut,
				"/v1/dashboards/annotated-malformed",
				configuration.Server.AdminToken,
				"application/json",
				makeDashboardEnvelope(t, nil, doc),
			)
			assert.True(
				t,
				response.Code == http.StatusBadRequest || response.Code == http.StatusUnprocessableEntity,
				"expected 400 or 422 for %s, got %d: %s",
				testCase.name,
				response.Code,
				response.Body.String(),
			)
		})
	}
}
