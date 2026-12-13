// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validFunnelDashboard() Dashboard {
	return Dashboard{
		Version:   1,
		Dashboard: "checkout-conversion",
		Title:     "Checkout conversion",
		Project:   "checkout-api",
		Variables: []Variable{
			{Name: "env", Values: []string{"prod", "staging"}, Default: "prod"},
		},
		Queries: map[string]NamedQuery{
			"checkout_cart": {
				Metric: "checkout.stage.cart",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
			"checkout_shipping": {
				Metric: "checkout.stage.shipping",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
			"checkout_paid": {
				Metric: "checkout.stage.paid",
				Agg:    "sum",
				Where:  map[string]string{"env": "$env"},
			},
		},
		Sections: []Section{
			{
				ID:    "conversion",
				Title: "Checkout conversion",
				Rows: []Row{
					{
						Height: RowHeightMedium,
						Widgets: []Widget{
							{
								Type:         WidgetTypeFunnel,
								Title:        "Checkout funnel",
								Unit:         "users",
								FunnelLayout: FunnelLayoutVertical,
								Steps: []FunnelStep{
									{ID: "cart", Label: "Cart viewed", Query: "checkout_cart"},
									{ID: "shipping", Label: "Shipping entered", Query: "checkout_shipping"},
									{ID: "paid", Label: "Payment succeeded", Query: "checkout_paid"},
								},
							},
						},
					},
				},
			},
		},
	}
}

func TestFunnelSchemaHelpersAndJSONStrictness(t *testing.T) {
	t.Parallel()

	assert.True(t, IsValidFunnelLayout(FunnelLayoutVertical))
	assert.True(t, IsValidFunnelLayout(FunnelLayoutHorizontal))
	assert.False(t, IsValidFunnelLayout(""))
	assert.False(t, IsValidFunnelLayout("diagonal"))

	assert.Equal(t, DefaultFunnelLayout, (Widget{}).EffectiveFunnelLayout())
	assert.Equal(t, FunnelLayoutHorizontal, (Widget{FunnelLayout: FunnelLayoutHorizontal}).EffectiveFunnelLayout())

	assert.True(t, IsValidFunnelStepID("cart"))
	assert.True(t, IsValidFunnelStepID("Stage_01-beta"))
	assert.False(t, IsValidFunnelStepID(""))
	assert.False(t, IsValidFunnelStepID("-leading-dash"))
	assert.False(t, IsValidFunnelStepID("_leading_underscore"))
	assert.False(t, IsValidFunnelStepID("has space"))

	var layout FunnelLayout
	require.NoError(t, json.Unmarshal([]byte(`"horizontal"`), &layout))
	assert.Equal(t, FunnelLayoutHorizontal, layout)

	require.ErrorContains(t, json.Unmarshal([]byte(`null`), &layout), "funnel_layout")
	require.ErrorContains(t, json.Unmarshal([]byte(`""`), &layout), "funnel_layout")
	require.ErrorContains(t, layout.UnmarshalText(nil), "funnel_layout")

	var widget Widget
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"funnel","steps":null}`), &widget), "steps must be an array, not null")
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"funnel","funnel_layout":null}`), &widget), "funnel_layout")
	require.ErrorContains(t, json.Unmarshal([]byte(`{"type":"funnel","funnel_layout":""}`), &widget), "funnel_layout")

	var step FunnelStep
	require.ErrorContains(t, json.Unmarshal([]byte(`null`), &step), "funnel step must be an object, not null")
	require.ErrorContains(t, json.Unmarshal([]byte(`{"label":null,"query":"cart"}`), &step), "funnel step label")
	for _, field := range []string{"id", "query", "formula", "agg"} {
		require.ErrorContains(
			t,
			json.Unmarshal(fmt.Appendf(nil, `{"label":"Cart",%q:null}`, field), &step),
			"funnel step "+field,
		)
		require.ErrorContains(
			t,
			json.Unmarshal(fmt.Appendf(nil, `{"label":"Cart",%q:"   "}`, field), &step),
			"funnel step "+field,
		)
	}
	require.Error(t, json.Unmarshal([]byte(`{"label":"Cart","query":"cart","unknown":1}`), &step))
}

