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

func TestStateTimelineWidgetPublication(t *testing.T) {
	config := newTestConfig(t)
	config.Server.AdminToken = "dash-admin-token"
	serverInstance, _ := startTestServer(t, config)
	handler := serverInstance.queryHandler()
	const path = "/v1/dashboards/service-availability"
	const document = `{"version":1,"dashboard":"service-availability","title":"Service Availability","queries":{"probe_status":{"metric":"service.probe.status","agg":"last","group_by":["service"],"step":"1m"}},"sections":[{"id":"overview","title":"Overview","rows":[{"height":"medium","widgets":[{"type":"state_timeline","title":"Service availability","query":"probe_status","state_map":[{"label":"Healthy","tone":"healthy","value":1},{"label":"Maintenance","tone":"info","value":2},{"label":"Down","tone":"critical","value":0}]}]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		recorder := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, config.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return recorder.Code, recorder.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("state_timeline") {
			require.Equal(t, http.StatusBadRequest, code, body)
			return
		}
		require.Equal(t, http.StatusOK, code, body)
	}

	invalidCases := []struct {
		name           string
		replaceOld     string
		replaceNew     string
		expectedStatus int
		expectedSubstr string
	}{
		{
			name:           "empty state_map",
			replaceOld:     `[{"label":"Healthy","tone":"healthy","value":1},{"label":"Maintenance","tone":"info","value":2},{"label":"Down","tone":"critical","value":0}]`,
			replaceNew:     `[]`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "state_map",
		},
		{
			name:           "overlapping exact values",
			replaceOld:     `{"label":"Maintenance","tone":"info","value":2}`,
			replaceNew:     `{"label":"Maintenance","tone":"info","value":1}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "state_map[1]",
		},
		{
			name:           "combining value and min",
			replaceOld:     `{"label":"Healthy","tone":"healthy","value":1}`,
			replaceNew:     `{"label":"Healthy","tone":"healthy","value":1,"min":0}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "state_map[0]",
		},
		{
			name:           "null state_map",
			replaceOld:     `[{"label":"Healthy","tone":"healthy","value":1},{"label":"Maintenance","tone":"info","value":2},{"label":"Down","tone":"critical","value":0}]`,
			replaceNew:     `null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "state_map",
		},
		{
			name:           "null tone",
			replaceOld:     `"tone":"healthy"`,
			replaceNew:     `"tone":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "tone",
		},
		{
			name:           "empty tone",
			replaceOld:     `"tone":"healthy"`,
			replaceNew:     `"tone":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "tone",
		},
		{
			name:           "unknown field in state_map entry",
			replaceOld:     `"value":1`,
			replaceNew:     `"value":1,"color":"#00ff00"`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "color",
		},
	}

	for _, testCase := range invalidCases {
		for _, suffix := range []string{"?dry_run=true", ""} {
			invalid := strings.Replace(document, testCase.replaceOld, testCase.replaceNew, 1)
			require.NotEqual(t, document, invalid, "test case %s did not mutate document", testCase.name)
			code, body := put(suffix, new(int64(1)), invalid)
			require.Equal(t, testCase.expectedStatus, code, "%s (%s): %s", testCase.name, suffix, body)
			assert.Contains(t, body, testCase.expectedSubstr, "%s (%s)", testCase.name, suffix)
		}
	}

	// Stored revision remains untouched at 1 after all failed writes.
	recorder := doDashboardHTTP(t, handler, http.MethodGet, path, config.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("state_timeline"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}
