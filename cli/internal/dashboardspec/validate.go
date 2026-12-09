// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

var validMetricAggregations = []string{
	"avg", "sum", "min", "max", "last", "count", "rate",
	"p50", "p90", "p95", "p99",
}

// UnsupportedVersionError is returned when a dashboard document carries a
// schema version newer than the CLI supports.
type UnsupportedVersionError struct {
	Version    int
	MaxVersion int
}

// Error formats the unsupported version error naming the highest supported version.
func (e *UnsupportedVersionError) Error() string {
	return fmt.Sprintf("dashboard version %d exceeds the highest supported version %d", e.Version, e.MaxVersion)
}

// ValidationError describes a single validation failure at a specific location
// in a dashboard document.
type ValidationError struct {
	File        string `json:"file,omitempty"`
	SectionID   string `json:"section_id,omitempty"`
	RowIndex    *int   `json:"row_index,omitempty"`
	WidgetIndex *int   `json:"widget_index,omitempty"`
	Field       string `json:"field,omitempty"`
	Message     string `json:"message"`
	Cause       error  `json:"-"`
}

// Error formats the validation error with file, section id, row index, widget
// index, and field when present, matching server/internal/dashboard wording.
func (e ValidationError) Error() string {
	var location []string
	if e.SectionID != "" {
		location = append(location, fmt.Sprintf("section %q", e.SectionID))
	}
	if e.RowIndex != nil {
		location = append(location, fmt.Sprintf("row %d", *e.RowIndex))
	}
	if e.WidgetIndex != nil {
		location = append(location, fmt.Sprintf("widget %d", *e.WidgetIndex))
	}

	prefix := strings.Join(location, " ")
	var detail string
	switch {
	case prefix != "" && e.Field != "":
		detail = fmt.Sprintf("%s (%s): %s", prefix, e.Field, e.Message)
	case prefix != "":
		detail = fmt.Sprintf("%s: %s", prefix, e.Message)
	case e.Field != "":
		detail = fmt.Sprintf("%s: %s", e.Field, e.Message)
	default:
		detail = e.Message
	}

	if e.File != "" {
		return fmt.Sprintf("%s: %s", e.File, detail)
	}
	return detail
}

// Unwrap returns the underlying sentinel or typed cause when present.
func (e ValidationError) Unwrap() error {
	return e.Cause
}

// ValidationErrors collects every validation failure found in a dashboard document.
type ValidationErrors []ValidationError

// Error joins all validation error messages separated by newlines.
func (e ValidationErrors) Error() string {
	lines := make([]string, len(e))
	for index, item := range e {
		lines[index] = item.Error()
	}
	return strings.Join(lines, "\n")
}

// Unwrap exposes each individual ValidationError to errors.Is and errors.As.
func (e ValidationErrors) Unwrap() []error {
	errs := make([]error, len(e))
	for index, item := range e {
		errs[index] = item
	}
	return errs
}

// Validate checks the dashboard document fail-closed against LatestVersion and
// returns every validation error found, never stopping at the first.
func (d Dashboard) Validate() error {
	return d.ValidateFile("")
}

// ValidateFile checks the dashboard document fail-closed against LatestVersion,
// tagging every returned ValidationError with file.
func (d Dashboard) ValidateFile(file string) error {
	return d.validateWithMaxVersion(file, LatestVersion)
}

type parsedQueryMeta struct {
	source     QuerySource
	step       time.Duration
	stepSet    bool
	stepValid  bool
	rangeDur   time.Duration
	rangeSet   bool
	rangeValid bool
	agg        string
}

