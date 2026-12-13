// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDistributionHeatmapYAML(t *testing.T) {
	t.Parallel()
	if os.Getenv("GOWORK") == "off" {
		t.Skip("distribution heatmaps require the workspace dashboard SDK")
	}
	const raw = `version: 1
dashboard: latency
title: Latency
sections:
  - id: overview
    title: Overview
    rows:
      - height: tall
        widgets:
          - type: heatmap
            heatmap_mode: distribution
            metric: latency
            step: 1m
`
	board, err := ParseYAML("board.yaml", []byte(raw))
	require.NoError(t, err)
	compiled, err := CompileJSON(board)
	require.NoError(t, err)
	require.Contains(t, string(compiled), `"heatmap_mode":"distribution"`)
	for _, replace := range []string{"step: 5s", "step: 1m\n            agg: avg", "bad_key: true"} {
		_, err := ParseYAML("board.yaml", []byte(strings.Replace(raw, "step: 1m", replace, 1)))
		require.Error(t, err)
	}
}
