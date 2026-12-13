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

func TestScatterDashboardPublicationRoundTrip(t *testing.T) {
	config := newTestConfig(t)
	config.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, config)
	handler := srv.queryHandler()

	const path = "/v1/dashboards/payload-vs-latency"
	const document = `{
 "version":1,"dashboard":"payload-vs-latency","title":"Request size vs latency","project":"checkout-api","range":"1h",
 "queries":{
  "request_size":{"metric":"http.request.size_bytes","agg":"avg","group_by":["service"]},
  "request_latency":{"metric":"http.server.duration_ms","agg":"p99","group_by":["service"]}
 },
 "sections":[{"id":"correlation","title":"Payload and latency","rows":[{"height":"tall","widgets":[
  {"type":"scatter","title":"Request size vs p99 latency","x_query":"request_size","y_query":"request_latency","x_label":"Request size","y_label":"p99 latency","x_unit":"bytes","y_unit":"ms","step":"1m","max_points":500},
  {"type":"timeseries","query":"request_latency","unit":"ms"}
 ]}]}]}`

	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		recorder := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, config.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return recorder.Code, recorder.Body.String()
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("scatter") {
			require.True(t, code == http.StatusBadRequest || code == http.StatusUnprocessableEntity, "unexpected status %d: %s", code, body)
			return
		}
		require.Equal(t, http.StatusOK, code, body)
	}

	for _, suffix := range []string{"?dry_run=true", ""} {
		invalidAgg := strings.Replace(document, `"type":"scatter"`, `"type":"scatter","agg":"avg"`, 1)
		code, body := put(suffix, new(int64(1)), invalidAgg)
		require.Equal(t, http.StatusUnprocessableEntity, code, body)
		assert.Contains(t, body, "agg")

		invalidMaxPoints := strings.Replace(document, `"max_points":500`, `"max_points":0`, 1)
		code, body = put(suffix, new(int64(1)), invalidMaxPoints)
		require.Equal(t, http.StatusUnprocessableEntity, code, body)
		assert.Contains(t, body, "max_points")

		nullMaxPoints := strings.Replace(document, `"max_points":500`, `"max_points":null`, 1)
		code, body = put(suffix, new(int64(1)), nullMaxPoints)
		require.Equal(t, http.StatusBadRequest, code, body)
		assert.Contains(t, body, "max_points")

		unknownField := strings.Replace(document, `"type":"scatter"`, `"type":"scatter","trendline":"linear"`, 1)
		code, body = put(suffix, new(int64(1)), unknownField)
		require.Equal(t, http.StatusBadRequest, code, body)
		assert.Contains(t, body, "trendline")
	}

	recorder := doDashboardHTTP(t, handler, http.MethodGet, path, config.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var payload struct {
		Revision int64 `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.Equal(t, int64(1), payload.Revision)

	bodyText := recorder.Body.String()
	assert.Contains(t, bodyText, `"type":"scatter"`)
	assert.Contains(t, bodyText, `"x_query":"request_size"`)
	assert.Contains(t, bodyText, `"y_query":"request_latency"`)
	assert.Contains(t, bodyText, `"x_label":"Request size"`)
	assert.Contains(t, bodyText, `"y_label":"p99 latency"`)
	assert.Contains(t, bodyText, `"x_unit":"bytes"`)
	assert.Contains(t, bodyText, `"y_unit":"ms"`)
	assert.Contains(t, bodyText, `"max_points":500`)

	// Verify legacy v1 board without scatter fields still publishes cleanly.
	const legacyPath = "/v1/dashboards/legacy-board"
	const legacyDoc = `{
 "version":1,"dashboard":"legacy-board","title":"Legacy board","project":"checkout-api",
 "sections":[{"id":"overview","title":"Overview","rows":[{"height":"medium","widgets":[
  {"type":"timeseries","metric":"http.server.duration_ms","agg":"p99","unit":"ms"}
 ]}]}]}`
	legacyRec := doDashboardHTTP(t, handler, http.MethodPut, legacyPath, config.Server.AdminToken, "", makeDashboardEnvelope(t, nil, legacyDoc))
	require.Equal(t, http.StatusOK, legacyRec.Code, legacyRec.Body.String())
}
