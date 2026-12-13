// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiagramFlowchartYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	testdataDir := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata")
	for _, baseName := range []string{"valid_diagram_static", "valid_diagram_flowchart"} {
		t.Run(baseName, func(t *testing.T) {
			yamlPath := filepath.Join(testdataDir, baseName+".yaml")
			goldenPath := filepath.Join(testdataDir, baseName+".golden.json")

			board, err := ParseFile(yamlPath)
			require.NoError(t, err)
			assert.Empty(t, board.Lint())

			compiled, err := CompileJSONIndent(board)
			require.NoError(t, err)
			golden, err := os.ReadFile(goldenPath)
			require.NoError(t, err)
			assert.Equal(t, string(golden), string(compiled))

			projected, err := ProjectJSONToYAML(compiled)
			require.NoError(t, err)
			reparsed, err := ParseYAML("projected.yaml", projected)
			require.NoError(t, err)
			assert.Equal(t, board, reparsed)
		})
	}

	t.Run("rejects unknown field inside binding", func(t *testing.T) {
		const invalidYAML = `version: 1
dashboard: bad-binding
title: Bad Binding
queries:
  checkout_p99:
    metric: checkout.latency
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: diagram
            mermaid: |
              flowchart LR
                api[API] --> db[(DB)]
            bindings:
              - target: api
                query: checkout_p99
                crit_above: 500
`
		_, err := ParseYAML("bad.yaml", []byte(invalidYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "crit_above")
	})

	t.Run("rejects dangling target and unsafe mermaid", func(t *testing.T) {
		const danglingYAML = `version: 1
dashboard: dangling-target
title: Dangling Target
queries:
  checkout_p99:
    metric: checkout.latency
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: diagram
            mermaid: |
              flowchart LR
                api[API] --> db[(DB)]
            bindings:
              - target: ghost
                query: checkout_p99
`
		_, err := ParseYAML("dangling.yaml", []byte(danglingYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bindings[0].target")

		const unsafeYAML = `version: 1
dashboard: unsafe-mermaid
title: Unsafe Mermaid
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: diagram
            mermaid: |
              %%{init: {'theme': 'dark'}}%%
              flowchart LR
                api[API] --> db[(DB)]
`
		_, err = ParseYAML("unsafe.yaml", []byte(unsafeYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mermaid")
	})

	t.Run("rejects explicit YAML null and empty strict binding fields", func(t *testing.T) {
		invalidDocs := []string{
			"version: 1\ndashboard: d\ntitle: D\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: tall\n        widgets:\n          - type: diagram\n            mermaid: null\n",
			"version: 1\ndashboard: d\ntitle: D\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: tall\n        widgets:\n          - type: diagram\n            mermaid: \"flowchart LR\\n  a --> b\"\n            bindings: null\n",
			"version: 1\ndashboard: d\ntitle: D\nqueries:\n  q:\n    metric: m\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: tall\n        widgets:\n          - type: diagram\n            mermaid: \"flowchart LR\\n  a --> b\"\n            bindings:\n              - target: a\n                query: q\n                agg: null\n",
			"version: 1\ndashboard: d\ntitle: D\nqueries:\n  q:\n    metric: m\nsections:\n  - id: s\n    title: S\n    rows:\n      - height: tall\n        widgets:\n          - type: diagram\n            mermaid: \"flowchart LR\\n  a --> b\"\n            bindings:\n              - target: a\n                query: q\n                agg: \"\"\n",
		}
		for _, doc := range invalidDocs {
			_, err := ParseYAML("invalid.yaml", []byte(doc))
			require.Error(t, err)
		}
	})
}
