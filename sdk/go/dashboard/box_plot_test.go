// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBoxPlotSources(t *testing.T) {
	board := validBaseDashboard()
	board.Queries["reduced"] = NamedQuery{Metric: "api.latency", Agg: "avg"}
	board.Queries["sliced"] = NamedQuery{Metric: "api.latency", Step: "1m"}
	row := &board.Sections[0].Rows[0]
	row.Widgets = []Widget{
		{Type: WidgetTypeBoxPlot, Query: "checkout_latency"},
		{Type: WidgetTypeBoxPlot, Metric: "api.latency", GroupBy: []string{"release"}, Top: 5},
	}
	require.NoError(t, board.Validate())

	for _, tc := range []struct {
		widget Widget
		field  string
	}{
		{Widget{}, "query"},
		{Widget{Query: "errors"}, "query"},
		{Widget{Source: QuerySourceLogs}, "source"},
		{Widget{Formula: "checkout_latency * 2"}, "formula"},
		{Widget{Metric: "latency", Query: "checkout_latency"}, "query"},
		{Widget{Metric: "latency", Agg: "p50"}, "agg"},
		{Widget{Metric: "latency", Aggs: []string{"p50", "p90"}}, "aggs"},
		{Widget{Metric: "latency", AggOrder: AggOrderAfter}, "agg_order"},
		{Widget{Metric: "latency", Step: "1m"}, "step"},
		{Widget{Metric: "latency", Search: "error"}, "q"},
		{Widget{Metric: "latency", Levels: []string{"error"}}, "levels"},
		{Widget{Query: "reduced"}, "query"},
		{Widget{Query: "sliced"}, "query"},
	} {
		tc.widget.Type = WidgetTypeBoxPlot
		row.Widgets = []Widget{tc.widget}
		err := board.Validate()
		require.Error(t, err, "%+v", tc.widget)
		assert.ErrorContains(t, err, `section "overview" row 0 widget 0 (`+tc.field+")")
	}
}