func TestFunnelValidationValidVariants(t *testing.T) {
	t.Parallel()

	t.Run("basic metric funnel with explicit ids and vertical layout", func(t *testing.T) {
		board := validFunnelDashboard()
		require.NoError(t, board.Validate())

		encoded, err := json.Marshal(board)
		require.NoError(t, err)
		var decoded Dashboard
		require.NoError(t, json.Unmarshal(encoded, &decoded))
		assert.Equal(t, board, decoded)
	})

	t.Run("horizontal layout with omitted ids inheriting query and named formula names", func(t *testing.T) {
		board := validFunnelDashboard()
		board.Formulas = map[string]string{
			"paid_plus_shipping": "checkout_paid + checkout_shipping",
		}
		board.Sections[0].Rows[0].Widgets[0].FunnelLayout = FunnelLayoutHorizontal
		board.Sections[0].Rows[0].Widgets[0].Steps = []FunnelStep{
			{Label: "Cart viewed", Query: "checkout_cart"},
			{Label: "Combined completion", Formula: "paid_plus_shipping"},
		}
		require.NoError(t, board.Validate())
	})

	t.Run("mixed log and metric stages with inline formula and explicit id", func(t *testing.T) {
		board := validFunnelDashboard()
		board.Queries["cart_logs"] = NamedQuery{
			Source: QuerySourceLogs,
			Search: "event:cart_viewed",
		}
		board.Queries["paid_no_agg"] = NamedQuery{
			Metric: "checkout.stage.paid",
		}
		board.Queries["bonus_paid"] = NamedQuery{
			Metric: "checkout.stage.bonus_paid",
			Agg:    "count",
		}
		board.Sections[0].Rows[0].Widgets[0].Agg = "sum"
		board.Sections[0].Rows[0].Widgets[0].Where = map[string]string{"region": "us-east", "env": "$env"}
		board.Sections[0].Rows[0].Widgets[0].Step = "5m"
		board.Sections[0].Rows[0].Widgets[0].Range = "6h"
		board.Sections[0].Rows[0].Widgets[0].FunnelLayout = ""
		board.Sections[0].Rows[0].Widgets[0].Steps = []FunnelStep{
			{Label: "Cart log", Query: "cart_logs"},
			{ID: "paid", Label: "Paid metric", Query: "paid_no_agg"},
			{ID: "total_paid", Label: "Total paid", Formula: "paid_no_agg + bonus_paid", Agg: "sum"},
		}
		require.NoError(t, board.Validate())
	})

	t.Run("step level additive agg overrides non-additive query default on direct query step", func(t *testing.T) {
		board := validFunnelDashboard()
		board.Queries["checkout_cart"] = NamedQuery{Metric: "checkout.stage.cart", Agg: "avg"}
		board.Sections[0].Rows[0].Widgets[0].Steps[0].Agg = "sum"
		require.NoError(t, board.Validate())
	})

	t.Run("purely log-backed funnel without agg", func(t *testing.T) {
		board := validFunnelDashboard()
		board.Queries = map[string]NamedQuery{
			"log_cart": {Source: QuerySourceLogs, Search: "cart"},
			"log_paid": {Source: QuerySourceLogs, Search: "paid"},
		}
		board.Sections[0].Rows[0].Widgets[0].Steps = []FunnelStep{
			{Label: "Cart", Query: "log_cart"},
			{Label: "Paid", Query: "log_paid"},
		}
		require.NoError(t, board.Validate())
	})

	t.Run("legacy dashboards omitting steps and funnel_layout remain valid", func(t *testing.T) {
		board := Dashboard{
			Version:   1,
			Dashboard: "legacy-board",
			Title:     "Legacy",
			Sections: []Section{
				{
					ID:    "main",
					Title: "Main",
					Rows: []Row{
						{
							Height: RowHeightCompact,
							Widgets: []Widget{
								{Type: WidgetTypeStat, Metric: "http.requests", Agg: "sum"},
							},
						},
					},
				},
			},
		}
		require.NoError(t, board.Validate())
	})
}

