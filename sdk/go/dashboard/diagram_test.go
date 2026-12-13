// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func diagramBaseBoard(widget Widget) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "checkout-topology",
		Title:     "Checkout topology",
		Project:   "checkout-api",
		Variables: []Variable{
			{Name: "env", Values: []string{"prod", "staging"}, Default: "prod"},
		},
		Queries: map[string]NamedQuery{
			"checkout_p99": {
				Metric: "checkout.latency",
				Agg:    "p99",
				Where:  map[string]string{"env": "$env"},
			},
			"orders_rate": {
				Metric: "orders.requests",
				Agg:    "rate",
			},
			"checkout_errors": {
				Metric: "checkout.errors",
				Agg:    "sum",
			},
			"checkout_total": {
				Metric: "checkout.requests",
				Agg:    "sum",
			},
			"checkout_logs": {
				Source: QuerySourceLogs,
				Levels: []string{"error"},
			},
		},
		Formulas: map[string]string{
			"error_rate": "checkout_errors / checkout_total * 100",
		},
		Sections: []Section{
			{
				ID:    "topology",
				Title: "Topology",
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

func assertValidationHasField(t *testing.T, err error, expectedField, expectedSubstring string) {
	t.Helper()
	require.Error(t, err)
	var findings ValidationErrors
	require.True(t, errors.As(err, &findings), "expected ValidationErrors, got %T: %v", err, err)
	for _, finding := range findings {
		if finding.Field == expectedField && (expectedSubstring == "" || assert.ObjectsAreEqual(true, containsSubstring(finding.Message, expectedSubstring))) {
			return
		}
	}
	t.Fatalf("expected validation error on field %q containing %q, got findings: %+v", expectedField, expectedSubstring, findings)
}

func containsSubstring(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for start := 0; start+len(needle) <= len(haystack); start++ {
		if haystack[start:start+len(needle)] == needle {
			return start
		}
	}
	return -1
}

func TestDiagramWidgetValidCases(t *testing.T) {
	t.Run("static flowchart without bindings", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Checkout overview",
			Mermaid: "flowchart LR\n" +
				"  api[Checkout API] --> db[(Orders)]\n",
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("metric-bound flowchart with nodes explicit edge IDs and subgraphs", func(t *testing.T) {
		warnAbove := 300.0
		criticalAbove := 500.0
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Title:   "Checkout path",
			Project: "checkout-api",
			Range:   "1h",
			Step:    "1m",
			Where:   map[string]string{"env": "$env"},
			Mermaid: "flowchart LR\n" +
				"  subgraph core[Checkout Core]\n" +
				"    api[Checkout API] orders@--> db[(Orders)]\n" +
				"  end\n",
			Bindings: []DiagramBinding{
				{
					Target:        "api",
					Query:         "checkout_p99",
					Unit:          "ms",
					WarnAbove:     &warnAbove,
					CriticalAbove: &criticalAbove,
				},
				{
					Target: "orders",
					Query:  "orders_rate",
					Unit:   "req/s",
				},
				{
					Target: "db",
					Query:  "checkout_logs",
					Label:  "DB errors",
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

	t.Run("formula-bound flowchart with named and inline formulas and multiple bindings per target", func(t *testing.T) {
		warnAbove := 1.0
		criticalAbove := 5.0
		warnBelow := 99.0
		criticalBelow := 95.0
		board := diagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Checkout health",
			Mermaid: "flowchart TD\n" +
				"  api[Checkout API] orders@--> db[(Orders)]\n",
			Bindings: []DiagramBinding{
				{
					Target:        "api",
					Label:         "p99",
					Query:         "checkout_p99",
					Agg:           "p99",
					Unit:          "ms",
					WarnAbove:     new(300.0),
					CriticalAbove: new(500.0),
				},
				{
					Target:        "api",
					Label:         "Error %",
					Formula:       "error_rate",
					Agg:           "sum",
					AggOrder:      AggOrderBefore,
					Unit:          "%",
					WarnAbove:     &warnAbove,
					CriticalAbove: &criticalAbove,
				},
				{
					Target:        "api",
					Label:         "Success %",
					Formula:       "(checkout_total - checkout_errors) / checkout_total * 100",
					Agg:           "avg",
					AggOrder:      AggOrderAfter,
					Unit:          "%",
					WarnBelow:     &warnBelow,
					CriticalBelow: &criticalBelow,
				},
				{
					Target: "api",
					Label:  "Errors",
					Query:  "checkout_logs",
				},
			},
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
		assert.Equal(t, AggOrderBefore, board.Sections[0].Rows[0].Widgets[0].Bindings[0].EffectiveAggOrder())
		assert.Equal(t, AggOrderAfter, board.Sections[0].Rows[0].Widgets[0].Bindings[2].EffectiveAggOrder())
	})
}

func TestDiagramWidgetInvalidCases(t *testing.T) {
	t.Run("empty or whitespace mermaid", func(t *testing.T) {
		for _, source := range []string{"", "   \n\t  "} {
			board := diagramBaseBoard(Widget{
				Type:    WidgetTypeDiagram,
				Mermaid: source,
			})
			assertValidationHasField(t, board.Validate(), "mermaid", "non-empty mermaid")
		}
	})

	t.Run("unsafe mermaid directives HTML click links frontmatter and external URLs", func(t *testing.T) {
		unsafeCases := []struct {
			name   string
			source string
		}{
			{
				name:   "init directive",
				source: "%%{init: {'theme': 'dark'}}%%\nflowchart LR\n  a --> b\n",
			},
			{
				name:   "frontmatter",
				source: "---\ntitle: Evil\n---\nflowchart LR\n  a --> b\n",
			},
			{
				name:   "html script",
				source: "flowchart LR\n  a[\"<script>alert(1)</script>\"] --> b\n",
			},
			{
				name:   "click interaction",
				source: "flowchart LR\n  a --> b\n  click a \"https://example.com\"\n",
			},
			{
				name:   "external url",
				source: "flowchart LR\n  a[API] --> b[https://example.com/icon.svg]\n",
			},
		}
		for _, testCase := range unsafeCases {
			t.Run(testCase.name, func(t *testing.T) {
				board := diagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: testCase.source,
				})
				assertValidationHasField(t, board.Validate(), "mermaid", "")
			})
		}
	})

	t.Run("duplicate explicit edge IDs rejected by parser", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "flowchart LR\n" +
				"  a[A] orders@--> b[B]\n" +
				"  b orders@--> c[C]\n",
		})
		assertValidationHasField(t, board.Validate(), "mermaid", "duplicate")
	})

	t.Run("unsupported mermaid syntaxes rejected until enabled", func(t *testing.T) {
		syntaxes := []struct {
			name   string
			source string
			want   string
		}{
			{
				name:   "architecture",
				source: "architecture-beta\n  service api(server)[API]\n",
				want:   "architecture",
			},
			{
				name:   "sequence",
				source: "sequenceDiagram\n  participant A\n  A->>B: ping\n",
				want:   "sequence",
			},
			{
				name:   "state",
				source: "stateDiagram-v2\n  [*] --> Active\n",
				want:   "state",
			},
		}
		for _, testCase := range syntaxes {
			t.Run(testCase.name, func(t *testing.T) {
				board := diagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: testCase.source,
				})
				assertValidationHasField(t, board.Validate(), "mermaid", testCase.want)
			})
		}
	})

	t.Run("dangling binding target and empty target", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "", Query: "checkout_p99"},
				{Target: "missing_node", Query: "checkout_p99"},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0].target", "required")
		assertValidationHasField(t, err, "bindings[1].target", "does not match any bindable element")
	})

	t.Run("missing or conflicting query and formula", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] orders@--> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api"},
				{Target: "db", Query: "checkout_p99", Formula: "error_rate"},
				{Target: "orders", Query: "error_rate"},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0].query", "either query or formula")
		assertValidationHasField(t, err, "bindings[1].query", "cannot specify both")
		assertValidationHasField(t, err, "bindings[2].query", "is a formula, not a query")
	})

	t.Run("undeclared query and invalid formula", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "no_such_query"},
				{Target: "db", Formula: "unknown_a / unknown_b"},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0].query", "undeclared query")
		assertValidationHasField(t, err, "bindings[1].formula", "undeclared")
	})

	t.Run("invalid agg and agg_order", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99", Agg: "median"},
				{Target: "api", Query: "checkout_p99", AggOrder: AggOrderAfter},
				{Target: "db", Formula: "error_rate", AggOrder: AggOrder("during")},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0].agg", "unsupported aggregation")
		assertValidationHasField(t, err, "bindings[1].agg_order", "only applies to a binding with a formula")
		assertValidationHasField(t, err, "bindings[2].agg_order", "unsupported agg_order")
	})

	t.Run("duplicate binding detection", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99", Unit: "ms"},
				{Target: "api", Query: "checkout_p99", Unit: "s"},
				{Target: "db", Formula: "error_rate"},
				{Target: "db", Formula: "error_rate", AggOrder: AggOrderBefore},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[1]", "duplicate binding")
		assertValidationHasField(t, err, "bindings[3]", "duplicate binding")
	})

	t.Run("non-finite and inverted thresholds", func(t *testing.T) {
		nanValue := math.NaN()
		infValue := math.Inf(1)
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99", WarnAbove: &nanValue},
				{Target: "api", Query: "orders_rate", CriticalBelow: &infValue},
				{Target: "db", Query: "checkout_p99", WarnAbove: new(300.0), CriticalAbove: new(200.0)},
				{Target: "db", Query: "orders_rate", WarnBelow: new(50.0), CriticalBelow: new(80.0)},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0].warn_above", "finite")
		assertValidationHasField(t, err, "bindings[1].critical_below", "finite")
		assertValidationHasField(t, err, "bindings[2]", "critical_above must be greater than or equal to warn_above")
		assertValidationHasField(t, err, "bindings[3]", "critical_below must be less than or equal to warn_below")
	})

	t.Run("exceeding MaxDiagramBindingsPerTarget", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99"},
				{Target: "api", Query: "orders_rate"},
				{Target: "api", Query: "checkout_errors"},
				{Target: "api", Query: "checkout_total"},
				{Target: "api", Query: "checkout_logs"},
			},
		})
		assertValidationHasField(t, board.Validate(), "bindings[4].target", "exceeds maximum of 4 bindings per target")
	})

	t.Run("exceeding MaxDiagramBindings", func(t *testing.T) {
		var source strings.Builder
		source.WriteString("flowchart LR\n")
		bindings := make([]DiagramBinding, 0, MaxDiagramBindings+1)
		for index := range MaxDiagramBindings + 1 {
			nodeID := fmt.Sprintf("n%d", index)
			fmt.Fprintf(&source, "  %s[%s]\n", nodeID, nodeID)
			bindings = append(bindings, DiagramBinding{
				Target: nodeID,
				Query:  "checkout_p99",
			})
		}
		board := diagramBaseBoard(Widget{
			Type:     WidgetTypeDiagram,
			Mermaid:  source.String(),
			Bindings: bindings,
		})
		assertValidationHasField(t, board.Validate(), "bindings", "exceeds maximum of 64 bindings")
	})

	t.Run("diagram fields rejected on non-diagram widgets", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:     WidgetTypeStat,
			Query:    "checkout_p99",
			Mermaid:  "flowchart LR\n  a --> b\n",
			Bindings: []DiagramBinding{{Target: "a", Query: "checkout_p99"}},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "mermaid", "only supported on diagram")
		assertValidationHasField(t, err, "bindings", "only supported on diagram")
	})

	t.Run("disallowed top-level fields on diagram widgets", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:      WidgetTypeDiagram,
			Mermaid:   "flowchart LR\n  api[API] --> db[(DB)]\n",
			Query:     "checkout_p99",
			Unit:      "ms",
			ColourBy:  &ColourThresholds{WarnAbove: new(100.0)},
			Agg:       "p99",
			AggOrder:  AggOrderAfter,
			Aggs:      []string{"p50", "p99"},
			GroupBy:   []string{"env"},
			Top:       5,
			Compare:   ComparePreviousWindow,
			Sparkline: true,
			Threshold: &ThresholdRule{Op: ">", Value: 10},
			Of:        new(100.0),
			Style:     MeterStyleRadial,
			Markdown:  "# note",
			Limit:     10,
		})
		err := board.Validate()
		for _, field := range []string{
			"query", "unit", "colour_by", "agg", "agg_order", "aggs",
			"group_by", "top", "compare", "sparkline", "threshold",
			"of", "style", "markdown", "limit",
		} {
			assertValidationHasField(t, err, field, "")
		}
	})
}