func (d Dashboard) validateWithMaxVersion(file string, maxVersion int) error {
	var errs ValidationErrors

	addError := func(err ValidationError) {
		err.File = file
		errs = append(errs, err)
	}

	if d.Version < 1 {
		addError(ValidationError{
			Field:   "version",
			Message: "version is required and must be a positive integer",
		})
	} else if d.Version > maxVersion {
		cause := &UnsupportedVersionError{
			Version:    d.Version,
			MaxVersion: maxVersion,
		}
		addError(ValidationError{
			Field:   "version",
			Message: cause.Error(),
			Cause:   cause,
		})
	}

	if d.Dashboard == "" {
		addError(ValidationError{
			Field:   "dashboard",
			Message: "dashboard name is required",
		})
	} else if !IsValidDashboardName(d.Dashboard) {
		addError(ValidationError{
			Field:   "dashboard",
			Message: fmt.Sprintf("invalid dashboard name %q (must match %s)", d.Dashboard, namePattern.String()),
		})
	}

	if strings.TrimSpace(d.Title) == "" {
		addError(ValidationError{
			Field:   "title",
			Message: "title is required",
		})
	}

	boardRange, _ := parsePositiveDuration(DefaultRange)
	boardRangeValid := true
	if d.Range != "" {
		parsed, err := parsePositiveDuration(d.Range)
		if err != nil {
			boardRangeValid = false
			addError(ValidationError{
				Field:   "range",
				Message: err.Error(),
			})
		} else {
			boardRange = parsed
		}
	}

	if d.Refresh != "" {
		if _, err := parsePositiveDuration(d.Refresh); err != nil {
			addError(ValidationError{
				Field:   "refresh",
				Message: err.Error(),
			})
		}
	}

	declaredVariables := make(map[string]struct{}, len(d.Variables))
	for index, variable := range d.Variables {
		fieldPrefix := fmt.Sprintf("variables[%d]", index)
		if variable.Name == "" {
			addError(ValidationError{
				Field:   fieldPrefix + ".name",
				Message: "variable name is required",
			})
		} else if !variableNamePattern.MatchString(variable.Name) {
			addError(ValidationError{
				Field:   fieldPrefix + ".name",
				Message: fmt.Sprintf("invalid variable name %q (must match %s)", variable.Name, variableNamePattern.String()),
			})
		} else if _, exists := declaredVariables[variable.Name]; exists {
			addError(ValidationError{
				Field:   fieldPrefix + ".name",
				Message: fmt.Sprintf("duplicate variable name %q", variable.Name),
			})
		} else {
			declaredVariables[variable.Name] = struct{}{}
		}

		hasFrom := variable.From != ""
		hasValues := len(variable.Values) > 0
		switch {
		case hasFrom && hasValues:
			addError(ValidationError{
				Field:   fieldPrefix,
				Message: "variable cannot specify both from and values",
			})
		case !hasFrom && !hasValues:
			addError(ValidationError{
				Field:   fieldPrefix,
				Message: "variable must specify either from: dimension or non-empty values",
			})
		case hasFrom:
			if variable.From != VariableSourceDimension {
				addError(ValidationError{
					Field:   fieldPrefix + ".from",
					Message: fmt.Sprintf("unsupported variable source %q (must be %q)", variable.From, VariableSourceDimension),
				})
			}
		case hasValues:
			seenValues := make(map[string]struct{}, len(variable.Values))
			for valueIndex, value := range variable.Values {
				if strings.TrimSpace(value) == "" {
					addError(ValidationError{
						Field:   fmt.Sprintf("%s.values[%d]", fieldPrefix, valueIndex),
						Message: "variable value must not be empty",
					})
					continue
				}
				if _, dup := seenValues[value]; dup {
					addError(ValidationError{
						Field:   fmt.Sprintf("%s.values[%d]", fieldPrefix, valueIndex),
						Message: fmt.Sprintf("duplicate variable value %q", value),
					})
				}
				seenValues[value] = struct{}{}
			}
			if variable.Default != "" {
				if _, exists := seenValues[variable.Default]; !exists {
					addError(ValidationError{
						Field:   fieldPrefix + ".default",
						Message: fmt.Sprintf("default value %q is not in values", variable.Default),
					})
				}
			}
		}
	}

	validateVarRefs := func(sectionID string, rowIndex *int, widgetIndex *int, field string, value string) {
		for _, ref := range extractVariableRefs(value) {
			if _, ok := declaredVariables[ref]; !ok {
				addError(ValidationError{
					SectionID:   sectionID,
					RowIndex:    rowIndex,
					WidgetIndex: widgetIndex,
					Field:       field,
					Message:     fmt.Sprintf("references undeclared variable %q", ref),
				})
			}
		}
	}

	validateVarRefs("", nil, nil, "project", d.Project)

	queryMeta := make(map[string]parsedQueryMeta, len(d.Queries))
	for _, queryName := range slices.Sorted(maps.Keys(d.Queries)) {
		namedQuery := d.Queries[queryName]
		fieldPrefix := fmt.Sprintf("queries.%s", queryName)
		if !IsValidQueryName(queryName) {
			addError(ValidationError{
				Field:   fieldPrefix,
				Message: fmt.Sprintf("invalid query name %q (must match %s)", queryName, queryNamePattern.String()),
			})
		}

		meta := parsedQueryMeta{
			source:     QuerySourceMetrics,
			stepValid:  true,
			rangeValid: true,
			agg:        namedQuery.Agg,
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

		if namedQuery.Agg != "" && !isValidAggregation(namedQuery.Agg) {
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
		for groupIndex, dim := range namedQuery.GroupBy {
			if strings.TrimSpace(dim) == "" {
				addError(ValidationError{
					Field:   fmt.Sprintf("%s.group_by[%d]", fieldPrefix, groupIndex),
					Message: "group_by dimension must not be empty",
				})
			}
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

	if len(d.Sections) == 0 {
		addError(ValidationError{
			Field:   "sections",
			Message: "at least one section is required",
		})
	}

	seenSectionIDs := make(map[string]struct{}, len(d.Sections))
	logStreamCount := 0

	for sectionIndex, section := range d.Sections {
		sectionLabel := section.ID
		if sectionLabel == "" {
			sectionLabel = fmt.Sprintf("#%d", sectionIndex)
		}

		if section.ID == "" {
			addError(ValidationError{
				SectionID: sectionLabel,
				Field:     "id",
				Message:   "section id is required",
			})
		} else if !IsValidSectionID(section.ID) {
			addError(ValidationError{
				SectionID: sectionLabel,
				Field:     "id",
				Message:   fmt.Sprintf("invalid section id %q (must match %s)", section.ID, namePattern.String()),
			})
		} else if _, exists := seenSectionIDs[section.ID]; exists {
			addError(ValidationError{
				SectionID: sectionLabel,
				Field:     "id",
				Message:   fmt.Sprintf("duplicate section id %q", section.ID),
			})
		} else {
			seenSectionIDs[section.ID] = struct{}{}
		}

		if strings.TrimSpace(section.Title) == "" {
			addError(ValidationError{
				SectionID: sectionLabel,
				Field:     "title",
				Message:   "section title is required",
			})
		}

		if len(section.Rows) == 0 {
			addError(ValidationError{
				SectionID: sectionLabel,
				Field:     "rows",
				Message:   "section must contain at least one row",
			})
		}

		for rowIndex, row := range section.Rows {
			rowIdx := rowIndex
			if !isValidRowHeight(row.Height) {
				addError(ValidationError{
					SectionID: sectionLabel,
					RowIndex:  &rowIdx,
					Field:     "height",
					Message:   fmt.Sprintf("invalid row height %q (must be compact, medium, or tall)", row.Height),
				})
			}

			if len(row.Widgets) == 0 {
				addError(ValidationError{
					SectionID: sectionLabel,
					RowIndex:  &rowIdx,
					Field:     "widgets",
					Message:   "row must contain at least one widget",
				})
				continue
			}

			declaredSpanSum := 0
			undeclaredSpanCount := 0
			hasInvalidIndividualSpan := false
			for widgetIndex, widget := range row.Widgets {
				widgetIdx := widgetIndex
				if widget.Span == nil {
					undeclaredSpanCount++
					continue
				}
				span := *widget.Span
				if span < 1 || span > RowColumns {
					hasInvalidIndividualSpan = true
					addError(ValidationError{
						SectionID:   sectionLabel,
						RowIndex:    &rowIdx,
						WidgetIndex: &widgetIdx,
						Field:       "span",
						Message:     fmt.Sprintf("span %d must be between 1 and %d", span, RowColumns),
					})
					continue
				}
				declaredSpanSum += span
			}

			if !hasInvalidIndividualSpan {
				if declaredSpanSum > RowColumns {
					addError(ValidationError{
						SectionID: sectionLabel,
						RowIndex:  &rowIdx,
						Field:     "span",
						Message:   fmt.Sprintf("declared spans sum to %d, exceeding %d columns", declaredSpanSum, RowColumns),
					})
				} else if undeclaredSpanCount > 0 && RowColumns-declaredSpanSum < undeclaredSpanCount {
					addError(ValidationError{
						SectionID: sectionLabel,
						RowIndex:  &rowIdx,
						Field:     "span",
						Message:   fmt.Sprintf("remaining %d columns cannot give at least 1 column to each of %d widgets without a declared span", RowColumns-declaredSpanSum, undeclaredSpanCount),
					})
				}
			}

			for widgetIndex, widget := range row.Widgets {
				widgetIdx := widgetIndex
				addWidgetError := func(field, message string) {
					addError(ValidationError{
						SectionID:   sectionLabel,
						RowIndex:    &rowIdx,
						WidgetIndex: &widgetIdx,
						Field:       field,
						Message:     message,
					})
				}

				if widget.Type == WidgetTypeLogStream {
					logStreamCount++
					if logStreamCount > MaxLogStreamWidgets {
						addWidgetError("type", fmt.Sprintf("exceeds maximum of %d log_stream widgets per dashboard", MaxLogStreamWidgets))
					}
				}

				widgetRange := boardRange
				widgetRangeValid := boardRangeValid
				if widget.Range != "" {
					parsed, err := parsePositiveDuration(widget.Range)
					if err != nil {
						widgetRangeValid = false
						addWidgetError("range", err.Error())
					} else {
						widgetRange = parsed
					}
				}

				var widgetStep time.Duration
				widgetStepSet := false
				widgetStepValid := true
				if widget.Step != "" {
					widgetStepSet = true
					parsed, err := parsePositiveDuration(widget.Step)
					if err != nil {
						widgetStepValid = false
						addWidgetError("step", err.Error())
					} else {
						widgetStep = parsed
					}
				}

				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "project", widget.Project)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "service", widget.Service)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "release", widget.Release)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "env", widget.Env)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "op", widget.Op)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "name", widget.Name)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "q", widget.Search)
				validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "ruleset", widget.RuleSet)
				for _, whereKey := range slices.Sorted(maps.Keys(widget.Where)) {
					if strings.TrimSpace(whereKey) == "" {
						addWidgetError("where", "filter key must not be empty")
					}
					validateVarRefs(sectionLabel, &rowIdx, &widgetIdx, "where."+whereKey, widget.Where[whereKey])
				}

				validateWidgetCommonOptions(widget, addWidgetError)

				hasQuery := widget.Query != ""
				hasFormula := widget.Formula != ""
				hasInlineMetric := strings.TrimSpace(widget.Metric) != ""
				hasInlineSource := widget.Source != ""

				sourceChoices := 0
				if hasQuery {
					sourceChoices++
				}
				if hasFormula {
					sourceChoices++
				}
				if hasInlineMetric || hasInlineSource {
					sourceChoices++
				}
				if sourceChoices > 1 {
					addWidgetError("query", "widget cannot combine query, formula, and inline metric/source")
				}
				if hasInlineSource {
					switch widget.Source {
					case QuerySourceMetrics:
						if !hasInlineMetric {
							addWidgetError("metric", "metric is required when source is metrics")
						}
					case QuerySourceLogs:
						if hasInlineMetric {
							addWidgetError("metric", "metric cannot be set when source is logs")
						}
					default:
						addWidgetError("source", fmt.Sprintf("unsupported inline source %q (must be %q or %q)", widget.Source, QuerySourceMetrics, QuerySourceLogs))
					}
				}

				var referencedQuery parsedQueryMeta
				referencedQueryDeclared := false
				if hasQuery {
					meta, exists := queryMeta[widget.Query]
					if !exists {
						addWidgetError("query", fmt.Sprintf("references undeclared query %q", widget.Query))
					} else {
						referencedQuery = meta
						referencedQueryDeclared = true
					}
				}

				var formulaQueryRefs []string
				if hasFormula {
					formulaQueryRefs = validateWidgetFormula(
						widget.Formula,
						queryMeta,
						widgetRange,
						widgetRangeValid,
						widgetStep,
						widgetStepSet,
						widgetStepValid,
						addWidgetError,
					)
				}

				if widget.Type == "" {
					addWidgetError("type", "widget type is required")
					continue
				}
				if !IsValidWidgetType(widget.Type) {
					addWidgetError("type", fmt.Sprintf("unsupported widget type %q", widget.Type))
					continue
				}

				validateWidgetByType(
					widget,
					hasQuery,
					hasFormula,
					hasInlineMetric,
					hasInlineSource,
					referencedQuery,
					referencedQueryDeclared,
					formulaQueryRefs,
					queryMeta,
					addWidgetError,
				)
			}
		}
	}

	if d.Glance != nil {
		seenGlanceSections := make(map[string]struct{}, len(d.Glance.Sections))
		for index, sectionID := range d.Glance.Sections {
			if _, exists := seenSectionIDs[sectionID]; !exists {
				addError(ValidationError{
					Field:   fmt.Sprintf("glance.sections[%d]", index),
					Message: fmt.Sprintf("references unknown section id %q", sectionID),
				})
			} else if _, dup := seenGlanceSections[sectionID]; dup {
				addError(ValidationError{
					Field:   fmt.Sprintf("glance.sections[%d]", index),
					Message: fmt.Sprintf("duplicate section id %q in glance.sections", sectionID),
				})
			} else {
				seenGlanceSections[sectionID] = struct{}{}
			}
		}
		if d.Glance.DimAfter != "" && !isValidClockTime(d.Glance.DimAfter) {
			addError(ValidationError{
				Field:   "glance.dim_after",
				Message: fmt.Sprintf("invalid dim_after %q (must be 24-hour HH:MM)", d.Glance.DimAfter),
			})
		}
		if d.Glance.AlertTakeover != "" && !isValidAlertTakeover(d.Glance.AlertTakeover) {
			addError(ValidationError{
				Field:   "glance.alert_takeover",
				Message: fmt.Sprintf("invalid alert_takeover %q (must be none, info, warning, or critical)", d.Glance.AlertTakeover),
			})
		}
	}

	if len(errs) == 0 {
		return nil
	}
	return errs
}

