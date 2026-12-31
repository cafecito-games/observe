// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	minBatchStep = 10 * time.Second
)

type plannedQuery struct {
	name            string
	source          dashboard.QuerySource
	project         string
	metric          string
	search          string
	levels          []string
	where           map[string]string
	groupBy         []string
	sortedGroupBy   []string
	effectiveAgg    string
	groupKey        string
	whereKey        string
	levelsKey       string
	groupByCacheKey string
}

type plannedFormula struct {
	name        string
	expression  string
	output      model.BatchMetricOutput
	agg         string
	aggOrder    dashboard.AggOrder
	top         int
	compare     dashboard.CompareMode
	leafRefs    []string
	groupedDims []string
	subProgram  *formula.Program
}

type batchPlan struct {
	from                      time.Time
	to                        time.Time
	step                      time.Duration
	stepExplicit              bool
	windowSeconds             float64
	includeQueries            bool
	hasComparePrevious        bool
	hasComparePreviousMetrics bool
	prevFrom                  time.Time
	prevTo                    time.Time
	queries                   []plannedQuery
	queryByName               map[string]*plannedQuery
	formulas                  []plannedFormula
	formulaByName             map[string]*plannedFormula
	program                   *formula.Program
	seriesProgram             *formula.Program
	prevSeriesProgram         *formula.Program
	needsCurrentSeries        bool
	needsPrevSeries           bool
	needsMetrics              bool
	needsLogs                 bool
}

