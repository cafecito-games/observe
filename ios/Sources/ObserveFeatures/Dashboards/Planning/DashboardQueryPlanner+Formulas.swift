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
        let annotations: [DashboardAnnotationExecution]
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
        let leaves = try resolveValidatedFormulaLeaves(
            graph: graph,
            widget: widget,
            widgetType: widgetType,
            context: context
        )
        let effectiveAggregation = try resolveFormulaEffectiveAggregation(
            widget: widget, widgetType: widgetType, leafNames: graph.leafQueryNames, context: context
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
            ? try resolveTimeseriesComparisonOffset(compare: widget.compare, window: leaves.window) : nil
        let annotations = try compileAnnotations(
            for: widget, widgetType: widgetType, window: leaves.window, context: context
        )
        let batchInput = SingleWidgetBatchInput(
            graph: graph, leaves: leaves, primarySpec: primarySpec, sparklineSpec: sparklineSpec,
            comparisonOffsetSeconds: comparison.offsetSeconds, effectiveAggregation: effectiveAggregation,
            resolvedTop: resolvedTop, comparisonOffset: comparisonOffset, annotations: annotations
        )
        return try buildSingleWidgetBatchPlan(batchInput)
    }

    private static func resolveValidatedFormulaLeaves(
        graph: ResolvedFormulaGraph,
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedFormulaLeaves {
        let baseLeaves = try resolveAndValidateFormulaLeaves(
            leafNames: graph.leafQueryNames, widget: widget, widgetType: widgetType, context: context
        )
        return try applyTypeSpecificFormulaConstraints(widget: widget, widgetType: widgetType, leaves: baseLeaves)
    }

    private static func makePrimaryFormulaSpec(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        expression: String,
        effectiveAggregation: MetricAggregation,
        options: (resolvedTop: Int?, compareMode: DashboardCompareMode?)
    ) -> FormulaOutputSemanticSpec {
        let isScalar = [.stat, .meter, .bar, .pie, .treemap, .geoMap].contains(widgetType)
        let primaryOutput: BatchMetricOutput = isScalar ? .scalar : .series
        let isStackedBar = widgetType == .bar && widget.effectiveBarMode.isStacked
        let passEffectiveAggregation =
            [.stackedArea, .pie, .treemap, .stateTimeline].contains(widgetType) || isStackedBar
        let omitsWireTop =
            [.pie, .treemap, .statusGrid, .geoMap].contains(widgetType)
            || (widgetType == .bar && widget.effectiveBarMode.isMultiSeries)
        return FormulaOutputSemanticSpec(
            expression: expression,
            output: primaryOutput,
            aggregation: passEffectiveAggregation ? effectiveAggregation : widget.aggregation,
            aggregationOrder: isScalar ? widget.aggregationOrder : nil,
            top: omitsWireTop ? nil : options.resolvedTop,
            compare: options.compareMode
        )
    }

    private static func applyTypeSpecificFormulaConstraints(
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        leaves: ResolvedFormulaLeaves
    ) throws(DashboardPlanningError) -> ResolvedFormulaLeaves {
        if widgetType == .bar && widget.effectiveBarMode.isMultiSeries {
            try validateMultiSeriesBarDimensions(widget, effectiveGroupBy: leaves.groupedDimensions, isFormula: true)
        }
        if widgetType == .geoMap {
            try validateGeoMapGrouping(widget: widget, effectiveGroupBy: leaves.groupedDimensions, isFormula: true)
        }
        guard widgetType == .statusGrid else { return leaves }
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

    internal static func resolveAndValidateFormulaGraph(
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
        guard widgetType == .stackedArea || widgetType == .pie || widgetType == .treemap || isStackedBar else {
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

    internal struct AssembledFormulaBatch {
        let request: CanonicalMetricBatchRequest
        let primaryName: String
        let sparklineName: String?
    }

    internal static func assembleFormulaBatch(
        _ input: SingleWidgetBatchInput
    ) throws(DashboardPlanningError) -> AssembledFormulaBatch {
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
        return AssembledFormulaBatch(request: batchRequest, primaryName: primaryName, sparklineName: sparklineName)
    }

    private static func buildSingleWidgetBatchPlan(
        _ input: SingleWidgetBatchInput
    ) throws(DashboardPlanningError) -> DashboardWidgetPlanState {
        let assembled = try assembleFormulaBatch(input)
        return makeFormulaExecutionPlan(
            batchRequest: assembled.request,
            primaryName: assembled.primaryName,
            sparklineName: assembled.sparklineName,
            input: input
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
