// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTableYAMLParseCompileAndProject(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	rawYAML := `version: 1
dashboard: service-health
title: Service health
project: checkout-api
queries:
  rps_by_svc:
    metric: http.requests
    agg: rate
    group_by: [service, region]
  errors_by_svc:
    metric: http.errors
    agg: rate
    group_by: [service, region]
  p99_by_svc:
    metric: http.duration
    agg: p99
    group_by: [region, service]
formulas:
  error_rate: "(errors_by_svc / rps_by_svc) * 100"
sections:
  - id: services
    title: Services
    rows:
      - height: tall
        widgets:
          - type: table
            title: Service health
            span: 12
            limit: 25
            sort:
              column: error_rate
              direction: desc
            columns:
              - id: rps
                label: RPS
                query: rps_by_svc
                unit: req/s
                sparkline: true
              - id: error_rate
                label: Error rate
                formula: error_rate
                agg: sum
                agg_order: before
                unit: "%"
                colour_by:
                  warn_above: 1
                  critical_above: 5
              - id: p99
                label: p99
                query: p99_by_svc
                unit: ms
                sparkline: true
`

	board, err := ParseYAML("service-health.yaml", []byte(rawYAML))
	require.NoError(t, err)

	compiled, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(compiled), `"type":"table"`)
	assert.Contains(t, string(compiled), `"direction":"desc"`)

	projected, err := ProjectJSONToYAML(compiled)
	require.NoError(t, err)
	assert.Contains(t, string(projected), "type: table")
	assert.Contains(t, string(projected), "direction: desc")

	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)
}

func TestTableSortDirectionYAMLMalformedAndNullRejected(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	malformedCases := []struct {
		name      string
		direction string
	}{
		{name: "explicit null", direction: "null"},
		{name: "tilde null", direction: "~"},
		{name: "bare empty null", direction: ""},
		{name: "empty string", direction: `""`},
		{name: "whitespace only", direction: `"   "`},
		{name: "padded asc", direction: `" asc "`},
		{name: "unknown enum", direction: "up"},
		{name: "boolean", direction: "true"},
		{name: "integer", direction: "1"},
	}

	for _, testCase := range malformedCases {
		t.Run(testCase.name, func(t *testing.T) {
			directionLine := "              direction:"
			if testCase.direction != "" {
				directionLine += " " + testCase.direction
			}
			rawYAML := "version: 1\ndashboard: bad-table\ntitle: Bad Table\nproject: api\nqueries:\n  rps:\n    metric: http.requests\n    agg: rate\n    group_by: [service]\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: medium\n        widgets:\n          - type: table\n            sort:\n              column: rps\n" + directionLine + "\n            columns:\n              - id: rps\n                query: rps\n"
			_, err := ParseYAML("bad.yaml", []byte(rawYAML))
			require.Error(t, err)
			if testCase.direction == "null" || testCase.direction == "~" || testCase.direction == "" {
				assert.Contains(t, err.Error(), "bad.yaml: line 19, column 15:")
				assert.Contains(t, err.Error(), "sort.direction")
			}
		})
	}
}

func TestTableSortDirectionYAMLMergeKeyNullRejection(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	t.Run("merged null sort.direction rejected", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-null-dir
title: Merge Null Dir
project: api
queries:
  rps:
    metric: http.requests
    agg: rate
    group_by: [service]
    where: &null_dir
      direction: null
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - type: table
            sort:
              <<: *null_dir
              column: rps
            columns:
              - id: rps
                query: rps
`
		_, err := ParseYAML("merge-null.yaml", []byte(rawYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sort.direction")
		assert.Contains(t, err.Error(), "not null")
	})

	t.Run("explicit sort.direction overrides merged null", func(t *testing.T) {
		rawYAML := `version: 1
dashboard: merge-override-dir
title: Merge Override Dir
project: api
queries:
  rps:
    metric: http.requests
    agg: rate
    group_by: [service]
    where: &null_dir
      direction: null
sections:
  - id: s
    title: S
    rows:
      - height: medium
        widgets:
          - type: table
            sort:
              <<: *null_dir
              column: rps
              direction: asc
            columns:
              - id: rps
                query: rps
`
		board, err := ParseYAML("merge-override.yaml", []byte(rawYAML))
		require.NoError(t, err)
		compiled, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(compiled), `"direction":"asc"`)
	})

	t.Run("explicit null columns sort limit and fractional limit rejected", func(t *testing.T) {
		cases := []struct {
			name    string
			snippet string
		}{
			{name: "null columns", snippet: "            columns: null\n"},
			{name: "null sort", snippet: "            sort: null\n            columns:\n              - id: rps\n                query: rps\n"},
			{name: "null limit", snippet: "            limit: null\n            columns:\n              - id: rps\n                query: rps\n"},
			{name: "fractional limit", snippet: "            limit: 12.5\n            columns:\n              - id: rps\n                query: rps\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rawYAML := "version: 1\ndashboard: bad-nulls\ntitle: Bad Nulls\nproject: api\nqueries:\n  rps:\n    metric: http.requests\n    agg: rate\n    group_by: [service]\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: medium\n        widgets:\n          - type: table\n" + tc.snippet
				_, err := ParseYAML("bad-nulls.yaml", []byte(rawYAML))
				require.Error(t, err)
			})
		}
	})
}