func TestDiagramLintAndDiff(t *testing.T) {
	t.Run("Lint warns on formula binding division without unit", func(t *testing.T) {
		board := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Formula: "error_rate"},
				{Target: "db", Formula: "error_rate", Unit: "%"},
			},
		})
		require.NoError(t, board.Validate())
		warnings := board.Lint()
		require.Len(t, warnings, 1)
		assert.Equal(t, "bindings[0].unit", warnings[0].Field)
	})

	t.Run("ComputeDiff detects mermaid and bindings edits", func(t *testing.T) {
		before := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Title:   "Checkout path",
			Mermaid: "flowchart LR\n  api[API] orders@--> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99", Unit: "ms", WarnAbove: new(300.0)},
			},
		})

		mermaidEdited := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Title:   "Checkout path",
			Mermaid: "flowchart LR\n  api[Checkout Service] orders@--> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99", Unit: "ms", WarnAbove: new(300.0)},
			},
		})
		diffMermaid := ComputeDiff(&before, mermaidEdited)
		require.Len(t, diffMermaid.WidgetsChanged, 1)
		assert.Equal(t, WidgetTypeDiagram, diffMermaid.WidgetsChanged[0].Type)

		bindingsEdited := diagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Title:   "Checkout path",
			Mermaid: "flowchart LR\n  api[API] orders@--> db[(DB)]\n",
			Bindings: []DiagramBinding{
				{Target: "api", Query: "checkout_p99", Unit: "ms", WarnAbove: new(250.0)},
				{Target: "orders", Query: "orders_rate", Unit: "req/s"},
			},
		})
		diffBindings := ComputeDiff(&before, bindingsEdited)
		require.Len(t, diffBindings.WidgetsChanged, 1)
		assert.Equal(t, WidgetTypeDiagram, diffBindings.WidgetsChanged[0].Type)
	})
}

func TestDiagramStrictJSONNullAndEmptyRejection(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"null mermaid", `{"type":"diagram","mermaid":null}`},
		{"null bindings", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":null}`},
		{"null binding element", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[null]}`},
		{"null binding target", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":null,"query":"q"}]}`},
		{"empty binding target", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"","query":"q"}]}`},
		{"null binding query", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","query":null}]}`},
		{"empty binding query", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","query":""}]}`},
		{"null binding formula", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","formula":null}]}`},
		{"empty binding formula", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","formula":"  "}]}`},
		{"null binding agg", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","query":"q","agg":null}]}`},
		{"empty binding agg", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","query":"q","agg":""}]}`},
		{"null binding agg_order", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","formula":"f","agg_order":null}]}`},
		{"empty binding agg_order", `{"type":"diagram","mermaid":"flowchart LR\n a --> b","bindings":[{"target":"a","formula":"f","agg_order":""}]}`},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var widget Widget
			err := json.Unmarshal([]byte(testCase.payload), &widget)
			require.Error(t, err)
		})
	}
}
