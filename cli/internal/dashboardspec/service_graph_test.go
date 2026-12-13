// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServiceGraphYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace dashboard SDK")
	}
	const prefix = `version: 1
dashboard: dependencies
title: Dependencies
project: api
sections:
  - id: traces
    title: Traces
    rows:
      - height: medium
        widgets:
          - type: service_graph
            range: 10m
            limit: 20
`
	_, err := ParseYAML("graph.yaml", []byte(prefix))
	require.NoError(t, err)
	for _, field := range []string{"agg: sum", "metric: latency", "formula: X", "unknown: x"} {
		_, err = ParseYAML("graph.yaml", []byte(prefix+"            "+field+"\n"))
		require.Error(t, err)
	}
}