func validateWidgetCommonOptions(widget Widget, addWidgetError func(field, message string)) {
	if widget.Agg != "" && !isValidAggregation(widget.Agg) {
		addWidgetError("agg", fmt.Sprintf("unsupported aggregation %q", widget.Agg))
	}
	if len(widget.Aggs) > 0 && widget.Type != WidgetTypeQuantileBand {
		addWidgetError("aggs", "aggs is only supported on quantile_band widgets")
	}
	if widget.Top < 0 {
		addWidgetError("top", "top must be non-negative")
	}
	if widget.Limit < 0 {
		addWidgetError("limit", "limit must be non-negative")
	}
	for groupIndex, dim := range widget.GroupBy {
		if strings.TrimSpace(dim) == "" {
			addWidgetError(fmt.Sprintf("group_by[%d]", groupIndex), "group_by dimension must not be empty")
		}
	}
	if widget.Compare != "" && widget.Compare != ComparePreviousWindow {
		addWidgetError("compare", fmt.Sprintf("unsupported compare mode %q (must be %q)", widget.Compare, ComparePreviousWindow))
	}
	if widget.ColourBy != nil {
		validateColourBy(*widget.ColourBy, addWidgetError)
	}
	if widget.Threshold != nil {
		validateThreshold(*widget.Threshold, addWidgetError)
	}
	if widget.Of != nil {
		if math.IsNaN(*widget.Of) || math.IsInf(*widget.Of, 0) || *widget.Of <= 0 {
			addWidgetError("of", "of must be a finite positive number")
		}
	}
	if widget.MinMs != nil {
		if math.IsNaN(*widget.MinMs) || math.IsInf(*widget.MinMs, 0) || *widget.MinMs < 0 {
			addWidgetError("min_ms", "min_ms must be a finite non-negative number")
		}
	}
	for levelIndex, level := range widget.Levels {
		if !isValidLogLevel(level) {
			addWidgetError(fmt.Sprintf("levels[%d]", levelIndex), fmt.Sprintf("invalid log level %q", level))
		}
	}
	for stateIndex, state := range widget.States {
		if !isValidAlertState(state) {
			addWidgetError(fmt.Sprintf("states[%d]", stateIndex), fmt.Sprintf("invalid alert state %q (must be firing, pending, or ok)", state))
		}
	}
	if widget.Status != "" && !isValidIssueStatus(widget.Status) {
		addWidgetError("status", fmt.Sprintf("invalid issue status %q (must be unresolved, resolved, or ignored)", widget.Status))
	}
	if widget.OrderBy != "" && !isValidIssueOrderBy(widget.OrderBy) {
		addWidgetError("order_by", fmt.Sprintf("invalid order_by %q (must be events, last_seen, or first_seen)", widget.OrderBy))
	}
}

