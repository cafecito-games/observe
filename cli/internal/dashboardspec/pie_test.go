// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
)

func TestPieWidgetYAML(t *testing.T) {
	t.Parallel()

	const baseDocument = `version: 1
dashboard: http-status-shares
title: HTTP status shares
project: checkout-api
queries:
  http_requests:
    metric: http.requests
    agg: sum
    group_by: [status_class]
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            title: HTTP status classes
            query: http_requests
            pie_style: donut
            show_total: true
            pie_labels: percent
            top: 2
`

	board, err := ParseYAML("http-status.yaml", []byte(baseDocument))
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("pie") {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)

	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"pie"`)
	assert.Contains(t, string(encoded), `"pie_style":"donut"`)
	assert.Contains(t, string(encoded), `"show_total":true`)
	assert.Contains(t, string(encoded), `"pie_labels":"percent"`)

	projected, err := ProjectJSONToYAML(encoded)
	require.NoError(t, err)
	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)

	// Explicitly present empty strings, YAML nulls, invalid enums, and unknown keys fail closed.
	invalidCases := []struct {
		name      string
		yaml      string
		errSubstr string
	}{
		{
			name: "empty pie_style string",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.requests
            agg: sum
            pie_style: ""
`,
			errSubstr: "pie_style must not be empty",
		},
		{
			name: "null pie_style",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.requests
            agg: sum
            pie_style: null
`,
			errSubstr: "pie_style must be a non-empty string, not null",
		},
		{
			name: "tilde null pie_labels",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.requests
            agg: sum
            pie_labels: ~
`,
			errSubstr: "pie_labels must be a non-empty string, not null",
		},
		{
			name: "empty pie_labels string",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.requests
            agg: sum
            pie_labels: ""
`,
			errSubstr: "pie_labels must not be empty",
		},
		{
			name: "show_total without donut",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.requests
            agg: sum
            show_total: true
`,
			errSubstr: "widget 0 (show_total)",
		},
		{
			name: "percentile agg rejected",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.latency
            agg: p95
`,
			errSubstr: "widget 0 (agg)",
		},
		{
			name: "merge key null pie_style",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
queries:
  reqs:
    metric: http.requests
    agg: sum
    where: &pie_defaults
      pie_style: null
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - <<: *pie_defaults
            type: pie
            metric: http.requests
            agg: sum
`,
			errSubstr: "pie_style must be a non-empty string, not null",
		},
		{
			name: "merge key null pie_labels",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
queries:
  reqs:
    metric: http.requests
    agg: sum
    where: &pie_defaults
      pie_labels: ~
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - <<: *pie_defaults
            type: pie
            metric: http.requests
            agg: sum
`,
			errSubstr: "pie_labels must be a non-empty string, not null",
		},
		{
			name: "unknown field rejected",
			yaml: `version: 1
dashboard: http-status-shares
title: HTTP status shares
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: pie
            metric: http.requests
            agg: sum
            inner_radius: 0.6
`,
			errSubstr: "inner_radius",
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			_, parseErr := ParseYAML("invalid.yaml", []byte(testCase.yaml))
			require.Error(t, parseErr)
			assert.ErrorContains(t, parseErr, testCase.errSubstr)
		})
	}
}
