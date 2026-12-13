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

func TestBoxPlotYAML(t *testing.T) {
	const document = `version: 1
dashboard: release-latency
title: Release latency
queries:
  latency: {metric: api.latency, group_by: [release]}
sections:
  - id: summary
    title: Summary
    rows:
      - height: medium
        widgets:
          - type: box_plot
            query: latency
`
	parse := func(extra string) (dashboard.Dashboard, error) {
		return ParseYAML("latency.yaml", []byte(document+extra))
	}
	board, err := parse("")
	if os.Getenv("GOWORK") == "off" && !dashboard.IsValidWidgetType("box_plot") {
		require.ErrorContains(t, err, "unsupported widget type")
		return
	}
	require.NoError(t, err)
	encoded, err := CompileJSON(board)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"type":"box_plot"`)
	_, err = parse("            agg: p99\n")
	require.ErrorContains(t, err, "widget 0 (agg)")
	_, err = parse("            whiskers: tukey\n")
	require.ErrorContains(t, err, "whiskers")
}
