// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDistributionHeatmapOptions(t *testing.T) {
	t.Parallel()
	board := validBaseDashboard()
	row := &board.Sections[0].Rows[0]
	row.Widgets = []Widget{{Type: WidgetTypeHeatmap, HeatmapMode: "distribution", Query: "checkout_latency"}}
	board.Queries["checkout_latency"] = NamedQuery{Metric: "latency", Step: "1m"}
	require.NoError(t, board.Validate())
	row.Widgets[0] = Widget{Type: WidgetTypeHeatmap, Metric: "latency", Agg: "avg"}
	require.NoError(t, board.Validate())
	board.Queries["aggregated"] = NamedQuery{Metric: "latency", Agg: "avg"}
	board.Queries["bad_step"] = NamedQuery{Metric: "latency", Step: "15s"}
	for _, tc := range []struct {
		field  string
		change func(*Widget)
	}{
		{"heatmap_mode", func(w *Widget) { w.HeatmapMode = "other" }},
		{"heatmap_mode", func(w *Widget) { w.Type = WidgetTypeHistogram }},
		{"step", func(w *Widget) { w.Step = "" }},
		{"step", func(w *Widget) { w.Step = "15s" }},
		{"step", func(w *Widget) { w.Step = "0s" }},
		{"step", func(w *Widget) { w.Metric = ""; w.Query = "bad_step"; w.Step = "" }},
		{"query", func(w *Widget) { w.Metric = ""; w.Query = "aggregated" }},
		{"query", func(w *Widget) { w.Metric = ""; w.Query = "errors" }},
		{"formula", func(w *Widget) { w.Metric = ""; w.Formula = "total" }},
		{"source", func(w *Widget) { w.Metric = ""; w.Source = QuerySourceLogs }},
		{"agg", func(w *Widget) { w.Agg = "p90" }},
		{"q", func(w *Widget) { w.Search = "bad" }},
		{"limit", func(w *Widget) { w.Limit = 10 }},
	} {
		w := Widget{Type: WidgetTypeHeatmap, HeatmapMode: "distribution", Metric: "latency", Step: "10s"}
		tc.change(&w)
		row.Widgets[0] = w
		var errs ValidationErrors
		require.ErrorAs(t, board.Validate(), &errs)
		fields := []string{}
		for _, e := range errs {
			fields = append(fields, e.Field)
		}
		require.Contains(t, fields, tc.field)
	}
}
