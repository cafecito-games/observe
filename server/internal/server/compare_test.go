// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestTimeseriesComparePublication(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/compare-overlay"
	const document = `{
		"version": 1,
		"dashboard": "compare-overlay",
		"title": "Compare Overlay",
		"project": "api",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{
				"height": "medium",
				"widgets": [
					{"type": "timeseries", "title": "Latency vs previous", "metric": "http.latency", "agg": "p95", "compare": "previous_window"},
					{"type": "timeseries", "title": "Requests vs last week", "metric": "http.requests", "agg": "rate", "compare": "168h"}
				]
			}]
		}]
	}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		require.Equal(t, http.StatusOK, code, body)
	}

	invalidDocs := []struct {
		name           string
		doc            string
		expectedStatus int
		expectedBody   string
	}{
		{
			name:           "invalid offset 7d",
			doc:            strings.Replace(document, `"168h"`, `"7d"`, 1),
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   "compare",
		},
		{
			name:           "explicit null compare",
			doc:            strings.Replace(document, `"168h"`, `null`, 1),
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "compare",
		},
		{
			name:           "explicit empty compare",
			doc:            strings.Replace(document, `"168h"`, `""`, 1),
			expectedStatus: http.StatusBadRequest,
			expectedBody:   "compare",
		},
		{
			name:           "explicit offset on stat",
			doc:            strings.Replace(document, `"type": "timeseries", "title": "Requests vs last week"`, `"type": "stat", "title": "Requests vs last week"`, 1),
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   "compare",
		},
		{
			name:           "compare on unsupported bar widget",
			doc:            strings.Replace(document, `"type": "timeseries", "title": "Latency vs previous"`, `"type": "bar", "title": "Latency vs previous"`, 1),
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   "compare",
		},
	}

	for _, testCase := range invalidDocs {
		t.Run(testCase.name, func(t *testing.T) {
			for _, suffix := range []string{"?dry_run=true", ""} {
				code, body := put(suffix, new(int64(1)), testCase.doc)
				require.Equal(t, testCase.expectedStatus, code, body)
				assert.Contains(t, body, testCase.expectedBody)
			}
		})
	}

	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	widgets := record.Document.Sections[0].Rows[0].Widgets
	require.Len(t, widgets, 2)
	assert.Equal(t, dashboard.ComparePreviousWindow, widgets[0].Compare)
	assert.Equal(t, dashboard.CompareMode("168h"), widgets[1].Compare)
}
