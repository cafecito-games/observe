// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
)

func TestValidateRejectsReservedReferenceNames(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "reserved query name",
			mutate: func(board *Dashboard) {
				board.Queries["rate"] = NamedQuery{Metric: "api.requests"}
			},
			expected: []expectedValidationError{
				{field: "queries.rate", contains: `"rate" is reserved for a future formula function`},
			},
		},
		{
			name: "reserved query name differing only in case",
			mutate: func(board *Dashboard) {
				board.Queries["Min"] = NamedQuery{Metric: "api.requests"}
			},
			expected: []expectedValidationError{
				{field: "queries.Min", contains: `"Min" is reserved for a future formula function`},
			},
		},
		{
			name: "reserved formula name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"max": "errors / total"}
			},
			expected: []expectedValidationError{
				{field: "formulas.max", contains: `"max" is reserved for a future formula function`},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateNamedFormulas(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "invalid formula name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error-rate": "errors / total"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error-rate", contains: "invalid formula name"},
			},
		},
		{
			name: "empty expression",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "   "}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "formula expression is empty"},
			},
		},
		{
			name: "unparseable expression",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / "}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "unexpected end of formula"},
			},
		},
		{
			name: "name declared as both query and formula",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"total": "errors / total"}
			},
			expected: []expectedValidationError{
				{field: "formulas.total", contains: `"total" is already declared as a query`},
			},
		},
		{
			name: "references an undeclared name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / requests"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: `references undeclared query or formula "requests"`},
			},
		},
		{
			name: "references a reserved name",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / sum"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: `"sum" is reserved for a future formula function`},
			},
		},
		{
			name: "constant division by zero",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "errors / 0"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "division by zero"},
			},
		},
		{
			name: "self reference",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"error_rate": "error_rate + 1"}
			},
			expected: []expectedValidationError{
				{field: "formulas.error_rate", contains: "formula reference cycle: error_rate -> error_rate"},
			},
		},
		{
			name: "mutual cycle",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{
					"first":  "second + 1",
					"second": "first + 1",
				}
			},
			expected: []expectedValidationError{
				{field: "formulas.first", contains: "formula reference cycle: first -> second -> first"},
			},
		},
		{
			name: "transitive cycle reached through another formula",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{
					"entry":  "second + total",
					"second": "third + 1",
					"third":  "second + 1",
				}
			},
			expected: []expectedValidationError{
				{field: "formulas.second", contains: "formula reference cycle: second -> third -> second"},
			},
		},
		{
			name: "formula depending on formula with unknown reference emits only root error",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{
					"alpha": "zeta + total",
					"zeta":  "missing + total",
				}
			},
			expected: []expectedValidationError{
				{field: "formulas.zeta", contains: `references undeclared query or formula "missing"`},
			},
		},
		{
			name: "diamond named formulas surface leaf step conflict",
			mutate: func(board *Dashboard) {
				board.Queries["slow"] = NamedQuery{Metric: "api.requests", Step: "5m"}
				board.Formulas = map[string]string{
					"shared": "errors / total",
					"left":   "shared * 100",
					"right":  "shared + slow",
					"final":  "left + right",
				}
			},
			expected: []expectedValidationError{
				{field: "formulas.final", contains: "resolve to different steps"},
				{field: "formulas.right", contains: "resolve to different steps"},
			},
		},
		{
			name: "operands resolve to different steps",
			mutate: func(board *Dashboard) {
				board.Queries["slow"] = NamedQuery{Metric: "api.requests", Step: "5m"}
				board.Formulas = map[string]string{"ratio": "total / slow"}
			},
			expected: []expectedValidationError{
				{field: "formulas.ratio", contains: "resolve to different steps"},
			},
		},
		{
			name: "operands resolve to different windows",
			mutate: func(board *Dashboard) {
				board.Queries["daily"] = NamedQuery{Metric: "api.requests", Range: "24h"}
				board.Formulas = map[string]string{"ratio": "total / daily"}
			},
			expected: []expectedValidationError{
				{field: "formulas.ratio", contains: "resolve to different windows"},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateWidgetReferencingNamedFormula(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{
		"error_rate":    "errors / total * 100",
		"error_rate_x2": "error_rate * 2",
	}
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "error_rate_x2",
		Agg:     "sum",
		Unit:    "%",
	})

	require.NoError(t, board.Validate())
}

func TestValidateWidgetFormulaMixesNamedFormulaAndQuery(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{"error_rate": "errors / total * 100"}
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "error_rate + total",
		Agg:     "sum",
		Unit:    "%",
	})

	require.NoError(t, board.Validate())
}

