// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func architectureBaseBoard(widget Widget) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "prod-architecture",
		Title:     "Production architecture",
		Project:   "orders-api",
		Range:     "1h",
		Variables: []Variable{
			{Name: "env", Values: []string{"prod", "staging"}, Default: "prod"},
		},
		Queries: map[string]NamedQuery{
			"api_cpu": {
				Metric: "service.cpu.utilization",
				Agg:    "avg",
				Where:  map[string]string{"env": "$env", "service": "api"},
			},
			"db_pool_util": {
				Metric: "db.pool.utilization",
				Agg:    "avg",
				Where:  map[string]string{"env": "$env", "service": "orders-db"},
			},
			"api_db_rps": {
				Metric: "db.queries.total",
				Agg:    "rate",
				Where:  map[string]string{"env": "$env", "service": "api"},
			},
			"prod_errors": {
				Metric: "http.requests.errors",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
			"prod_total": {
				Metric: "http.requests.total",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
		},
		Formulas: map[string]string{
			"prod_error_rate": "prod_errors / prod_total * 100",
		},
		Sections: []Section{
			{
				ID:    "deployment",
				Title: "Production deployment",
				Rows: []Row{
					{
						Height:  RowHeightTall,
						Widgets: []Widget{widget},
					},
				},
			},
		},
	}
}

func TestDiagramArchitectureValidCases(t *testing.T) {
	t.Run("static architecture-beta and architecture diagrams without bindings", func(t *testing.T) {
		for _, header := range []string{"architecture-beta", "architecture"} {
			t.Run(header, func(t *testing.T) {
				board := architectureBaseBoard(Widget{
					Type:  WidgetTypeDiagram,
					Title: "Deployment topology",
					Mermaid: header + "\n" +
						"  group prod(cloud)[Production]\n" +
						"  service api(server)[API] in prod\n" +
						"  service db(database)[Orders] in prod\n" +
						"  api:R -- L:db\n",
				})
				require.NoError(t, board.Validate())
				assert.Empty(t, board.Lint())
			})
		}
	})

	t.Run("bound architecture diagram with service group and connection bindings", func(t *testing.T) {
		board := architectureBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Orders deployment",
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n" +
				"  service db(database)[Orders] in prod\n" +
				"  api:R -- L:db\n",
			Bindings: []DiagramBinding{
				{
					Target:        "api",
					Label:         "CPU",
					Query:         "api_cpu",
					Unit:          "%",
					WarnAbove:     new(70.0),
					CriticalAbove: new(90.0),
				},
				{
					Target:        "db",
					Label:         "Pool",
					Query:         "db_pool_util",
					Unit:          "%",
					WarnAbove:     new(75.0),
					CriticalAbove: new(90.0),
				},
				{
					Target: "api:R--L:db",
					Label:  "QPS",
					Query:  "api_db_rps",
					Unit:   "req/s",
				},
				{
					Target:        "prod",
					Label:         "Err",
					Formula:       "prod_error_rate",
					Unit:          "%",
					WarnAbove:     new(1.0),
					CriticalAbove: new(5.0),
				},
			},
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())

		encoded, err := json.Marshal(board)
		require.NoError(t, err)
		var decoded Dashboard
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		assert.Equal(t, board, decoded)
	})

	t.Run("nested groups junctions group border edges align and distinct ports", func(t *testing.T) {
		board := architectureBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Nested deployment",
			Mermaid: "architecture-beta\n" +
				"  title Core Deployment\n" +
				"  accTitle: Core Infra\n" +
				"  accDescr: Production cluster topology\n" +
				"  group vpc(cloud)[VPC]\n" +
				"  group app(logos:aws-vpc)[App Tier] in vpc\n" +
				"  service edge(internet)[Edge] in vpc\n" +
				"  service api \"API\"[API] in app\n" +
				"  service db(database)[Orders] in app\n" +
				"  junction split in app\n" +
				"  align row edge api db\n" +
				"  align column api split\n" +
				"  edge:R --> L:api\n" +
				"  api{group}:R <--[SQL]--> L:db\n" +
				"  api:B -- T:split\n" +
				"  api:B -- T:db\n",
			Bindings: []DiagramBinding{
				{Target: "vpc", Query: "api_cpu", Unit: "%"},
				{Target: "app", Formula: "prod_error_rate", Unit: "%"},
				{Target: "api", Query: "api_cpu", Unit: "%"},
				{Target: "api:R--L:db", Query: "api_db_rps", Unit: "req/s"},
				{Target: "api:B--T:db", Query: "db_pool_util", Unit: "%"},
			},
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("renaming service display label preserves bindings unchanged", func(t *testing.T) {
		bindings := []DiagramBinding{
			{Target: "api", Query: "api_cpu", Unit: "%"},
			{Target: "db", Query: "db_pool_util", Unit: "%"},
			{Target: "api:R--L:db", Query: "api_db_rps", Unit: "req/s"},
		}
		before := architectureBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n" +
				"  service db(database)[Orders] in prod\n" +
				"  api:R -- L:db\n",
			Bindings: bindings,
		})
		after := architectureBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n" +
				"  service db(database)[Orders DB] in prod\n" +
				"  api:R -- L:db\n",
			Bindings: bindings,
		})
		require.NoError(t, before.Validate())
		require.NoError(t, after.Validate())
	})

	t.Run("static diagram with ambiguous parallel connections passes when unbound", func(t *testing.T) {
		board := architectureBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "architecture-beta\n" +
				"  service api(server)[API]\n" +
				"  service db(database)[Orders]\n" +
				"  api:R -- L:db\n" +
				"  api:R --> L:db\n",
		})
		require.NoError(t, board.Validate())
	})

	t.Run("committed architecture golden JSON fixtures decode and validate cleanly", func(t *testing.T) {
		for _, fixtureName := range []string{
			"valid_diagram_architecture_static.golden.json",
			"valid_diagram_architecture.golden.json",
		} {
			t.Run(fixtureName, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join("testdata", fixtureName))
				require.NoError(t, err)
				var decoded Dashboard
				require.NoError(t, json.Unmarshal(raw, &decoded))
				require.NoError(t, decoded.Validate())
				assert.Empty(t, decoded.Lint())
			})
		}
	})
}

