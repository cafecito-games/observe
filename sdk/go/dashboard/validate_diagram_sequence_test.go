// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sequenceDiagramBaseBoard(widget Widget) Dashboard {
	return Dashboard{
		Version:   LatestVersion,
		Dashboard: "checkout-sequence",
		Title:     "Checkout request sequence",
		Project:   "checkout-api",
		Variables: []Variable{
			{Name: "env", Values: []string{"prod", "staging"}, Default: "prod"},
		},
		Queries: map[string]NamedQuery{
			"checkout_error_rate": {
				Metric: "checkout.error_rate",
				Agg:    "avg",
				Where:  map[string]string{"env": "$env"},
			},
			"orders_lookup_p95": {
				Metric: "orders.lookup.latency",
				Agg:    "p95",
				Where:  map[string]string{"env": "$env"},
			},
			"checkout_errors": {
				Metric: "checkout.errors",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
			"checkout_total": {
				Metric: "checkout.requests",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
			"checkout_logs": {
				Source: QuerySourceLogs,
				Levels: []string{"error"},
			},
		},
		Formulas: map[string]string{
			"error_ratio": "checkout_errors / checkout_total",
			"error_pct":   "checkout_errors / checkout_total * 100",
		},
		Sections: []Section{
			{
				ID:    "sequence",
				Title: "Request sequence",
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

func TestSequenceDiagramWidgetValidCases(t *testing.T) {
	t.Run("static sequence diagram without bindings", func(t *testing.T) {
		board := sequenceDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Checkout sequence",
			Mermaid: "sequenceDiagram\n" +
				"  participant API as Checkout\n" +
				"  participant DB as Orders\n" +
				"  API->>DB: Fetch order\n" +
				"  DB-->>API: Result\n",
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("bound checkout sequence on participant and annotated message", func(t *testing.T) {
		warnError := 1.0
		criticalError := 5.0
		warnLatency := 200.0
		criticalLatency := 500.0
		board := sequenceDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Checkout request sequence",
			Mermaid: "sequenceDiagram\n" +
				"  participant API as Checkout\n" +
				"  participant DB as Orders\n" +
				"  %% observe-id: lookup\n" +
				"  API->>DB: Fetch order\n" +
				"  DB-->>API: Result\n",
			Bindings: []DiagramBinding{
				{
					Target:        "API",
					Query:         "checkout_error_rate",
					Unit:          "%",
					WarnAbove:     &warnError,
					CriticalAbove: &criticalError,
				},
				{
					Target:        "lookup",
					Query:         "orders_lookup_p95",
					Unit:          "ms",
					WarnAbove:     &warnLatency,
					CriticalAbove: &criticalLatency,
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
		assert.Contains(t, decoded.Sections[0].Rows[0].Widgets[0].Mermaid, "%% observe-id: lookup")
	})

	t.Run("duplicate unannotated call before annotated call keeps lookup uniquely bound", func(t *testing.T) {
		board := sequenceDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Checkout duplicate call",
			Mermaid: "sequenceDiagram\n" +
				"  participant API as Checkout Service\n" +
				"  participant DB as Orders\n" +
				"  API->>DB: Fetch order\n" +
				"  %% observe-id: lookup\n" +
				"  API->>DB: Fetch order\n" +
				"  DB-->>API: Result\n",
			Bindings: []DiagramBinding{
				{Target: "API", Query: "checkout_error_rate", Unit: "%"},
				{Target: "lookup", Query: "orders_lookup_p95", Unit: "ms"},
			},
		})
		require.NoError(t, board.Validate())
	})

	t.Run("multiple bindings on participant and message with formula agg and agg_order", func(t *testing.T) {
		warnAbove := 1.0
		criticalAbove := 5.0
		board := sequenceDiagramBaseBoard(Widget{
			Type:  WidgetTypeDiagram,
			Title: "Multi-bound sequence",
			Mermaid: "sequenceDiagram\n" +
				"  participant API as Checkout\n" +
				"  database DB as Orders\n" +
				"  %% observe-id: lookup\n" +
				"  API->>DB: Fetch order\n",
			Bindings: []DiagramBinding{
				{
					Target:        "API",
					Label:         "Err %",
					Formula:       "error_pct",
					Agg:           "sum",
					AggOrder:      AggOrderBefore,
					Unit:          "%",
					WarnAbove:     &warnAbove,
					CriticalAbove: &criticalAbove,
				},
				{
					Target:   "API",
					Label:    "Success %",
					Formula:  "(checkout_total - checkout_errors) / checkout_total * 100",
					Agg:      "avg",
					AggOrder: AggOrderAfter,
					Unit:     "%",
				},
				{
					Target: "API",
					Label:  "Errors",
					Query:  "checkout_logs",
				},
				{
					Target: "lookup",
					Label:  "p95",
					Query:  "orders_lookup_p95",
					Agg:    "p95",
					Unit:   "ms",
				},
				{
					Target: "lookup",
					Label:  "p99",
					Query:  "orders_lookup_p95",
					Agg:    "p99",
					Unit:   "ms",
				},
			},
		})
		require.NoError(t, board.Validate())
		assert.Empty(t, board.Lint())
	})

	t.Run("complex sequence with all 8 participant kinds box create destroy self-message activations fragments rect notes autonumber", func(t *testing.T) {
		source := strings.Join([]string{
			"sequenceDiagram",
			"  title Checkout Full Flow",
			"  accTitle: Checkout Full Flow",
			"  accDescr: End to end checkout sequence",
			"  autonumber 10 5",
			"  box rgba(200,220,255,0.2) Edge",
			"    actor User as Shopper",
			"    participant API as Gateway",
			"  end",
			"  boundary EdgeProxy",
			"  control Orchestrator",
			"  entity OrderEntity",
			"  database DB as Orders",
			"  collections Shards",
			"  queue Events",
			"  create participant Worker as AsyncWorker",
			"  User->>+API: Submit order",
			"  API->>API: Validate token",
			"  %% observe-id: lookup.orders",
			"  API->>+DB: Fetch order",
			"  alt cache hit",
			"    DB-->>-API: Cached row",
			"  else cache miss",
			"    par fanout",
			"      API()->>()Shards: Read shard",
			"    and publish",
			"      API->>Events: Publish audit",
			"    end",
			"  end",
			"  critical charge card",
			"    API->>Worker: Charge",
			"  option timeout",
			"    Worker--xAPI: Charge timeout",
			"  end",
			"  opt retry budget",
			"    loop 3 times",
			"      break circuit open",
			"        rect rgb(240,240,240)",
			"          Note left of API: Idempotency check",
			"          Note right of DB: Replica read",
			"          Note over API,DB: Retry window",
			"          activate Worker",
			"          deactivate Worker",
			"        end",
			"      end",
			"    end",
			"  end",
			"  API-->>-User: Confirmation",
			"  destroy Worker",
			"  autonumber off",
		}, "\n") + "\n"

		board := sequenceDiagramBaseBoard(Widget{
			Type:    WidgetTypeDiagram,
			Title:   "Full sequence coverage",
			Mermaid: source,
			Bindings: []DiagramBinding{
				{Target: "API", Query: "checkout_error_rate", Unit: "%"},
				{Target: "lookup.orders", Query: "orders_lookup_p95", Unit: "ms"},
				{Target: "Worker", Query: "checkout_logs"},
			},
		})
		require.NoError(t, board.Validate())
	})

	t.Run("committed golden JSON fixtures validate cleanly", func(t *testing.T) {
		for _, fixtureName := range []string{
			"valid_diagram_sequence_static.golden.json",
			"valid_diagram_sequence_bound.golden.json",
		} {
			raw, err := os.ReadFile(filepath.Join("testdata", fixtureName))
			require.NoError(t, err)
			var board Dashboard
			require.NoError(t, json.Unmarshal(raw, &board))
			require.NoError(t, board.Validate(), fixtureName)
			assert.Empty(t, board.Lint(), fixtureName)
		}
	})
}

func TestSequenceDiagramWidgetInvalidCases(t *testing.T) {
	t.Run("observe-id syntax and placement violations fail closed", func(t *testing.T) {
		invalidSources := []struct {
			name   string
			source string
		}{
			{
				name: "duplicate observe-id",
				source: "sequenceDiagram\n" +
					"  %% observe-id: lookup\n" +
					"  API->>DB: First\n" +
					"  %% observe-id: lookup\n" +
					"  API->>DB: Second\n",
			},
			{
				name: "observe-id colliding with participant ID",
				source: "sequenceDiagram\n" +
					"  participant API as Checkout\n" +
					"  participant DB as Orders\n" +
					"  %% observe-id: API\n" +
					"  API->>DB: Fetch order\n",
			},
			{
				name: "dangling observe-id at EOF",
				source: "sequenceDiagram\n" +
					"  API->>DB: Fetch order\n" +
					"  %% observe-id: trailing\n",
			},
			{
				name: "misplaced observe-id before note",
				source: "sequenceDiagram\n" +
					"  %% observe-id: bad_note\n" +
					"  Note over API,DB: Cannot annotate note\n",
			},
			{
				name: "misplaced observe-id before fragment",
				source: "sequenceDiagram\n" +
					"  %% observe-id: bad_alt\n" +
					"  alt ok\n" +
					"    API->>DB: Fetch\n" +
					"  end\n",
			},
			{
				name: "misplaced observe-id before participant",
				source: "sequenceDiagram\n" +
					"  %% observe-id: bad_participant\n" +
					"  participant API\n",
			},
			{
				name: "consecutive observe-id comments",
				source: "sequenceDiagram\n" +
					"  %% observe-id: first\n" +
					"  %% observe-id: second\n" +
					"  API->>DB: Fetch\n",
			},
			{
				name: "malformed observe-id starting with digit",
				source: "sequenceDiagram\n" +
					"  %% observe-id: 123bad\n" +
					"  API->>DB: Fetch\n",
			},
			{
				name: "malformed empty observe-id",
				source: "sequenceDiagram\n" +
					"  %% observe-id:   \n" +
					"  API->>DB: Fetch\n",
			},
		}
		for _, testCase := range invalidSources {
			t.Run(testCase.name, func(t *testing.T) {
				board := sequenceDiagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: testCase.source,
				})
				assertValidationHasField(t, board.Validate(), "mermaid", "")
			})
		}
	})

	t.Run("binding targeting unknown ID alias unannotated message box or note fails closed", func(t *testing.T) {
		source := strings.Join([]string{
			"sequenceDiagram",
			"  box Edge Services",
			"    participant API as Checkout",
			"  end",
			"  participant DB as Orders",
			"  %% observe-id: lookup",
			"  API->>DB: Fetch order",
			"  DB-->>API: Result",
			"  Note over API,DB: Retry note",
		}, "\n") + "\n"

		invalidTargets := []struct {
			name   string
			target string
		}{
			{name: "unknown ID", target: "ghost"},
			{name: "participant alias instead of ID", target: "Checkout"},
			{name: "unannotated message text", target: "Result"},
			{name: "box label", target: "Edge Services"},
			{name: "note text", target: "Retry note"},
		}
		for _, testCase := range invalidTargets {
			t.Run(testCase.name, func(t *testing.T) {
				board := sequenceDiagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: source,
					Bindings: []DiagramBinding{
						{Target: testCase.target, Query: "orders_lookup_p95"},
					},
				})
				assertValidationHasField(t, board.Validate(), "bindings[0].target", "does not match")
			})
		}
	})

	t.Run("disallowed actor menu statements directives frontmatter HTML URLs and unclosed blocks fail closed", func(t *testing.T) {
		invalidSources := []struct {
			name   string
			source string
		}{
			{
				name:   "link actor menu",
				source: "sequenceDiagram\n  participant API\n  link API: Docs @ https://example.com\n",
			},
			{
				name:   "links actor menu",
				source: "sequenceDiagram\n  participant API\n  links API: {\"Docs\": \"https://example.com\"}\n",
			},
			{
				name:   "properties actor menu",
				source: "sequenceDiagram\n  participant API\n  properties API: {\"tier\": \"critical\"}\n",
			},
			{
				name:   "details actor menu",
				source: "sequenceDiagram\n  participant API\n  details API: {\"owner\": \"checkout\"}\n",
			},
			{
				name:   "init directive",
				source: "%%{init: {'theme': 'dark'}}%%\nsequenceDiagram\n  API->>DB: Fetch\n",
			},
			{
				name:   "yaml frontmatter",
				source: "---\ntitle: Unsafe\n---\nsequenceDiagram\n  API->>DB: Fetch\n",
			},
			{
				name:   "raw html script",
				source: "sequenceDiagram\n  API->>DB: <script>alert(1)</script>\n",
			},
			{
				name:   "external url",
				source: "sequenceDiagram\n  API->>DB: https://example.com/payload\n",
			},
			{
				name:   "unclosed alt block",
				source: "sequenceDiagram\n  alt ok\n    API->>DB: Fetch\n",
			},
			{
				name:   "unclosed box block",
				source: "sequenceDiagram\n  box Edge\n    participant API\n",
			},
			{
				name:   "unclosed rect block",
				source: "sequenceDiagram\n  rect rgb(240,240,240)\n    API->>DB: Fetch\n",
			},
			{
				name:   "oversized diagram source",
				source: "sequenceDiagram\n  API->>DB: " + strings.Repeat("x", 70_000) + "\n",
			},
		}
		for _, testCase := range invalidSources {
			t.Run(testCase.name, func(t *testing.T) {
				board := sequenceDiagramBaseBoard(Widget{
					Type:    WidgetTypeDiagram,
					Mermaid: testCase.source,
				})
				assertValidationHasField(t, board.Validate(), "mermaid", "")
			})
		}
	})

	t.Run("invalid thresholds on sequence binding fail closed", func(t *testing.T) {
		warnAbove := 500.0
		criticalAbove := 200.0
		nanValue := math.NaN()
		board := sequenceDiagramBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "sequenceDiagram\n" +
				"  %% observe-id: lookup\n" +
				"  API->>DB: Fetch\n",
			Bindings: []DiagramBinding{
				{
					Target:        "lookup",
					Query:         "orders_lookup_p95",
					WarnAbove:     &warnAbove,
					CriticalAbove: &criticalAbove,
				},
				{
					Target:    "API",
					Query:     "checkout_error_rate",
					WarnBelow: &nanValue,
				},
			},
		})
		err := board.Validate()
		assertValidationHasField(t, err, "bindings[0]", "critical_above")
		assertValidationHasField(t, err, "bindings[1].warn_below", "finite")
	})

	t.Run("lint warns on dimensionless division formula in sequence binding", func(t *testing.T) {
		board := sequenceDiagramBaseBoard(Widget{
			Type: WidgetTypeDiagram,
			Mermaid: "sequenceDiagram\n" +
				"  participant API\n" +
				"  API->>DB: Fetch\n",
			Bindings: []DiagramBinding{
				{
					Target:  "API",
					Formula: "error_ratio",
				},
			},
		})
		require.NoError(t, board.Validate())
		warnings := board.Lint()
		require.NotEmpty(t, warnings)
		assert.Contains(t, warnings[0].Field, "bindings[0].unit")
	})
}