func validateColourBy(colour ColourThresholds, addWidgetError func(field, message string)) {
	if colour.WarnAbove == nil && colour.CriticalAbove == nil && colour.WarnBelow == nil && colour.CriticalBelow == nil {
		addWidgetError("colour_by", "colour_by must set at least one threshold")
		return
	}
	checkFinite := func(field string, value *float64) bool {
		if value == nil {
			return true
		}
		if math.IsNaN(*value) || math.IsInf(*value, 0) {
			addWidgetError("colour_by."+field, field+" must be a finite number")
			return false
		}
		return true
	}
	warnAboveValid := checkFinite("warn_above", colour.WarnAbove)
	critAboveValid := checkFinite("critical_above", colour.CriticalAbove)
	warnBelowValid := checkFinite("warn_below", colour.WarnBelow)
	critBelowValid := checkFinite("critical_below", colour.CriticalBelow)

	if warnAboveValid && critAboveValid && colour.WarnAbove != nil && colour.CriticalAbove != nil && *colour.CriticalAbove < *colour.WarnAbove {
		addWidgetError("colour_by", "critical_above must be greater than or equal to warn_above")
	}
	if warnBelowValid && critBelowValid && colour.WarnBelow != nil && colour.CriticalBelow != nil && *colour.CriticalBelow > *colour.WarnBelow {
		addWidgetError("colour_by", "critical_below must be less than or equal to warn_below")
	}
}

