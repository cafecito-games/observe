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
	leafSet := make(map[string]struct{}, len(queryMeta))
	for queryName := range queryMeta {
		leafSet[queryName] = struct{}{}
	}

	expressions := make(map[string]formula.Expr, len(names))
	perFormulaErrors := make(map[string][]ValidationError, len(names))
	for _, name := range names {
		expressions[name] = nil
		fieldPrefix := fmt.Sprintf("formulas.%s", name)
		addFormulaError := func(message string) {
			perFormulaErrors[name] = append(perFormulaErrors[name], ValidationError{
				Field:   fieldPrefix,
				Message: message,
			})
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

		expressions[name] = parsed
	}

	graph := formula.ResolveGraph(expressions, leafSet)

	for _, name := range names {
		for _, validationErr := range perFormulaErrors[name] {
			addError(validationErr)
		}
		parsed := expressions[name]
		if parsed == nil {
			continue
		}
		fieldPrefix := fmt.Sprintf("formulas.%s", name)
		issues := graph.Issues[name]
		reportFormulaRefIssues(issues, func(message string) {
			addError(ValidationError{Field: fieldPrefix, Message: message})
		})
		formulaMeta[name] = parsedFormulaMeta{
			expression: parsed,
			usable:     len(issues) == 0 && !graph.Cyclic[name],
		}
	}

	for _, cycle := range graph.Cycles {
		addError(ValidationError{
			Field:   fmt.Sprintf("formulas.%s", cycle[0]),
			Message: fmt.Sprintf("formula reference cycle: %s", strings.Join(cycle, " -> ")),
		})
	}

	for _, name := range graph.Order {
		meta, exists := formulaMeta[name]
		if !exists || !meta.usable {
			continue
		}
		for _, referenced := range graph.DirectFormulas[name] {
			referencedMeta, referencedExists := formulaMeta[referenced]
			if !referencedExists || !referencedMeta.usable {
				meta.usable = false
				break
			}
		}
		if meta.usable {
			meta.leafQueries = graph.Leaves[name]
		}
		formulaMeta[name] = meta
	}

	for _, name := range names {
		meta, exists := formulaMeta[name]
		if !exists || !meta.usable {
			continue
		}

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

// reportFormulaRefIssues formats unresolved or reserved formula reference
// diagnostics returned by the shared formula reference-graph primitive.
func reportFormulaRefIssues(issues []formula.RefIssue, addFormulaError func(message string)) {
	for _, issue := range issues {
		if issue.Kind == formula.RefReserved {
			addFormulaError(fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a name", issue.Name))
		} else {
			addFormulaError(fmt.Sprintf("references undeclared query or formula %q", issue.Name))
		}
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
	leafSet := make(map[string]struct{}, len(queryMeta))
	for queryName := range queryMeta {
		leafSet[queryName] = struct{}{}
	}
	formulaSet := make(map[string]struct{}, len(declaredFormulas))
	for formulaName := range declaredFormulas {
		formulaSet[formulaName] = struct{}{}
	}

	classified := formula.ClassifyRefs(expression, leafSet, formulaSet)
	reportFormulaRefIssues(classified.Issues, addFormulaError)
	return classified.Leaves, classified.Formulas, len(classified.Issues) == 0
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
