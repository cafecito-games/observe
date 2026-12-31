// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"time"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
)

// Default server metric tier retention horizons used as reference bounds for
// offline dashboard linting. Because sdk/go has no access to live server
// configuration, warnings explicitly state that default retentions are assumed.
const (
	defaultRawRetentionWindow    = 14 * 24 * time.Hour
	defaultHourlyRetentionWindow = 400 * 24 * time.Hour
	defaultDailyRetentionWindow  = 1095 * 24 * time.Hour
	hourlyTierStep               = time.Hour
	dailyTierStep                = 24 * time.Hour
)

// Lint returns advisory findings for a dashboard that already validates. It is
// independent of Validate so that a board is never rejected for a convention,
// and it is safe to call on a document that does not validate.
func (d Dashboard) Lint() ValidationWarnings {
	var warnings ValidationWarnings

	boardRangeRaw := d.Range
	if boardRangeRaw == "" {
		boardRangeRaw = DefaultRange
	}
	boardRange, boardRangeErr := parsePositiveDuration(boardRangeRaw)

	for _, section := range d.Sections {
		for rowIndex, row := range section.Rows {
			for widgetIndex, widget := range row.Widgets {
				if widget.Type == WidgetTypeDiagram {
					for bindingIndex, binding := range widget.Bindings {
						if binding.Formula == "" || binding.Unit != "" {
							continue
						}
						expression, err := formula.Parse(binding.Formula)
						if err != nil {
							continue
						}
						if !d.formulaDivides(expression, make(map[string]struct{})) {
							continue
						}
						warnings = append(warnings, ValidationWarning{
							SectionID:   section.ID,
							RowIndex:    new(rowIndex),
							WidgetIndex: new(widgetIndex),
							Field:       fmt.Sprintf("bindings[%d].unit", bindingIndex),
							Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
						})
					}
					continue
				}
				if widget.Formula != "" && widget.Unit == "" {
					if expression, err := formula.Parse(widget.Formula); err == nil && d.formulaDivides(expression, make(map[string]struct{})) {
						warnings = append(warnings, ValidationWarning{
							SectionID:   section.ID,
							RowIndex:    new(rowIndex),
							WidgetIndex: new(widgetIndex),
							Field:       "unit",
							Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
						})
					}
				}
				for columnIndex, column := range widget.Columns {
					if column.Formula == "" || column.Unit != "" {
						continue
					}
					expression, err := formula.Parse(column.Formula)
					if err != nil {
						continue
					}
					if !d.formulaDivides(expression, make(map[string]struct{})) {
						continue
					}
					warnings = append(warnings, ValidationWarning{
						SectionID:   section.ID,
						RowIndex:    new(rowIndex),
						WidgetIndex: new(widgetIndex),
						Field:       fmt.Sprintf("columns[%d].unit", columnIndex),
						Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
					})
				}

				if warning, ok := d.lintMetricTierRetention(section.ID, rowIndex, widgetIndex, widget, boardRangeRaw, boardRange, boardRangeErr == nil); ok {
					warnings = append(warnings, warning)
				}
			}
		}
	}

	return warnings
}

