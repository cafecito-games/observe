// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseYAMLRejectsExplicitNullAnnotationKind(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "explicit null",
			yaml: `version: 1
dashboard: annotated-null
title: Annotated Null
queries:
  deploys:
    source: logs
    where:
      event_type: deployment
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: null
`,
		},
		{
			name: "tilde null",
			yaml: `version: 1
dashboard: annotated-tilde
title: Annotated Tilde
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: ~
`,
		},
		{
			name: "bare empty scalar",
			yaml: `version: 1
dashboard: annotated-bare
title: Annotated Bare
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind:
`,
		},
		{
			name: "null via YAML merge key",
			yaml: `version: 1
dashboard: annotated-merge
title: Annotated Merge
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - <<: &base_annotation
                  query: deploys
                  kind: null
`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			_, err := ParseYAML("board.yaml", []byte(testCase.yaml))
			require.Error(t, err)
			assert.Contains(t, err.Error(), `annotation kind must be a string ("deployment" or "incident"), not null`)
		})
	}
}

func TestParseYAMLRejectsNonIntegerAnnotationLimit(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		yaml       string
		wantLine   int
		wantColumn int
		wantPath   string
	}{
		{
			name: "fractional positive limit",
			yaml: `version: 1
dashboard: annotated-float-pos
title: Annotated Float
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
                limit: 200.5
`,
			wantLine:   18,
			wantColumn: 24,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "fractional negative limit",
			yaml: `version: 1
dashboard: annotated-float-neg
title: Annotated Negative Float
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
                limit: -0.5
`,
			wantLine:   18,
			wantColumn: 24,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "explicit null limit",
			yaml: `version: 1
dashboard: annotated-limit-null
title: Annotated Null Limit
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
                limit: null
`,
			wantLine:   18,
			wantColumn: 24,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "string limit",
			yaml: `version: 1
dashboard: annotated-limit-string
title: Annotated String Limit
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
                limit: "50"
`,
			wantLine:   18,
			wantColumn: 24,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "sequence limit",
			yaml: `version: 1
dashboard: annotated-limit-seq
title: Annotated Sequence Limit
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
                limit: [50]
`,
			wantLine:   18,
			wantColumn: 24,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "fractional limit via YAML merge key",
			yaml: `version: 1
dashboard: annotated-limit-merge-float
title: Annotated Merge Float Limit
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - <<: &base_annotation
                  query: deploys
                  kind: deployment
                  limit: 200.5
`,
			wantLine:   19,
			wantColumn: 26,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "null limit via YAML merge key",
			yaml: `version: 1
dashboard: annotated-limit-merge-null
title: Annotated Merge Null Limit
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - <<: &base_annotation_null
                  query: deploys
                  kind: deployment
                  limit: null
`,
			wantLine:   19,
			wantColumn: 26,
			wantPath:   "sections[0].rows[0].widgets[0].annotations[0].limit must be an integer",
		},
		{
			name: "explicit null annotations list",
			yaml: `version: 1
dashboard: annotated-list-null
title: Annotated Null List
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations: null
`,
			wantLine:   12,
			wantColumn: 26,
			wantPath:   "sections[0].rows[0].widgets[0].annotations must be a list, not null",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			_, err := ParseYAML("board.yaml", []byte(testCase.yaml))
			require.Error(t, err)
			var parseErrs ParseErrors
			require.ErrorAs(t, err, &parseErrs)
			require.NotEmpty(t, parseErrs)
			assert.Equal(t, testCase.wantLine, parseErrs[0].Line)
			assert.Equal(t, testCase.wantColumn, parseErrs[0].Column)
			assert.Contains(t, parseErrs[0].Message, testCase.wantPath)
		})
	}
}

func TestParseYAMLAnnotationsRoundTripAndRejections(t *testing.T) {
	t.Parallel()

	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	validYAML := `version: 1
dashboard: api-annotated
title: API Latency with Annotations
project: prod
queries:
  latency:
    source: metrics
    metric: http.server.duration
    agg: p99
  deploys:
    source: logs
    where:
      event_type: deployment
  incidents:
    source: logs
    levels: [error]
    where:
      event_type: incident
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: timeseries
            title: Latency
            query: latency
            annotations:
              - query: deploys
                kind: deployment
                label: Releases
                label_field: release
                limit: 80
              - query: incidents
                kind: incident
                label_field: attr.title
`
	board, err := ParseYAML("board.yaml", []byte(validYAML))
	require.NoError(t, err)

	compiledJSON, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(compiledJSON), `"annotations":[`)
	assert.Contains(t, string(compiledJSON), `"label_field":"release"`)

	projectedYAML, err := ProjectJSONToYAML(compiledJSON)
	require.NoError(t, err)

	reparsed, err := ParseYAML("projected.yaml", projectedYAML)
	require.NoError(t, err)
	recompiledJSON, err := CompileJSON(reparsed)
	require.NoError(t, err)
	assert.JSONEq(t, string(compiledJSON), string(recompiledJSON))

	badCases := []struct {
		name      string
		yaml      string
		wantError string
	}{
		{
			name: "annotations non-array",
			yaml: `version: 1
dashboard: bad-ann
title: Bad
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations: "bad"
`,
			wantError: "cannot unmarshal",
		},
		{
			name: "empty kind string",
			yaml: `version: 1
dashboard: bad-empty-kind
title: Bad
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: ""
`,
			wantError: "annotation kind must not be empty",
		},
		{
			name: "unknown kind",
			yaml: `version: 1
dashboard: bad-kind
title: Bad
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: release
`,
			wantError: "unsupported annotation kind",
		},
		{
			name: "metric query reference",
			yaml: `version: 1
dashboard: bad-metric
title: Bad
queries:
  latency:
    source: metrics
    metric: http.server.duration
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            query: latency
            annotations:
              - query: latency
                kind: deployment
`,
			wantError: `must have source logs`,
		},
		{
			name: "limit exceeds max",
			yaml: `version: 1
dashboard: bad-limit
title: Bad
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
                limit: 999
`,
			wantError: "limit 999 exceeds maximum of 200",
		},
		{
			name: "annotations on stat",
			yaml: `version: 1
dashboard: bad-stat
title: Bad
queries:
  deploys:
    source: logs
sections:
  - id: main
    title: Main
    rows:
      - height: medium
        widgets:
          - type: stat
            metric: http.server.duration
            annotations:
              - query: deploys
                kind: deployment
`,
			wantError: "annotations is only supported on timeseries widgets",
		},
	}

	for _, testCase := range badCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			_, parseErr := ParseYAML("bad.yaml", []byte(testCase.yaml))
			require.Error(t, parseErr)
			assert.Contains(t, parseErr.Error(), testCase.wantError)
		})
	}
}
