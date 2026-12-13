// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static let formulaAdditiveAggregations: Set<MetricAggregation> = [.sum, .count, .rate]

    internal struct ResolvedFormulaGraph {
        let preferredName: String
        let targetExpression: String
        let helperFormulas: [FormulaHelperDefinition]
        let leafQueryNames: [String]
    }

    internal struct ResolvedFormulaLeaves {
        let queries: [CanonicalBatchMetricQuery]
        let window: DashboardAbsoluteWindow
        let step: TimeInterval
        let hasExplicitStep: Bool
        let groupedDimensions: [String]
    }

    internal struct SingleWidgetBatchInput {
        let graph: ResolvedFormulaGraph
        let leaves: ResolvedFormulaLeaves
        let primarySpec: FormulaOutputSemanticSpec
        let sparklineSpec: FormulaOutputSemanticSpec?
        let comparisonOffsetSeconds: TimeInterval?
        let effectiveAggregation: MetricAggregation
        let resolvedTop: Int?
        let comparisonOffset: TimeInterval?
    }

    internal static func compileFormulaWidget(
        _ widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let trimmedFormula = widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !trimmedFormula.isEmpty else {
            throw .invalidFormula(reason: "formula expression must not be empty")
        }

        let graph = try resolveAndValidateFormulaGraph(expressionText: trimmedFormula, context: context)
        let baseLeaves = try resolveAndValidateFormulaLeaves(
            leafNames: graph.leafQueryNames,
            widget: widget,
            widgetType: widgetType,
            context: context
        )
        let isMultiSeriesBar = widgetType == .bar && widget.effectiveBarMode.isMultiSeries
        if isMultiSeriesBar {
            try validateMultiSeriesBarDimensions(
                widget,
                effectiveGroupBy: baseLeaves.groupedDimensions,
                isFormula: true
            )
        }
        let leaves = try applyStatusGridFormulaConstraints(
            widget: widget,
            widgetType: widgetType,
            leaves: baseLeaves
        )
        let effectiveAggregation = try resolveFormulaEffectiveAggregation(
            widget: widget,
            widgetType: widgetType,
            leafNames: graph.leafQueryNames,
            context: context
        )
        let resolvedTop = try resolveTop(widgetTop: widget.top, namedQueryTop: nil)
        let comparison = try resolveFormulaComparisonPlan(widget: widget, widgetType: widgetType, window: leaves.window)
        let primarySpec = makePrimaryFormulaSpec(
            widget: widget,
            widgetType: widgetType,
            expression: graph.targetExpression,
            effectiveAggregation: effectiveAggregation,
            options: (resolvedTop: resolvedTop, compareMode: comparison.compareMode)
        )
        let sparklineSpec = makeSparklineSpec(
            widget: widget, widgetType: widgetType, expression: graph.targetExpression, resolvedTop: resolvedTop
        )

        let comparisonOffset: TimeInterval? =
            widgetType == .timeseries
            ? try resolveTimeseriesComparisonOffset(compare: widget.compare, window: leaves.window)
            : nil

        return try buildSingleWidgetBatchPlan(
            SingleWidgetBatchInput(
                graph: graph,
                leaves: leaves,
                primarySpec: primarySpec,
                sparklineSpec: sparklineSpec,
                comparisonOffsetSeconds: comparison.offsetSeconds,
                effectiveAggregation: effectiveAggregation,
                resolvedTop: resolvedTop,
                comparisonOffset: comparisonOffset
            )
        )
    }

    private static func makePrimaryFormulaSpec(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        expression: String,
        effectiveAggregation: MetricAggregation,
        options: (resolvedTop: Int?, compareMode: DashboardCompareMode?)
    ) -> FormulaOutputSemanticSpec {
        let primaryOutput: BatchMetricOutput =
            (widgetType == .stat || widgetType == .meter || widgetType == .bar || widgetType == .pie)
            ? .scalar
            : .series
        let passEffectiveAggregation =
            widgetType == .stackedArea || widgetType == .pie || widgetType == .stateTimeline
            || (widgetType == .bar && widget.effectiveBarMode.isStacked)
        let isMultiSeriesBar = widgetType == .bar && widget.effectiveBarMode.isMultiSeries
        return FormulaOutputSemanticSpec(
            expression: expression,
            output: primaryOutput,
            aggregation: passEffectiveAggregation ? effectiveAggregation : widget.aggregation,
            aggregationOrder: primaryOutput == .scalar ? widget.aggregationOrder : nil,
            top: (widgetType == .pie || widgetType == .statusGrid || isMultiSeriesBar) ? nil : options.resolvedTop,
            compare: options.compareMode
        )
    }

    private static func applyStatusGridFormulaConstraints(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        leaves: ResolvedFormulaLeaves
    ) throws(DashboardPlanningError) -> ResolvedFormulaLeaves {
        guard widgetType == .statusGrid else {
            return leaves
        }
        if leaves.groupedDimensions.isEmpty {
            throw .invalidFormula(reason: "status_grid formula must reference at least one grouped query")
        }
        let clampedStep = try validateAndClampStatusGridStep(
            widget: widget,
            windowDuration: leaves.window.duration,
            step: leaves.step,
            hasExplicitStep: leaves.hasExplicitStep
        )
        return ResolvedFormulaLeaves(
            queries: leaves.queries,
            window: leaves.window,
            step: clampedStep,
            hasExplicitStep: leaves.hasExplicitStep,
            groupedDimensions: leaves.groupedDimensions
        )
    }

    private static func makeSparklineSpec(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        expression: String,
        resolvedTop: Int?
    ) -> FormulaOutputSemanticSpec? {
        guard widgetType == .stat && widget.sparkline else {
            return nil
        }
        return FormulaOutputSemanticSpec(
            expression: expression,
            output: .series,
            aggregation: widget.aggregation,
            aggregationOrder: nil,
            top: resolvedTop,
            compare: nil
        )
    }

    private static func resolveAndValidateFormulaGraph(
        expressionText: String,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedFormulaGraph {
        let symbols = DashboardFormulaSymbols(document: context.document)
        let analysis = DashboardFormulaLinter.analyze(expressionText, symbols: symbols)
        if let firstDiagnostic = analysis.diagnostics.first {
            throw .invalidFormula(reason: firstDiagnostic.message)
        }

        let directNamedFormula = context.document.formulas[expressionText] != nil ? expressionText : nil
        let targetExpression: String
        let initialFormulaDeps: [String]
        if let directName = directNamedFormula {
            try validateNamedFormulaHealthy(directName, report: context.boardFormulaReport)
            targetExpression = (context.document.formulas[directName] ?? "").trimmingCharacters(
                in: .whitespacesAndNewlines
            )
            initialFormulaDeps = context.boardFormulaReport.graph.directFormulas[directName] ?? []
        } else {
            targetExpression = expressionText
            initialFormulaDeps = analysis.directFormulaReferences
        }

        let reachableHelpers = try collectReachableHelperFormulas(
            roots: initialFormulaDeps,
            context: context
        )
        let leafNames = analysis.resolvedLeafQueries
        guard !leafNames.isEmpty else {
            throw .invalidFormula(reason: "formula must reference at least one declared query")
        }
        try validateLeafIdentifiers(leafNames, context: context)

        return ResolvedFormulaGraph(
            preferredName: directNamedFormula ?? "formula_1",
            targetExpression: targetExpression,
            helperFormulas: reachableHelpers,
            leafQueryNames: leafNames
        )
    }

    private static func validateNamedFormulaHealthy(
        _ name: String,
        report: DashboardBoardFormulaReport
    ) throws(DashboardPlanningError) {
        if let formulaAnalysis = report.formulaAnalyses[name], let diagnostic = formulaAnalysis.diagnostics.first {
            throw .invalidFormula(reason: diagnostic.message)
        }
        if report.graph.cyclicFormulas.contains(name) {
            throw .invalidFormula(reason: "formula '\(name)' participates in a reference cycle")
        }
    }

    private static func collectReachableHelperFormulas(
        roots: [String],
        context: BoardContext
    ) throws(DashboardPlanningError) -> [FormulaHelperDefinition] {
        var visited: Set<String> = []
        var stack = roots
        let report = context.boardFormulaReport

        while let current = stack.popLast() {
            guard visited.insert(current).inserted else {
                continue
            }
            try validateNamedFormulaHealthy(current, report: report)
            guard context.document.formulas[current] != nil else {
                throw .invalidFormula(reason: "references undeclared formula '\(current)'")
            }
            stack.append(contentsOf: report.graph.directFormulas[current] ?? [])
        }

        let orderedNames = report.graph.order.filter { visited.contains($0) }
        guard orderedNames.count == visited.count else {
            throw .invalidFormula(reason: "formula references an invalid or cyclic named formula")
        }

        return orderedNames.map { name in
            let rawExpression = (context.document.formulas[name] ?? "").trimmingCharacters(
                in: .whitespacesAndNewlines
            )
            return FormulaHelperDefinition(name: name, expression: rawExpression)
        }
    }

    private static func validateLeafIdentifiers(
        _ leafNames: [String],
        context: BoardContext
    ) throws(DashboardPlanningError) {
        for name in leafNames {
            if let diagnostic = context.boardFormulaReport.queryDiagnostics[name]?.first {
                throw .invalidFormula(reason: diagnostic.message)
            }
            guard DashboardFormulaReservedNames.isValidIdentifier(name),
                !DashboardFormulaReservedNames.isReserved(name)
            else {
                throw .invalidFormula(reason: "invalid leaf query identifier '\(name)'")
            }
            guard context.document.queries[name] != nil else {
                throw .missingNamedQuery(name: name)
            }
        }
    }

    private static func resolveFormulaEffectiveAggregation(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        leafNames: [String],
        context: BoardContext
    ) throws(DashboardPlanningError) -> MetricAggregation {
        if widgetType == .statusGrid || widgetType == .stateTimeline {
            return widget.aggregation ?? .last
        }
        let isStackedBar = widgetType == .bar && widget.effectiveBarMode.isStacked
        guard widgetType == .stackedArea || widgetType == .pie || isStackedBar else {
            return widget.aggregation ?? .avg
        }
        let subject = isStackedBar ? "\(widget.effectiveBarMode.rawValue) bar" : widgetType.rawValue
        if let explicit = widget.aggregation {
            guard Self.formulaAdditiveAggregations.contains(explicit) else {
                throw .invalidAggregation(
                    reason: "\(subject) does not allow non-additive aggregation '\(explicit.rawValue)'"
                )
            }
            return explicit
        }
        for name in leafNames {
            guard let leafAgg = context.document.queries[name]?.aggregation,
                Self.formulaAdditiveAggregations.contains(leafAgg)
            else {
                continue
            }
            return leafAgg
        }
        let allLogs = leafNames.allSatisfy { context.document.queries[$0]?.source == .logs }
        return allLogs ? .count : .sum
    }

    private static func buildSingleWidgetBatchPlan(
        _ input: SingleWidgetBatchInput
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        var usedNames = Set(input.leaves.queries.map(\.name))
        var formulas = input.graph.helperFormulas.map { helper -> CanonicalBatchMetricFormula in
            usedNames.insert(helper.name)
            return CanonicalBatchMetricFormula(name: helper.name, expression: helper.expression, output: .scalar)
        }

        let primaryName = allocateFormulaIdentifier(preferred: input.graph.preferredName, usedNames: &usedNames)
        formulas.append(makeFormulaItem(name: primaryName, spec: input.primarySpec))

        let sparklineName = input.sparklineSpec.map { spec -> String in
            let allocated = allocateFormulaIdentifier(preferred: "\(primaryName)_sparkline", usedNames: &usedNames)
            formulas.append(makeFormulaItem(name: allocated, spec: spec))
            return allocated
        }

        guard formulas.count <= BatchMetricsRequest.maxFormulas else {
            throw .invalidFormula(
                reason: "formula requires \(formulas.count) formulas, exceeding maximum of "
                    + "\(BatchMetricsRequest.maxFormulas)"
            )
        }

        let batchRequest = CanonicalMetricBatchRequest(
            window: input.leaves.window,
            step: input.leaves.step,
            queries: input.leaves.queries,
            formulas: formulas
        )
        return makeFormulaExecutionPlan(
            batchRequest: batchRequest,
            primaryName: primaryName,
            sparklineName: sparklineName,
            input: input
        )
    }

    private static func makeFormulaExecutionPlan(
        batchRequest: CanonicalMetricBatchRequest,
        primaryName: String,
        sparklineName: String?,
        input: SingleWidgetBatchInput
    ) -> DashboardWidgetPlanState {
        let shiftedComparison = makeShiftedFormulaComparisonRequest(input: input, primaryName: primaryName)
        let semanticIdentity = FormulaWidgetSemanticIdentity(
            leafQueries: input.leaves.queries,
            helperFormulas: input.graph.helperFormulas,
            primarySpec: input.primarySpec,
            sparklineSpec: input.sparklineSpec,
            step: input.leaves.step
        )
        let timeseriesPreviousRequest = input.comparisonOffset.map {
            DashboardRequestKey.metricBatch(batchRequest.shiftedBack(by: $0))
        }
        let target = DashboardFormulaTarget(
            primaryFormulaName: primaryName,
            sparklineFormulaName: sparklineName,
            comparisonFormulaName: shiftedComparison?.formulaName,
            baselineFormulaName: input.comparisonOffset != nil ? primaryName : nil,
            effectiveAggregation: input.effectiveAggregation,
            groupedDimensions: input.leaves.groupedDimensions,
            top: input.resolvedTop,
            semanticIdentity: semanticIdentity
        )
        return .executable(
            DashboardWidgetExecution(
                primaryRequest: .metricBatch(batchRequest),
                previousWindowRequest: shiftedComparison?.request ?? timeseriesPreviousRequest,
                comparisonOffset: input.comparisonOffset,
                allowsBaselineDegradation: input.comparisonOffset != nil,
                formulaTarget: target
            )
        )
    }

    internal static func makeFormulaItem(
        name: String,
        spec: FormulaOutputSemanticSpec
    ) -> CanonicalBatchMetricFormula {
        CanonicalBatchMetricFormula(
            name: name, expression: spec.expression, output: spec.output,
            aggregation: spec.aggregation, aggregationOrder: spec.aggregationOrder,
            top: spec.top, compare: spec.compare
        )
    }

    internal static func allocateFormulaIdentifier(
        preferred: String,
        usedNames: inout Set<String>
    ) -> String {
        let base = sanitizeFormulaIdentifier(preferred)
        if !usedNames.contains(base) && !DashboardFormulaReservedNames.isReserved(base) {
            usedNames.insert(base)
            return base
        }

        var suffixIndex = 2
        while true {
            let suffix = "_\(suffixIndex)"
            let maxBaseLength = max(1, 64 - suffix.count)
            let truncatedBase = String(base.prefix(maxBaseLength))
            let candidate = "\(truncatedBase)\(suffix)"
            if !usedNames.contains(candidate) && !DashboardFormulaReservedNames.isReserved(candidate) {
                usedNames.insert(candidate)
                return candidate
            }
            suffixIndex += 1
        }
    }

    private static func sanitizeFormulaIdentifier(_ raw: String) -> String {
        let trimmed = String(raw.prefix(64))
        return DashboardFormulaReservedNames.isValidIdentifier(trimmed) ? trimmed : "formula_1"
    }
}
