// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMeterStyleYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	const meterTemplate = `version: 1
dashboard: pool-health
title: Pool Health
sections:
  - id: pool
    title: Pool
    rows:
      - height: medium
        widgets:
          - type: meter
            title: Connection pool
            metric: db.pool.connections.acquired
            agg: last
            of: 20
`

	t.Run("accepts omitted style and omits style in compiled JSON", func(t *testing.T) {
		board, err := ParseYAML("pool.yaml", []byte(meterTemplate))
		require.NoError(t, err)
		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), `"style"`)
	})

	t.Run("accepts radial style and preserves style in compiled JSON", func(t *testing.T) {
		board, err := ParseYAML("pool.yaml", []byte(meterTemplate+"            style: radial\n"))
		require.NoError(t, err)
		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"style":"radial"`)
	})

	t.Run("rejects explicitly empty style on meter widget", func(t *testing.T) {
		_, err := ParseYAML("pool.yaml", []byte(meterTemplate+"            style: \"\"\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported meter style ""`)
	})

	t.Run("rejects explicitly empty style on stat widget", func(t *testing.T) {
		const statYAML = `version: 1
dashboard: stat-empty-style
title: Stat Empty Style
sections:
  - id: overview
    title: Overview
    rows:
      - height: compact
        widgets:
          - type: stat
            metric: api.latency
            style: ""
`
		_, err := ParseYAML("stat.yaml", []byte(statYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported meter style ""`)
	})

	t.Run("rejects padded and whitespace-only style values", func(t *testing.T) {
		for _, line := range []string{
			"            style: \"   \"\n",
			"            style: \" radial \"\n",
		} {
			_, err := ParseYAML("pool.yaml", []byte(meterTemplate+line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported meter style")
		}
	})

	t.Run("rejects explicit YAML null style on meter and stat widgets with location", func(t *testing.T) {
		for _, line := range []string{
			"            style: null\n",
			"            style: ~\n",
			"            style:\n",
		} {
			_, err := ParseYAML("pool.yaml", []byte(meterTemplate+line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "pool.yaml: line 15, column 13:")
			assert.Contains(t, err.Error(), "unsupported meter style null")
		}

		const statNullYAML = `version: 1
dashboard: stat-null-style
title: Stat Null Style
sections:
  - id: overview
    title: Overview
    rows:
      - height: compact
        widgets:
          - type: stat
            metric: api.latency
            style: null
`
		_, err := ParseYAML("stat.yaml", []byte(statNullYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stat.yaml: line 12, column 13:")
		assert.Contains(t, err.Error(), "unsupported meter style null")
	})
}
