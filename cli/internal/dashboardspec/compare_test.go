// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompareYAMLParseCompileAndProject(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	rawYAML := `version: 1
dashboard: latency-compare
title: Latency Comparison
project: api
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: timeseries
            title: Checkout p95 vs previous window
            metric: http.server.duration
            agg: p95
            unit: ms
            compare: previous_window
          - type: timeseries
            title: Traffic vs last week
            metric: http.requests
            agg: rate
            group_by: [service]
            unit: req/s
            compare: 168h
`

	board, err := ParseYAML("latency-compare.yaml", []byte(rawYAML))
	require.NoError(t, err)

	compiled, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(compiled), `"compare":"previous_window"`)
	assert.Contains(t, string(compiled), `"compare":"168h"`)

	projected, err := ProjectJSONToYAML(compiled)
	require.NoError(t, err)
	assert.Contains(t, string(projected), "compare: previous_window")
	assert.Contains(t, string(projected), "compare: 168h")

	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)
}

func TestCompareYAMLMalformedAndUnsupportedRejected(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	malformedCases := []struct {
		name       string
		widgetType string
		compare    string
		isNull     bool
	}{
		{name: "null on timeseries", widgetType: "timeseries", compare: "null", isNull: true},
		{name: "tilde null on timeseries", widgetType: "timeseries", compare: "~", isNull: true},
		{name: "bare empty null on timeseries", widgetType: "timeseries", compare: "", isNull: true},
		{name: "null on stat", widgetType: "stat", compare: "null", isNull: true},
		{name: "empty string on timeseries", widgetType: "timeseries", compare: `""`},
		{name: "whitespace only", widgetType: "timeseries", compare: `"   "`},
		{name: "padded previous_window", widgetType: "timeseries", compare: `" previous_window "`},
		{name: "padded duration", widgetType: "timeseries", compare: `" 24h "`},
		{name: "integer", widgetType: "timeseries", compare: "42"},
		{name: "boolean", widgetType: "timeseries", compare: "true"},
		{name: "sequence", widgetType: "timeseries", compare: "[24h]"},
		{name: "non-Go unit 7d", widgetType: "timeseries", compare: "7d"},
		{name: "non-Go unit 1w", widgetType: "timeseries", compare: "1w"},
		{name: "zero duration", widgetType: "timeseries", compare: "0s"},
		{name: "negative duration", widgetType: "timeseries", compare: "-1h"},
		{name: "offset on stat rejected", widgetType: "stat", compare: "24h"},
		{name: "compare on bar rejected", widgetType: "bar", compare: "previous_window"},
	}

	for _, testCase := range malformedCases {
		t.Run(testCase.name, func(t *testing.T) {
			compareLine := "            compare:"
			if testCase.compare != "" {
				compareLine += " " + testCase.compare
			}
			rawYAML := "version: 1\ndashboard: bad-compare\ntitle: Bad Compare\nproject: api\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: medium\n        widgets:\n          - type: " + testCase.widgetType + "\n            metric: http.requests\n            agg: rate\n" + compareLine + "\n"
			_, err := ParseYAML("bad-compare.yaml", []byte(rawYAML))
			require.Error(t, err)
			if testCase.isNull {
				assert.Contains(t, err.Error(), "bad-compare.yaml: line 14, column 13:")
				assert.Contains(t, err.Error(), "compare")
			}
		})
	}
}

func TestCompareYAMLMergeKeyPrecedenceAndNullRejection(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	t.Run("merged single alias with null compare is rejected", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-null
title: Merge Null
project: api
queries:
  reqs:
    metric: http.requests
    agg: rate
    where: &null_compare
      compare: null
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: *null_compare
            type: timeseries
            metric: http.requests
            agg: rate
`
		_, err := ParseYAML("merge-null.yaml", []byte(rawYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "compare")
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
    where: &null_compare
      compare: null
  q_week:
    metric: http.requests
    agg: rate
    where: &week_compare
      compare: 168h
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: [*null_compare, *week_compare]
            type: timeseries
            metric: http.requests
            agg: rate
`
		_, err := ParseYAML("merge-seq.yaml", []byte(rawYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not null")
	})

	t.Run("merged sequence where earlier alias is 168h overrides later null", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-seq-week-first
title: Merge Seq Week First
project: api
queries:
  q_null:
    metric: http.requests
    agg: rate
    where: &null_compare
      compare: null
  q_week:
    metric: http.requests
    agg: rate
    where: &week_compare
      compare: 168h
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: [*week_compare, *null_compare]
            type: timeseries
            metric: http.requests
            agg: rate
`
		board, err := ParseYAML("merge-seq-ok.yaml", []byte(rawYAML))
		require.NoError(t, err)
		compiled, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(compiled), `"compare":"168h"`)
	})

	t.Run("explicit widget compare overrides merged null", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-override
title: Merge Override
project: api
queries:
  reqs:
    metric: http.requests
    agg: rate
    where: &null_compare
      compare: null
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - <<: *null_compare
            type: timeseries
            metric: http.requests
            agg: rate
            compare: 24h
`
		board, err := ParseYAML("merge-override.yaml", []byte(rawYAML))
		require.NoError(t, err)
		compiled, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(compiled), `"compare":"24h"`)
	})
}