func TestDiagramArchitectureInvalidCases(t *testing.T) {
	t.Run("parser errors fail closed on mermaid field", func(t *testing.T) {
		invalidSources := []struct {
			name   string
			source string
		}{
			{
				name:   "unknown parent group",
				source: "architecture-beta\n  service api(server)[API] in missing\n",
			},
			{
				name:   "unknown edge endpoint",
				source: "architecture-beta\n  service api(server)[API]\n  api:R -- L:missing\n",
			},
			{
				name:   "invalid port",
				source: "architecture-beta\n  service api(server)[API]\n  service db(database)[Orders]\n  api:X -- L:db\n",
			},
			{
				name:   "group modifier on ungrouped service",
				source: "architecture-beta\n  service api(server)[API]\n  service db(database)[Orders]\n  api{group}:R -- L:db\n",
			},
			{
				name:   "duplicate service and group ID",
				source: "architecture-beta\n  group api(cloud)[Prod]\n  service api(server)[API]\n",
			},
			{
				name:   "external icon URL",
				source: "architecture-beta\n  service api(https://example.com/icon.svg)[API]\n",
			},
			{
				name:   "relative icon path",
				source: "architecture-beta\n  service api(../icon)[API]\n",
			},
			{
				name:   "unsafe init directive",
				source: "%%{init: {'theme': 'dark'}}%%\narchitecture-beta\n  service api(server)[API]\n",
			},
			{
				name:   "unsafe html tag",
				source: "architecture-beta\n  service api(server)[\"<script>alert(1)</script>\"]\n",
			},
			{
				name:   "unsafe frontmatter",
				source: "---\ntitle: Evil\n---\narchitecture-beta\n  service api(server)[API]\n",
			},
		}
		for _, testCase := range invalidSources {
			t.Run(testCase.name, func(t *testing.T) {
				board := architectureBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: testCase.source,
				})
				assertValidationHasField(t, board.Validate(), "mermaid", "")
			})
		}
	})

	t.Run("ambiguous parallel connection selector rejected when bound", func(t *testing.T) {
		board := architectureBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "architecture-beta\n" +
				"  service api(server)[API]\n" +
				"  service db(database)[Orders]\n" +
				"  api:R -- L:db\n" +
				"  api:R --> L:db\n",
			Bindings: []DiagramBinding{
				{Target: "api:R--L:db", Query: "api_db_rps", Unit: "req/s"},
			},
		})
		assertValidationHasField(t, board.Validate(), "bindings[0].target", "ambiguous")
	})

	t.Run("junction ID rejected as structural only", func(t *testing.T) {
		board := architectureBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "architecture-beta\n" +
				"  service api(server)[API]\n" +
				"  service db(database)[Orders]\n" +
				"  junction split\n" +
				"  api:R -- L:split\n" +
				"  split:R -- L:db\n",
			Bindings: []DiagramBinding{
				{Target: "split", Query: "api_cpu", Unit: "%"},
			},
		})
		assertValidationHasField(t, board.Validate(), "bindings[0].target", "junction")
	})

	t.Run("reversed whitespace-padded and lowercase-port connection selectors fail closed", func(t *testing.T) {
		badSelectors := []string{
			"db:L--R:api",
			"api:R -- L:db",
			"api:r--l:db",
			" api:R--L:db ",
		}
		for _, selector := range badSelectors {
			t.Run(selector, func(t *testing.T) {
				board := architectureBaseBoard(Widget{
					Type: WidgetTypeDiagram,
					Mermaid: "architecture-beta\n" +
						"  service api(server)[API]\n" +
						"  service db(database)[Orders]\n" +
						"  api:R -- L:db\n",
					Bindings: []DiagramBinding{
						{Target: selector, Query: "api_db_rps"},
					},
				})
				assertValidationHasField(t, board.Validate(), "bindings[0].target", "does not match any bindable element")
			})
		}
	})

	t.Run("exceeding nesting depth and binding limits fails closed", func(t *testing.T) {
		deepSource := "architecture-beta\n" +
			"  group g1(cloud)[G1]\n" +
			"  group g2(cloud)[G2] in g1\n" +
			"  group g3(cloud)[G3] in g2\n" +
			"  group g4(cloud)[G4] in g3\n" +
			"  group g5(cloud)[G5] in g4\n" +
			"  group g6(cloud)[G6] in g5\n" +
			"  group g7(cloud)[G7] in g6\n" +
			"  group g8(cloud)[G8] in g7\n" +
			"  group g9(cloud)[G9] in g8\n"
		deepBoard := architectureBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: deepSource,
		})
		assertValidationHasField(t, deepBoard.Validate(), "mermaid", "depth")

		var oversizedSource strings.Builder
		oversizedSource.WriteString("architecture-beta\n")
		bindings := make([]DiagramBinding, 0, MaxDiagramBindings+1)
		for index := range MaxDiagramBindings + 1 {
			serviceID := fmt.Sprintf("svc%d", index)
			fmt.Fprintf(&oversizedSource, "  service %s(server)[%s]\n", serviceID, serviceID)
			bindings = append(bindings, DiagramBinding{Target: serviceID, Query: "api_cpu"})
		}
		oversizedBoard := architectureBaseBoard(Widget{
			Type:     WidgetTypeDiagram,
			Mermaid:  oversizedSource.String(),
			Bindings: bindings,
		})
		assertValidationHasField(t, oversizedBoard.Validate(), "bindings", "exceeds maximum of 64 bindings")
	})
}