func validateThreshold(threshold ThresholdRule, addWidgetError func(field, message string)) {
	if !slices.Contains([]string{">", ">=", "<", "<=", "=="}, threshold.Op) {
		addWidgetError("threshold.op", fmt.Sprintf("invalid threshold operator %q (must be >, >=, <, <=, or ==)", threshold.Op))
	}
	if math.IsNaN(threshold.Value) || math.IsInf(threshold.Value, 0) {
		addWidgetError("threshold.value", "threshold value must be a finite number")
	}
}

func validateWidgetFormula(
	expressionText string,
	queryMeta map[string]parsedQueryMeta,
	widgetRange time.Duration,
	widgetRangeValid bool,
	widgetStep time.Duration,
	widgetStepSet bool,
	widgetStepValid bool,
	addWidgetError func(field, message string),
) []string {
	parsed, err := ParseFormula(expressionText)
	if err != nil {
		addWidgetError("formula", fmt.Sprintf("invalid formula %q: %v", expressionText, err))
		return nil
	}

	references := FormulaQueryRefs(parsed)
	if len(references) == 0 {
		addWidgetError("formula", "formula must reference at least one declared query")
		return nil
	}

	type resolvedOperand struct {
		name       string
		step       time.Duration
		stepSet    bool
		stepValid  bool
		rangeDur   time.Duration
		rangeValid bool
	}

	operands := make([]resolvedOperand, 0, len(references))
	for _, ref := range references {
		meta, exists := queryMeta[ref]
		if !exists {
			addWidgetError("formula", fmt.Sprintf("references undeclared query %q", ref))
			continue
		}

		operand := resolvedOperand{name: ref}
		if meta.stepSet {
			operand.step = meta.step
			operand.stepSet = true
			operand.stepValid = meta.stepValid
		} else if widgetStepSet {
			operand.step = widgetStep
			operand.stepSet = true
			operand.stepValid = widgetStepValid
		} else {
			operand.step = 0
			operand.stepSet = false
			operand.stepValid = true
		}

		if meta.rangeSet {
			operand.rangeDur = meta.rangeDur
			operand.rangeValid = meta.rangeValid
		} else {
			operand.rangeDur = widgetRange
			operand.rangeValid = widgetRangeValid
		}

		operands = append(operands, operand)
	}

	if len(operands) < 2 {
		return references
	}

	var firstStep *resolvedOperand
	stepMismatch := false
	for index := range operands {
		if !operands[index].stepValid {
			continue
		}
		if firstStep == nil {
			firstStep = &operands[index]
			continue
		}
		if operands[index].stepSet != firstStep.stepSet || operands[index].step != firstStep.step {
			stepMismatch = true
			break
		}
	}
	if stepMismatch {
		var descriptions []string
		for _, operand := range operands {
			if !operand.stepValid {
				continue
			}
			if operand.stepSet {
				descriptions = append(descriptions, fmt.Sprintf("%s=%s", operand.name, operand.step))
			} else {
				descriptions = append(descriptions, fmt.Sprintf("%s=default", operand.name))
			}
		}
		addWidgetError("formula", fmt.Sprintf("queries feeding formula resolve to different steps (%s)", strings.Join(descriptions, ", ")))
	}

	var firstRange *resolvedOperand
	rangeMismatch := false
	for index := range operands {
		if !operands[index].rangeValid {
			continue
		}
		if firstRange == nil {
			firstRange = &operands[index]
			continue
		}
		if operands[index].rangeDur != firstRange.rangeDur {
			rangeMismatch = true
			break
		}
	}
	if rangeMismatch {
		var descriptions []string
		for _, operand := range operands {
			if !operand.rangeValid {
				continue
			}
			descriptions = append(descriptions, fmt.Sprintf("%s=%s", operand.name, operand.rangeDur))
		}
		addWidgetError("formula", fmt.Sprintf("queries feeding formula resolve to different windows (%s)", strings.Join(descriptions, ", ")))
	}
	return references
}