func TestValidateWidgetFormulaResolvesLeafQueriesThroughNamedFormula(t *testing.T) {
	board := validBaseDashboard()
	board.Queries["slow"] = NamedQuery{Metric: "api.requests", Step: "5m"}
	board.Formulas = map[string]string{"ratio": "total / 2"}
	widgetIndex := 1
	board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
		Type:    WidgetTypeStat,
		Title:   "Ratio",
		Formula: "ratio + slow",
		Agg:     "sum",
		Unit:    "req",
	})

	assertValidationErrors(t, board.Validate(), []expectedValidationError{
		{
			sectionID:   "overview",
			rowIndex:    new(0),
			widgetIndex: &widgetIndex,
			field:       "formula",
			contains:    "resolve to different steps",
		},
	})
}

func TestValidateFormulaSeriesMatching(t *testing.T) {
	widgetIndex := 1
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "identical group_by sets agree",
			mutate: func(board *Dashboard) {
				board.Queries["errors_by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}}
				board.Queries["total_by_service"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "errors_by_service / total_by_service",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
		{
			name: "group_by sets differing only in order agree",
			mutate: func(board *Dashboard) {
				board.Queries["left"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "env"}}
				board.Queries["right"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"env", "service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "left / right",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
		{
			name: "ungrouped operand broadcasts across a grouped one",
			mutate: func(board *Dashboard) {
				board.Queries["errors_by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "errors_by_service / total",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
		{
			name: "conflicting group_by sets are rejected",
			mutate: func(board *Dashboard) {
				board.Queries["by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}}
				board.Queries["by_env"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"env"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "by_service / by_env",
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: &widgetIndex,
					field:       "formula",
					contains:    "queries feeding formula group by different dimensions (by_service=[service], by_env=[env])",
				},
			},
		},
		{
			name: "top on a formula operand is rejected",
			mutate: func(board *Dashboard) {
				board.Queries["by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service"}, Top: 5}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "by_service / total",
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: &widgetIndex,
					field:       "formula",
					contains:    `query "by_service" sets top, which would rank series before the formula is applied; set top on the widget instead`,
				},
			},
		},
		{
			name: "group_by on a formula widget is rejected",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "errors / total",
					GroupBy: []string{"service"},
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{
					sectionID:   "overview",
					rowIndex:    new(0),
					widgetIndex: &widgetIndex,
					field:       "group_by",
					contains:    "group_by is not valid on a formula widget; group the queries the formula references",
				},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			if len(testCase.expected) == 0 {
				require.NoError(t, board.Validate())
				return
			}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateRejectsDuplicateGroupByDimensions(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(board *Dashboard)
		expected []expectedValidationError
	}{
		{
			name: "duplicate dimension on a named query",
			mutate: func(board *Dashboard) {
				board.Queries["by_service"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "service"}}
			},
			expected: []expectedValidationError{
				{field: "queries.by_service.group_by[1]", contains: `duplicate group_by dimension "service"`},
			},
		},
		{
			name: "duplicate dimension on a widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].GroupBy = []string{"env", "service", "env"}
			},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: new(0), field: "group_by[2]", contains: `duplicate group_by dimension "env"`},
			},
		},
		{
			// A repeated dimension resolves to the same label set, so it must
			// not also be reported as a grouping conflict against an operand
			// that groups by that same dimension once.
			name: "duplicate dimension is not also a grouping conflict",
			mutate: func(board *Dashboard) {
				board.Queries["left"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "service"}}
				board.Queries["right"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "left / right",
					Agg:     "sum",
					Unit:    "%",
				})
			},
			expected: []expectedValidationError{
				{field: "queries.left.group_by[1]", contains: `duplicate group_by dimension "service"`},
			},
		},
		{
			name: "distinct dimensions in a different order still agree",
			mutate: func(board *Dashboard) {
				board.Queries["left"] = NamedQuery{Metric: "api.errors", GroupBy: []string{"service", "env"}}
				board.Queries["right"] = NamedQuery{Metric: "api.requests", GroupBy: []string{"env", "service"}}
				board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, Widget{
					Type:    WidgetTypeTimeseries,
					Formula: "left / right",
					Agg:     "sum",
					Unit:    "%",
				})
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			testCase.mutate(&board)
			if len(testCase.expected) == 0 {
				require.NoError(t, board.Validate())
				return
			}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestValidateAggOrder(t *testing.T) {
	widgetIndex := 1
	tests := []struct {
		name     string
		widget   Widget
		expected []expectedValidationError
	}{
		{
			name:   "before on a formula stat",
			widget: Widget{Type: WidgetTypeStat, Formula: "errors / total", Agg: "sum", AggOrder: AggOrderBefore, Unit: "%"},
		},
		{
			name:   "after on a formula meter",
			widget: Widget{Type: WidgetTypeMeter, Formula: "errors / total", Agg: "avg", AggOrder: AggOrderAfter, Of: new(1.0), Unit: "%"},
		},
		{
			name:   "unsupported value",
			widget: Widget{Type: WidgetTypeStat, Formula: "errors / total", Agg: "sum", AggOrder: "sideways", Unit: "%"},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: &widgetIndex, field: "agg_order", contains: `unsupported agg_order "sideways"`},
			},
		},
		{
			name:   "set without a formula",
			widget: Widget{Type: WidgetTypeStat, Query: "total", Agg: "sum", AggOrder: AggOrderBefore, Unit: "req"},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: &widgetIndex, field: "agg_order", contains: "agg_order only applies to a widget with a formula"},
			},
		},
		{
			name:   "set on a widget that plots every bucket",
			widget: Widget{Type: WidgetTypeTimeseries, Formula: "errors / total", Agg: "sum", AggOrder: AggOrderBefore, Unit: "%"},
			expected: []expectedValidationError{
				{sectionID: "overview", rowIndex: new(0), widgetIndex: &widgetIndex, field: "agg_order", contains: "agg_order only applies to stat and meter widgets"},
			},
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			board := validBaseDashboard()
			board.Sections[0].Rows[0].Widgets = append(board.Sections[0].Rows[0].Widgets, testCase.widget)
			if len(testCase.expected) == 0 {
				require.NoError(t, board.Validate())
				return
			}
			assertValidationErrors(t, board.Validate(), testCase.expected)
		})
	}
}

