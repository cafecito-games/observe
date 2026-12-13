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
)

func TestDashboardStatTargetAndTrendPublishAndValidation(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	serverConfig := newTestConfig(t)
	serverConfig.Server.AdminToken = "dash-admin-token"
	srv, _ := startTestServer(t, serverConfig)
	handler := srv.queryHandler()

	const validDocument = `{
		"version": 1,
		"dashboard": "kpi-targets",
		"title": "KPI Targets",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "stat",
					"title": "Daily signups",
					"metric": "users.signups",
					"agg": "sum",
					"target": 100,
					"compare_offset": "24h",
					"compare_display": "both",
					"trend_polarity": "higher_is_better",
					"sparkline": true
				}]
			}]
		}]
	}`

	putResp := doDashboardHTTP(
		t,
		handler,
		http.MethodPut,
		"/v1/dashboards/kpi-targets",
		"dash-admin-token",
		"application/json",
		makeDashboardEnvelope(t, nil, validDocument),
	)
	require.Equal(t, http.StatusOK, putResp.Code, putResp.Body.String())

	getResp := doDashboardHTTP(
		t,
		handler,
		http.MethodGet,
		"/v1/dashboards/kpi-targets",
		"dash-admin-token",
		"",
		nil,
	)
	require.Equal(t, http.StatusOK, getResp.Code, getResp.Body.String())

	var record map[string]any
	require.NoError(t, json.Unmarshal(getResp.Body.Bytes(), &record))
	docJSON, err := json.Marshal(record["document"])
	require.NoError(t, err)
	assert.Contains(t, string(docJSON), `"target":100`)
	assert.Contains(t, string(docJSON), `"compare_offset":"24h"`)
	assert.Contains(t, string(docJSON), `"compare_display":"both"`)
	assert.Contains(t, string(docJSON), `"trend_polarity":"higher_is_better"`)

	invalidCases := []struct {
		name       string
		docJSON    string
		wantStatus int
		wantText   string
	}{
		{
			name: "conflicting compare and compare_offset",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"compare": "previous_window",
							"compare_offset": "24h"
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantText:   "cannot combine compare and compare_offset",
		},
		{
			name: "non-positive target",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"target": 0
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantText:   "target must be a finite positive number",
		},
		{
			name: "invalid compare_display null",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"compare_offset": "24h",
							"compare_display": null
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusBadRequest,
			wantText:   "unsupported compare_display null",
		},
		{
			name: "invalid compare_offset empty string",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"compare_offset": ""
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusBadRequest,
			wantText:   `compare_offset must be a positive duration string, not ""`,
		},
		{
			name: "invalid compare_offset whitespace string",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"compare_offset": "   "
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusBadRequest,
			wantText:   `compare_offset must be a positive duration string, not "   "`,
		},
		{
			name: "invalid compare_offset null",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"compare_offset": null
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusBadRequest,
			wantText:   "compare_offset must be a positive duration string, not null",
		},
		{
			name: "invalid target null",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "stat",
							"metric": "users.signups",
							"target": null
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusBadRequest,
			wantText:   "target must be a positive number, not null",
		},
		{
			name: "non-stat widget with stat target",
			docJSON: `{
				"version": 1,
				"dashboard": "bad-board",
				"title": "Bad",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{
						"height": "medium",
						"widgets": [{
							"type": "bar",
							"metric": "users.signups",
							"target": 100
						}]
					}]
				}]
			}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantText:   "target is only supported on stat widgets",
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			resp := doDashboardHTTP(
				t,
				handler,
				http.MethodPut,
				"/v1/dashboards/bad-board",
				"dash-admin-token",
				"application/json",
				makeDashboardEnvelope(t, nil, testCase.docJSON),
			)
			assert.Equal(t, testCase.wantStatus, resp.Code, resp.Body.String())
			var problem struct {
				Detail string `json:"detail"`
				Errors []struct {
					Message string `json:"message"`
				} `json:"errors"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &problem); err == nil {
				var combined strings.Builder
				combined.WriteString(problem.Detail)
				for _, item := range problem.Errors {
					combined.WriteByte('\n')
					combined.WriteString(item.Message)
				}
				assert.Contains(t, combined.String(), testCase.wantText)
			} else {
				assert.Contains(t, resp.Body.String(), testCase.wantText)
			}
		})
	}
}
