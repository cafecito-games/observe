// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStackModeYAMLParseCompileAndProject(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	rawYAML := `version: 1
dashboard: status-mix
title: HTTP Status Mix
project: api
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: stacked_area
            title: HTTP status class mix
            metric: http.requests
            agg: rate
            group_by: [status_class]
            unit: req/s
            stack_mode: percent
            threshold:
              op: ">="
              value: 95
              label: 95% 2xx SLO
`

	board, err := ParseYAML("status-mix.yaml", []byte(rawYAML))
	require.NoError(t, err)

	compiled, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(compiled), `"stack_mode":"percent"`)

	projected, err := ProjectJSONToYAML(compiled)
	require.NoError(t, err)
	assert.Contains(t, string(projected), "stack_mode: percent")

	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)
}

func TestStackModeYAMLMalformedTypesRejected(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	malformedCases := []struct {
		name       string
		widgetType string
		stackMode  string
	}{
		{name: "null on stacked_area", widgetType: "stacked_area", stackMode: "null"},
		{name: "tilde null on stacked_area", widgetType: "stacked_area", stackMode: "~"},
		{name: "bare empty null on stacked_area", widgetType: "stacked_area", stackMode: ""},
		{name: "null on timeseries", widgetType: "timeseries", stackMode: "null"},
		{name: "empty on stacked_area", widgetType: "stacked_area", stackMode: `""`},
		{name: "empty on timeseries", widgetType: "timeseries", stackMode: `""`},
		{name: "whitespace only", widgetType: "stacked_area", stackMode: `"   "`},
		{name: "padded percent", widgetType: "stacked_area", stackMode: `" percent "`},
		{name: "boolean", widgetType: "stacked_area", stackMode: "true"},
		{name: "integer", widgetType: "stacked_area", stackMode: "100"},
		{name: "sequence", widgetType: "stacked_area", stackMode: "[percent]"},
		{name: "unknown enum", widgetType: "stacked_area", stackMode: "fraction"},
	}

	for _, testCase := range malformedCases {
		t.Run(testCase.name, func(t *testing.T) {
			stackModeLine := "            stack_mode:"
			if testCase.stackMode != "" {
				stackModeLine += " " + testCase.stackMode
			}
			rawYAML := "version: 1\ndashboard: bad-mode\ntitle: Bad Mode\nproject: api\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: medium\n        widgets:\n          - type: " + testCase.widgetType + "\n            metric: http.requests\n            agg: rate\n" + stackModeLine + "\n"
			_, err := ParseYAML("bad.yaml", []byte(rawYAML))
			require.Error(t, err)
			if testCase.stackMode == "null" || testCase.stackMode == "~" || testCase.stackMode == "" {
				assert.Contains(t, err.Error(), "bad.yaml: line 14, column 13:")
				assert.Contains(t, err.Error(), "stack_mode")
			}
		})
	}
}
