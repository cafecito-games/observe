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

func TestStatusGridWidgetPublication(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	const path = "/v1/dashboards/fleet-status"
	const document = `{
 "version":1,"dashboard":"fleet-status","title":"Fleet status","range":"1h",
 "queries":{"host_cpu":{"metric":"host.cpu.utilization","agg":"last","group_by":["server_id"]}},
 "sections":[{"id":"fleet","title":"Fleet","rows":[{"height":"medium","widgets":[
 {"type":"status_grid","title":"Host CPU","query":"host_cpu","freshness":"5m","status_sort":"name","tile_values":true,"top":12,"unit":"%","colour_by":{"warn_above":80,"critical_above":95}}]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("status_grid") {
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
			name:           "freshness below 10s",
			replaceOld:     `"freshness":"5m"`,
			replaceNew:     `"freshness":"5s"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "freshness",
		},
		{
			name:           "freshness exceeds range",
			replaceOld:     `"freshness":"5m"`,
			replaceNew:     `"freshness":"2h"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "freshness",
		},
		{
			name:           "named query top",
			replaceOld:     `"group_by":["server_id"]`,
			replaceNew:     `"group_by":["server_id"],"top":4`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "query",
		},
		{
			name:           "null freshness",
			replaceOld:     `"freshness":"5m"`,
			replaceNew:     `"freshness":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "freshness",
		},
		{
			name:           "empty freshness",
			replaceOld:     `"freshness":"5m"`,
			replaceNew:     `"freshness":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "freshness",
		},
		{
			name:           "null status_sort",
			replaceOld:     `"status_sort":"name"`,
			replaceNew:     `"status_sort":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "status_sort",
		},
		{
			name:           "empty status_sort",
			replaceOld:     `"status_sort":"name"`,
			replaceNew:     `"status_sort":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "status_sort",
		},
		{
			name:           "null tile_values",
			replaceOld:     `"tile_values":true`,
			replaceNew:     `"tile_values":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "tile_values",
		},
	}

	expectedRev := int64(1)
	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			mutated := strings.Replace(document, testCase.replaceOld, testCase.replaceNew, 1)
			code, body := put("", &expectedRev, mutated)
			assert.Equal(t, testCase.expectedStatus, code, body)
			assert.Contains(t, body, testCase.expectedSubstr)
		})
	}

	// Verify the stored revision was untouched after rejected updates.
	getRec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.AdminToken, "", nil)
	require.Equal(t, http.StatusOK, getRec.Code, getRec.Body.String())
	var payload struct {
		Revision int64 `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(getRec.Body.Bytes(), &payload))
	assert.Equal(t, int64(1), payload.Revision)
	assert.Contains(t, getRec.Body.String(), `"type":"status_grid"`)
	assert.Contains(t, getRec.Body.String(), `"freshness":"5m"`)
	assert.Contains(t, getRec.Body.String(), `"status_sort":"name"`)
	assert.Contains(t, getRec.Body.String(), `"tile_values":true`)
}
