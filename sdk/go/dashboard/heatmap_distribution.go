// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import "time"

func validateDistributionHeatmap(w Widget, query parsedQueryMeta, addError func(string, string)) {
	step := query.step
	if w.Step != "" {
		step, _ = parsePositiveDuration(w.Step) // Common validation reports malformed durations.
	}
	if w.Step == "" && !query.stepSet {
		addError("step", "distribution heatmap requires a step on the widget or named query")
	} else if step%(10*time.Second) != 0 {
		addError("step", "distribution heatmap step must be divisible by 10s")
	}
	if query.agg != "" {
		addError("query", "distribution heatmap cannot use a named query with agg")
	}
	for _, option := range []struct {
		key string
		set bool
	}{
		{"formula", w.Formula != ""}, {"agg", w.Agg != ""}, {"compare", w.Compare != ""},
		{"sparkline", w.Sparkline}, {"colour_by", w.ColourBy != nil}, {"threshold", w.Threshold != nil},
		{"of", w.Of != nil}, {"ruleset", w.RuleSet != ""}, {"states", len(w.States) > 0},
		{"levels", len(w.Levels) > 0}, {"q", w.Search != ""}, {"status", w.Status != ""},
		{"level", w.Level != ""}, {"order_by", w.OrderBy != ""}, {"service", w.Service != ""},
		{"op", w.Op != ""}, {"name", w.Name != ""}, {"min_ms", w.MinMs != nil},
		{"release", w.Release != ""}, {"env", w.Env != ""}, {"limit", w.Limit != 0}, {"markdown", w.Markdown != ""},
	} {
		if option.set {
			addError(option.key, "distribution heatmap does not support "+option.key)
		}
	}
}
