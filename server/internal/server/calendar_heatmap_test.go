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

func TestCalendarHeatmapWidgetPublication(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	const path = "/v1/dashboards/incident-calendar"
	const document = `{
 "version":1,"dashboard":"incident-calendar","title":"Daily incident activity","range":"2160h",
 "queries":{"daily_errors":{"metric":"http.requests.errors","agg":"sum"},"error_logs":{"source":"logs","levels":["error","fatal"]}},
 "sections":[{"id":"activity","title":"Activity","rows":[{"height":"medium","widgets":[
 {"type":"calendar_heatmap","title":"Daily errors","query":"daily_errors","time_zone":"America/New_York","week_start":"sunday","colour_scale":"severity","unit":"errors","span":6},
 {"type":"calendar_heatmap","title":"Error logs","query":"error_logs","time_zone":"Asia/Kolkata","week_start":"monday","colour_scale":"sequential","span":6}]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("calendar_heatmap") {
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
			name:           "invalid time_zone Local",
			replaceOld:     `"time_zone":"America/New_York"`,
			replaceNew:     `"time_zone":"Local"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "time_zone",
		},
		{
			name:           "abbreviated time_zone EST",
			replaceOld:     `"time_zone":"America/New_York"`,
			replaceNew:     `"time_zone":"EST"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "time_zone",
		},
		{
			name:           "unsupported week_start",
			replaceOld:     `"week_start":"sunday"`,
			replaceNew:     `"week_start":"friday"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "week_start",
		},
		{
			name:           "unsupported colour_scale",
			replaceOld:     `"colour_scale":"severity"`,
			replaceNew:     `"colour_scale":"rainbow"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "colour_scale",
		},
		{
			name:           "non-additive agg",
			replaceOld:     `"agg":"sum"`,
			replaceNew:     `"agg":"avg"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "non-additive aggregation",
		},
		{
			name:           "explicit step rejected",
			replaceOld:     `"unit":"errors"`,
			replaceNew:     `"unit":"errors","step":"1h"`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedSubstr: "step",
		},
		{
			name:           "null time_zone",
			replaceOld:     `"time_zone":"America/New_York"`,
			replaceNew:     `"time_zone":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "time_zone",
		},
		{
			name:           "empty time_zone",
			replaceOld:     `"time_zone":"America/New_York"`,
			replaceNew:     `"time_zone":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "time_zone",
		},
		{
			name:           "null week_start",
			replaceOld:     `"week_start":"sunday"`,
			replaceNew:     `"week_start":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "week_start",
		},
		{
			name:           "empty week_start",
			replaceOld:     `"week_start":"sunday"`,
			replaceNew:     `"week_start":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "week_start",
		},
		{
			name:           "null colour_scale",
			replaceOld:     `"colour_scale":"severity"`,
			replaceNew:     `"colour_scale":null`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "colour_scale",
		},
		{
			name:           "empty colour_scale",
			replaceOld:     `"colour_scale":"severity"`,
			replaceNew:     `"colour_scale":""`,
			expectedStatus: http.StatusBadRequest,
			expectedSubstr: "colour_scale",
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
	assert.Contains(t, getRec.Body.String(), `"type":"calendar_heatmap"`)
	assert.Contains(t, getRec.Body.String(), `"time_zone":"America/New_York"`)
	assert.Contains(t, getRec.Body.String(), `"week_start":"sunday"`)
	assert.Contains(t, getRec.Body.String(), `"colour_scale":"severity"`)
}