func TestFunnelValidationRejections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		mutate        func(*Dashboard)
		expectedField string
		expectedMsg   string
	}{
		{
			name: "missing steps",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps = nil
			},
			expectedField: "steps",
			expectedMsg:   "at least 2 steps",
		},
		{
			name: "single step",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps = board.Sections[0].Rows[0].Widgets[0].Steps[:1]
			},
			expectedField: "steps",
			expectedMsg:   "at least 2 steps",
		},
		{
			name: "more than 20 steps",
			mutate: func(board *Dashboard) {
				steps := make([]FunnelStep, MaxFunnelSteps+1)
				for index := range steps {
					steps[index] = FunnelStep{
						ID:    fmt.Sprintf("step_%d", index),
						Label: fmt.Sprintf("Step %d", index),
						Query: "checkout_cart",
					}
				}
				board.Sections[0].Rows[0].Widgets[0].Steps = steps
			},
			expectedField: "steps",
			expectedMsg:   "exceeds maximum of 20 steps",
		},
		{
			name: "blank step label",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[1].Label = "   "
			},
			expectedField: "steps[1].label",
			expectedMsg:   "label is required",
		},
		{
			name: "step sets neither query nor formula",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[0].Query = ""
			},
			expectedField: "steps[0].query",
			expectedMsg:   "must specify either query or formula",
		},
		{
			name: "step sets both query and formula",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[0].Formula = "checkout_cart + checkout_paid"
			},
			expectedField: "steps[0].query",
			expectedMsg:   "cannot specify both query and formula",
		},
		{
			name: "invalid explicit step id",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[0].ID = "-bad!"
			},
			expectedField: "steps[0].id",
			expectedMsg:   "invalid funnel step id",
		},
		{
			name: "inline formula missing id",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[1] = FunnelStep{
					Label:   "Combined",
					Formula: "checkout_cart + checkout_shipping",
				}
			},
			expectedField: "steps[1].id",
			expectedMsg:   "funnel step id is required when using an inline formula",
		},
		{
			name: "duplicate explicit step id",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[2].ID = "cart"
			},
			expectedField: "steps[2].id",
			expectedMsg:   `duplicate funnel step id "cart"`,
		},
		{
			name: "duplicate implicit query step id",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps = []FunnelStep{
					{Label: "First", Query: "checkout_cart"},
					{Label: "Second", Query: "checkout_cart"},
				}
			},
			expectedField: "steps[1].id",
			expectedMsg:   `duplicate funnel step id "checkout_cart"`,
		},
		{
			name: "explicit id collides with implicit query id",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps = []FunnelStep{
					{Label: "Cart", Query: "checkout_cart"},
					{ID: "checkout_cart", Label: "Paid", Query: "checkout_paid"},
				}
			},
			expectedField: "steps[1].id",
			expectedMsg:   `duplicate funnel step id "checkout_cart"`,
		},
		{
			name: "undeclared step query",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[0].Query = "missing_query"
			},
			expectedField: "steps[0].query",
			expectedMsg:   `references undeclared query "missing_query"`,
		},
		{
			name: "step query references declared formula",
			mutate: func(board *Dashboard) {
				board.Formulas = map[string]string{"paid_combo": "checkout_paid + checkout_shipping"}
				board.Sections[0].Rows[0].Widgets[0].Steps[2].Query = "paid_combo"
			},
			expectedField: "steps[2].query",
			expectedMsg:   `reference it with formula: instead of query:`,
		},
		{
			name: "widget level non-additive agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Agg = "avg"
			},
			expectedField: "agg",
			expectedMsg:   "only sum, count, and rate are additive",
		},
		{
			name: "widget level percentile agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Agg = "p95"
			},
			expectedField: "agg",
			expectedMsg:   "only sum, count, and rate are additive",
		},
		{
			name: "step level non-additive agg",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Steps[0].Agg = "p99"
			},
			expectedField: "steps[0].agg",
			expectedMsg:   "only sum, count, and rate are additive",
		},
		{
			name: "query step missing additive agg",
			mutate: func(board *Dashboard) {
				board.Queries["checkout_cart"] = NamedQuery{Metric: "checkout.stage.cart"}
			},
			expectedField: "steps[0].agg",
			expectedMsg:   "funnel step requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "query step non-additive query agg without override",
			mutate: func(board *Dashboard) {
				board.Queries["checkout_cart"] = NamedQuery{Metric: "checkout.stage.cart", Agg: "avg"}
			},
			expectedField: "steps[0].query",
			expectedMsg:   "only sum, count, and rate are additive",
		},
		{
			name: "query step with group_by",
			mutate: func(board *Dashboard) {
				query := board.Queries["checkout_cart"]
				query.GroupBy = []string{"region"}
				board.Queries["checkout_cart"] = query
			},
			expectedField: "steps[0].query",
			expectedMsg:   "must not set group_by",
		},
		{
			name: "query step with top",
			mutate: func(board *Dashboard) {
				query := board.Queries["checkout_cart"]
				query.Top = 5
				board.Queries["checkout_cart"] = query
			},
			expectedField: "steps[0].query",
			expectedMsg:   "must not set top",
		},
		{
			name: "formula step with grouped leaf",
			mutate: func(board *Dashboard) {
				board.Queries["grouped_paid"] = NamedQuery{Metric: "checkout.stage.paid", Agg: "sum", GroupBy: []string{"region"}}
				board.Sections[0].Rows[0].Widgets[0].Steps[2] = FunnelStep{
					ID:      "paid_formula",
					Label:   "Paid",
					Formula: "grouped_paid + checkout_paid",
				}
			},
			expectedField: "steps[2].formula",
			expectedMsg:   "grouped query",
		},
		{
			name: "formula step with non-additive leaf",
			mutate: func(board *Dashboard) {
				board.Queries["avg_paid"] = NamedQuery{Metric: "checkout.stage.paid", Agg: "avg"}
				board.Sections[0].Rows[0].Widgets[0].Steps[2] = FunnelStep{
					ID:      "paid_formula",
					Label:   "Paid",
					Formula: "avg_paid + checkout_paid",
					Agg:     "sum",
				}
			},
			expectedField: "steps[2].formula",
			expectedMsg:   "non-additive aggregation",
		},
		{
			name: "formula step with metric leaves missing agg",
			mutate: func(board *Dashboard) {
				board.Queries["no_agg_a"] = NamedQuery{Metric: "checkout.a"}
				board.Queries["no_agg_b"] = NamedQuery{Metric: "checkout.b"}
				board.Sections[0].Rows[0].Widgets[0].Steps[2] = FunnelStep{
					ID:      "paid_formula",
					Label:   "Paid",
					Formula: "no_agg_a + no_agg_b",
				}
			},
			expectedField: "steps[2].agg",
			expectedMsg:   "funnel step requires an additive aggregation (sum, count, or rate)",
		},
		{
			name: "formula step with conflicting additive leaf aggs",
			mutate: func(board *Dashboard) {
				board.Queries["sum_q"] = NamedQuery{Metric: "checkout.a", Agg: "sum"}
				board.Queries["rate_q"] = NamedQuery{Metric: "checkout.b", Agg: "rate"}
				board.Sections[0].Rows[0].Widgets[0].Steps[2] = FunnelStep{
					ID:      "paid_formula",
					Label:   "Paid",
					Formula: "sum_q + rate_q",
				}
			},
			expectedField: "steps[2].formula",
			expectedMsg:   "conflicting aggregations",
		},
		{
			name: "mismatched stage windows across steps",
			mutate: func(board *Dashboard) {
				query := board.Queries["checkout_paid"]
				query.Range = "24h"
				board.Queries["checkout_paid"] = query
			},
			expectedField: "steps",
			expectedMsg:   "different time windows",
		},
		{
			name: "mismatched stage bucket steps across steps",
			mutate: func(board *Dashboard) {
				query := board.Queries["checkout_paid"]
				query.Step = "5m"
				board.Queries["checkout_paid"] = query
			},
			expectedField: "steps",
			expectedMsg:   "different bucket steps",
		},
		{
			name: "invalid funnel_layout",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].FunnelLayout = "diagonal"
			},
			expectedField: "funnel_layout",
			expectedMsg:   "unsupported funnel_layout",
		},
		{
			name: "steps on non-funnel widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:   WidgetTypeStat,
					Metric: "http.requests",
					Agg:    "sum",
					Steps:  []FunnelStep{{Label: "Cart", Query: "checkout_cart"}},
				}
			},
			expectedField: "steps",
			expectedMsg:   "steps is only supported on funnel widgets",
		},
		{
			name: "funnel_layout on non-funnel widget",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0] = Widget{
					Type:         WidgetTypeStat,
					Metric:       "http.requests",
					Agg:          "sum",
					FunnelLayout: FunnelLayoutHorizontal,
				}
			},
			expectedField: "funnel_layout",
			expectedMsg:   "funnel_layout is only supported on funnel widgets",
		},
		{
			name: "disallowed top-level query on funnel",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Query = "checkout_cart"
			},
			expectedField: "query",
			expectedMsg:   "funnel widget does not accept query",
		},
		{
			name: "disallowed top-level group_by on funnel",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].GroupBy = []string{"region"}
			},
			expectedField: "group_by",
			expectedMsg:   "funnel widget does not accept group_by",
		},
		{
			name: "disallowed top-level colour_by on funnel",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].ColourBy = &ColourThresholds{WarnAbove: new(10.0)}
			},
			expectedField: "colour_by",
			expectedMsg:   "funnel widget does not accept colour_by",
		},
		{
			name: "disallowed top-level sparkline on funnel",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Sparkline = true
			},
			expectedField: "sparkline",
			expectedMsg:   "funnel widget does not accept sparkline",
		},
		{
			name: "disallowed top-level threshold on funnel",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Threshold = &ThresholdRule{Op: ">", Value: 10}
			},
			expectedField: "threshold",
			expectedMsg:   "funnel widget does not accept threshold",
		},
		{
			name: "undeclared variable in widget where",
			mutate: func(board *Dashboard) {
				board.Sections[0].Rows[0].Widgets[0].Where = map[string]string{"region": "$undeclared"}
			},
			expectedField: "where.region",
			expectedMsg:   `references undeclared variable "undeclared"`,
		},
		{
			name: "exceeds 64 unique leaf queries across funnel",
			mutate: func(board *Dashboard) {
				var exprTerms []string
				for index := range 65 {
					name := fmt.Sprintf("q_%d", index)
					board.Queries[name] = NamedQuery{Metric: fmt.Sprintf("m.%d", index), Agg: "sum"}
					exprTerms = append(exprTerms, name)
				}
				board.Sections[0].Rows[0].Widgets[0].Steps = []FunnelStep{
					{ID: "first", Label: "First", Formula: exprTerms[0] + " + " + exprTerms[1]},
					{ID: "all", Label: "All", Formula: strings.Join(exprTerms, " + ")},
				}
			},
			expectedField: "steps",
			expectedMsg:   "exceeding maximum of 64",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			board := validFunnelDashboard()
			testCase.mutate(&board)
			err := board.Validate()
			require.Error(t, err)

			var validationErrs ValidationErrors
			require.ErrorAs(t, err, &validationErrs)
			found := false
			for _, finding := range validationErrs {
				if finding.Field == testCase.expectedField && assert.Contains(t, finding.Message, testCase.expectedMsg) {
					found = true
					break
				}
			}
			assert.True(t, found, "expected error on field %q containing %q; got %v", testCase.expectedField, testCase.expectedMsg, validationErrs)
		})
	}
}

