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

func TestPieWidgetPublication(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	const path = "/v1/dashboards/http-status-shares"
	const document = `{
 "version":1,"dashboard":"http-status-shares","title":"HTTP Status Shares",
 "queries":{"http_requests":{"metric":"http.requests","agg":"sum","group_by":["status_class"]}},
 "sections":[{"id":"overview","title":"Overview","rows":[{"height":"medium","widgets":[
 {"type":"pie","title":"Status classes","query":"http_requests","pie_style":"donut","show_total":true,"pie_labels":"percent","top":2}]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("pie") {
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
			name:           "show_total without donut",
			replaceOld:     `"pie_style":"donut"`,
			replaceNew:     `"pie_style":"pie"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "show_total",
		},
		{
			name:           "non-additive agg",
			replaceOld:     `"agg":"sum"`,
			replaceNew:     `"agg":"p95"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "agg",
		},
		{
			name:           "named query top",
			replaceOld:     `"group_by":["status_class"]`,
			replaceNew:     `"group_by":["status_class"],"top":2`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "query",
		},
		{
			name:           "empty pie_style",
			replaceOld:     `"pie_style":"donut"`,
			replaceNew:     `"pie_style":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "pie_style",
		},
		{
			name:           "null pie_style",
			replaceOld:     `"pie_style":"donut"`,
			replaceNew:     `"pie_style":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "pie_style",
		},
		{
			name:           "empty pie_labels",
			replaceOld:     `"pie_labels":"percent"`,
			replaceNew:     `"pie_labels":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "pie_labels",
		},
		{
			name:           "null pie_labels",
			replaceOld:     `"pie_labels":"percent"`,
			replaceNew:     `"pie_labels":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "pie_labels",
		},
		{
			name:           "null show_total",
			replaceOld:     `"show_total":true`,
			replaceNew:     `"show_total":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "show_total",
		},
		{
			name:           "unknown key",
			replaceOld:     `"top":2`,
			replaceNew:     `"top":2,"unknown_pie_opt":true`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "unknown_pie_opt",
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
	assert.Equal(t, dashboard.WidgetType("pie"), record.Document.Sections[0].Rows[0].Widgets[0].Type)
}