func planBatch(req model.BatchMetricsRequest) (*batchPlan, error) {
	if req.From.IsZero() || req.To.IsZero() {
		return nil, &ValidationError{
			Field:   "from",
			Message: "batch request requires non-zero 'from' and 'to' timestamps",
		}
	}
	from := req.From.UTC()
	to := req.To.UTC()
	if !to.After(from) {
		return nil, &ValidationError{
			Field:   "to",
			Message: "'to' must be after 'from'",
		}
	}
	if req.Step < 0 {
		return nil, &ValidationError{
			Field:   "step",
			Message: "'step' must be positive",
		}
	}
	stepExplicit := req.Step > 0
	step := req.Step
	if step == 0 {
		step = defaultStepForRange(to.Sub(from))
	}
	if step < minBatchStep {
		step = minBatchStep
	}
	if step%time.Second != 0 {
		return nil, &ValidationError{
			Field:   "step",
			Message: "'step' must be a whole number of seconds",
		}
	}

	if len(req.Queries) == 0 && len(req.Formulas) == 0 {
		return nil, &ValidationError{
			Field:   "queries",
			Message: "batch request must declare at least one query or formula",
		}
	}
	if len(req.Queries) == 0 {
		return nil, &ValidationError{
			Field:   "queries",
			Message: "batch request must declare at least one query",
		}
	}
	if len(req.Formulas) == 0 && !req.IncludeQueries {
		return nil, &ValidationError{
			Field:   "formulas",
			Message: "batch request must declare at least one formula when include_queries is false",
		}
	}
	if len(req.Queries) > model.MaxBatchQueries {
		return nil, &ValidationError{
			Field:   "queries",
			Message: fmt.Sprintf("batch request has %d queries, exceeding maximum of %d", len(req.Queries), model.MaxBatchQueries),
		}
	}
	if len(req.Formulas) > model.MaxBatchFormulas {
		return nil, &ValidationError{
			Field:   "formulas",
			Message: fmt.Sprintf("batch request has %d formulas, exceeding maximum of %d", len(req.Formulas), model.MaxBatchFormulas),
		}
	}

	plan := &batchPlan{
		from:           from,
		to:             to,
		step:           step,
		stepExplicit:   stepExplicit,
		windowSeconds:  to.Sub(from).Seconds(),
		includeQueries: req.IncludeQueries,
		queries:        make([]plannedQuery, len(req.Queries)),
		queryByName:    make(map[string]*plannedQuery, len(req.Queries)),
		formulas:       make([]plannedFormula, len(req.Formulas)),
		formulaByName:  make(map[string]*plannedFormula, len(req.Formulas)),
	}

	declaredNames := make(map[string]string, len(req.Queries)+len(req.Formulas))
	leafNames := make([]string, 0, len(req.Queries))

	for index, rawQuery := range req.Queries {
		planned, err := validateQuery(index, rawQuery, declaredNames)
		if err != nil {
			return nil, err
		}
		declaredNames[planned.name] = "query"
		plan.queries[index] = planned
		plan.queryByName[planned.name] = &plan.queries[index]
		leafNames = append(leafNames, planned.name)
	}

	expressions := make(map[string]string, len(req.Formulas))
	for index, rawFormula := range req.Formulas {
		planned, err := validateFormulaHeader(index, rawFormula, declaredNames)
		if err != nil {
			return nil, err
		}
		declaredNames[planned.name] = "formula"
		plan.formulas[index] = planned
		plan.formulaByName[planned.name] = &plan.formulas[index]
		expressions[planned.name] = planned.expression
		if planned.compare == dashboard.ComparePreviousWindow {
			plan.hasComparePrevious = true
		}
	}

	if plan.hasComparePrevious {
		window := to.Sub(from)
		prevFrom := from.Add(-window)
		if !prevFrom.Before(from) {
			return nil, &ValidationError{
				Field:   "from",
				Message: "previous comparison window underflows timestamp bounds",
			}
		}
		plan.prevFrom = prevFrom
		plan.prevTo = from
	}

	if len(plan.formulas) > 0 {
		program, err := formula.Compile(expressions, leafNames)
		if err != nil {
			return nil, translateCompileError(err)
		}
		plan.program = program

		directFormulaDeps := buildDirectFormulaDeps(program, plan.formulaByName)
		currentSeriesExprs := make(map[string]string)
		prevSeriesExprs := make(map[string]string)

		for index := range plan.formulas {
			item := &plan.formulas[index]
			item.leafRefs = program.LeafRefs(item.name)
			if len(item.leafRefs) == 0 {
				return nil, &ValidationError{
					Field:   fmt.Sprintf("formulas[%d].expression", index),
					Formula: item.name,
					Message: "formula must reference at least one declared query",
				}
			}

			groupedDims, err := validateFormulaGrouping(index, item.name, item.leafRefs, plan.queryByName)
			if err != nil {
				return nil, err
			}
			item.groupedDims = groupedDims

			subExprs := collectFormulaSubgraph(item.name, directFormulaDeps, expressions)
			subProgram, err := formula.Compile(subExprs, item.leafRefs)
			if err != nil {
				return nil, translateCompileError(err)
			}
			item.subProgram = subProgram

			if item.compare == dashboard.ComparePreviousWindow {
				for _, leafName := range item.leafRefs {
					if plan.queryByName[leafName].source != dashboard.QuerySourceLogs {
						plan.hasComparePreviousMetrics = true
						break
					}
				}
			}

			usesSeriesEval := item.output == model.BatchMetricOutputSeries ||
				(item.output == model.BatchMetricOutputScalar && item.aggOrder == dashboard.AggOrderAfter)
			if usesSeriesEval {
				plan.needsCurrentSeries = true
				maps.Copy(currentSeriesExprs, subExprs)
				if item.compare == dashboard.ComparePreviousWindow {
					plan.needsPrevSeries = true
					maps.Copy(prevSeriesExprs, subExprs)
				}
			}
		}

		if len(currentSeriesExprs) > 0 {
			seriesProgram, err := formula.Compile(currentSeriesExprs, leafNames)
			if err != nil {
				return nil, translateCompileError(err)
			}
			plan.seriesProgram = seriesProgram
		}
		if len(prevSeriesExprs) > 0 {
			prevSeriesProgram, err := formula.Compile(prevSeriesExprs, leafNames)
			if err != nil {
				return nil, translateCompileError(err)
			}
			plan.prevSeriesProgram = prevSeriesProgram
		}
	}

	// Determine which backend sources are actually needed during execution.
	usedQueryNames := make(map[string]struct{}, len(plan.queries))
	if plan.includeQueries {
		for index := range plan.queries {
			usedQueryNames[plan.queries[index].name] = struct{}{}
		}
	}
	for index := range plan.formulas {
		for _, leafName := range plan.formulas[index].leafRefs {
			usedQueryNames[leafName] = struct{}{}
		}
	}
	for queryName := range usedQueryNames {
		query := plan.queryByName[queryName]
		if query.source == dashboard.QuerySourceLogs {
			plan.needsLogs = true
		} else {
			plan.needsMetrics = true
		}
	}

	return plan, nil
}