func validateWidgetByType(
	widget Widget,
	hasQuery bool,
	hasFormula bool,
	hasInlineMetric bool,
	hasInlineSource bool,
	referencedQuery parsedQueryMeta,
	referencedQueryDeclared bool,
	formulaQueryRefs []string,
	queryMeta map[string]parsedQueryMeta,
	addWidgetError func(field, message string),
) {
	hasAnyDataSource := hasQuery || hasFormula || hasInlineMetric || hasInlineSource

	rejectMetricSources := func(typeName string) {
		if hasQuery {
			addWidgetError("query", fmt.Sprintf("%s widget does not accept query", typeName))
		}
		if hasFormula {
			addWidgetError("formula", fmt.Sprintf("%s widget does not accept formula", typeName))
		}
		if hasInlineMetric {
			addWidgetError("metric", fmt.Sprintf("%s widget does not accept metric", typeName))
		}
		if hasInlineSource {
			addWidgetError("source", fmt.Sprintf("%s widget does not accept source", typeName))
		}
	}

	switch widget.Type {
	case WidgetTypeStat:
		if !hasAnyDataSource {
			addWidgetError("query", "stat widget requires query, formula, or inline metric/source")
		}

	case WidgetTypeMeter:
		if !hasAnyDataSource {
			addWidgetError("query", "meter widget requires query, formula, or inline metric/source")
		}
		if widget.Of == nil {
			addWidgetError("of", "meter widget requires a positive denominator in of")
		}

	case WidgetTypeTimeseries:
		if !hasAnyDataSource {
			addWidgetError("query", "timeseries widget requires query, formula, or inline metric/source")
		}

	case WidgetTypeBar:
		if !hasAnyDataSource {
			addWidgetError("query", "bar widget requires query, formula, or inline metric/source")
		}

	case WidgetTypeHeatmap:
		if !hasAnyDataSource {
			addWidgetError("query", "heatmap widget requires query, formula, or inline metric")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", "heatmap widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("heatmap widget requires a metric query, but %q has source logs", widget.Query))
		}

	case WidgetTypeQuantileBand:
		if !hasQuery && !hasInlineMetric {
			addWidgetError("query", "quantile_band widget requires a metric query or inline metric")
		}
		if hasFormula {
			addWidgetError("formula", "quantile_band widget does not support formula")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", "quantile_band widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("quantile_band widget requires a metric query, but %q has source logs", widget.Query))
		}
		if widget.Agg != "" {
			addWidgetError("agg", "quantile_band widget uses aggs (a list of quantiles) rather than a single agg")
		}
		if len(widget.Aggs) > 0 {
			seenQuantiles := make(map[string]struct{}, len(widget.Aggs))
			for index, agg := range widget.Aggs {
				if !isPercentileAggregation(agg) {
					addWidgetError(fmt.Sprintf("aggs[%d]", index), fmt.Sprintf("quantile_band aggregation %q must be a percentile (p50, p90, p95, or p99)", agg))
					continue
				}
				if _, dup := seenQuantiles[agg]; dup {
					addWidgetError(fmt.Sprintf("aggs[%d]", index), fmt.Sprintf("duplicate quantile aggregation %q", agg))
				}
				seenQuantiles[agg] = struct{}{}
			}
			if len(seenQuantiles) < 2 {
				addWidgetError("aggs", "quantile_band aggs must include at least two distinct percentiles")
			}
		}

	case WidgetTypeStackedArea:
		if !hasAnyDataSource {
			addWidgetError("query", "stacked_area widget requires query, formula, or inline metric")
		}
		effectiveAgg := widget.Agg
		if effectiveAgg == "" && referencedQueryDeclared {
			effectiveAgg = referencedQuery.agg
		}
		if effectiveAgg != "" {
			if isValidAggregation(effectiveAgg) && !isAdditiveAggregation(effectiveAgg) {
				if isPercentileAggregation(effectiveAgg) {
					addWidgetError("agg", fmt.Sprintf("stacked_area does not allow percentile aggregation %q; only sum, count, and rate are additive", effectiveAgg))
				} else {
					addWidgetError("agg", fmt.Sprintf("stacked_area does not allow non-additive aggregation %q; only sum, count, and rate are additive", effectiveAgg))
				}
			}
		} else {
			isMetricBacked := hasInlineMetric || (referencedQueryDeclared && referencedQuery.source == QuerySourceMetrics)
			if isMetricBacked && !hasFormula {
				addWidgetError("agg", "stacked_area requires an additive aggregation (sum, count, or rate)")
			}
		}
		if hasFormula {
			for _, ref := range formulaQueryRefs {
				meta, exists := queryMeta[ref]
				if !exists || meta.agg == "" || !isValidAggregation(meta.agg) || isAdditiveAggregation(meta.agg) {
					continue
				}
				if isPercentileAggregation(meta.agg) {
					addWidgetError("formula", fmt.Sprintf("stacked_area formula references query %q with percentile aggregation %q; only sum, count, and rate are additive", ref, meta.agg))
				} else {
					addWidgetError("formula", fmt.Sprintf("stacked_area formula references query %q with non-additive aggregation %q; only sum, count, and rate are additive", ref, meta.agg))
				}
			}
		}

	case WidgetTypeHistogram:
		if !hasQuery && !hasInlineMetric {
			addWidgetError("query", "histogram widget requires a metric query or inline metric")
		}
		if hasFormula {
			addWidgetError("formula", "histogram widget does not support formula")
		}
		if hasInlineSource && widget.Source == QuerySourceLogs {
			addWidgetError("source", "histogram widget requires a metric source, not logs")
		}
		if referencedQueryDeclared && referencedQuery.source == QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("histogram widget requires a metric query, but %q has source logs", widget.Query))
		}

	case WidgetTypeLogVolume:
		if hasFormula {
			addWidgetError("formula", "log_volume widget does not accept formula")
		}
		if hasInlineMetric {
			addWidgetError("metric", "log_volume widget does not accept metric")
		}
		if hasInlineSource && widget.Source != QuerySourceLogs {
			addWidgetError("source", "log_volume widget only supports source logs")
		}
		if referencedQueryDeclared && referencedQuery.source != QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("log_volume widget requires a log query, but %q is a metric query", widget.Query))
		}

	case WidgetTypeLogStream:
		if hasFormula {
			addWidgetError("formula", "log_stream widget does not accept formula")
		}
		if hasInlineMetric {
			addWidgetError("metric", "log_stream widget does not accept metric")
		}
		if hasInlineSource && widget.Source != QuerySourceLogs {
			addWidgetError("source", "log_stream widget only supports source logs")
		}
		if referencedQueryDeclared && referencedQuery.source != QuerySourceLogs {
			addWidgetError("query", fmt.Sprintf("log_stream widget requires a log query, but %q is a metric query", widget.Query))
		}

	case WidgetTypeAlertStatus:
		rejectMetricSources(string(WidgetTypeAlertStatus))

	case WidgetTypeAlertList:
		rejectMetricSources(string(WidgetTypeAlertList))

	case WidgetTypeIssueList:
		rejectMetricSources(string(WidgetTypeIssueList))

	case WidgetTypeTransactions:
		rejectMetricSources(string(WidgetTypeTransactions))

	case WidgetTypeSessionHealth:
		rejectMetricSources(string(WidgetTypeSessionHealth))

	case WidgetTypeNote:
		rejectMetricSources(string(WidgetTypeNote))
		if strings.TrimSpace(widget.Markdown) == "" {
			addWidgetError("markdown", "note widget requires non-empty markdown")
		}
	}
}

