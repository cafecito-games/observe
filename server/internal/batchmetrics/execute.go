// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package batchmetrics

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/sdk/go/dashboard/formula"
	"github.com/cafecito-games/observe/server/internal/model"
)

type windowSpec struct {
	from        time.Time
	to          time.Time
	exclusiveTo bool
}

type leafFetchKey struct {
	source      dashboard.QuerySource
	project     string
	metric      string
	search      string
	levelsKey   string
	whereKey    string
	groupByKey  string
	requiredAgg string
	fromNanos   int64
	toNanos     int64
	exclusiveTo bool
	stepNanos   int64
}

type fetchedLeaf struct {
	source   dashboard.QuerySource
	metric   *model.MetricQueryResult
	logCount *model.LogCountResult
	series   []formula.Series
}

type groupedScalarEntry struct {
	key    string
	pairs  []labelPair
	labels map[string]string
	value  formula.Scalar
}

type scalarLeafSummary struct {
	grouped   bool
	empty     bool
	ungrouped formula.Scalar
	byGroup   map[string]groupedScalarEntry
	groups    []groupedScalarEntry
}

type evaluatedScalarSeries struct {
	key    string
	pairs  []labelPair
	labels map[string]string
	value  formula.Scalar
}

func (s *Service) executePlan(ctx context.Context, plan *batchPlan) (*model.BatchMetricsResult, error) {
	if plan.needsMetrics && s.metrics == nil {
		return nil, errors.New("metric query backend is unavailable")
	}
	if plan.needsLogs && s.logs == nil {
		return nil, errors.New("log count query backend is unavailable")
	}

	budget := model.NewQueryBudget(s.limits)

	currentWindow := windowSpec{
		from:        plan.from,
		to:          plan.to,
		exclusiveTo: false,
	}

	var prevWindow windowSpec
	if plan.hasComparePrevious {
		prevWindow = windowSpec{
			from:        plan.prevFrom,
			to:          plan.prevTo,
			exclusiveTo: true,
		}
	}

	// When the caller omitted step and the batch reads metrics, resolve any
	// required tier promotion across the current window and any previous
	// comparison window that actually references metric leaves BEFORE enforcing
	// point budgets or fetching leaves so every operand and the response Step
	// agree on one promoted step.
	if !plan.stepExplicit && plan.needsMetrics {
		if promoter, ok := s.metrics.(MetricStepPromoter); ok {
			promoted, err := promoter.ResolveMetricQueryStep(ctx, currentWindow.from, currentWindow.to, currentWindow.exclusiveTo, plan.step, false)
			if err != nil {
				return nil, err
			}
			effectiveStep := max(plan.step, promoted)
			if plan.hasComparePreviousMetrics {
				prevPromoted, err := promoter.ResolveMetricQueryStep(ctx, prevWindow.from, prevWindow.to, prevWindow.exclusiveTo, effectiveStep, false)
				if err != nil {
					return nil, err
				}
				effectiveStep = max(effectiveStep, prevPromoted)
			}
			plan.step = effectiveStep
		}
	}

	if err := checkWindowBudget(budget, currentWindow, plan.step); err != nil {
		return nil, err
	}
	if plan.hasComparePrevious {
		if err := checkWindowBudget(budget, prevWindow, plan.step); err != nil {
			return nil, err
		}
	}

	cache := make(map[leafFetchKey]*fetchedLeaf)

	// Phase 1: fetch current-window series leaves needed by include_queries,
	// series formulas, or scalar agg_order:after formulas.
	currentSeriesLeaves := make(map[string][]formula.Series)
	if plan.includeQueries {
		emittedLeaves := make(map[*fetchedLeaf]struct{}, len(plan.queries))
		for index := range plan.queries {
			query := &plan.queries[index]
			leaf, err := s.fetchLeaf(ctx, query, currentWindow, plan.step, !plan.stepExplicit, query.effectiveAgg, budget, cache)
			if err != nil {
				return nil, err
			}
			// A cached leaf reused by another included query still duplicates
			// its points in the response body, so charge those emitted points
			// against the shared point budget.
			if _, alreadyEmitted := emittedLeaves[leaf]; alreadyEmitted {
				if err := chargeSeriesPoints(budget, leaf.series); err != nil {
					return nil, err
				}
			} else {
				emittedLeaves[leaf] = struct{}{}
			}
			currentSeriesLeaves[query.name] = leaf.series
		}
	}

	var currentSeriesResults map[string][]formula.Series
	if plan.needsCurrentSeries {
		for index := range plan.formulas {
			item := &plan.formulas[index]
			if item.output == model.BatchMetricOutputScalar && item.aggOrder == dashboard.AggOrderBefore {
				continue
			}
			for _, leafName := range item.leafRefs {
				if _, ok := currentSeriesLeaves[leafName]; ok {
					continue
				}
				query := plan.queryByName[leafName]
				leaf, err := s.fetchLeaf(ctx, query, currentWindow, plan.step, !plan.stepExplicit, query.effectiveAgg, budget, cache)
				if err != nil {
					return nil, err
				}
				currentSeriesLeaves[leafName] = leaf.series
			}
		}

		if err := precheckSeriesProgramBudget(ctx, plan.seriesProgram, currentSeriesLeaves, budget); err != nil {
			return nil, err
		}

		evaluated, err := plan.seriesProgram.EvaluateSeries(ctx, currentSeriesLeaves)
		if err != nil {
			return nil, translateEvalError(err)
		}
		currentSeriesResults = evaluated

		for _, name := range plan.seriesProgram.Order() {
			if err := chargeSeriesPoints(budget, currentSeriesResults[name]); err != nil {
				return nil, err
			}
		}
	}

	// Phase 2: evaluate all current-window formula outputs (including before
	// scalar leaves) before starting any previous-window work, so budget
	// exhaustion on the current window stops immediately.
	currentScalarByIndex := make([][]evaluatedScalarSeries, len(plan.formulas))
	seriesOutputByIndex := make([][]model.BatchMetricSeries, len(plan.formulas))

	for index := range plan.formulas {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item := &plan.formulas[index]
		switch item.output {
		case model.BatchMetricOutputSeries:
			ranked, err := buildSeriesFormulaOutput(ctx, currentSeriesResults[item.name], item.agg, item.top, plan.windowSeconds)
			if err != nil {
				return nil, err
			}
			seriesOutputByIndex[index] = ranked

		case model.BatchMetricOutputScalar:
			scalars, err := s.evaluateScalarFormula(
				ctx, plan, item, currentWindow, currentSeriesResults, budget, cache,
			)
			if err != nil {
				return nil, err
			}
			currentScalarByIndex[index] = scalars
		}
	}

	// Phase 3: evaluate previous-window comparison plans over [prevFrom, from)
	// with identical step, aggregation, and order.
	var prevSeriesResults map[string][]formula.Series
	if plan.needsPrevSeries {
		prevSeriesLeaves := make(map[string][]formula.Series)
		for index := range plan.formulas {
			item := &plan.formulas[index]
			if item.compare != dashboard.ComparePreviousWindow || item.aggOrder != dashboard.AggOrderAfter {
				continue
			}
			for _, leafName := range item.leafRefs {
				if _, ok := prevSeriesLeaves[leafName]; ok {
					continue
				}
				query := plan.queryByName[leafName]
				leaf, err := s.fetchLeaf(ctx, query, prevWindow, plan.step, !plan.stepExplicit, query.effectiveAgg, budget, cache)
				if err != nil {
					return nil, err
				}
				prevSeriesLeaves[leafName] = leaf.series
			}
		}

		if err := precheckSeriesProgramBudget(ctx, plan.prevSeriesProgram, prevSeriesLeaves, budget); err != nil {
			return nil, err
		}

		evaluated, err := plan.prevSeriesProgram.EvaluateSeries(ctx, prevSeriesLeaves)
		if err != nil {
			return nil, translateEvalError(err)
		}
		prevSeriesResults = evaluated

		for _, name := range plan.prevSeriesProgram.Order() {
			if err := chargeSeriesPoints(budget, prevSeriesResults[name]); err != nil {
				return nil, err
			}
		}
	}

	prevScalarByIndex := make([][]evaluatedScalarSeries, len(plan.formulas))
	if plan.hasComparePrevious {
		for index := range plan.formulas {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			item := &plan.formulas[index]
			if item.compare != dashboard.ComparePreviousWindow {
				continue
			}
			prevScalars, err := s.evaluateScalarFormula(
				ctx, plan, item, prevWindow, prevSeriesResults, budget, cache,
			)
			if err != nil {
				return nil, err
			}
			prevScalarByIndex[index] = prevScalars
		}
	}

	// Phase 4: assemble final deterministic results in declaration order.
	formulaResults := make([]model.BatchFormulaResult, len(plan.formulas))
	for index := range plan.formulas {
		item := &plan.formulas[index]
		switch item.output {
		case model.BatchMetricOutputSeries:
			formulaResults[index] = model.BatchFormulaResult{
				Name:   item.name,
				Output: model.BatchMetricOutputSeries,
				Series: seriesOutputByIndex[index],
			}

		case model.BatchMetricOutputScalar:
			hasCompare := item.compare == dashboard.ComparePreviousWindow
			ranked := buildScalarFormulaOutput(currentScalarByIndex[index], prevScalarByIndex[index], hasCompare, item.top)
			res := model.BatchFormulaResult{
				Name:   item.name,
				Output: model.BatchMetricOutputScalar,
				Series: ranked,
			}
			if hasCompare {
				prevFromCopy := plan.prevFrom
				prevToCopy := plan.prevTo
				res.PreviousFrom = &prevFromCopy
				res.PreviousTo = &prevToCopy
			}
			formulaResults[index] = res
		}
	}

	var (
		resolution  time.Duration
		coveredFrom time.Time
		partial     bool
	)
	for _, leaf := range cache {
		if leaf == nil || leaf.source != dashboard.QuerySourceMetrics || leaf.metric == nil {
			continue
		}
		if leaf.metric.Resolution > resolution {
			resolution = leaf.metric.Resolution
		}
		if !leaf.metric.CoveredFrom.IsZero() && (coveredFrom.IsZero() || leaf.metric.CoveredFrom.After(coveredFrom)) {
			coveredFrom = leaf.metric.CoveredFrom
		}
		if leaf.metric.Partial {
			partial = true
		}
	}

	result := &model.BatchMetricsResult{
		From:        plan.from,
		To:          plan.to,
		Step:        plan.step,
		Resolution:  resolution,
		CoveredFrom: coveredFrom,
		Partial:     partial,
		Formulas:    formulaResults,
	}

	if plan.includeQueries {
		queriesOut := make([]model.BatchQueryResult, len(plan.queries))
		for index := range plan.queries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			query := &plan.queries[index]
			queriesOut[index] = model.BatchQueryResult{
				Name:   query.name,
				Output: model.BatchMetricOutputSeries,
				Series: convertFormulaSeriesToBatchSeries(currentSeriesLeaves[query.name]),
			}
		}
		result.Queries = queriesOut
	}

	return result, nil
}