func (d Dashboard) lintMetricTierRetention(
	sectionID string,
	rowIndex, widgetIndex int,
	widget Widget,
	boardRangeRaw string,
	boardRange time.Duration,
	hasBoardRange bool,
) (ValidationWarning, bool) {
	if !d.widgetUsesMetrics(widget) {
		return ValidationWarning{}, false
	}

	rangeRaw := boardRangeRaw
	effectiveRange := boardRange
	hasRange := hasBoardRange

	if widget.Query != "" {
		if q, ok := d.Queries[widget.Query]; ok && q.Range != "" {
			if parsed, err := parsePositiveDuration(q.Range); err == nil {
				rangeRaw = q.Range
				effectiveRange = parsed
				hasRange = true
			}
		}
	}
	if widget.Range != "" {
		parsed, err := parsePositiveDuration(widget.Range)
		if err != nil {
			return ValidationWarning{}, false
		}
		rangeRaw = widget.Range
		effectiveRange = parsed
		hasRange = true
	}
	if !hasRange || effectiveRange <= defaultRawRetentionWindow {
		return ValidationWarning{}, false
	}

	stepRaw := ""
	if widget.Query != "" {
		if q, ok := d.Queries[widget.Query]; ok && q.Step != "" {
			stepRaw = q.Step
		}
	}
	if widget.Step != "" {
		stepRaw = widget.Step
	}
	if stepRaw == "" {
		return ValidationWarning{}, false
	}
	effectiveStep, err := parsePositiveDuration(stepRaw)
	if err != nil {
		return ValidationWarning{}, false
	}

	var msg string
	switch {
	case effectiveRange <= defaultHourlyRetentionWindow:
		if effectiveStep%hourlyTierStep != 0 {
			msg = fmt.Sprintf(
				"range %s with step %s outruns default metric tier retentions (assuming defaults: 14d raw, 400d 1h, 1095d 1d); use a step divisible by 1h (such as 1h or 24h) or narrow the range",
				rangeRaw, stepRaw,
			)
		}
	case effectiveRange <= defaultDailyRetentionWindow:
		if effectiveStep%dailyTierStep != 0 {
			msg = fmt.Sprintf(
				"range %s with step %s outruns default metric tier retentions (assuming defaults: 14d raw, 400d 1h, 1095d 1d); use a step divisible by 24h or narrow the range",
				rangeRaw, stepRaw,
			)
		}
	default:
		if effectiveStep%dailyTierStep != 0 {
			msg = fmt.Sprintf(
				"range %s with step %s outruns default metric tier retentions (assuming defaults: 14d raw, 400d 1h, 1095d 1d); use a step divisible by 24h and note that ranges beyond 1095d will be clipped at covered_from",
				rangeRaw, stepRaw,
			)
		} else {
			msg = fmt.Sprintf(
				"range %s exceeds the default 1d metric tier retention of 1095d (assuming defaults: 14d raw, 400d 1h, 1095d 1d); older timestamps will be clipped at covered_from",
				rangeRaw,
			)
		}
	}
	if msg == "" {
		return ValidationWarning{}, false
	}
	return ValidationWarning{
		SectionID:   sectionID,
		RowIndex:    new(rowIndex),
		WidgetIndex: new(widgetIndex),
		Field:       "step",
		Message:     msg,
	}, true
}

func (d Dashboard) widgetUsesMetrics(widget Widget) bool {
	switch widget.Type {
	case WidgetTypeLogVolume,
		WidgetTypeLogStream,
		WidgetTypeIssueList,
		WidgetTypeAlertList,
		WidgetTypeAlertStatus,
		WidgetTypeSessionHealth,
		WidgetTypeTransactions,
		WidgetTypeServiceGraph,
		WidgetTypeNote,
		WidgetTypeDiagram:
		return false
	}

	if widget.Source == QuerySourceLogs {
		return false
	}
	if widget.Query != "" {
		if q, ok := d.Queries[widget.Query]; ok && q.Source == QuerySourceLogs {
			return false
		}
		return true
	}
	if widget.Formula != "" {
		expr, err := formula.Parse(widget.Formula)
		if err != nil {
			return true
		}
		return d.formulaUsesMetrics(expr, make(map[string]struct{}))
	}
	return widget.Metric != "" || widget.Source == QuerySourceMetrics || widget.Source == ""
}

func (d Dashboard) formulaUsesMetrics(expression formula.Expr, visited map[string]struct{}) bool {
	refs := formula.QueryRefs(expression)
	if len(refs) == 0 {
		return false
	}
	for _, ref := range refs {
		if q, ok := d.Queries[ref]; ok {
			if q.Source != QuerySourceLogs {
				return true
			}
			continue
		}
		if text, declared := d.Formulas[ref]; declared {
			if _, seen := visited[ref]; seen {
				continue
			}
			visited[ref] = struct{}{}
			if sub, err := formula.Parse(text); err == nil && d.formulaUsesMetrics(sub, visited) {
				return true
			}
		}
	}
	return false
}

// formulaDivides reports whether expression divides, following references into
// named formulas. visited guards against a reference cycle, which Validate
// rejects but Lint must survive.
func (d Dashboard) formulaDivides(expression formula.Expr, visited map[string]struct{}) bool {
	if formula.HasDivision(expression) {
		return true
	}
	for _, reference := range formula.QueryRefs(expression) {
		text, declared := d.Formulas[reference]
		if !declared {
			continue
		}
		if _, seen := visited[reference]; seen {
			continue
		}
		visited[reference] = struct{}{}
		referenced, err := formula.Parse(text)
		if err != nil {
			continue
		}
		if d.formulaDivides(referenced, visited) {
			return true
		}
	}
	return false
}
