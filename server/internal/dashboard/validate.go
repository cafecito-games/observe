// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/dashboard/formula"
	"github.com/cafecito-games/observe/server/internal/model"
)

// UnsupportedVersionError is returned when a submitted document carries a
// schema version newer than the server supports.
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
	SectionID   string `json:"section_id,omitempty"`
	RowIndex    *int   `json:"row_index,omitempty"`
	WidgetIndex *int   `json:"widget_index,omitempty"`
	Field       string `json:"field,omitempty"`
	Message     string `json:"message"`
	Cause       error  `json:"-"`
}

// Error formats the validation error with section id, row index, widget index,
// and field when present.
func (e ValidationError) Error() string {
	return formatFinding(e.SectionID, e.RowIndex, e.WidgetIndex, e.Field, e.Message)
}

// formatFinding renders the location of a validation error or warning followed
// by its message.
func formatFinding(sectionID string, rowIndex, widgetIndex *int, field, message string) string {
	var location []string
	if sectionID != "" {
		location = append(location, fmt.Sprintf("section %q", sectionID))
	}
	if rowIndex != nil {
		location = append(location, fmt.Sprintf("row %d", *rowIndex))
	}
	if widgetIndex != nil {
		location = append(location, fmt.Sprintf("widget %d", *widgetIndex))
	}

	prefix := strings.Join(location, " ")
	switch {
	case prefix != "" && field != "":
		return fmt.Sprintf("%s (%s): %s", prefix, field, message)
	case prefix != "":
		return fmt.Sprintf("%s: %s", prefix, message)
	case field != "":
		return fmt.Sprintf("%s: %s", field, message)
	default:
		return message
	}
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

// ValidationWarning describes an advisory finding that does not make a
// dashboard invalid. Warnings never block a save: Validate stays fail-closed
// and reports only genuine errors, while Lint reports conventions a board is
// free to ignore.
type ValidationWarning struct {
	SectionID   string `json:"section_id,omitempty"`
	RowIndex    *int   `json:"row_index,omitempty"`
	WidgetIndex *int   `json:"widget_index,omitempty"`
	Field       string `json:"field,omitempty"`
	Message     string `json:"message"`
}

// String formats the warning with section id, row index, widget index, and
// field when present. A warning is deliberately not an error: nothing should
// be able to return one where a validation failure is expected.
func (w ValidationWarning) String() string {
	return formatFinding(w.SectionID, w.RowIndex, w.WidgetIndex, w.Field, w.Message)
}

// ValidationWarnings collects every advisory finding in a dashboard document.
type ValidationWarnings []ValidationWarning

// String joins all warning messages separated by newlines.
func (w ValidationWarnings) String() string {
	lines := make([]string, len(w))
	for index, item := range w {
		lines[index] = item.String()
	}
	return strings.Join(lines, "\n")
}

// Validate checks the dashboard document fail-closed against LatestVersion and
// returns every validation error found, never stopping at the first.
func (d Dashboard) Validate() error {
	return d.validateWithMaxVersion(LatestVersion)
}

// Lint returns advisory findings for a dashboard that already validates. It is
// independent of Validate so that a board is never rejected for a convention,
// and it is safe to call on a document that does not validate.
func (d Dashboard) Lint() ValidationWarnings {
	var warnings ValidationWarnings

	for _, section := range d.Sections {
		for rowIndex, row := range section.Rows {
			for widgetIndex, widget := range row.Widgets {
				if widget.Formula == "" || widget.Unit != "" {
					continue
				}
				expression, err := formula.Parse(widget.Formula)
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
					Field:       "unit",
					Message:     "formula divides but no unit is set; a ratio is dimensionless, so set unit (for example \"%\") to say what the number means",
				})
			}
		}
	}

	return warnings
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

type parsedQueryMeta struct {
	source     QuerySource
	step       time.Duration
	stepSet    bool
	stepValid  bool
	rangeDur   time.Duration
	rangeSet   bool
	rangeValid bool
	agg        string
	groupBy    []string
	top        int
}