func parsePositiveDuration(raw string) (time.Duration, error) {
	duration, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", raw)
	}
	return duration, nil
}

func isValidRowHeight(height RowHeight) bool {
	return height == RowHeightCompact || height == RowHeightMedium || height == RowHeightTall
}

func isValidAlertTakeover(level AlertTakeoverLevel) bool {
	switch level {
	case AlertTakeoverNone, AlertTakeoverInfo, AlertTakeoverWarning, AlertTakeoverCritical:
		return true
	default:
		return false
	}
}

func isValidClockTime(raw string) bool {
	if !clockTimePattern.MatchString(raw) {
		return false
	}
	hours, err := strconv.Atoi(raw[:2])
	if err != nil || hours < 0 || hours > 23 {
		return false
	}
	minutes, err := strconv.Atoi(raw[3:5])
	if err != nil || minutes < 0 || minutes > 59 {
		return false
	}
	return true
}

func isValidAggregation(agg string) bool {
	return slices.Contains(validMetricAggregations, agg)
}

func isPercentileAggregation(agg string) bool {
	switch agg {
	case "p50", "p90", "p95", "p99":
		return true
	default:
		return false
	}
}

func isAdditiveAggregation(agg string) bool {
	switch agg {
	case "sum", "count", "rate":
		return true
	default:
		return false
	}
}