func validateQuery(index int, raw model.BatchMetricQuery, declaredNames map[string]string) (plannedQuery, error) {
	prefix := fmt.Sprintf("queries[%d]", index)
	name := raw.Name
	if !dashboard.IsValidQueryName(name) {
		return plannedQuery{}, &ValidationError{
			Field:   prefix + ".name",
			Query:   name,
			Message: fmt.Sprintf("invalid query name %q", name),
		}
	}
	if formula.IsReservedName(name) {
		return plannedQuery{}, &ValidationError{
			Field:   prefix + ".name",
			Query:   name,
			Message: fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a query name", name),
		}
	}
	if existingKind, duplicate := declaredNames[name]; duplicate {
		return plannedQuery{}, &ValidationError{
			Field:   prefix + ".name",
			Query:   name,
			Message: fmt.Sprintf("duplicate name %q (already declared as a %s)", name, existingKind),
		}
	}

	if raw.Top != 0 {
		return plannedQuery{}, &ValidationError{
			Field:   prefix + ".top",
			Query:   name,
			Message: "top is forbidden on batch query operands; set top on the formula instead",
		}
	}

	source := raw.Source
	if source == "" {
		source = dashboard.QuerySourceMetrics
	}

	planned := plannedQuery{
		name:    name,
		source:  source,
		project: strings.TrimSpace(raw.Project),
	}

	switch source {
	case dashboard.QuerySourceMetrics:
		metric := strings.TrimSpace(raw.Metric)
		if metric == "" {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".metric",
				Query:   name,
				Message: "metric is required when source is metrics",
			}
		}
		if raw.Search != "" {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".q",
				Query:   name,
				Message: "q is only valid when source is logs",
			}
		}
		if len(raw.Levels) > 0 {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".levels",
				Query:   name,
				Message: "levels is only valid when source is logs",
			}
		}
		if raw.Agg != "" && !dashboard.IsValidAggregation(raw.Agg) {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".agg",
				Query:   name,
				Message: fmt.Sprintf("unsupported aggregation %q", raw.Agg),
			}
		}
		planned.metric = metric
		if raw.Agg != "" {
			planned.effectiveAgg = raw.Agg
		} else {
			planned.effectiveAgg = "avg"
		}

		if len(raw.GroupBy) > 0 {
			seenDims := make(map[string]struct{}, len(raw.GroupBy))
			groupBy := make([]string, 0, len(raw.GroupBy))
			for dimIndex, dim := range raw.GroupBy {
				if err := validateFilterKey(dim); err != nil {
					return plannedQuery{}, &ValidationError{
						Field:   fmt.Sprintf("%s.group_by[%d]", prefix, dimIndex),
						Query:   name,
						Message: fmt.Sprintf("invalid group_by dimension: %v", err),
					}
				}
				if _, duplicate := seenDims[dim]; duplicate {
					return plannedQuery{}, &ValidationError{
						Field:   fmt.Sprintf("%s.group_by[%d]", prefix, dimIndex),
						Query:   name,
						Message: fmt.Sprintf("duplicate group_by dimension %q", dim),
					}
				}
				seenDims[dim] = struct{}{}
				groupBy = append(groupBy, dim)
			}
			planned.groupBy = groupBy
			planned.sortedGroupBy = slices.Clone(groupBy)
			slices.Sort(planned.sortedGroupBy)
			planned.groupKey = encodeStringSlice(planned.sortedGroupBy)
			planned.groupByCacheKey = planned.groupKey
		}

	case dashboard.QuerySourceLogs:
		if raw.Metric != "" {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".metric",
				Query:   name,
				Message: "metric cannot be set when source is logs",
			}
		}
		if raw.Agg != "" {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".agg",
				Query:   name,
				Message: "agg cannot be set when source is logs",
			}
		}
		if len(raw.GroupBy) > 0 {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".group_by",
				Query:   name,
				Message: "group_by cannot be set when source is logs",
			}
		}
		planned.search = strings.TrimSpace(raw.Search)
		planned.effectiveAgg = "count"

		if len(raw.Levels) > 0 {
			seenLevels := make(map[string]struct{}, len(raw.Levels))
			levels := make([]string, 0, len(raw.Levels))
			for levelIndex, rawLevel := range raw.Levels {
				normalized := strings.ToLower(strings.TrimSpace(rawLevel))
				if !isValidLogLevel(normalized) {
					return plannedQuery{}, &ValidationError{
						Field:   fmt.Sprintf("%s.levels[%d]", prefix, levelIndex),
						Query:   name,
						Message: fmt.Sprintf("invalid log level %q", rawLevel),
					}
				}
				if _, duplicate := seenLevels[normalized]; duplicate {
					continue
				}
				seenLevels[normalized] = struct{}{}
				levels = append(levels, normalized)
			}
			slices.Sort(levels)
			planned.levels = levels
			planned.levelsKey = encodeStringSlice(levels)
		}

	default:
		return plannedQuery{}, &ValidationError{
			Field:   prefix + ".source",
			Query:   name,
			Message: fmt.Sprintf("unsupported query source %q (must be %q or %q)", raw.Source, dashboard.QuerySourceMetrics, dashboard.QuerySourceLogs),
		}
	}

	if len(raw.Where) > 0 {
		whereCopy := make(map[string]string, len(raw.Where))
		sortedKeys := slices.Sorted(maps.Keys(raw.Where))
		var (
			hasEnv         bool
			envVal         string
			hasEnvironment bool
			environmentVal string
		)
		for _, key := range sortedKeys {
			if err := validateFilterKey(key); err != nil {
				return plannedQuery{}, &ValidationError{
					Field:   prefix + ".where",
					Query:   name,
					Message: fmt.Sprintf("invalid where filter key: %v", err),
				}
			}
			value := raw.Where[key]
			switch key {
			case "env":
				hasEnv = true
				envVal = value
			case "environment":
				hasEnvironment = true
				environmentVal = value
			}
			whereCopy[key] = value
		}
		if source == dashboard.QuerySourceLogs && hasEnv && hasEnvironment && envVal != environmentVal {
			return plannedQuery{}, &ValidationError{
				Field:   prefix + ".where",
				Query:   name,
				Message: fmt.Sprintf("conflicting 'env' and 'environment' filters: %q and %q", envVal, environmentVal),
			}
		}
		planned.where = whereCopy
		planned.whereKey = encodeStringMap(whereCopy, sortedKeys)
	}

	return planned, nil
}

