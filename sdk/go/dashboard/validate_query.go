// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
)

// validateQueries checks every declared named query and returns the step,
// window, grouping, and aggregation each one resolves to, for the formula and
// widget checks that follow.
func (d Dashboard) validateQueries(
	boardRange time.Duration,
	boardRangeValid bool,
	validateVarRefs func(sectionID string, rowIndex, widgetIndex *int, field, value string),
	addError func(ValidationError),
) map[string]parsedQueryMeta {
	queryMeta := make(map[string]parsedQueryMeta, len(d.Queries))
	for _, queryName := range slices.Sorted(maps.Keys(d.Queries)) {
		namedQuery := d.Queries[queryName]
		fieldPrefix := fmt.Sprintf("queries.%s", queryName)
		if !IsValidQueryName(queryName) {
			addError(ValidationError{
				Field:   fieldPrefix,
				Message: fmt.Sprintf("invalid query name %q (must match %s)", queryName, queryNamePattern.String()),
			})
		} else if formula.IsReservedName(queryName) {
			addError(ValidationError{
				Field:   fieldPrefix,
				Message: fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a query name", queryName),
			})
		}

		meta := parsedQueryMeta{
			source:     QuerySourceMetrics,
			stepValid:  true,
			rangeValid: true,
			agg:        namedQuery.Agg,
			groupBy:    namedQuery.GroupBy,
			top:        namedQuery.Top,
		}

		switch namedQuery.Source {
		case "", QuerySourceMetrics:
			meta.source = QuerySourceMetrics
			if strings.TrimSpace(namedQuery.Metric) == "" {
				addError(ValidationError{
					Field:   fieldPrefix + ".metric",
					Message: "metric is required for metric query",
				})
			}
			if len(namedQuery.Levels) > 0 {
				addError(ValidationError{
					Field:   fieldPrefix + ".levels",
					Message: "levels is only valid for log queries",
				})
			}
			if strings.TrimSpace(namedQuery.Search) != "" {
				addError(ValidationError{
					Field:   fieldPrefix + ".q",
					Message: "q is only valid for log queries",
				})
			}
		case QuerySourceLogs:
			meta.source = QuerySourceLogs
			if strings.TrimSpace(namedQuery.Metric) != "" {
				addError(ValidationError{
					Field:   fieldPrefix + ".metric",
					Message: "metric cannot be set when source is logs",
				})
			}
			if namedQuery.Agg != "" {
				addError(ValidationError{
					Field:   fieldPrefix + ".agg",
					Message: "agg cannot be set when source is logs",
				})
			}
			if len(namedQuery.GroupBy) > 0 {
				addError(ValidationError{
					Field:   fieldPrefix + ".group_by",
					Message: "group_by cannot be set when source is logs",
				})
			}
			if namedQuery.Top != 0 {
				addError(ValidationError{
					Field:   fieldPrefix + ".top",
					Message: "top cannot be set when source is logs",
				})
			}
			for levelIndex, level := range namedQuery.Levels {
				if !isValidLogLevel(level) {
					addError(ValidationError{
						Field:   fmt.Sprintf("%s.levels[%d]", fieldPrefix, levelIndex),
						Message: fmt.Sprintf("invalid log level %q", level),
					})
				}
			}
		default:
			addError(ValidationError{
				Field:   fieldPrefix + ".source",
				Message: fmt.Sprintf("unsupported query source %q (must be %q or %q)", namedQuery.Source, QuerySourceMetrics, QuerySourceLogs),
			})
		}

		if namedQuery.Agg != "" && !IsValidAggregation(namedQuery.Agg) {
			addError(ValidationError{
				Field:   fieldPrefix + ".agg",
				Message: fmt.Sprintf("unsupported aggregation %q", namedQuery.Agg),
			})
		}
		if namedQuery.Top < 0 {
			addError(ValidationError{
				Field:   fieldPrefix + ".top",
				Message: "top must be non-negative",
			})
		}
		seenDimensions := make(map[string]struct{}, len(namedQuery.GroupBy))
		for groupIndex, dim := range namedQuery.GroupBy {
			if strings.TrimSpace(dim) == "" {
				addError(ValidationError{
					Field:   fmt.Sprintf("%s.group_by[%d]", fieldPrefix, groupIndex),
					Message: "group_by dimension must not be empty",
				})
				continue
			}
			if _, duplicate := seenDimensions[dim]; duplicate {
				addError(ValidationError{
					Field:   fmt.Sprintf("%s.group_by[%d]", fieldPrefix, groupIndex),
					Message: fmt.Sprintf("duplicate group_by dimension %q", dim),
				})
				continue
			}
			seenDimensions[dim] = struct{}{}
		}

		if namedQuery.Step != "" {
			meta.stepSet = true
			parsed, err := parsePositiveDuration(namedQuery.Step)
			if err != nil {
				meta.stepValid = false
				addError(ValidationError{
					Field:   fieldPrefix + ".step",
					Message: err.Error(),
				})
			} else {
				meta.step = parsed
			}
		}

		if namedQuery.Range != "" {
			meta.rangeSet = true
			parsed, err := parsePositiveDuration(namedQuery.Range)
			if err != nil {
				meta.rangeValid = false
				addError(ValidationError{
					Field:   fieldPrefix + ".range",
					Message: err.Error(),
				})
			} else {
				meta.rangeDur = parsed
			}
		}

		validateVarRefs("", nil, nil, fieldPrefix+".project", namedQuery.Project)
		validateVarRefs("", nil, nil, fieldPrefix+".q", namedQuery.Search)
		for _, whereKey := range slices.Sorted(maps.Keys(namedQuery.Where)) {
			if strings.TrimSpace(whereKey) == "" {
				addError(ValidationError{
					Field:   fieldPrefix + ".where",
					Message: "filter key must not be empty",
				})
			}
			validateVarRefs("", nil, nil, fmt.Sprintf("%s.where.%s", fieldPrefix, whereKey), namedQuery.Where[whereKey])
		}

		queryMeta[queryName] = meta
	}
	return queryMeta
}