func isValidLogLevel(level string) bool {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace", "debug", "info", "warn", "warning", "error", "fatal":
		return true
	default:
		return false
	}
}

func isValidAlertState(state string) bool {
	switch state {
	case "firing", "pending", "ok":
		return true
	default:
		return false
	}
}

func isValidIssueStatus(status string) bool {
	switch status {
	case "unresolved", "resolved", "ignored":
		return true
	default:
		return false
	}
}

func isValidIssueOrderBy(orderBy IssueOrderBy) bool {
	switch orderBy {
	case IssueOrderByEvents, IssueOrderByLastSeen, IssueOrderByFirstSeen:
		return true
	default:
		return false
	}
}

// extractVariableRefs returns distinct $name interpolation references in
// first-appearance order. Escaped $$ pairs are treated as literal dollar signs.
func extractVariableRefs(input string) []string {
	if !strings.Contains(input, "$") {
		return nil
	}
	seen := make(map[string]struct{})
	var references []string
	index := 0
	for index < len(input) {
		if input[index] != '$' {
			index++
			continue
		}
		if index+1 < len(input) && input[index+1] == '$' {
			index += 2
			continue
		}
		start := index + 1
		if start >= len(input) || !isIdentStart(input[start]) {
			index++
			continue
		}
		end := start + 1
		for end < len(input) && isIdentContinue(input[end]) {
			end++
		}
		name := input[start:end]
		if _, exists := seen[name]; !exists {
			seen[name] = struct{}{}
			references = append(references, name)
		}
		index = end
	}
	return references
}
