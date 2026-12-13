// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal struct CompiledFunnelStageInput {
        let stageID: String
        let label: String
        let expression: String
        let effectiveAggregation: MetricAggregation
        let sourceQueryName: String?
        let metricName: String?
        let leafNames: [String]
        let helperFormulas: [FormulaHelperDefinition]
    }

    internal struct FunnelStepCompilationContext {
        let step: DashboardFunnelStep
        let index: Int
        let widget: DashboardWidget
        let boardContext: BoardContext
    }

    internal static func compileFunnelWidget(
        _ widget: DashboardWidget,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        try validateFunnelTopLevelOptions(widget)

        guard widget.steps.count >= 2 else {
            throw .invalidWidgetConfiguration(
                reason: "funnel widget requires at least 2 steps (got \(widget.steps.count))"
            )
        }
        guard widget.steps.count <= DashboardFunnelStep.maxStepsPerWidget else {
            throw .invalidWidgetConfiguration(
                reason: "funnel widget exceeds maximum of \(DashboardFunnelStep.maxStepsPerWidget) steps "
                    + "(got \(widget.steps.count))"
            )
        }

        var seenStageIDs: Set<String> = []
        var compiledStages: [CompiledFunnelStageInput] = []
        compiledStages.reserveCapacity(widget.steps.count)

        for (index, step) in widget.steps.enumerated() {
            let stepContext = FunnelStepCompilationContext(
                step: step,
                index: index,
                widget: widget,
                boardContext: context
            )
            let compiled = try compileSingleFunnelStep(stepContext, seenStageIDs: &seenStageIDs)
            compiledStages.append(compiled)
        }

        return try buildFunnelBatchPlan(
            widget: widget,
            compiledStages: compiledStages,
            context: context
        )
    }

    private static func validateFunnelTopLevelOptions(
        _ widget: DashboardWidget
    ) throws(DashboardPlanningError) {
        try rejectTelemetryQuerySources(widget, widgetTypeName: "funnel")
        if let rawMetric = widget.metric, !rawMetric.isEmpty {
            if rawMetric.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                throw .invalidDataSource(reason: "funnel widget does not accept metric")
            }
        }

        for (field, isSet) in disallowedFunnelTopLevelOptions(for: widget) where isSet {
            throw .invalidWidgetConfiguration(reason: "funnel widget does not accept \(field)")
        }

        if let widgetAggregation = widget.aggregation {
            guard Self.formulaAdditiveAggregations.contains(widgetAggregation) else {
                throw .invalidAggregation(
                    reason: "funnel does not allow non-additive aggregation '\(widgetAggregation.rawValue)'; "
                        + "only sum, count, and rate are additive"
                )
            }
        }
    }

    private static func disallowedFunnelTopLevelOptions(for widget: DashboardWidget) -> [(String, Bool)] {
        [
            ("group_by", !widget.groupBy.isEmpty),
            ("top", (widget.top ?? 0) != 0),
            ("compare", widget.compare != nil),
            ("sparkline", widget.sparkline),
            ("colour_by", widget.colourBy != nil),
            ("threshold", widget.threshold != nil),
            ("of", widget.of != nil),
            ("q", !(widget.search?.isEmpty ?? true)),
            ("levels", !widget.levels.isEmpty),
            ("ruleset", !(widget.ruleset?.isEmpty ?? true)),
            ("states", !widget.states.isEmpty),
            ("status", widget.status != nil),
            ("level", widget.level != nil),
            ("order_by", widget.orderBy != nil),
            ("service", !(widget.service?.isEmpty ?? true)),
            ("op", !(widget.operation?.isEmpty ?? true)),
            ("name", !(widget.name?.isEmpty ?? true)),
            ("min_ms", widget.minimumDurationMilliseconds != nil),
            ("release", !(widget.release?.isEmpty ?? true)),
            ("env", !(widget.environment?.isEmpty ?? true)),
            ("limit", (widget.limit ?? 0) != 0),
            ("markdown", !(widget.markdown?.isEmpty ?? true)),
        ]
    }

    private static func buildFunnelBatchPlan(
        widget: DashboardWidget,
        compiledStages: [CompiledFunnelStageInput],
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let (uniqueLeafNames, helperByName) = collectFunnelLeavesAndHelpers(from: compiledStages)
        let resolvedLeaves = try resolveAndValidateFormulaLeaves(
            leafNames: uniqueLeafNames,
            widget: widget,
            widgetType: .funnel,
            context: context
        )
        let orderedHelpers = context.boardFormulaReport.graph.order.compactMap { helperByName[$0] }
        let assembled = try assembleFunnelBatchFormulas(
            compiledStages: compiledStages,
            resolvedQueries: resolvedLeaves.queries,
            orderedHelpers: orderedHelpers
        )

        let batchRequest = CanonicalMetricBatchRequest(
            window: resolvedLeaves.window,
            step: resolvedLeaves.step,
            queries: resolvedLeaves.queries,
            formulas: assembled.formulas
        )
        let normalizedUnit = DashboardVariableResolver.normalizeOptionalRawString(widget.unit)
        let layout = widget.effectiveFunnelLayout
        let semanticIdentity = FunnelWidgetSemanticIdentity(
            leafQueries: resolvedLeaves.queries,
            helperFormulas: orderedHelpers,
            stages: assembled.stageSpecs,
            step: resolvedLeaves.step,
            unit: normalizedUnit,
            layout: layout
        )
        let target = DashboardFunnelTarget(
            stages: assembled.stageTargets,
            unit: normalizedUnit,
            layout: layout,
            semanticIdentity: semanticIdentity
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metricBatch(batchRequest),
                funnelTarget: target
            )
        )
    }

    private struct AssembledFunnelFormulas {
        let formulas: [CanonicalBatchMetricFormula]
        let stageTargets: [DashboardFunnelStageTarget]
        let stageSpecs: [FunnelStageSemanticSpec]
    }

    private static func collectFunnelLeavesAndHelpers(
        from compiledStages: [CompiledFunnelStageInput]
    ) -> ([String], [String: FormulaHelperDefinition]) {
        var seenLeafNames: Set<String> = []
        var uniqueLeafNames: [String] = []
        var helperByName: [String: FormulaHelperDefinition] = [:]

        for stage in compiledStages {
            for leafName in stage.leafNames where seenLeafNames.insert(leafName).inserted {
                uniqueLeafNames.append(leafName)
            }
            for helper in stage.helperFormulas where helperByName[helper.name] == nil {
                helperByName[helper.name] = helper
            }
        }
        return (uniqueLeafNames, helperByName)
    }

    private static func assembleFunnelBatchFormulas(
        compiledStages: [CompiledFunnelStageInput],
        resolvedQueries: [CanonicalBatchMetricQuery],
        orderedHelpers: [FormulaHelperDefinition]
    ) throws(DashboardPlanningError) -> AssembledFunnelFormulas {
        var usedNames = Set(resolvedQueries.map(\.name))
        var batchFormulas: [CanonicalBatchMetricFormula] = orderedHelpers.map { helper in
            usedNames.insert(helper.name)
            return CanonicalBatchMetricFormula(name: helper.name, expression: helper.expression, output: .scalar)
        }
        var stageTargets: [DashboardFunnelStageTarget] = []
        var stageSpecs: [FunnelStageSemanticSpec] = []
        stageTargets.reserveCapacity(compiledStages.count)
        stageSpecs.reserveCapacity(compiledStages.count)

        for (index, stage) in compiledStages.enumerated() {
            let formulaName = allocateFormulaIdentifier(preferred: "funnel_stage_\(index + 1)", usedNames: &usedNames)
            batchFormulas.append(
                CanonicalBatchMetricFormula(
                    name: formulaName,
                    expression: stage.expression,
                    output: .scalar,
                    aggregation: stage.effectiveAggregation,
                    aggregationOrder: .before
                )
            )
            stageTargets.append(
                DashboardFunnelStageTarget(
                    stageID: stage.stageID,
                    label: stage.label,
                    formulaName: formulaName,
                    effectiveAggregation: stage.effectiveAggregation,
                    sourceQueryName: stage.sourceQueryName,
                    metricName: stage.metricName
                )
            )
            stageSpecs.append(
                FunnelStageSemanticSpec(
                    stageID: stage.stageID,
                    label: stage.label,
                    expression: stage.expression,
                    effectiveAggregation: stage.effectiveAggregation
                )
            )
        }

        guard batchFormulas.count <= BatchMetricsRequest.maxFormulas else {
            throw .invalidFormula(
                reason: "funnel widget expands to \(batchFormulas.count) batch formulas, "
                    + "exceeding maximum of \(BatchMetricsRequest.maxFormulas)"
            )
        }
        return AssembledFunnelFormulas(formulas: batchFormulas, stageTargets: stageTargets, stageSpecs: stageSpecs)
    }
}
