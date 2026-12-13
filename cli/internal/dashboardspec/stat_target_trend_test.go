// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatTargetAndTrendYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	const baseStatTemplate = `version: 1
dashboard: stat-trends
title: Stat Trends
sections:
  - id: kpis
    title: KPIs
    rows:
      - height: medium
        widgets:
          - type: stat
            title: Daily signups
            metric: users.signups
            agg: sum
`

	t.Run("accepts legacy stat omitting new fields and omits them in compiled JSON", func(t *testing.T) {
		board, err := ParseYAML("stat.yaml", []byte(baseStatTemplate))
		require.NoError(t, err)
		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), `"target"`)
		assert.NotContains(t, string(encoded), `"compare_offset"`)
		assert.NotContains(t, string(encoded), `"compare_display"`)
		assert.NotContains(t, string(encoded), `"trend_polarity"`)
	})

	t.Run("accepts extended stat options, compiles canonical JSON, and projects back to YAML losslessly", func(t *testing.T) {
		const extendedYAML = `version: 1
dashboard: stat-trends
title: Stat Trends
sections:
  - id: kpis
    title: KPIs
    rows:
      - height: medium
        widgets:
          - type: stat
            title: Daily signups
            metric: users.signups
            agg: sum
            target: 100
            compare_offset: 24h
            compare_display: both
            trend_polarity: higher_is_better
            sparkline: true
          - type: stat
            title: Checkout p99
            metric: checkout.latency
            agg: p99
            unit: ms
            compare_offset: 168h
            compare_display: relative
            trend_polarity: lower_is_better
            colour_by:
              warn_above: 100
              critical_above: 250
