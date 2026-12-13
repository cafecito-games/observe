// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    private struct OperandStepSpec: Equatable {
        let isExplicit: Bool
        let rawSeconds: TimeInterval?
    }

    private struct ResolvedSingleLeaf {
        let query: CanonicalBatchMetricQuery
        let window: DashboardAbsoluteWindow
        let stepSpec: OperandStepSpec
        let rawGroupBy: [String]
    }

    private struct LeafResolutionContext {
        let widget: DashboardWidget
        let widgetType: DashboardWidgetType
        let widgetRangeWindow: DashboardAbsoluteWindow?
        let widgetStepSeconds: TimeInterval?
        let boardContext: BoardContext
    }

    private struct LeafDescriptor {
        let name: String
        let namedQuery: DashboardNamedQuery
        let project: String?
        let whereFilters: [DashboardCanonicalFilter]
        let window: DashboardAbsoluteWindow
        let stepSpec: OperandStepSpec
    }

    internal static func resolveAndValidateFormulaLeaves(
        leafNames: [String],
        widget: DashboardWidget,
        widgetType: DashboardWidgetType,
        context: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedFormulaLeaves {
        guard leafNames.count <= BatchMetricsRequest.maxQueries else {
            throw .invalidFormula(
                reason: "formula references \(leafNames.count) queries, exceeding maximum of "
                    + "\(BatchMetricsRequest.maxQueries)"
            )
        }

        let leafContext = LeafResolutionContext(
            widget: widget,
            widgetType: widgetType,
            widgetRangeWindow: try parseOptionalWindowOverride(widget.range, now: context.compiledAt),
            widgetStepSeconds: try parseOptionalWholeSecondStep(widget.step),
            boardContext: context
        )

        var resolvedLeaves: [ResolvedSingleLeaf] = []
        resolvedLeaves.reserveCapacity(leafNames.count)
        for name in leafNames {
            guard let namedQuery = context.document.queries[name] else {
                throw .missingNamedQuery(name: name)
            }
            resolvedLeaves.append(
                try resolveSingleFormulaLeaf(name: name, namedQuery: namedQuery, context: leafContext))
        }

        let agreedWindow = try validateLeafWindowAgreement(resolvedLeaves)
        let agreedStepResult = try validateLeafStepAgreement(
            resolvedLeaves, window: agreedWindow, now: context.compiledAt)
        let groupedDimensions = try validateLeafGroupingAgreement(resolvedLeaves, widgetType: widgetType)
        let sortedQueries = resolvedLeaves.map(\.query).sorted { $0.name < $1.name }

        return ResolvedFormulaLeaves(
            queries: sortedQueries,
            window: agreedWindow,
            step: agreedStepResult.step,
            hasExplicitStep: agreedStepResult.isExplicit,
            groupedDimensions: groupedDimensions
        )
    }

    private static func resolveSingleFormulaLeaf(
        name: String,
        namedQuery: DashboardNamedQuery,
        context: LeafResolutionContext
    ) throws(DashboardPlanningError) -> ResolvedSingleLeaf {
        if let queryTop = namedQuery.top, queryTop != 0 {
            throw .invalidFormula(
                reason: "query '\(name)' sets top, which would rank series before the formula is applied; "
                    + "set top on the widget instead"
            )
        }

        let descriptor = LeafDescriptor(
            name: name,
            namedQuery: namedQuery,
            project: try resolveEffectiveProject(
                widget: context.widget,
                namedQuery: namedQuery,
                context: context.boardContext
            ),
            whereFilters: try resolveMergedWhereFilters(
                widget: context.widget,
                namedQuery: namedQuery,
                context: context.boardContext
            ),
            window: try resolveOperandWindow(namedQuery: namedQuery, context: context),
            stepSpec: try resolveOperandStepSpec(
                namedQuery: namedQuery,
                widgetStepSeconds: context.widgetStepSeconds
            )
        )

        switch namedQuery.source ?? .metrics {
        case .metrics:
            return try buildMetricFormulaLeaf(
                descriptor,
                widget: context.widget,
                widgetType: context.widgetType
            )
        case .logs:
            if context.widgetType == .geoMap {
                throw .invalidFormula(
                    reason: "geo_map formula references log query '\(descriptor.name)'; geo_map requires metric queries"
                )
            }
            return try buildLogFormulaLeaf(descriptor, boardContext: context.boardContext)
        }
    }

    private static func buildMetricFormulaLeaf(
        _ descriptor: LeafDescriptor,
        widget: DashboardWidget,
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) -> ResolvedSingleLeaf {
        let namedQuery = descriptor.namedQuery
        try validateNamedMetricQuery(namedQuery)
        guard let metric = namedQuery.metric?.trimmingCharacters(in: .whitespacesAndNewlines), !metric.isEmpty else {
            throw .invalidDataSource(reason: "named metric query '\(descriptor.name)' is missing a metric name")
        }
        let sortedGroupBy = try validateGroupBy(namedQuery.groupBy)
        let isStackedBar = widgetType == .bar && widget.effectiveBarMode.isStacked
        let requiresAdditive =
            widgetType == .stackedArea || widgetType == .pie || widgetType == .treemap || isStackedBar
        if requiresAdditive, let leafAgg = namedQuery.aggregation {
            let subject = isStackedBar ? "\(widget.effectiveBarMode.rawValue) bar" : widgetType.rawValue
            guard Self.formulaAdditiveAggregations.contains(leafAgg) else {
                throw .invalidAggregation(
                    reason: "\(subject) formula references query '\(descriptor.name)' with non-additive "
                        + "aggregation '\(leafAgg.rawValue)'"
                )
            }
        }
        let leafAggregation: MetricAggregation?
        switch widgetType {
        case .statusGrid:
            leafAggregation = namedQuery.aggregation ?? widget.aggregation ?? .last
        case .stateTimeline:
            leafAggregation = namedQuery.aggregation ?? .last
        default:
            leafAggregation = namedQuery.aggregation
        }
        let query = CanonicalBatchMetricQuery(
            name: descriptor.name,
            source: .metrics,
            project: descriptor.project,
            metric: metric,
            whereFilters: descriptor.whereFilters,
            groupBy: sortedGroupBy,
            aggregation: leafAggregation
        )
        return ResolvedSingleLeaf(
            query: query,
            window: descriptor.window,
            stepSpec: descriptor.stepSpec,
            rawGroupBy: namedQuery.groupBy
        )
    }

    private static func buildLogFormulaLeaf(
        _ descriptor: LeafDescriptor,
        boardContext: BoardContext
    ) throws(DashboardPlanningError) -> ResolvedSingleLeaf {
        let namedQuery = descriptor.namedQuery
        try validateNamedLogQuery(namedQuery)
        try validateLogEnvFilterConflict(descriptor.whereFilters)
        let search = try substituteOptionalString(
            DashboardVariableResolver.normalizeOptionalRawString(namedQuery.search),
            context: boardContext
        )
        let query = CanonicalBatchMetricQuery(
            name: descriptor.name,
            source: .logs,
            project: descriptor.project,
            search: search,
            levels: namedQuery.levels,
            whereFilters: descriptor.whereFilters
        )
        return ResolvedSingleLeaf(
            query: query,
            window: descriptor.window,
            stepSpec: descriptor.stepSpec,
            rawGroupBy: []
        )
    }

    private static func validateLogEnvFilterConflict(
        _ filters: [DashboardCanonicalFilter]
    ) throws(DashboardPlanningError) {
        let envValue = filters.first { $0.key == "env" }?.value
        let environmentValue = filters.first { $0.key == "environment" }?.value
        if let envValue, let environmentValue, envValue != environmentValue {
            throw .invalidFilter(
                reason: "conflicting 'env' and 'environment' filters: '\(envValue)' and '\(environmentValue)'"
            )
        }
    }

    private static func resolveOperandWindow(
        namedQuery: DashboardNamedQuery,
        context: LeafResolutionContext
    ) throws(DashboardPlanningError) -> DashboardAbsoluteWindow {
        if let queryRangeWindow = try parseOptionalWindowOverride(
            namedQuery.range,
            now: context.boardContext.compiledAt
        ) {
            return queryRangeWindow
        }
        if let widgetRangeWindow = context.widgetRangeWindow {
            return widgetRangeWindow
        }
        switch context.boardContext.boardWindowResult {
        case .success(let boardWindow):
            return boardWindow
        case .failure(let error):
            throw error
        }
    }

    private static func resolveOperandStepSpec(
        namedQuery: DashboardNamedQuery,
        widgetStepSeconds: TimeInterval?
    ) throws(DashboardPlanningError) -> OperandStepSpec {
        if let queryStep = try parseOptionalWholeSecondStep(namedQuery.step) {
            return OperandStepSpec(isExplicit: true, rawSeconds: queryStep)
        }
        if let widgetStepSeconds {
            return OperandStepSpec(isExplicit: true, rawSeconds: widgetStepSeconds)
        }
        return OperandStepSpec(isExplicit: false, rawSeconds: nil)
    }

    private static func parseOptionalWindowOverride(
        _ rawRange: String?,
        now: Date
    ) throws(DashboardPlanningError) -> DashboardAbsoluteWindow? {
        guard let normalized = DashboardVariableResolver.normalizeOptionalRawString(rawRange) else {
            return nil
        }
        guard let seconds = DashboardDurationParser.parsePositiveDuration(normalized) else {
            throw .invalidDuration(field: "range", rawValue: normalized)
        }
        return DashboardAbsoluteWindow(from: now.addingTimeInterval(-seconds), to: now)
    }

    private static func parseOptionalWholeSecondStep(
        _ rawStep: String?
    ) throws(DashboardPlanningError) -> TimeInterval? {
        guard let normalized = DashboardVariableResolver.normalizeOptionalRawString(rawStep) else {
            return nil
        }
        guard let seconds = DashboardDurationParser.parsePositiveDuration(normalized) else {
            throw .invalidDuration(field: "step", rawValue: normalized)
        }
        let maxSupportedSeconds = Double(Int64.max / 1_000_000_000)
        guard seconds <= maxSupportedSeconds else {
            throw .invalidDuration(field: "step", rawValue: normalized)
        }
        let nanoseconds = Int64((seconds * 1_000_000_000).rounded())
        guard nanoseconds % 1_000_000_000 == 0 else {
            throw .invalidDuration(field: "step", rawValue: normalized)
        }
        return seconds
    }

    private static func validateLeafWindowAgreement(
        _ leaves: [ResolvedSingleLeaf]
    ) throws(DashboardPlanningError) -> DashboardAbsoluteWindow {
        guard let firstWindow = leaves.first?.window else {
            throw .invalidFormula(reason: "formula must reference at least one declared query")
        }
        guard firstWindow.to > firstWindow.from else {
            throw .invalidTimeRange(reason: "batch query window end must be after start")
        }
        for leaf in leaves.dropFirst() where leaf.window != firstWindow {
            throw .invalidFormula(reason: "queries feeding formula resolve to different windows")
        }
        return firstWindow
    }

    private static func validateLeafStepAgreement(
        _ leaves: [ResolvedSingleLeaf],
        window: DashboardAbsoluteWindow,
        now: Date
    ) throws(DashboardPlanningError) -> (step: TimeInterval, isExplicit: Bool) {
        guard let firstStep = leaves.first?.stepSpec else {
            throw .invalidFormula(reason: "formula must reference at least one declared query")
        }
        for leaf in leaves.dropFirst() where leaf.stepSpec != firstStep {
            throw .invalidFormula(reason: "queries feeding formula resolve to different steps")
        }
        if firstStep.isExplicit, let rawSeconds = firstStep.rawSeconds {
            return (max(rawSeconds, TimeRange.minimumStep), true)
        }
        return (window.timeRange.queryParameters(now: now, step: nil).step, false)
    }

    private static func validateLeafGroupingAgreement(
        _ leaves: [ResolvedSingleLeaf],
        widgetType: DashboardWidgetType
    ) throws(DashboardPlanningError) -> [String] {
        var canonicalGroupBy: [String]?
        var displayGroupBy: [String] = []
        for leaf in leaves where !leaf.query.groupBy.isEmpty {
            if let existing = canonicalGroupBy {
                guard leaf.query.groupBy == existing else {
                    throw .invalidGroupBy(reason: "queries feeding formula group by different dimensions")
                }
                if widgetType == .treemap, leaf.rawGroupBy != displayGroupBy {
                    throw .invalidGroupBy(
                        reason: "treemap formula queries must declare group_by dimensions in the same hierarchy order"
                    )
                }
            } else {
                canonicalGroupBy = leaf.query.groupBy
                displayGroupBy = leaf.rawGroupBy
            }
        }
        if widgetType == .treemap, displayGroupBy.isEmpty {
            throw .invalidGroupBy(
                reason:
                    "treemap formula requires at least one grouped query with group_by dimensions "
                    + "to define hierarchy levels"
            )
        }
        return displayGroupBy
    }
}
