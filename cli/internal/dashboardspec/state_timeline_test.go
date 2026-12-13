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

func TestStateTimelineWidgetYAML(t *testing.T) {
	t.Parallel()

	const baseDocument = `version: 1
dashboard: service-availability
title: Service Availability
project: checkout-api
queries:
  probe_status:
    metric: service.probe.status
    group_by: [service]
    agg: last
    step: 1m
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            title: Service availability
            query: probe_status
            state_map:
              - value: 1
                label: Healthy
                tone: healthy
              - value: 2
                label: Maintenance
                tone: info
              - value: 0
                label: Down
                tone: critical
`

	board, err := ParseYAML("service-availability.yaml", []byte(baseDocument))
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("state_timeline") {
		require.Error(t, err)
		return
	}
	require.NoError(t, err)

	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"state_timeline"`)
	assert.Contains(t, string(encoded), `"state_map":[`)
	assert.Contains(t, string(encoded), `"label":"Healthy"`)
	assert.Contains(t, string(encoded), `"tone":"healthy"`)

	projected, err := ProjectJSONToYAML(encoded)
	require.NoError(t, err)
	reparsed, err := ParseYAML("projected.yaml", projected)
	require.NoError(t, err)
	assert.Equal(t, board, reparsed)

	// Threshold band YAML round-trip.
	const rangeDocument = `version: 1
dashboard: slo-availability
title: SLO Availability
project: checkout-api
queries:
  good:
    metric: http.requests.good
    agg: sum
    group_by: [service]
  total:
    metric: http.requests.total
    agg: sum
    group_by: [service]
formulas:
  success_rate: "good / total * 100"
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            title: Checkout SLO status
            formula: success_rate
            step: 1m
            unit: "%"
            state_map:
              - min: 99
                label: Healthy
                tone: healthy
              - min: 95
                max: 99
                label: Degraded
                tone: warning
              - max: 95
                label: Down
                tone: critical
`
	rangeBoard, err := ParseYAML("slo-availability.yaml", []byte(rangeDocument))
	require.NoError(t, err)
	rangeJSON, err := CompileJSON(rangeBoard)
	require.NoError(t, err)
	rangeYAML, err := ProjectJSONToYAML(rangeJSON)
	require.NoError(t, err)
	rangeReparsed, err := ParseYAML("range-projected.yaml", rangeYAML)
	require.NoError(t, err)
	assert.Equal(t, rangeBoard, rangeReparsed)

	invalidCases := []struct {
		name      string
		yaml      string
		errSubstr string
	}{
		{
			name: "null state_map",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map: null
`,
			errSubstr: "state_map must be a list, not null",
		},
		{
			name: "bare empty scalar state_map",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
`,
			errSubstr: "state_map must be a list, not null",
		},
		{
			name: "null state_map entry",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - null
`,
			errSubstr: "state_map entry must be a mapping, not null",
		},
		{
			name: "null tone in state_map entry",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - label: Healthy
                tone: ~
                value: 1
`,
			errSubstr: "state_map tone must be a non-empty string, not null",
		},
		{
			name: "empty tone string in state_map entry",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - label: Healthy
                tone: ""
                value: 1
`,
			errSubstr: "state_map tone must not be empty",
		},
		{
			name: "null min in state_map entry",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - label: Healthy
                tone: healthy
                min: null
                max: 1
`,
			errSubstr: "state_map min must be a finite number, not null",
		},
		{
			name: "null value via YAML merge key",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - &base_entry
                value: null
              - <<: *base_entry
                label: Healthy
                tone: healthy
                min: 1
`,
			errSubstr: "state_map value must be a finite number, not null",
		},
		{
			name: "overlapping ranges",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - label: A
                tone: warning
                min: 0
                max: 10
              - label: B
                tone: critical
                min: 5
                max: 15
`,
			errSubstr: "overlaps with state_map[0]",
		},
		{
			name: "unknown key inside state_map entry",
			yaml: `version: 1
dashboard: bad-state-map
title: Bad
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: state_timeline
            metric: service.probe.status
            state_map:
              - label: Healthy
                tone: healthy
                value: 1
                color: "#00ff00"
`,
			errSubstr: "color",
		},
	}

	for _, testCase := range invalidCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, parseErr := ParseYAML("invalid.yaml", []byte(testCase.yaml))
			require.Error(t, parseErr)
			assert.Contains(t, parseErr.Error(), testCase.errSubstr)
		})
	}
}