func TestEffectiveAggOrderDefaultsToBefore(t *testing.T) {
	assert.Equal(t, AggOrderBefore, Widget{}.EffectiveAggOrder())
	assert.Equal(t, AggOrderBefore, Widget{AggOrder: AggOrderBefore}.EffectiveAggOrder())
	assert.Equal(t, AggOrderAfter, Widget{AggOrder: AggOrderAfter}.EffectiveAggOrder())
}

func TestValidateFormulaEquivalentDurationsPass(t *testing.T) {
	board := validBaseDashboard()
	qErrors := board.Queries["errors"]
	qErrors.Step = "60s"
	qErrors.Range = "60m"
	board.Queries["errors"] = qErrors

	qTotal := board.Queries["total"]
	qTotal.Step = "1m"
	qTotal.Range = "1h"
	board.Queries["total"] = qTotal

	board.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:    WidgetTypeStat,
		Title:   "Error rate",
		Formula: "errors / total * 100",
	}

	require.NoError(t, board.Validate())
}

func TestValidateFormulaInheritsWidgetStepToMatchExplicitQueryStep(t *testing.T) {
	board := validBaseDashboard()
	qErrors := board.Queries["errors"]
	qErrors.Step = "1m"
	board.Queries["errors"] = qErrors

	board.Sections[0].Rows[0].Widgets[0] = Widget{
		Type:    WidgetTypeTimeseries,
		Title:   "Error rate",
		Formula: "errors / total * 100",
		Step:    "1m",
	}

	require.NoError(t, board.Validate())
}

func TestAcceptedQueryNamesParseAsSingleFormulaIdentifier(t *testing.T) {
	accepted := []string{
		"errors",
		"checkout_latency",
		"_internal_1",
		"Total2",
		"a",
	}
	for _, name := range accepted {
		require.True(t, IsValidQueryName(name), "expected %q to be a valid query name", name)
		parsed, err := formula.Parse(name)
		require.NoError(t, err)
		ref, ok := parsed.(*formula.QueryRefExpr)
		require.True(t, ok, "expected %q to parse as a single QueryRefExpr", name)
		assert.Equal(t, name, ref.Name)
		assert.Equal(t, []string{name}, formula.QueryRefs(parsed))
	}

	rejected := []string{
		"",
		"error-count",
		"1total",
		"has space",
		"a+b",
		"$service",
	}
	for _, name := range rejected {
		assert.False(t, IsValidQueryName(name), "expected %q to be rejected as a query name", name)
	}
}

func TestValidateWidgetQueryNamingAFormulaPointsAtTheRightField(t *testing.T) {
	board := validBaseDashboard()
	board.Formulas = map[string]string{"error_rate": "errors / total * 100"}
	board.Sections[0].Rows[0].Widgets[0].Query = "error_rate"

	assertValidationErrors(t, board.Validate(), []expectedValidationError{
		{
			sectionID:   "overview",
			rowIndex:    new(0),
			widgetIndex: new(0),
			field:       "query",
			contains:    `"error_rate" is a formula, not a query; reference it with formula: instead of query:`,
		},
	})
}