`
		board, err := ParseYAML("stat.yaml", []byte(extendedYAML))
		require.NoError(t, err)

		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"target":100`)
		assert.Contains(t, string(encoded), `"compare_offset":"24h"`)
		assert.Contains(t, string(encoded), `"compare_display":"both"`)
		assert.Contains(t, string(encoded), `"trend_polarity":"higher_is_better"`)
		assert.Contains(t, string(encoded), `"compare_offset":"168h"`)
		assert.Contains(t, string(encoded), `"compare_display":"relative"`)
		assert.Contains(t, string(encoded), `"trend_polarity":"lower_is_better"`)

		projectedYAML, err := ProjectJSONToYAML(encoded)
		require.NoError(t, err)
		reparsed, err := ParseYAML("projected.yaml", projectedYAML)
		require.NoError(t, err)
		reencoded, err := CompileJSON(reparsed)
		require.NoError(t, err)
		assert.Equal(t, string(encoded), string(reencoded))
	})

	t.Run("rejects malformed stat target and trend configurations", func(t *testing.T) {
		cases := []struct {
			name    string
			extra   string
			wantErr string
		}{
			{
				name:    "conflicting compare and compare_offset",
				extra:   "            compare: previous_window\n            compare_offset: 24h\n",
				wantErr: "cannot combine compare and compare_offset",
			},
			{
				name:    "target zero",
				extra:   "            target: 0\n",
				wantErr: "target must be a finite positive number",
			},
			{
				name:    "target negative",
				extra:   "            target: -5\n",
				wantErr: "target must be a finite positive number",
			},
			{
				name:    "non-Go compare_offset 1d",
				extra:   "            compare_offset: 1d\n",
				wantErr: "invalid duration",
			},
			{
				name:    "invalid compare_display",
				extra:   "            compare_offset: 24h\n            compare_display: invalid\n",
				wantErr: `unsupported compare_display "invalid"`,
			},
			{
				name:    "invalid trend_polarity",
				extra:   "            compare_offset: 24h\n            trend_polarity: invalid\n",
				wantErr: `unsupported trend_polarity "invalid"`,
			},
			{
				name:    "compare_display without active comparison",
				extra:   "            compare_display: absolute\n",
				wantErr: "compare_display requires compare or compare_offset",
			},
			{
				name:    "trend_polarity without active comparison",
				extra:   "            trend_polarity: lower_is_better\n",
				wantErr: "trend_polarity requires compare or compare_offset",
			},
			{
				name:    "explicit empty compare_display",
				extra:   "            compare_offset: 24h\n            compare_display: \"\"\n",
				wantErr: `unsupported compare_display ""`,
			},
			{
				name:    "explicit empty trend_polarity",
				extra:   "            compare_offset: 24h\n            trend_polarity: \"\"\n",
				wantErr: `unsupported trend_polarity ""`,
			},
			{
				name:    "explicit empty compare_offset",
				extra:   "            compare_offset: \"\"\n",
				wantErr: `invalid duration "" for compare_offset`,
			},
		}

		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				_, err := ParseYAML("stat.yaml", []byte(baseStatTemplate+testCase.extra))
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErr)
			})
		}
	})

	t.Run("rejects stat target and trend fields on non-stat widgets", func(t *testing.T) {
		const nonStatYAML = `version: 1
dashboard: non-stat
title: Non Stat
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: timeseries
            metric: api.latency
            compare_offset: 24h
            compare_display: relative
            trend_polarity: lower_is_better
            target: 100
`
		_, err := ParseYAML("non_stat.yaml", []byte(nonStatYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "compare_offset is only supported on stat widgets")
		assert.Contains(t, err.Error(), "compare_display is only supported on stat widgets")
		assert.Contains(t, err.Error(), "trend_polarity is only supported on stat widgets")
		assert.Contains(t, err.Error(), "target is only supported on stat widgets")
	})

	t.Run("rejects explicit YAML null, tilde, and bare empty scalars on new fields", func(t *testing.T) {
		for _, testCase := range []struct {
			line    string
			wantErr string
		}{
			{"            compare_display: null\n", "unsupported compare_display null"},
			{"            compare_display: ~\n", "unsupported compare_display null"},
			{"            compare_display:\n", "unsupported compare_display null"},
			{"            trend_polarity: null\n", "unsupported trend_polarity null"},
			{"            trend_polarity: ~\n", "unsupported trend_polarity null"},
			{"            trend_polarity:\n", "unsupported trend_polarity null"},
			{"            compare_offset: null\n", "invalid duration null for compare_offset"},
			{"            compare_offset: ~\n", "invalid duration null for compare_offset"},
			{"            compare_offset:\n", "invalid duration null for compare_offset"},
			{"            target: null\n", "target must be a positive number, not null"},
			{"            target: ~\n", "target must be a positive number, not null"},
			{"            target:\n", "target must be a positive number, not null"},
		} {
			_, err := ParseYAML("stat.yaml", []byte(baseStatTemplate+testCase.line))
			require.Error(t, err, "line %q must fail closed", testCase.line)
			assert.Contains(t, err.Error(), testCase.wantErr)
		}
	})

	t.Run("rejects explicit YAML null inherited via merge keys unless directly overridden", func(t *testing.T) {
		const mergedNullYAML = `version: 1
dashboard: merged-null
title: Merged Null
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - &base_stat
            type: stat
            metric: api.latency
            compare_offset: 24h
            compare_display: both
          - <<: *base_stat
            trend_polarity: null
`
		_, err := ParseYAML("merged_direct.yaml", []byte(mergedNullYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported trend_polarity null")

		const inheritedNullYAML = `version: 1
dashboard: inherited-null
title: Inherited Null
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: stat
            metric: api.latency
            <<:
              compare_offset: 24h
              compare_display: null
`
		_, err = ParseYAML("inherited_null.yaml", []byte(inheritedNullYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported compare_display null")

		const overriddenNullYAML = `version: 1
dashboard: overridden-null
title: Overridden Null
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: stat
            metric: api.latency
            compare_offset: 24h
            compare_display: relative
            <<:
              compare_display: null
`
		// A direct non-null override takes precedence over the merged mapping's null.
		_, err = ParseYAML("overridden.yaml", []byte(overriddenNullYAML))
		require.NoError(t, err)

		const inheritedNullTargetYAML = `version: 1
dashboard: inherited-null-target
title: Inherited Null Target
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: stat
            metric: users.signups
            <<:
              target: null
`
		_, err = ParseYAML("inherited_null_target.yaml", []byte(inheritedNullTargetYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "target must be a positive number, not null")

		const overriddenNullTargetYAML = `version: 1
dashboard: overridden-null-target
title: Overridden Null Target
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: stat
            metric: users.signups
            target: 100
            <<:
              target: null
`
		_, err = ParseYAML("overridden_null_target.yaml", []byte(overriddenNullTargetYAML))
		require.NoError(t, err)
	})
}