func checkWindowBudget(budget *model.QueryBudget, window windowSpec, step time.Duration) error {
	if err := budget.CheckWindow(window.from, window.to); err != nil {
		return err
	}
	maxPoints := budget.Limits().MaxPoints
	if maxPoints <= 0 {
		return nil
	}
	effectiveEnd := window.to
	if window.exclusiveTo && window.to.After(window.from) {
		effectiveEnd = window.to.Add(-time.Nanosecond)
	}
	bucketsInRange := int64(effectiveEnd.Sub(window.from)/step) + 1
	if bucketsInRange > int64(maxPoints) {
		return fmt.Errorf(
			"%w: %d time buckets exceeds the maximum of %d points; widen 'step' or narrow the range",
			model.ErrQueryBudgetExceeded, bucketsInRange, maxPoints,
		)
	}
	return nil
}

func (s *Service) fetchLeaf(
	ctx context.Context,
	query *plannedQuery,
	window windowSpec,
	step time.Duration,
	implicitStep bool,
	requiredAgg string,
	budget *model.QueryBudget,
	cache map[leafFetchKey]*fetchedLeaf,
) (*fetchedLeaf, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	cacheAgg := requiredAgg
	if query.source == dashboard.QuerySourceLogs {
		cacheAgg = "count"
	}

	key := leafFetchKey{
		source:      query.source,
		project:     query.project,
		metric:      query.metric,
		search:      query.search,
		levelsKey:   query.levelsKey,
		whereKey:    query.whereKey,
		groupByKey:  query.groupByCacheKey,
		requiredAgg: cacheAgg,
		fromNanos:   window.from.UnixNano(),
		toNanos:     window.to.UnixNano(),
		exclusiveTo: window.exclusiveTo,
		stepNanos:   int64(step),
	}
	if cached, ok := cache[key]; ok {
		return cached, nil
	}

	beforeSeries := budget.MatchedSeries()
	beforePoints := budget.Points()
	opts := model.QueryOptions{
		ExclusiveTo: window.exclusiveTo,
		Budget:      budget,
	}

	switch query.source {
	case dashboard.QuerySourceMetrics:
		metricQuery := model.MetricQuery{
			Project:      query.project,
			Name:         query.metric,
			From:         window.from,
			To:           window.to,
			Step:         step,
			ImplicitStep: implicitStep,
			Aggregations: []string{cacheAgg},
			Where:        maps.Clone(query.where),
			GroupBy:      slices.Clone(query.sortedGroupBy),
		}
		res, err := s.metrics.QueryMetricsWithOptions(ctx, metricQuery, opts)
		if err != nil {
			if errors.Is(err, model.ErrQueryBudgetExceeded) || errors.Is(err, model.ErrResolutionUnavailable) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, fmt.Errorf("execute metric query %q: %w", query.name, err)
		}
		if res == nil {
			res = &model.MetricQueryResult{}
		}
		if implicitStep && res.Step > 0 && res.Step != step {
			return nil, &model.ResolutionUnavailableError{
				From:              window.from,
				To:                window.to,
				RequestedStep:     step,
				MinStep:           res.Step,
				ServingResolution: res.Resolution.String(),
			}
		}
		if err := reconcileMetricLeafBudget(res, beforeSeries, beforePoints, budget); err != nil {
			return nil, err
		}

		leaf := &fetchedLeaf{
			source: dashboard.QuerySourceMetrics,
			metric: res,
			series: metricResultToFormulaSeries(res, cacheAgg),
		}
		cache[key] = leaf
		return leaf, nil

	case dashboard.QuerySourceLogs:
		logQuery := model.LogCountQuery{
			Project: query.project,
			From:    window.from,
			To:      window.to,
			Step:    step,
			Search:  query.search,
			Levels:  slices.Clone(query.levels),
			Where:   maps.Clone(query.where),
		}
		res, err := s.logs.QueryLogCountsWithOptions(ctx, logQuery, opts)
		if err != nil {
			if errors.Is(err, model.ErrQueryBudgetExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			return nil, fmt.Errorf("execute log query %q: %w", query.name, err)
		}
		if res == nil {
			res = &model.LogCountResult{}
		}
		if err := reconcileLogLeafBudget(res, beforeSeries, beforePoints, budget); err != nil {
			return nil, err
		}

		leaf := &fetchedLeaf{
			source:   dashboard.QuerySourceLogs,
			logCount: res,
			series:   logResultToFormulaSeries(res),
		}
		cache[key] = leaf
		return leaf, nil

	default:
		return nil, fmt.Errorf("unsupported query source %q", query.source)
	}
}

func reconcileMetricLeafBudget(res *model.MetricQueryResult, beforeSeries, beforePoints int, budget *model.QueryBudget) error {
	if budget == nil {
		return nil
	}
	chargedSeries := budget.MatchedSeries() - beforeSeries
	if chargedSeries < len(res.Series) {
		if err := budget.ChargeMatchedSeries(len(res.Series) - chargedSeries); err != nil {
			return err
		}
	}
	returnedPoints := 0
	for _, series := range res.Series {
		returnedPoints += len(series.Points)
	}
	chargedPoints := budget.Points() - beforePoints
	if chargedPoints < returnedPoints {
		if err := budget.ChargePoints(returnedPoints - chargedPoints); err != nil {
			return err
		}
	}
	return nil
}

func reconcileLogLeafBudget(res *model.LogCountResult, beforeSeries, beforePoints int, budget *model.QueryBudget) error {
	if budget == nil {
		return nil
	}
	expectedSeries := 0
	if len(res.Points) > 0 || res.Total > 0 {
		expectedSeries = 1
	}
	chargedSeries := budget.MatchedSeries() - beforeSeries
	if chargedSeries < expectedSeries {
		if err := budget.ChargeMatchedSeries(expectedSeries - chargedSeries); err != nil {
			return err
		}
	}
	chargedPoints := budget.Points() - beforePoints
	if chargedPoints < len(res.Points) {
		if err := budget.ChargePoints(len(res.Points) - chargedPoints); err != nil {
			return err
		}
	}
	return nil
}

func metricResultToFormulaSeries(res *model.MetricQueryResult, agg string) []formula.Series {
	if res == nil || len(res.Series) == 0 {
		return nil
	}
	out := make([]formula.Series, 0, len(res.Series))
	for _, item := range res.Series {
		points := make([]formula.Point, len(item.Points))
		for pointIndex, point := range item.Points {
			val, ok := point.Values[agg]
			scalar := formula.Gap()
			if ok {
				scalar = formula.Number(val)
			}
			points[pointIndex] = formula.Point{
				Timestamp: point.Timestamp.UTC(),
				Value:     scalar,
			}
		}
		var labels map[string]string
		if len(item.Labels) > 0 {
			labels = maps.Clone(item.Labels)
		}
		out = append(out, formula.Series{
			Labels: labels,
			Points: points,
		})
	}
	return out
}

func logResultToFormulaSeries(res *model.LogCountResult) []formula.Series {
	if res == nil || len(res.Points) == 0 {
		return nil
	}
	points := make([]formula.Point, len(res.Points))
	for index, point := range res.Points {
		points[index] = formula.Point{
			Timestamp: point.Timestamp.UTC(),
			Value:     formula.Number(float64(point.Count)),
		}
	}
	return []formula.Series{{
		Points: points,
	}}
}

func (s *Service) evaluateScalarFormula(
	ctx context.Context,
	plan *batchPlan,
	item *plannedFormula,
	window windowSpec,
	seriesResults map[string][]formula.Series,
	budget *model.QueryBudget,
	cache map[leafFetchKey]*fetchedLeaf,
) ([]evaluatedScalarSeries, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	switch item.aggOrder {
	case dashboard.AggOrderAfter:
		evaluatedSeries := seriesResults[item.name]
		results := make([]evaluatedScalarSeries, 0, len(evaluatedSeries))
		for _, series := range evaluatedSeries {
			reduced, err := reduceFormulaPoints(ctx, series.Points, item.agg, plan.windowSeconds)
			if err != nil {
				return nil, err
			}
			pairs, key := canonicalLabelPairs(series.Labels)
			var labels map[string]string
			if len(series.Labels) > 0 {
				labels = maps.Clone(series.Labels)
			}
			results = append(results, evaluatedScalarSeries{
				key:    key,
				pairs:  pairs,
				labels: labels,
				value:  reduced,
			})
		}
		return results, nil

	case dashboard.AggOrderBefore:
		leafSummaries := make(map[string]scalarLeafSummary, len(item.leafRefs))
		groupEntries := make(map[string]groupedScalarEntry)
		hasAnyUngrouped := false

		for _, leafName := range item.leafRefs {
			query := plan.queryByName[leafName]
			leaf, err := s.fetchLeaf(ctx, query, window, plan.step, !plan.stepExplicit, item.agg, budget, cache)
			if err != nil {
				return nil, err
			}
			summary, err := buildScalarLeafSummary(query, leaf, item.agg, plan.windowSeconds)
			if err != nil {
				return nil, err
			}
			leafSummaries[leafName] = summary
			if summary.grouped {
				for _, entry := range summary.groups {
					if _, exists := groupEntries[entry.key]; !exists {
						groupEntries[entry.key] = entry
					}
				}
			} else if !summary.empty {
				hasAnyUngrouped = true
			}
		}

		if len(groupEntries) == 0 {
			if !hasAnyUngrouped {
				return nil, nil
			}
			if err := budget.ChargePoints(1); err != nil {
				return nil, err
			}
			leafValues := make(map[string]formula.Scalar, len(item.leafRefs))
			for _, leafName := range item.leafRefs {
				summary := leafSummaries[leafName]
				if !summary.grouped && !summary.empty {
					leafValues[leafName] = summary.ungrouped
				} else {
					leafValues[leafName] = formula.Gap()
				}
			}
			evaluated, err := item.subProgram.EvaluateScalars(ctx, leafValues)
			if err != nil {
				return nil, translateEvalError(err)
			}
			return []evaluatedScalarSeries{{
				value: evaluated[item.name],
			}}, nil
		}

		if err := budget.ChargePoints(len(groupEntries)); err != nil {
			return nil, err
		}

		orderedGroups := make([]groupedScalarEntry, 0, len(groupEntries))
		for _, entry := range groupEntries {
			orderedGroups = append(orderedGroups, entry)
		}
		slices.SortFunc(orderedGroups, func(left, right groupedScalarEntry) int {
			return compareLabelPairs(left.pairs, right.pairs)
		})

		results := make([]evaluatedScalarSeries, 0, len(orderedGroups))
		leafValues := make(map[string]formula.Scalar, len(item.leafRefs))
		for _, group := range orderedGroups {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for _, leafName := range item.leafRefs {
				summary := leafSummaries[leafName]
				switch {
				case summary.empty:
					leafValues[leafName] = formula.Gap()
				case summary.grouped:
					if match, ok := summary.byGroup[group.key]; ok {
						leafValues[leafName] = match.value
					} else {
						leafValues[leafName] = formula.Gap()
					}
				default:
					leafValues[leafName] = summary.ungrouped
				}
			}
			evaluated, err := item.subProgram.EvaluateScalars(ctx, leafValues)
			if err != nil {
				return nil, translateEvalError(err)
			}
			results = append(results, evaluatedScalarSeries{
				key:    group.key,
				pairs:  group.pairs,
				labels: maps.Clone(group.labels),
				value:  evaluated[item.name],
			})
		}
		return results, nil

	default:
		return nil, fmt.Errorf("unsupported agg_order %q", item.aggOrder)
	}
}

func buildScalarLeafSummary(
	query *plannedQuery,
	leaf *fetchedLeaf,
	agg string,
	windowSeconds float64,
) (scalarLeafSummary, error) {
	if query.source == dashboard.QuerySourceLogs {
		res := leaf.logCount
		if res == nil || (len(res.Points) == 0 && res.Total == 0) {
			return scalarLeafSummary{empty: true}, nil
		}
		var scalar formula.Scalar
		switch agg {
		case "count", "sum":
			scalar = formula.Number(float64(res.Total))
		case "rate":
			if windowSeconds > 0 {
				scalar = formula.Number(float64(res.Total) / windowSeconds)
			}
		default:
			values := make([]float64, len(res.Points))
			for index, point := range res.Points {
				values[index] = float64(point.Count)
			}
			scalar = reduceFiniteValues(values, agg, windowSeconds)
		}
		return scalarLeafSummary{
			grouped:   false,
			empty:     false,
			ungrouped: scalar,
		}, nil
	}

	res := leaf.metric
	if res == nil || len(res.Series) == 0 {
		return scalarLeafSummary{
			grouped: len(query.sortedGroupBy) > 0,
			empty:   true,
		}, nil
	}

	if len(query.sortedGroupBy) == 0 && len(res.Series[0].Labels) == 0 {
		if len(res.Series) > 1 {
			return scalarLeafSummary{}, &ValidationError{
				Query:   query.name,
				Message: "ungrouped metric leaf returned multiple series",
			}
		}
		series := res.Series[0]
		scalar := formula.Gap()
		if val, ok := series.Summary[agg]; ok {
			scalar = formula.Number(val)
		}
		return scalarLeafSummary{
			grouped:   false,
			empty:     false,
			ungrouped: scalar,
		}, nil
	}

	byGroup := make(map[string]groupedScalarEntry, len(res.Series))
	groups := make([]groupedScalarEntry, 0, len(res.Series))
	for _, series := range res.Series {
		pairs, key := canonicalLabelPairs(series.Labels)
		if _, duplicate := byGroup[key]; duplicate {
			return scalarLeafSummary{}, &ValidationError{
				Query:   query.name,
				Message: "duplicate series label set returned by metric leaf",
			}
		}
		scalar := formula.Gap()
		if val, ok := series.Summary[agg]; ok {
			scalar = formula.Number(val)
		}
		entry := groupedScalarEntry{
			key:    key,
			pairs:  pairs,
			labels: maps.Clone(series.Labels),
			value:  scalar,
		}
		byGroup[key] = entry
		groups = append(groups, entry)
	}
	slices.SortFunc(groups, func(left, right groupedScalarEntry) int {
		return compareLabelPairs(left.pairs, right.pairs)
	})
	return scalarLeafSummary{
		grouped: true,
		empty:   false,
		byGroup: byGroup,
		groups:  groups,
	}, nil
}

func precheckSeriesProgramBudget(
	ctx context.Context,
	program *formula.Program,
	leafSeries map[string][]formula.Series,
	budget *model.QueryBudget,
) error {
	if program == nil || budget == nil || budget.Limits().MaxPoints <= 0 {
		return nil
	}

	totalEstimated := 0
	for _, name := range program.Order() {
		if err := ctx.Err(); err != nil {
			return err
		}
		estimated, err := estimateFormulaSeriesPoints(ctx, program.LeafRefs(name), leafSeries, budget, totalEstimated)
		if err != nil {
			return err
		}
		totalEstimated += estimated
		if err := budget.CheckAdditionalPoints(totalEstimated); err != nil {
			return err
		}
	}
	return nil
}

func estimateFormulaSeriesPoints(
	ctx context.Context,
	leafRefs []string,
	leafSeries map[string][]formula.Series,
	budget *model.QueryBudget,
	alreadyPlanned int,
) (int, error) {
	ungroupedTimestamps := make(map[int64]struct{})
	groupedSeries := make(map[string]map[int64]struct{})

	for _, leafName := range leafRefs {
		seriesList := leafSeries[leafName]
		if len(seriesList) == 0 {
			continue
		}
		if len(seriesList) == 1 && len(seriesList[0].Labels) == 0 {
			for _, point := range seriesList[0].Points {
				ungroupedTimestamps[point.Timestamp.UTC().UnixNano()] = struct{}{}
			}
			continue
		}
		for _, series := range seriesList {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			_, key := canonicalLabelPairs(series.Labels)
			tsSet, exists := groupedSeries[key]
			if !exists {
				tsSet = make(map[int64]struct{}, len(series.Points))
				groupedSeries[key] = tsSet
			}
			for _, point := range series.Points {
				tsSet[point.Timestamp.UTC().UnixNano()] = struct{}{}
			}
		}
	}

	if len(groupedSeries) == 0 {
		return len(ungroupedTimestamps), nil
	}

	// Fast broadcast lower-bound check before walking per-group unions.
	maxPoints := budget.Limits().MaxPoints
	if len(ungroupedTimestamps) > 0 {
		broadcastLower := int64(len(groupedSeries)) * int64(len(ungroupedTimestamps))
		if int64(budget.Points())+int64(alreadyPlanned)+broadcastLower > int64(maxPoints) {
			return 0, fmt.Errorf(
				"%w: broadcast formula materialization exceeds the maximum of %d points; narrow filters or widen 'step'",
				model.ErrQueryBudgetExceeded, maxPoints,
			)
		}
	}

	total := 0
	for _, tsSet := range groupedSeries {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		count := len(tsSet)
		for ts := range ungroupedTimestamps {
			if _, exists := tsSet[ts]; !exists {
				count++
			}
		}
		total += count
		if err := budget.CheckAdditionalPoints(alreadyPlanned + total); err != nil {
			return 0, err
		}
	}
	return total, nil
}

func chargeSeriesPoints(budget *model.QueryBudget, seriesList []formula.Series) error {
	if budget == nil {
		return nil
	}
	total := 0
	for _, series := range seriesList {
		total += len(series.Points)
	}
	return budget.ChargePoints(total)
}

func buildSeriesFormulaOutput(
	ctx context.Context,
	evaluatedSeries []formula.Series,
	agg string,
	top int,
	windowSeconds float64,
) ([]model.BatchMetricSeries, error) {
	if len(evaluatedSeries) == 0 {
		return []model.BatchMetricSeries{}, nil
	}

	ranked := make([]rankedBatchSeries, 0, len(evaluatedSeries))
	for _, series := range evaluatedSeries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var score formula.Scalar
		if top > 0 {
			var err error
			score, err = reduceFormulaPoints(ctx, series.Points, agg, windowSeconds)
			if err != nil {
				return nil, err
			}
		}
		pairs, _ := canonicalLabelPairs(series.Labels)
		ranked = append(ranked, rankedBatchSeries{
			pairs:  pairs,
			score:  score,
			series: convertSingleFormulaSeries(series),
		})
	}

	return rankTopSeries(ranked, top), nil
}

