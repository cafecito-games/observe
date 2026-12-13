// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiagramFlowchartYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	testdataDir := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata")
	for _, baseName := range []string{
		"valid_diagram_static",
		"valid_diagram_flowchart",
		"valid_diagram_architecture_static",
		"valid_diagram_architecture",
	} {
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

	t.Run("rejects invalid architecture targets and external icon URL", func(t *testing.T) {
		const ambiguousYAML = `version: 1
dashboard: ambig-arch
title: Ambiguous Architecture
queries:
  api_db_rps:
    metric: db.queries.total
sections:
  - id: deployment
    title: Deployment
    rows:
      - height: tall
        widgets:
          - type: diagram
            mermaid: |
              architecture-beta
                service api(server)[API]
                service db(database)[Orders]
                api:R -- L:db
                api:R --> L:db
            bindings:
              - target: api:R--L:db
                query: api_db_rps
`
		_, err := ParseYAML("ambig.yaml", []byte(ambiguousYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bindings[0].target")
		assert.Contains(t, err.Error(), "ambiguous")

		const junctionYAML = `version: 1
dashboard: junction-arch
title: Junction Architecture
queries:
  api_cpu:
    metric: service.cpu.utilization
sections:
  - id: deployment
    title: Deployment
    rows:
      - height: tall
        widgets:
          - type: diagram
            mermaid: |
              architecture-beta
                service api(server)[API]
                junction split
                api:R -- L:split
            bindings:
              - target: split
                query: api_cpu
`
		_, err = ParseYAML("junction.yaml", []byte(junctionYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bindings[0].target")
		assert.Contains(t, err.Error(), "junction")

		const externalIconYAML = `version: 1
dashboard: icon-arch
title: External Icon Architecture
sections:
  - id: deployment
    title: Deployment
    rows:
      - height: tall
        widgets:
          - type: diagram
            mermaid: |
              architecture-beta
                service api(https://example.com/icon.svg)[API]
`
		_, err = ParseYAML("icon.yaml", []byte(externalIconYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mermaid")
	})

	t.Run("validates architecture YAML examples in docs/dashboards.md", func(t *testing.T) {
		docsPath := filepath.Join("..", "..", "..", "docs", "dashboards.md")
		content, err := os.ReadFile(docsPath)
		require.NoError(t, err)

		blocks := extractYAMLBlocksContaining(string(content), "architecture-beta")
		require.GreaterOrEqual(t, len(blocks), 2, "expected static and bound architecture YAML examples in docs/dashboards.md")
		for blockIndex, block := range blocks {
			board, parseErr := ParseYAML("docs/dashboards.md", []byte(block))
			require.NoError(t, parseErr, "doc example %d failed validation", blockIndex)
			assert.Empty(t, board.Lint(), "doc example %d produced lint warnings", blockIndex)
		}
	})
}

func extractYAMLBlocksContaining(markdown, needle string) []string {
	var results []string
	lines := strings.Split(markdown, "\n")
	inYAML := false
	var current []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inYAML {
			if trimmed == "```yaml" {
				inYAML = true
				current = current[:0]
			}
			continue
		}
		if trimmed == "```" {
			inYAML = false
			block := strings.Join(current, "\n") + "\n"
			if strings.Contains(block, needle) {
				results = append(results, block)
			}
			continue
		}
		current = append(current, line)
	}
	return results
}

func TestDiagramStateYAML(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	testdataDir := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata")
	for _, baseName := range []string{"valid_diagram_state_static", "valid_diagram_state_bound"} {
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

	t.Run("docs matchmaking YAML examples parse and project cleanly", func(t *testing.T) {
		const docsBoundExample = `version: 1
dashboard: matchmaking-state-live
title: Player matchmaking live
project: game-matchmaker
range: 1h
queries:
  matchmaking_players:
    metric: matchmaker.queue.players
    agg: last
  matchmaking_matched_rate:
    metric: matchmaker.matches.started
    agg: rate
sections:
  - id: lifecycle
    title: Player matchmaking lifecycle
    rows:
      - height: tall
        widgets:
          - type: diagram
            title: Player matchmaking flow
            mermaid: |
              stateDiagram-v2
                [*] --> Lobby
                Lobby --> Matchmaking: queue
                Matchmaking --> Playing: matched
                Playing --> Lobby: return
                Lobby --> [*]
            bindings:
              - target: Matchmaking
                query: matchmaking_players
                unit: players
                warn_above: 100
              - target: Matchmaking->Playing:matched
                query: matchmaking_matched_rate
                unit: matches/s
`
		board, err := ParseYAML("docs_state.yaml", []byte(docsBoundExample))
		require.NoError(t, err)
		assert.Empty(t, board.Lint())
	})

	t.Run("rejects ambiguous parallel transition and structural target", func(t *testing.T) {
		const ambiguousYAML = `version: 1
dashboard: ambiguous-state
title: Ambiguous State
queries:
  queue_rate:
    metric: matchmaker.queue.enqueued
    agg: rate
sections:
  - id: overview
    title: Overview
    rows:
      - height: tall
        widgets:
          - type: diagram
            mermaid: |
              stateDiagram-v2
                Lobby --> Matchmaking: queue
                Lobby --> Matchmaking: queue
            bindings:
              - target: Lobby->Matchmaking:queue
                query: queue_rate
`
		_, err := ParseYAML("ambiguous.yaml", []byte(ambiguousYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bindings[0].target")
		assert.Contains(t, err.Error(), "ambiguous transitions")

		const structuralYAML = `version: 1
dashboard: structural-state
title: Structural State
queries:
  players:
    metric: matchmaker.queue.players
    agg: last
sections:
  - id: overview
    title: Overview
    rows:
      - height: tall
        widgets:
          - type: diagram
            mermaid: |
              stateDiagram-v2
                state fork_node <<fork>>
                [*] --> fork_node
                fork_node --> Lobby
            bindings:
              - target: fork_node
                query: players
`
		_, err = ParseYAML("structural.yaml", []byte(structuralYAML))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bindings[0].target")
		assert.Contains(t, err.Error(), "structural state diagram element")
	})
}

func TestDiagramSequenceYAMLAndDocs(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	testdataDir := filepath.Join("..", "..", "..", "sdk", "go", "dashboard", "testdata")
	for _, baseName := range []string{"valid_diagram_sequence_static", "valid_diagram_sequence_bound"} {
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
			if baseName == "valid_diagram_sequence_bound" {
				assert.Contains(t, string(projected), "%% observe-id: lookup")
			}

			reparsed, err := ParseYAML("projected.yaml", projected)
			require.NoError(t, err)
			assert.Equal(t, board, reparsed)
		})
	}

	t.Run("rejects dangling observe-id alias target and actor menu", func(t *testing.T) {
		const danglingObserveID = `version: 1
dashboard: bad-seq-dangling
title: Bad Sequence
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: diagram
            mermaid: |
              sequenceDiagram
                API->>DB: Fetch order
                %% observe-id: dangling
`
		_, err := ParseYAML("dangling.yaml", []byte(danglingObserveID))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mermaid")

		const aliasTarget = `version: 1
dashboard: bad-seq-alias
title: Bad Sequence Alias
queries:
  checkout_error_rate:
    metric: checkout.error_rate
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: diagram
            mermaid: |
              sequenceDiagram
                participant API as Checkout
                participant DB as Orders
                API->>DB: Fetch order
            bindings:
              - target: Checkout
                query: checkout_error_rate
`
		_, err = ParseYAML("alias.yaml", []byte(aliasTarget))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bindings[0].target")

		const actorMenu = `version: 1
dashboard: bad-seq-menu
title: Bad Sequence Menu
sections:
  - id: overview
    title: Overview
    rows:
      - height: medium
        widgets:
          - type: diagram
            mermaid: |
              sequenceDiagram
                participant API
                link API: Docs @ https://example.com
`
		_, err = ParseYAML("menu.yaml", []byte(actorMenu))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mermaid")
	})

	t.Run("docs/dashboards.md sequence examples parse and round-trip cleanly", func(t *testing.T) {
		docBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "dashboards.md"))
		require.NoError(t, err)
		docText := string(docBytes)

		markers := [][2]string{
			{"<!-- sequence-static-yaml:start -->", "<!-- sequence-static-yaml:end -->"},
			{"<!-- sequence-bound-yaml:start -->", "<!-- sequence-bound-yaml:end -->"},
		}
		for _, pair := range markers {
			startIndex := strings.Index(docText, pair[0])
			require.NotEqual(t, -1, startIndex, "missing start marker %s", pair[0])
			afterStart := docText[startIndex+len(pair[0]):]
			endIndex := strings.Index(afterStart, pair[1])
			require.NotEqual(t, -1, endIndex, "missing end marker %s", pair[1])

			snippet := strings.TrimSpace(afterStart[:endIndex])
			snippet = strings.TrimPrefix(snippet, "```yaml")
			snippet = strings.TrimSuffix(strings.TrimSpace(snippet), "```")
			snippet = strings.TrimSpace(snippet)

			board, parseErr := ParseYAML("docs-sequence.yaml", []byte(snippet))
			require.NoError(t, parseErr, "doc snippet %s must validate cleanly", pair[0])
			assert.Empty(t, board.Lint(), "doc snippet %s must have zero lint warnings", pair[0])
		}
	})
}