func validateFormulaHeader(index int, raw model.BatchMetricFormula, declaredNames map[string]string) (plannedFormula, error) {
	prefix := fmt.Sprintf("formulas[%d]", index)
	name := raw.Name
	if !dashboard.IsValidQueryName(name) {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".name",
			Formula: name,
			Message: fmt.Sprintf("invalid formula name %q", name),
		}
	}
	if formula.IsReservedName(name) {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".name",
			Formula: name,
			Message: fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a formula name", name),
		}
	}
	if existingKind, duplicate := declaredNames[name]; duplicate {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".name",
			Formula: name,
			Message: fmt.Sprintf("duplicate name %q (already declared as a %s)", name, existingKind),
		}
	}

	if strings.TrimSpace(raw.Expression) == "" {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".expression",
			Formula: name,
			Message: "expression is required",
		}
	}

	output := raw.Output
	if output == "" {
		output = model.BatchMetricOutputSeries
	}
	if output != model.BatchMetricOutputSeries && output != model.BatchMetricOutputScalar {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".output",
			Formula: name,
			Message: fmt.Sprintf("unsupported output %q (must be %q or %q)", raw.Output, model.BatchMetricOutputSeries, model.BatchMetricOutputScalar),
		}
	}

	agg := raw.Agg
	if agg != "" && !dashboard.IsValidAggregation(agg) {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".agg",
			Formula: name,
			Message: fmt.Sprintf("unsupported aggregation %q", agg),
		}
	}
	effectiveAgg := agg
	if effectiveAgg == "" {
		effectiveAgg = "avg"
	}

	if raw.Top < 0 {
		return plannedFormula{}, &ValidationError{
			Field:   prefix + ".top",
			Formula: name,
			Message: "top must be non-negative",
		}
	}

	var aggOrder dashboard.AggOrder
	var compare dashboard.CompareMode

	switch output {
	case model.BatchMetricOutputSeries:
		if raw.AggOrder != "" {
			return plannedFormula{}, &ValidationError{
				Field:   prefix + ".agg_order",
				Formula: name,
				Message: "agg_order is only valid when output is scalar",
			}
		}
		if raw.Compare != "" {
			return plannedFormula{}, &ValidationError{
				Field:   prefix + ".compare",
				Formula: name,
				Message: "compare is only valid when output is scalar",
			}
		}

	case model.BatchMetricOutputScalar:
		aggOrder = raw.AggOrder
		if aggOrder == "" {
			aggOrder = dashboard.DefaultAggOrder
		} else if !dashboard.IsValidAggOrder(aggOrder) {
			return plannedFormula{}, &ValidationError{
				Field:   prefix + ".agg_order",
				Formula: name,
				Message: fmt.Sprintf("unsupported agg_order %q (must be %q or %q)", raw.AggOrder, dashboard.AggOrderBefore, dashboard.AggOrderAfter),
			}
		}
		if raw.Compare != "" {
			if raw.Compare != dashboard.ComparePreviousWindow {
				return plannedFormula{}, &ValidationError{
					Field:   prefix + ".compare",
					Formula: name,
					Message: fmt.Sprintf("unsupported compare mode %q (must be %q)", raw.Compare, dashboard.ComparePreviousWindow),
				}
			}
			compare = raw.Compare
		}
	}

	return plannedFormula{
		name:       name,
		expression: raw.Expression,
		output:     output,
		agg:        effectiveAgg,
		aggOrder:   aggOrder,
		top:        raw.Top,
		compare:    compare,
	}, nil
}

