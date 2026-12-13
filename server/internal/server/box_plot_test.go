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

func TestBoxPlotPublication(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()
	const path = "/v1/dashboards/latency"
	const document = `{
 "version":1,"dashboard":"latency","title":"Latency",
 "queries":{"latency":{"metric":"api.latency","group_by":["release"]}},
 "sections":[{"id":"summary","title":"Summary","rows":[{"height":"medium","widgets":[
 {"type":"box_plot","query":"latency"},
 {"type":"histogram","query":"latency"}]}]}]}`
	put := func(suffix string, revision *int64, doc string) (int, string) {
		t.Helper()
		rec := doDashboardHTTP(t, handler, http.MethodPut, path+suffix, cfg.Server.AdminToken, "", makeDashboardEnvelope(t, revision, doc))
		return rec.Code, rec.Body.String()
	}
	for _, suffix := range []string{"?dry_run=true", ""} {
		code, body := put(suffix, nil, document)
		if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("box_plot") {
			require.Equal(t, http.StatusUnprocessableEntity, code, body)
			require.Contains(t, body, "unsupported widget type")
			return
		}
		require.Equal(t, http.StatusOK, code, body)
	}
	for _, suffix := range []string{"?dry_run=true", ""} {
		for _, field := range []string{"agg", "bogus"} {
			invalid := strings.Replace(document, `"type":"box_plot"`, `"type":"box_plot","`+field+`":"sum"`, 1)
			code, body := put(suffix, new(int64(1)), invalid)
			if field == "agg" {
				require.Equal(t, http.StatusUnprocessableEntity, code, body)
			} else {
				require.Equal(t, http.StatusBadRequest, code, body)
			}
			assert.Contains(t, body, field)
		}
	}
	rec := doDashboardHTTP(t, handler, http.MethodGet, path, cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var record dashboardRecord
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &record))
	assert.Equal(t, int64(1), record.Revision)
	widget := record.Document.Sections[0].Rows[0].Widgets[0]
	assert.Equal(t, dashboard.Widget{Type: "box_plot", Query: "latency"}, widget)
}
