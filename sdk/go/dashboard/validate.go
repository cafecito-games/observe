// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboard

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
)

// Validate checks the dashboard document fail-closed against LatestVersion and
// returns every validation error found, never stopping at the first.
func (d Dashboard) Validate() error {
	return d.validateWithMaxVersion(LatestVersion)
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

	declaredVariables := d.validateVariables(addError)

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

	queryMeta := d.validateQueries(boardRange, boardRangeValid, validateVarRefs, addError)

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

				if widget.Type == WidgetTypeServiceGraph && strings.TrimSpace(cmp.Or(widget.Project, d.Project)) == "" {
					addWidgetError("project", "service_graph requires a widget or dashboard project")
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

				formulaContext := formulaOperandContext{
					rangeDur:   widgetRange,
					rangeValid: widgetRangeValid,
					step:       widgetStep,
					stepSet:    widgetStepSet,
					stepValid:  widgetStepValid,
				}

				var formulaQueryRefs []string
				if hasFormula {
					if len(widget.GroupBy) > 0 && widget.Type != WidgetTypeTable {
						addWidgetError("group_by", "group_by is not valid on a formula widget; group the queries the formula references")
					}
					formulaQueryRefs = validateWidgetFormula(
						widget.Formula,
						queryMeta,
						formulaMeta,
						d.Formulas,
						formulaContext,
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
					formulaMeta,
					d.Formulas,
					formulaContext,
					addWidgetError,
				)
				validateWidgetAnnotations(widget, queryMeta, d.Formulas, addWidgetError)
			}
		}
	}

	d.validateGlance(seenSectionIDs, addError)

	if len(errs) == 0 {
		return nil
	}
	return errs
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
	return slices.Contains(IssueStatuses, status)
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

// validateVariables checks every declared template variable and returns the
// set of names that may be referenced as $name elsewhere in the document.
func (d Dashboard) validateVariables(addError func(ValidationError)) map[string]struct{} {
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
	return declaredVariables
}

// validateGlance checks the chromeless glance-mode configuration against the
// sections the document actually declares.
func (d Dashboard) validateGlance(seenSectionIDs map[string]struct{}, addError func(ValidationError)) {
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
}
