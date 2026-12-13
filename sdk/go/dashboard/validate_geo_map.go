// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"strings"
)

func validateGeoMapWidget(
	widget Widget,
	hasAnyDataSource bool,
	hasQuery bool,
	hasFormula bool,
	hasInlineSource bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	if !hasAnyDataSource {
		addWidgetError("query", "geo_map widget requires a metric query, formula, or inline metric")
	}

	isLogSource := false
	if hasInlineSource && widget.Source == QuerySourceLogs {
		isLogSource = true
		addWidgetError("source", "geo_map widget requires a metric source, not logs")
	}
	if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
		isLogSource = true
		addWidgetError("query", fmt.Sprintf("geo_map widget requires a metric query, but %q has source logs", widget.Query))
	}
	if hasFormula {
		for _, reference := range formulaQueryRefs {
			meta, exists := queryMeta[reference]
			if exists && meta.source == QuerySourceLogs {
				isLogSource = true
				addWidgetError("formula", fmt.Sprintf("geo_map formula references log query %q; geo_map requires metric queries", reference))
			}
		}
	}
	if hasQuery && referencedQueryDeclared && referencedQuery.top > 0 {
		addWidgetError("query", fmt.Sprintf("geo_map query %q sets top, which truncates regions before mapping; remove top from the query and set top on the widget instead", widget.Query))
	}

	if hasFormula {
		validateFormulaGeoMapDimensions(widget.RegionDimension, formulaQueryRefs, queryMeta, addWidgetError)
	} else if hasAnyDataSource && !isLogSource && (!hasQuery || referencedQueryDeclared) {
		effectiveGroupBy := widget.GroupBy
		if len(effectiveGroupBy) == 0 && referencedQueryDeclared {
			effectiveGroupBy = referencedQuery.groupBy
		}
		if len(effectiveGroupBy) != 1 {
			addWidgetError("group_by", fmt.Sprintf("geo_map requires exactly one group_by dimension; got %d", len(effectiveGroupBy)))
		} else if strings.TrimSpace(widget.RegionDimension) != "" && widget.RegionDimension != effectiveGroupBy[0] {
			addWidgetError("region_dimension", fmt.Sprintf("region_dimension %q does not match group_by dimension %q", widget.RegionDimension, effectiveGroupBy[0]))
		}
	}

	if widget.Compare != "" {
		addWidgetError("compare", "compare is not supported on geo_map widgets")
	}
	if widget.Sparkline {
		addWidgetError("sparkline", "sparkline is not supported on geo_map widgets")
	}
	if widget.Of != nil {
		addWidgetError("of", "of is only supported on meter widgets")
	}
	if widget.Threshold != nil {
		addWidgetError("threshold", "threshold is not supported on geo_map widgets; use colour_by instead")
	}
	if widget.Search != "" {
		addWidgetError("q", "q is not supported on geo_map widgets")
	}
	if len(widget.Levels) > 0 {
		addWidgetError("levels", "levels is not supported on geo_map widgets")
	}
	for _, option := range []struct {
		field string
		set   bool
	}{
		{"ruleset", widget.RuleSet != ""},
		{"states", len(widget.States) > 0},
		{"status", widget.Status != ""},
		{"level", widget.Level != ""},
		{"order_by", widget.OrderBy != ""},
		{"service", widget.Service != ""},
		{"op", widget.Op != ""},
		{"name", widget.Name != ""},
		{"min_ms", widget.MinMs != nil},
		{"release", widget.Release != ""},
		{"env", widget.Env != ""},
		{"limit", widget.Limit != 0},
		{"markdown", widget.Markdown != ""},
	} {
		if option.set {
			addWidgetError(option.field, option.field+" is not supported on geo_map widgets")
		}
	}
}

func validateFormulaGeoMapDimensions(
	regionDimension string,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	if len(formulaQueryRefs) == 0 {
		return
	}
	var (
		effectiveGroupBy []string
		firstKey         string
		firstFound       bool
		hasInvalidLeaf   bool
		hasResolvedLeaf  bool
	)
	for _, reference := range formulaQueryRefs {
		meta, exists := queryMeta[reference]
		if !exists {
			continue
		}
		hasResolvedLeaf = true
		if meta.source == QuerySourceLogs {
			continue
		}
		if len(meta.groupBy) != 1 {
			hasInvalidLeaf = true
			addWidgetError(
				"formula",
				fmt.Sprintf("geo_map formula leaf query %q requires exactly one group_by dimension; got %d", reference, len(meta.groupBy)),
			)
			continue
		}
		key := meta.groupBy[0]
		if !firstFound {
			firstKey = key
			firstFound = true
			effectiveGroupBy = meta.groupBy
			continue
		}
		if key != firstKey {
			// Grouping conflict is already reported on the formula expression.
			return
		}
	}
	if !hasResolvedLeaf || hasInvalidLeaf {
		return
	}
	if len(effectiveGroupBy) != 1 {
		addWidgetError("formula", fmt.Sprintf("geo_map requires exactly one group_by dimension on referenced queries; got %d", len(effectiveGroupBy)))
		return
	}
	if strings.TrimSpace(regionDimension) != "" && regionDimension != effectiveGroupBy[0] {
		addWidgetError("region_dimension", fmt.Sprintf("region_dimension %q does not match group_by dimension %q", regionDimension, effectiveGroupBy[0]))
	}
}