func TestDiagramArchitectureLintAndDiff(t *testing.T) {
	t.Run("Lint warns on formula binding division without unit", func(t *testing.T) {
		board := architectureBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n",
			Bindings: []DiagramBinding{
				{Target: "prod", Formula: "prod_error_rate"},
				{Target: "api", Formula: "prod_error_rate", Unit: "%"},
			},
		})
		require.NoError(t, board.Validate())
		warnings := board.Lint()
		require.Len(t, warnings, 1)
		assert.Equal(t, "bindings[0].unit", warnings[0].Field)
	})

	t.Run("ComputeDiff detects architecture mermaid and bindings edits", func(t *testing.T) {
		before := architectureBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Orders deployment",
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n" +
				"  service db(database)[Orders] in prod\n" +
				"  api:R -- L:db\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "api_cpu", Unit: "%", WarnAbove: new(70.0)},
			},
		})

		mermaidEdited := architectureBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Orders deployment",
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n" +
				"  service db(database)[Orders DB] in prod\n" +
				"  api:R -- L:db\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "api_cpu", Unit: "%", WarnAbove: new(70.0)},
			},
		})
		diffMermaid := ComputeDiff(&before, mermaidEdited)
		require.Len(t, diffMermaid.WidgetsChanged, 1)
		assert.Equal(t, WidgetTypeDiagram, diffMermaid.WidgetsChanged[0].Type)

		bindingsEdited := architectureBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Orders deployment",
			Mermaid: "architecture-beta\n" +
				"  group prod(cloud)[Production]\n" +
				"  service api(server)[API] in prod\n" +
				"  service db(database)[Orders] in prod\n" +
				"  api:R -- L:db\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "api_cpu", Unit: "%", WarnAbove: new(70.0)},
				{Target: "api:R--L:db", Query: "api_db_rps", Unit: "req/s"},
			},
		})
		diffBindings := ComputeDiff(&before, bindingsEdited)
		require.Len(t, diffBindings.WidgetsChanged, 1)
		assert.Equal(t, WidgetTypeDiagram, diffBindings.WidgetsChanged[0].Type)
	})
}
