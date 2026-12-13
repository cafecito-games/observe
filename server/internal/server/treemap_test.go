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

func TestTreemapWidgetPublication(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	const path = "/v1/dashboards/disk-usage"
	const document = `{
 "version":1,"dashboard":"disk-usage","title":"Disk Usage",
 "queries":{"disk_used":{"metric":"host.disk.used_bytes","agg":"sum","group_by":["host","directory"]}},
 "sections":[{"id":"storage","title":"Storage","rows":[{"height":"tall","widgets":[
 {"type":"treemap","title":"Disk usage by host and directory","query":"disk_used","treemap_labels":"both","treemap_colour":"parent","top":5,"unit":"bytes"}]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("treemap") {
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
			name:           "missing group_by",
			replaceOld:     `"group_by":["host","directory"]`,
			replaceNew:     `"group_by":[]`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "group_by",
		},
		{
			name:           "non-additive percentile agg",
			replaceOld:     `"agg":"sum"`,
			replaceNew:     `"agg":"p95"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "agg",
		},
		{
			name:           "named query sets top",
			replaceOld:     `"group_by":["host","directory"]`,
			replaceNew:     `"group_by":["host","directory"],"top":5`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "query",
		},
		{
			name:           "invalid treemap_labels",
			replaceOld:     `"treemap_labels":"both"`,
			replaceNew:     `"treemap_labels":"all"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "treemap_labels",
		},
		{
			name:           "invalid treemap_colour",
			replaceOld:     `"treemap_colour":"parent"`,
			replaceNew:     `"treemap_colour":"depth"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "treemap_colour",
		},
		{
			name:           "empty treemap_labels",
			replaceOld:     `"treemap_labels":"both"`,
			replaceNew:     `"treemap_labels":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "treemap_labels",
		},
		{
			name:           "null treemap_labels",
			replaceOld:     `"treemap_labels":"both"`,
			replaceNew:     `"treemap_labels":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "treemap_labels",
		},
		{
			name:           "empty treemap_colour",
			replaceOld:     `"treemap_colour":"parent"`,
			replaceNew:     `"treemap_colour":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "treemap_colour",
		},
		{
			name:           "null treemap_colour",
			replaceOld:     `"treemap_colour":"parent"`,
			replaceNew:     `"treemap_colour":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "treemap_colour",
		},
		{
			name:           "unknown key",
			replaceOld:     `"top":5`,
			replaceNew:     `"top":5,"tile_padding":4`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "tile_padding",
		},
	}

	for _, testCase := range invalidCases {
		for _, suffix := range []string{"?dry_run=true", ""} {
			invalid := strings.Replace(document, testCase.replaceOld, testCase.replaceNew, 1)
			code, body := put(suffix, new(int64(1)), invalid)
			require.Equal(t, testCase.expectedStatus, code, "%s (%s): %s", testCase.name, suffix, body)
			assert.Contains(t, body, testCase.expectedSubstr, "%s (%s)", testCase.name, suffix)
		}
	}

	// Stored revision remains untouched at 1 after all failed writes.
	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	assert.Equal(t, dashboard.WidgetType("treemap"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}
