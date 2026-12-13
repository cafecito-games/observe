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

func TestGeoMapWidgetPublication(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	const path = "/v1/dashboards/geo-latency"
	const document = `{
 "version":1,"dashboard":"geo-latency","title":"Geo Latency","range":"1h",
 "queries":{"country_latency":{"metric":"http.server.duration","agg":"p95","group_by":["country"]}},
 "sections":[{"id":"geo","title":"Geographic","rows":[{"height":"tall","widgets":[
 {"type":"geo_map","title":"Latency by country","query":"country_latency","map_scope":"world","region_dimension":"country","top":8,"unit":"ms","colour_by":{"warn_above":200,"critical_above":500}}]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("geo_map") {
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
			name:           "unsupported map_scope",
			replaceOld:     `"map_scope":"world"`,
			replaceNew:     `"map_scope":"mars"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "map_scope",
		},
		{
			name:           "mismatched region_dimension",
			replaceOld:     `"region_dimension":"country"`,
			replaceNew:     `"region_dimension":"state"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "region_dimension",
		},
		{
			name:           "named query top",
			replaceOld:     `"group_by":["country"]`,
			replaceNew:     `"group_by":["country"],"top":5`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "query",
		},
		{
			name:           "null map_scope",
			replaceOld:     `"map_scope":"world"`,
			replaceNew:     `"map_scope":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "map_scope",
		},
		{
			name:           "empty map_scope",
			replaceOld:     `"map_scope":"world"`,
			replaceNew:     `"map_scope":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "map_scope",
		},
		{
			name:           "null region_dimension",
			replaceOld:     `"region_dimension":"country"`,
			replaceNew:     `"region_dimension":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "region_dimension",
		},
		{
			name:           "empty region_dimension",
			replaceOld:     `"region_dimension":"country"`,
			replaceNew:     `"region_dimension":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "region_dimension",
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
	assert.Contains(t, getRec.Body.String(), `"type":"geo_map"`)
	assert.Contains(t, getRec.Body.String(), `"map_scope":"world"`)
	assert.Contains(t, getRec.Body.String(), `"region_dimension":"country"`)
}