func buildScalarFormulaOutput(
	current []evaluatedScalarSeries,
	previous []evaluatedScalarSeries,
	hasCompare bool,
	top int,
) []model.BatchMetricSeries {
	if len(current) == 0 && len(previous) == 0 {
		return []model.BatchMetricSeries{}
	}

	prevByKey := make(map[string]evaluatedScalarSeries, len(previous))
	for _, item := range previous {
		prevByKey[item.key] = item
	}

	seen := make(map[string]struct{}, len(current)+len(previous))
	ranked := make([]rankedBatchSeries, 0, len(current)+len(previous))

	for _, item := range current {
		seen[item.key] = struct{}{}
		entry := model.BatchMetricSeries{
			Labels:   maps.Clone(item.labels),
			Value:    scalarToFloatPtr(item.value),
			HasValue: true,
		}
		if hasCompare {
			entry.HasPreviousValue = true
			if prev, ok := prevByKey[item.key]; ok {
				entry.PreviousValue = scalarToFloatPtr(prev.value)
			}
		}
		ranked = append(ranked, rankedBatchSeries{
			pairs:  item.pairs,
			score:  item.value,
			series: entry,
		})
	}

	if hasCompare {
		for _, prev := range previous {
			if _, ok := seen[prev.key]; ok {
				continue
			}
			entry := model.BatchMetricSeries{
				Labels:           maps.Clone(prev.labels),
				Value:            nil,
				HasValue:         true,
				PreviousValue:    scalarToFloatPtr(prev.value),
				HasPreviousValue: true,
			}
			ranked = append(ranked, rankedBatchSeries{
				pairs:  prev.pairs,
				score:  formula.Gap(),
				series: entry,
			})
		}
	}

	return rankTopSeries(ranked, top)
}

