// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestBarModesYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	const barTemplate = `version: 1
dashboard: bar-modes-board
title: Bar Modes
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - type: bar
            title: Requests by status
            metric: http.requests
            group_by: [service, status_class]
            agg: sum
`

	t.Run("omits bar fields in compiled JSON for legacy bar", func(t *testing.T) {
		board, err := ParseYAML("bar.yaml", []byte(barTemplate))
		require.NoError(t, err)
		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), `"orientation"`)
		assert.NotContains(t, string(encoded), `"bar_mode"`)
		assert.NotContains(t, string(encoded), `"category_by"`)
		assert.NotContains(t, string(encoded), `"series_by"`)
	})

	t.Run("preserves orientation, bar_mode, category_by, and series_by in compiled JSON", func(t *testing.T) {
		yamlDoc := barTemplate +
			"            orientation: vertical\n" +
			"            bar_mode: stacked_percent\n" +
			"            category_by: service\n" +
			"            series_by: status_class\n"
		board, err := ParseYAML("bar.yaml", []byte(yamlDoc))
		require.NoError(t, err)
		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"orientation":"vertical"`)
		assert.Contains(t, string(encoded), `"bar_mode":"stacked_percent"`)
		assert.Contains(t, string(encoded), `"category_by":"service"`)
		assert.Contains(t, string(encoded), `"series_by":"status_class"`)
	})

	t.Run("rejects explicitly empty orientation and bar_mode", func(t *testing.T) {
		_, err := ParseYAML("bar.yaml", []byte(barTemplate+"            orientation: \"\"\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported orientation ""`)

		_, err = ParseYAML("bar.yaml", []byte(barTemplate+"            bar_mode: \"\"\n"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported bar_mode ""`)
	})

	t.Run("rejects padded and unknown orientation and bar_mode values", func(t *testing.T) {
		for _, line := range []string{
			"            orientation: diagonal\n",
			"            orientation: \" vertical \"\n",
			"            orientation: \"   \"\n",
		} {
			_, err := ParseYAML("bar.yaml", []byte(barTemplate+line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported orientation")
		}

		for _, line := range []string{
			"            bar_mode: stacked_100\n",
			"            bar_mode: \" grouped \"\n",
			"            bar_mode: \"   \"\n",
		} {
			_, err := ParseYAML("bar.yaml", []byte(barTemplate+line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported bar_mode")
		}
	})

	t.Run("rejects explicit YAML null orientation and bar_mode with location", func(t *testing.T) {
		for _, line := range []string{
			"            orientation: null\n",
			"            orientation: ~\n",
			"            orientation:\n",
		} {
			_, err := ParseYAML("bar.yaml", []byte(barTemplate+line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "bar.yaml: line 15, column 13:")
			assert.Contains(t, err.Error(), "unsupported orientation null")
		}

		for _, line := range []string{
			"            bar_mode: null\n",
			"            bar_mode: ~\n",
			"            bar_mode:\n",
		} {
			_, err := ParseYAML("bar.yaml", []byte(barTemplate+line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "bar.yaml: line 15, column 13:")
			assert.Contains(t, err.Error(), "unsupported bar_mode null")
		}
	})

	t.Run("rejects explicit YAML null enum fields inherited via YAML merge key", func(t *testing.T) {
		const mergedNullYAML = `version: 1
dashboard: merged-null-bar
title: Merged Null Bar
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - &base_bar
            type: bar
            metric: http.requests
            group_by: [service, status_class]
            agg: sum
            orientation: vertical
          - <<: *base_bar
            bar_mode: null
`
		_, err := ParseYAML("merged.yaml", []byte(mergedNullYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported bar_mode null")

		const inheritedAnchorNullYAML = `version: 1
dashboard: inherited-null-bar
title: Inherited Null Bar
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - &bad_defaults
            type: bar
            metric: http.requests
            group_by: [service, status_class]
            agg: sum
            orientation: null
          - <<: *bad_defaults
            bar_mode: stacked
`
		_, err = ParseYAML("inherited.yaml", []byte(inheritedAnchorNullYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported orientation null")
	})

	t.Run("direct key overrides merged YAML null enum field", func(t *testing.T) {
		const overriddenYAML = `version: 1
dashboard: override-null-bar
title: Override Null Bar
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - &defaults
            type: bar
            metric: http.requests
            group_by: [service, status_class]
            agg: sum
            orientation: vertical
          - <<: [*defaults]
            orientation: horizontal
            bar_mode: grouped
`
		board, err := ParseYAML("override.yaml", []byte(overriddenYAML))
		require.NoError(t, err)
		encoded, err := CompileJSON(board)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), `"orientation":"horizontal"`)
		assert.Contains(t, string(encoded), `"bar_mode":"grouped"`)
	})

	t.Run("rejects explicit null and empty category_by and series_by in YAML", func(t *testing.T) {
		groupedBase := barTemplate + "            bar_mode: grouped\n"
		cases := []struct {
			line     string
			contains string
		}{
			{line: "            category_by: null\n", contains: "category_by must be a non-empty string, not null"},
			{line: "            category_by: ~\n", contains: "category_by must be a non-empty string, not null"},
			{line: "            category_by:\n", contains: "category_by must be a non-empty string, not null"},
			{line: "            category_by: \"\"\n", contains: "category_by must not be empty"},
			{line: "            category_by: \"   \"\n", contains: "category_by must not be empty"},
			{line: "            series_by: null\n", contains: "series_by must be a non-empty string, not null"},
			{line: "            series_by: ~\n", contains: "series_by must be a non-empty string, not null"},
			{line: "            series_by:\n", contains: "series_by must be a non-empty string, not null"},
			{line: "            series_by: \"\"\n", contains: "series_by must not be empty"},
			{line: "            series_by: \"   \"\n", contains: "series_by must not be empty"},
		}
		for _, testCase := range cases {
			_, err := ParseYAML("bar.yaml", []byte(groupedBase+testCase.line))
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.contains)
		}
	})

	t.Run("rejects empty or null category_by and series_by inherited via YAML merge key", func(t *testing.T) {
		const mergedEmptyYAML = `version: 1
dashboard: merged-empty-dim-bar
title: Merged Empty Dim Bar
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - &bad_dim_defaults
            type: bar
            metric: http.requests
            group_by: [service, status_class]
            agg: sum
            bar_mode: grouped
            category_by: ""
          - <<: *bad_dim_defaults
            series_by: null
`
		_, err := ParseYAML("merged-dim.yaml", []byte(mergedEmptyYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "category_by must not be empty")
		assert.Contains(t, err.Error(), "series_by must be a non-empty string, not null")
	})
}

func TestFindExplicitNullWidgetEnumFieldsMergePrecedence(t *testing.T) {
	const mergedDoc = `defaults: &null_defaults
  orientation: null
  bar_mode: ~
  style:
override_defaults: &valid_defaults
  orientation: vertical
  bar_mode: grouped
  style: linear
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - <<: *null_defaults
            type: bar
          - <<: *null_defaults
            type: bar
            orientation: vertical
            bar_mode: stacked
            style: linear
          - <<: [*valid_defaults, *null_defaults]
            type: bar
          - <<: [*null_defaults, *valid_defaults]
            type: bar
`
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(mergedDoc), &root))
	require.Equal(t, yaml.DocumentNode, root.Kind)
	require.Len(t, root.Content, 1)

	errs := findExplicitNullWidgetEnumFields("merge.yaml", root.Content[0])
	// Widget 0 inherits all 3 nulls; widget 1 overrides all 3; widget 2 gets valid_defaults first;
	// widget 3 gets null_defaults first -> 3 + 3 = 6 errors total.
	require.Len(t, errs, 6)
	joined := errs.Error()
	assert.Contains(t, joined, "unsupported orientation null")
	assert.Contains(t, joined, "unsupported bar_mode null")
	assert.Contains(t, joined, "unsupported meter style null")
}

func TestFindInvalidWidgetBarDimensionFieldsMergePrecedence(t *testing.T) {
	const mergedDoc = `defaults: &bad_dims
  category_by: ""
  series_by: null
override_dims: &valid_dims
  category_by: service
  series_by: status_class
sections:
  - id: traffic
    title: Traffic
    rows:
      - height: medium
        widgets:
          - <<: *bad_dims
            type: bar
          - <<: *bad_dims
            type: bar
            category_by: service
            series_by: status_class
          - <<: [*valid_dims, *bad_dims]
            type: bar
          - <<: [*bad_dims, *valid_dims]
            type: bar
          - type: bar
            category_by: "   "
            series_by: ~
`
	var root yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(mergedDoc), &root))
	require.Equal(t, yaml.DocumentNode, root.Kind)
	require.Len(t, root.Content, 1)

	errs := findInvalidWidgetBarDimensionFields("merge-dims.yaml", root.Content[0])
	// Widget 0 inherits both bad dims; widget 1 overrides both; widget 2 picks valid_dims first;
	// widget 3 picks bad_dims first; widget 4 has direct whitespace and tilde null -> 2 + 2 + 2 = 6 errors.
	require.Len(t, errs, 6)
	joined := errs.Error()
	assert.Contains(t, joined, "category_by must not be empty")
	assert.Contains(t, joined, "series_by must be a non-empty string, not null")
}