func validateFormulaGrouping(
	index int,
	formulaName string,
	leafRefs []string,
	queryByName map[string]*plannedQuery,
) ([]string, error) {
	var (
		firstKey     string
		firstDims    []string
		firstFound   bool
		mismatched   bool
		descriptions []string
	)
	for _, leafName := range leafRefs {
		leaf := queryByName[leafName]
		if leaf == nil || len(leaf.sortedGroupBy) == 0 {
			continue
		}
		descriptions = append(descriptions, fmt.Sprintf("%s=[%s]", leaf.name, strings.Join(leaf.sortedGroupBy, ",")))
		if !firstFound {
			firstFound = true
			firstKey = leaf.groupKey
			firstDims = leaf.sortedGroupBy
			continue
		}
		if leaf.groupKey != firstKey {
			mismatched = true
		}
	}
	if mismatched {
		return nil, &ValidationError{
			Field:   fmt.Sprintf("formulas[%d].expression", index),
			Formula: formulaName,
			Message: fmt.Sprintf("queries feeding formula group by different dimensions (%s)", strings.Join(descriptions, ", ")),
		}
	}
	return firstDims, nil
}

func buildDirectFormulaDeps(program *formula.Program, formulaByName map[string]*plannedFormula) map[string][]string {
	deps := make(map[string][]string, len(formulaByName))
	for _, name := range program.Order() {
		expr, ok := program.Expr(name)
		if !ok {
			continue
		}
		var refs []string
		for _, symbol := range formula.QueryRefs(expr) {
			if _, isFormula := formulaByName[symbol]; isFormula {
				refs = append(refs, symbol)
			}
		}
		deps[name] = refs
	}
	return deps
}

func collectFormulaSubgraph(root string, directDeps map[string][]string, allExprs map[string]string) map[string]string {
	sub := make(map[string]string)
	stack := []string{root}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, visited := sub[current]; visited {
			continue
		}
		sub[current] = allExprs[current]
		stack = append(stack, directDeps[current]...)
	}
	return sub
}

func translateCompileError(err error) error {
	var compileErr *formula.CompileError
	if errors.As(err, &compileErr) {
		return &ValidationError{
			Formula: compileErr.Formula,
			Message: compileErr.Message,
			Err:     err,
		}
	}
	return &ValidationError{
		Message: err.Error(),
		Err:     err,
	}
}

func validateFilterKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return errors.New("key must not be empty")
	}
	if key != trimmed {
		return fmt.Errorf("%q must not contain leading or trailing whitespace", key)
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return fmt.Errorf("%q must not contain control characters", key)
		}
	}
	return nil
}

func isValidLogLevel(level string) bool {
	switch level {
	case "trace", "debug", "info", "warn", "warning", "error", "fatal":
		return true
	default:
		return false
	}
}

func defaultStepForRange(dur time.Duration) time.Duration {
	switch {
	case dur <= 15*time.Minute:
		return 10 * time.Second
	case dur <= 6*time.Hour:
		return time.Minute
	case dur <= 24*time.Hour:
		return 5 * time.Minute
	case dur <= 7*24*time.Hour:
		return time.Hour
	case dur <= 90*24*time.Hour:
		return time.Hour
	default:
		return 24 * time.Hour
	}
}

func encodeStringSlice(items []string) string {
	if len(items) == 0 {
		return ""
	}
	var builder strings.Builder
	for _, item := range items {
		builder.WriteString(strconv.Itoa(len(item)))
		builder.WriteByte(':')
		builder.WriteString(item)
		builder.WriteByte(';')
	}
	return builder.String()
}

func encodeStringMap(values map[string]string, sortedKeys []string) string {
	if len(sortedKeys) == 0 {
		return ""
	}
	var builder strings.Builder
	for _, key := range sortedKeys {
		value := values[key]
		builder.WriteString(strconv.Itoa(len(key)))
		builder.WriteByte(':')
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(strconv.Itoa(len(value)))
		builder.WriteByte(':')
		builder.WriteString(value)
		builder.WriteByte(';')
	}
	return builder.String()
}