// parsedFormulaMeta holds a declared named formula resolved down to the leaf
// queries it reads, so a widget referencing it inherits the same step, window,
// and grouping checks as one that spells the arithmetic out inline.
type parsedFormulaMeta struct {
	expression  formula.Expr
	leafQueries []string
	usable      bool
}

func (d Dashboard) validateWithMaxVersion(maxVersion int) error {
	var errs ValidationErrors

	addError := func(err ValidationError) {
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

	formulaMeta := d.validateFormulas(queryMeta, boardRange, boardRangeValid, addError)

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
					_, isFormula := d.Formulas[widget.Query]
					switch {
					case exists:
						referencedQuery = meta
						referencedQueryDeclared = true
					case isFormula:
						addWidgetError("query", fmt.Sprintf("%q is a formula, not a query; reference it with formula: instead of query:", widget.Query))
					default:
						addWidgetError("query", fmt.Sprintf("references undeclared query %q", widget.Query))
					}
				}

				var formulaQueryRefs []string
				if hasFormula {
					if len(widget.GroupBy) > 0 {
						addWidgetError("group_by", "group_by is not valid on a formula widget; group the queries the formula references")
					}
					formulaQueryRefs = validateWidgetFormula(
						widget.Formula,
						queryMeta,
						formulaMeta,
						d.Formulas,
						formulaOperandContext{
							rangeDur:   widgetRange,
							rangeValid: widgetRangeValid,
							step:       widgetStep,
							stepSet:    widgetStepSet,
							stepValid:  widgetStepValid,
						},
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
	seenDimensions := make(map[string]struct{}, len(widget.GroupBy))
	for groupIndex, dim := range widget.GroupBy {
		if strings.TrimSpace(dim) == "" {
			addWidgetError(fmt.Sprintf("group_by[%d]", groupIndex), "group_by dimension must not be empty")
			continue
		}
		if _, duplicate := seenDimensions[dim]; duplicate {
			addWidgetError(fmt.Sprintf("group_by[%d]", groupIndex), fmt.Sprintf("duplicate group_by dimension %q", dim))
			continue
		}
		seenDimensions[dim] = struct{}{}
	}
	if widget.AggOrder != "" {
		switch {
		case !IsValidAggOrder(widget.AggOrder):
			addWidgetError("agg_order", fmt.Sprintf("unsupported agg_order %q (must be %q or %q)", widget.AggOrder, AggOrderBefore, AggOrderAfter))
		case widget.Type != WidgetTypeStat && widget.Type != WidgetTypeMeter:
			addWidgetError("agg_order", "agg_order only applies to stat and meter widgets, which reduce a series to one number")
		case widget.Formula == "":
			addWidgetError("agg_order", "agg_order only applies to a widget with a formula")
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

// validateFormulas checks every declared named formula and resolves it to the
// leaf queries it reads. Names are visited in sorted order so that a board
// with several problems reports them the same way every time.
func (d Dashboard) validateFormulas(
	queryMeta map[string]parsedQueryMeta,
	boardRange time.Duration,
	boardRangeValid bool,
	addError func(ValidationError),
) map[string]parsedFormulaMeta {
	formulaMeta := make(map[string]parsedFormulaMeta, len(d.Formulas))
	if len(d.Formulas) == 0 {
		return formulaMeta
	}

	names := slices.Sorted(maps.Keys(d.Formulas))
	directFormulaRefs := make(map[string][]string, len(names))

	for _, name := range names {
		fieldPrefix := fmt.Sprintf("formulas.%s", name)
		addFormulaError := func(message string) {
			addError(ValidationError{Field: fieldPrefix, Message: message})
		}

		switch {
		case !IsValidQueryName(name):
			addFormulaError(fmt.Sprintf("invalid formula name %q (must match %s)", name, queryNamePattern.String()))
			continue
		case formula.IsReservedName(name):
			addFormulaError(fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a formula name", name))
			continue
		}
		if _, clash := queryMeta[name]; clash {
			addFormulaError(fmt.Sprintf("%q is already declared as a query; a name may be a query or a formula, not both", name))
			continue
		}

		parsed, err := formula.Parse(d.Formulas[name])
		if err != nil {
			addFormulaError(err.Error())
			continue
		}
		if _, err := formula.Fold(parsed); err != nil {
			addFormulaError(err.Error())
			continue
		}
		if len(formula.QueryRefs(parsed)) == 0 {
			addFormulaError("formula must reference at least one declared query")
			continue
		}

		_, referencedFormulas, resolved := classifyFormulaRefs(parsed, queryMeta, d.Formulas, addFormulaError)
		directFormulaRefs[name] = referencedFormulas
		formulaMeta[name] = parsedFormulaMeta{expression: parsed, usable: resolved}
	}

	rejectFormulaCycles(names, directFormulaRefs, formulaMeta, addError)

	for _, name := range names {
		meta, exists := formulaMeta[name]
		if !exists || !meta.usable {
			continue
		}
		meta.leafQueries = expandFormulaLeaves(name, d.Formulas, queryMeta, formulaMeta)
		formulaMeta[name] = meta

		fieldPrefix := fmt.Sprintf("formulas.%s", name)
		// A named formula has no widget, so only an explicitly declared step
		// counts: an operand that leaves step to the widget cannot be proven to
		// line up with one that pins it.
		checkOperandAgreement(
			resolveFormulaOperands(meta.leafQueries, queryMeta, formulaOperandContext{
				rangeDur:   boardRange,
				rangeValid: boardRangeValid,
				stepValid:  true,
			}),
			func(message string) {
				addError(ValidationError{Field: fieldPrefix, Message: message})
			},
		)
	}

	return formulaMeta
}

// rejectFormulaCycles reports every reference cycle among named formulas and
// marks each formula that sits on or depends on one unusable, so that leaf
// expansion cannot recurse forever.
func rejectFormulaCycles(
	names []string,
	directFormulaRefs map[string][]string,
	formulaMeta map[string]parsedFormulaMeta,
	addError func(ValidationError),
) {
	const (
		unvisited = 0
		onStack   = 1
		done      = 2
	)
	state := make(map[string]int, len(names))
	reported := make(map[string]struct{}, len(names))
	var stack []string

	var visit func(name string) bool
	visit = func(name string) bool {
		switch state[name] {
		case onStack:
			cycleStart := slices.Index(stack, name)
			if cycleStart < 0 {
				return true
			}
			path := append(slices.Clone(stack[cycleStart:]), name)
			if _, already := reported[path[0]]; !already {
				for _, member := range path {
					reported[member] = struct{}{}
				}
				addError(ValidationError{
					Field:   fmt.Sprintf("formulas.%s", path[0]),
					Message: fmt.Sprintf("formula reference cycle: %s", strings.Join(path, " -> ")),
				})
			}
			return true
		case done:
			_, onCycle := reported[name]
			if onCycle {
				return true
			}
			meta, exists := formulaMeta[name]
			return exists && !meta.usable
		}

		state[name] = onStack
		stack = append(stack, name)
		cyclic := false
		for _, reference := range directFormulaRefs[name] {
			if visit(reference) {
				cyclic = true
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done

		if cyclic {
			if meta, exists := formulaMeta[name]; exists {
				meta.usable = false
				formulaMeta[name] = meta
			}
		}
		return cyclic
	}

	for _, name := range names {
		if state[name] == unvisited {
			visit(name)
		}
	}
}

// expandFormulaLeaves returns the leaf queries a named formula reads, following
// references through other named formulas, in first-appearance order.
func expandFormulaLeaves(
	name string,
	declaredFormulas map[string]string,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
) []string {
	var leaves []string
	visited := make(map[string]struct{})

	var walk func(current string)
	walk = func(current string) {
		if _, seen := visited[current]; seen {
			return
		}
		visited[current] = struct{}{}
		meta, exists := formulaMeta[current]
		if !exists || meta.expression == nil {
			return
		}
		for _, reference := range formula.QueryRefs(meta.expression) {
			if _, isQuery := queryMeta[reference]; isQuery {
				leaves = append(leaves, reference)
				continue
			}
			if _, isFormula := declaredFormulas[reference]; isFormula {
				walk(reference)
			}
		}
	}
	walk(name)

	return dedupeInOrder(leaves)
}

// resolvedOperand is a leaf query feeding a formula, with its step, window,
// and grouping resolved against the widget that renders it.
type resolvedOperand struct {
	name       string
	step       time.Duration
	stepSet    bool
	stepValid  bool
	rangeDur   time.Duration
	rangeValid bool
	groupBy    []string
	top        int
}

// formulaOperandContext carries the defaults a formula's leaf queries inherit
// when they do not set their own. A named formula is validated without a
// widget, so stepSet is false and only explicitly declared steps are compared.
type formulaOperandContext struct {
	rangeDur   time.Duration
	rangeValid bool
	step       time.Duration
	stepSet    bool
	stepValid  bool
}

// resolveFormulaOperands resolves each leaf query against the inherited
// context. Names absent from queryMeta are skipped: the caller has already
// reported them.
func resolveFormulaOperands(leaves []string, queryMeta map[string]parsedQueryMeta, context formulaOperandContext) []resolvedOperand {
	operands := make([]resolvedOperand, 0, len(leaves))
	for _, name := range leaves {
		meta, exists := queryMeta[name]
		if !exists {
			continue
		}

		operand := resolvedOperand{name: name, groupBy: meta.groupBy, top: meta.top}
		switch {
		case meta.stepSet:
			operand.step = meta.step
			operand.stepSet = true
			operand.stepValid = meta.stepValid
		case context.stepSet:
			operand.step = context.step
			operand.stepSet = true
			operand.stepValid = context.stepValid
		default:
			operand.stepValid = true
		}

		if meta.rangeSet {
			operand.rangeDur = meta.rangeDur
			operand.rangeValid = meta.rangeValid
		} else {
			operand.rangeDur = context.rangeDur
			operand.rangeValid = context.rangeValid
		}

		operands = append(operands, operand)
	}
	return operands
}

// checkOperandAgreement reports every way the leaf queries feeding one formula
// fail to line up into series that can be combined bucket by bucket.
func checkOperandAgreement(operands []resolvedOperand, addFormulaError func(message string)) {
	// Top-N ranks series by the operand's own values, which is not the same
	// ranking as the formula's, so the result would be the top slice of the
	// numerator rather than the top slice of the ratio.
	for _, operand := range operands {
		if operand.top != 0 {
			addFormulaError(fmt.Sprintf("query %q sets top, which would rank series before the formula is applied; set top on the widget instead", operand.name))
		}
	}

	if len(operands) < 2 {
		return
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
		addFormulaError(fmt.Sprintf("queries feeding formula resolve to different steps (%s)", strings.Join(descriptions, ", ")))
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
		addFormulaError(fmt.Sprintf("queries feeding formula resolve to different windows (%s)", strings.Join(descriptions, ", ")))
	}

	checkOperandGrouping(operands, addFormulaError)
}

// checkOperandGrouping requires every grouped operand to group by the same
// dimensions. An operand with no group_by resolves to a single series, which
// broadcasts across the grouped operand's series; two different groupings have
// no defined pairing, so they are rejected rather than guessed at.
func checkOperandGrouping(operands []resolvedOperand, addFormulaError func(message string)) {
	var (
		firstKey     string
		firstFound   bool
		mismatched   bool
		descriptions []string
	)
	for _, operand := range operands {
		if len(operand.groupBy) == 0 {
			continue
		}
		// Compact after sorting so the key is the dimension *set*: a repeated
		// dimension is reported where it is declared, and must not surface
		// again here as a phantom grouping conflict.
		key := strings.Join(slices.Compact(slices.Sorted(slices.Values(operand.groupBy))), "\x00")
		descriptions = append(descriptions, fmt.Sprintf("%s=[%s]", operand.name, strings.Join(operand.groupBy, ",")))
		if !firstFound {
			firstKey = key
			firstFound = true
			continue
		}
		if key != firstKey {
			mismatched = true
		}
	}
	if mismatched {
		addFormulaError(fmt.Sprintf("queries feeding formula group by different dimensions (%s)", strings.Join(descriptions, ", ")))
	}
}

// classifyFormulaRefs resolves the names an expression references into leaf
// queries and named formulas, reporting any that resolve to neither.
func classifyFormulaRefs(
	expression formula.Expr,
	queryMeta map[string]parsedQueryMeta,
	declaredFormulas map[string]string,
	addFormulaError func(message string),
) (queries []string, formulas []string, resolved bool) {
	resolved = true
	for _, reference := range formula.QueryRefs(expression) {
		_, isQuery := queryMeta[reference]
		_, isFormula := declaredFormulas[reference]
		switch {
		case isQuery:
			queries = append(queries, reference)
		case isFormula:
			formulas = append(formulas, reference)
		case formula.IsReservedName(reference):
			addFormulaError(fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a name", reference))
			resolved = false
		default:
			addFormulaError(fmt.Sprintf("references undeclared query or formula %q", reference))
			resolved = false
		}
	}
	return queries, formulas, resolved
}

// validateWidgetFormula parses and checks a widget's formula expression and
// returns the leaf queries it reads, following references into named formulas.
func validateWidgetFormula(
	expressionText string,
	queryMeta map[string]parsedQueryMeta,
	formulaMeta map[string]parsedFormulaMeta,
	declaredFormulas map[string]string,
	context formulaOperandContext,
	addWidgetError func(field, message string),
) []string {
	addFormulaError := func(message string) {
		addWidgetError("formula", message)
	}

	parsed, err := formula.Parse(expressionText)
	if err != nil {
		addFormulaError(fmt.Sprintf("invalid formula %q: %v", expressionText, err))
		return nil
	}
	if _, err := formula.Fold(parsed); err != nil {
		addFormulaError(err.Error())
		return nil
	}

	if len(formula.QueryRefs(parsed)) == 0 {
		addFormulaError("formula must reference at least one declared query")
		return nil
	}

	directQueries, directFormulas, resolved := classifyFormulaRefs(parsed, queryMeta, declaredFormulas, addFormulaError)
	if !resolved {
		return nil
	}

	leaves := directQueries
	for _, name := range directFormulas {
		meta, exists := formulaMeta[name]
		if !exists || !meta.usable {
			// The named formula is already reported at the board level; its
			// leaves are unknown, so the agreement checks cannot run.
			return nil
		}
		leaves = append(leaves, meta.leafQueries...)
	}
	leaves = dedupeInOrder(leaves)
	if len(leaves) == 0 {
		addFormulaError("formula must reference at least one declared query")
		return nil
	}

	checkOperandAgreement(resolveFormulaOperands(leaves, queryMeta, context), addFormulaError)
	return leaves
}

// dedupeInOrder removes repeats while keeping first-appearance order, so that
// diagnostics and operand lists stay deterministic.
func dedupeInOrder(names []string) []string {
	if len(names) < 2 {
		return names
	}
	seen := make(map[string]struct{}, len(names))
	deduped := make([]string, 0, len(names))
	for _, name := range names {
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		deduped = append(deduped, name)
	}
	return deduped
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
	return slices.Contains(model.MetricAggregations, agg)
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
	switch model.IssueStatus(status) {
	case model.IssueStatusUnresolved, model.IssueStatusResolved, model.IssueStatusIgnored:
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
		if start >= len(input) || !isVarIdentStart(input[start]) {
			index++
			continue
		}
		end := start + 1
		for end < len(input) && isVarIdentContinue(input[end]) {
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

func isVarIdentStart(character byte) bool {
	return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || character == '_'
}

func isVarIdentContinue(character byte) bool {
	return isVarIdentStart(character) || (character >= '0' && character <= '9')
}