func convertFormulaSeriesToBatchSeries(seriesList []formula.Series) []model.BatchMetricSeries {
	if len(seriesList) == 0 {
		return []model.BatchMetricSeries{}
	}
	ranked := make([]rankedBatchSeries, len(seriesList))
	for index, series := range seriesList {
		pairs, _ := canonicalLabelPairs(series.Labels)
		ranked[index] = rankedBatchSeries{
			pairs:  pairs,
			series: convertSingleFormulaSeries(series),
		}
	}
	return rankTopSeries(ranked, 0)
}

func convertSingleFormulaSeries(series formula.Series) model.BatchMetricSeries {
	points := make([]model.BatchMetricPoint, len(series.Points))
	for index, point := range series.Points {
		points[index] = model.BatchMetricPoint{
			Timestamp: point.Timestamp.UTC(),
			Value:     scalarToFloatPtr(point.Value),
		}
	}
	slices.SortFunc(points, func(left, right model.BatchMetricPoint) int {
		return left.Timestamp.Compare(right.Timestamp)
	})
	var labels map[string]string
	if len(series.Labels) > 0 {
		labels = maps.Clone(series.Labels)
	}
	return model.BatchMetricSeries{
		Labels: labels,
		Points: points,
	}
}

func translateEvalError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var evalErr *formula.EvalError
	if errors.As(err, &evalErr) {
		return &ValidationError{
			Formula: evalErr.Formula,
			Query:   evalErr.Leaf,
			Message: evalErr.Message,
			Err:     err,
		}
	}
	return err
}
