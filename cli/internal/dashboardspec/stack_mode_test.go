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

func TestStackModeYAMLMergeKeyPrecedenceAndNullRejection(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	t.Run("merged single alias with null stack_mode is rejected", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-null
title: Merge Null
project: api
queries:
  reqs:
    metric: http.requests
    agg: rate
    where: &null_stack
      stack_mode: null
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: *null_stack
            type: stacked_area
            metric: http.requests
            agg: rate
`
		_, err := ParseYAML("merge-null.yaml", []byte(rawYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stack_mode")
		assert.Contains(t, err.Error(), "not null")
	})

	t.Run("merged sequence where earlier alias is null is rejected", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-seq-null-first
title: Merge Seq Null First
project: api
queries:
  q_null:
    metric: http.requests
    agg: rate
    where: &null_stack
      stack_mode: null
  q_pct:
    metric: http.requests
    agg: rate
    where: &pct_stack
      stack_mode: percent
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: [*null_stack, *pct_stack]
            type: stacked_area
            metric: http.requests
            agg: rate
`
		_, err := ParseYAML("merge-seq.yaml", []byte(rawYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not null")
	})

	t.Run("merged sequence where earlier alias is percent overrides later null", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-seq-pct-first
title: Merge Seq Percent First
project: api
queries:
  q_null:
    metric: http.requests
    agg: rate
    where: &null_stack
      stack_mode: null
  q_pct:
    metric: http.requests
    agg: rate
    where: &pct_stack
      stack_mode: percent
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: [*pct_stack, *null_stack]
            type: stacked_area
            metric: http.requests
            agg: rate
`
		board, err := ParseYAML("merge-seq-ok.yaml", []byte(rawYAML))
		require.NoError(t, err)
		compiled, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(compiled), `"stack_mode":"percent"`)
	})

	t.Run("explicit widget stack_mode overrides merged null", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-override
title: Merge Override
project: api
queries:
  reqs:
    metric: http.requests
    agg: rate
    where: &null_stack
      stack_mode: null
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: *null_stack
            type: stacked_area
            metric: http.requests
            agg: rate
            stack_mode: percent
`
		board, err := ParseYAML("merge-override.yaml", []byte(rawYAML))
		require.NoError(t, err)
		compiled, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(compiled), `"stack_mode":"percent"`)
	})
}