func TestFunnelDiffDetectsStageAndLayoutEdits(t *testing.T) {
	t.Parallel()

	before := validFunnelDashboard()
	after := validFunnelDashboard()
	after.Sections[0].Rows[0].Widgets[0].FunnelLayout = FunnelLayoutHorizontal
	after.Sections[0].Rows[0].Widgets[0].Steps[1], after.Sections[0].Rows[0].Widgets[0].Steps[2] =
		after.Sections[0].Rows[0].Widgets[0].Steps[2], after.Sections[0].Rows[0].Widgets[0].Steps[1]

	diff := ComputeDiff(&before, after)
	require.Len(t, diff.WidgetsChanged, 1)
	assert.Equal(t, WidgetChange{
		Section: "conversion",
		Row:     0,
		Widget:  0,
		Type:    WidgetTypeFunnel,
		Title:   "Checkout funnel",
	}, diff.WidgetsChanged[0])
}

func TestFunnelBatchFormulaBudgetDoesNotOvercountDirectNamedStages(t *testing.T) {
	t.Parallel()

	board := validFunnelDashboard()
	board.Queries = map[string]NamedQuery{
		"base_q": {Metric: "checkout.events", Agg: "sum"},
	}
	board.Formulas = make(map[string]string, 45)
	for index := range 25 {
		board.Formulas[fmt.Sprintf("helper_%d", index)] = "base_q + 1"
	}
	steps := make([]FunnelStep, 0, MaxFunnelSteps)
	for index := range MaxFunnelSteps {
		stageName := fmt.Sprintf("stage_%d", index)
		// Spread references across all 25 helpers so all 25 helpers are reachable
		// from the 20 distinct direct named stage formulas (20 + 25 = 45 <= 64).
		firstHelper := fmt.Sprintf("helper_%d", index)
		secondHelper := fmt.Sprintf("helper_%d", (index+5)%25)
		board.Formulas[stageName] = firstHelper + " + " + secondHelper
		steps = append(steps, FunnelStep{
			Label:   fmt.Sprintf("Stage %d", index+1),
			Formula: stageName,
		})
	}
	board.Sections[0].Rows[0].Widgets[0].Steps = steps

	require.NoError(t, board.Validate())

	// Adding 20 more distinct helpers (20 stages + 45 helpers = 65 > 64) still fails closed.
	for index := 25; index < 45; index++ {
		board.Formulas[fmt.Sprintf("helper_%d", index)] = "base_q + 1"
	}
	board.Formulas["stage_0"] = "helper_0 + helper_25 + helper_26 + helper_27 + helper_28 + helper_29 + " +
		"helper_30 + helper_31 + helper_32 + helper_33 + helper_34 + helper_35 + helper_36 + " +
		"helper_37 + helper_38 + helper_39 + helper_40 + helper_41 + helper_42 + helper_43 + helper_44"

	err := board.Validate()
	require.Error(t, err)
	var validationErrs ValidationErrors
	require.ErrorAs(t, err, &validationErrs)
	foundBudgetError := false
	for _, finding := range validationErrs {
		if finding.Field == "steps" && strings.Contains(finding.Message, "exceeding maximum of 64") {
			foundBudgetError = true
			break
		}
	}
	assert.True(t, foundBudgetError, "expected 64-formula budget error; got %v", validationErrs)
}

func TestFunnelCyclicNamedFormulaReportsStageAndBoardDiagnostics(t *testing.T) {
	t.Parallel()

	board := validFunnelDashboard()
	board.Formulas = map[string]string{
		"a": "b",
		"b": "a",
	}
	board.Sections[0].Rows[0].Widgets[0].Steps[0] = FunnelStep{
		ID:      "cyclic_stage",
		Label:   "Cyclic stage",
		Formula: "a",
	}

	err := board.Validate()
	require.Error(t, err)

	var validationErrs ValidationErrors
	require.ErrorAs(t, err, &validationErrs)

	foundBoardCycle := false
	foundStageDiagnostic := false
	for _, finding := range validationErrs {
		if strings.HasPrefix(finding.Field, "formulas.") && strings.Contains(finding.Message, "cycle") {
			foundBoardCycle = true
		}
		if finding.Field == "steps[0].formula" {
			foundStageDiagnostic = true
		}
	}
	assert.True(t, foundBoardCycle, "expected board-level formula cycle diagnostic; got %v", validationErrs)
	assert.True(t, foundStageDiagnostic, "expected steps[0].formula diagnostic; got %v", validationErrs)
}
