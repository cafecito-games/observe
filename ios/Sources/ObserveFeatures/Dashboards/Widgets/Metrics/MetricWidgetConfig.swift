// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Standard server-support placeholder resolver for metric widgets.
///
/// Both formula-backed widgets and distribution histograms execute against dedicated endpoints
/// and degrade to `.placeholder(.serverSupportRequired(...))` at runtime when a server responds
/// with `404`, `405`, or `501`.
public enum MetricWidgetPlaceholderResolver: Sendable {
    /// Returns explicit placeholder copy when `widget` requires unsupported server features, or `nil` otherwise.
    public static func placeholderCopy(for _: DashboardWidget) -> DashboardPlaceholderCopy? {
        nil
    }
}

/// Unified pure outcome produced by every metric dashboard widget presentation builder.
public enum MetricWidgetOutcome<Content: Sendable & Equatable>: Sendable, Equatable {
    case loaded(Content)
    case empty(title: String, subtitle: String)
    case dataError(title: String, message: String)
    case serverSupportRequired(DashboardPlaceholderCopy)
}

/// Shared resolved metric widget metadata extracted from widget, named query, and compiled plan.
public struct MetricWidgetResolvedConfig: Sendable, Equatable {
    public static let defaultQuantileBandAggregations: [MetricAggregation] = [.p50, .p90, .p99]
    public static let additiveAggregations: Set<MetricAggregation> = [.sum, .count, .rate]
    public static let percentileOrder: [MetricAggregation] = [.p50, .p90, .p95, .p99]

    public let metricName: String?
    public let aggregation: MetricAggregation
    public let explicitAggregation: MetricAggregation?
    public let quantileAggregations: [MetricAggregation]
    public let groupBy: [String]
    public let top: Int?
    public let widgetUnit: String?
    public let thresholdRule: ObserveChartThresholdRule?
    public let colourBy: DashboardColourThresholds?
    public let barOrientation: ObserveBarOrientation
    public let barMode: ObserveBarLayoutMode
    public let categoryBy: String?
    public let seriesBy: String?
    public let resolvedWindow: DashboardAbsoluteWindow?
    public let plannedStep: TimeInterval?

    public static func resolve(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        resolvedWindow: DashboardAbsoluteWindow? = nil
    ) -> MetricWidgetResolvedConfig {
        let namedQuery = Self.resolveNamedQuery(widget: widget, document: document)
        let plannedRequest = Self.resolvePlannedMetricRequest(widgetPlan: widgetPlan)
        let plannedDistributionRequest = Self.resolvePlannedDistributionRequest(widgetPlan: widgetPlan)
        let plannedBatch = Self.resolvePlannedMetricBatch(widgetPlan: widgetPlan)
        let rawMetric =
            plannedRequest?.name
            ?? plannedDistributionRequest?.name
            ?? nonEmptyTrimmed(widget.metric)
            ?? nonEmptyTrimmed(namedQuery?.metric)
        let explicitAgg = widget.aggregation ?? namedQuery?.aggregation
        let fallbackAgg: MetricAggregation =
            (widget.kind.knownType == .statusGrid || widget.kind.knownType == .stateTimeline) ? .last : .avg
        let effectiveAgg =
            plannedRequest?.aggregations.first ?? plannedBatch?.target?.effectiveAggregation
            ?? explicitAgg ?? fallbackAgg
        let quantiles = Self.resolveQuantiles(widget: widget, plannedRequest: plannedRequest)
        let effectiveGroupBy = Self.resolveEffectiveGroupBy(
            widget: widget,
            namedQuery: namedQuery,
            plannedGroupBy: plannedBatch?.target?.groupedDimensions,
            document: document
        )
        let rawTop = widget.top ?? plannedBatch?.target?.top ?? namedQuery?.top
        let effectiveTop = rawTop.flatMap { $0 > 0 ? $0 : nil }
        let barOptions = Self.resolveBarOptions(widget: widget, effectiveGroupBy: effectiveGroupBy)

        let explicitStep =
            nonEmptyTrimmed(widget.step).flatMap(DashboardDurationParser.parsePositiveDuration)
            ?? nonEmptyTrimmed(namedQuery?.step).flatMap(DashboardDurationParser.parsePositiveDuration)
        let plannedStep = plannedRequest?.step ?? plannedBatch?.request.step ?? explicitStep

        return MetricWidgetResolvedConfig(
            metricName: rawMetric,
            aggregation: effectiveAgg,
            explicitAggregation: explicitAgg,
            quantileAggregations: quantiles,
            groupBy: effectiveGroupBy,
            top: effectiveTop,
            widgetUnit: nonEmptyTrimmed(widget.unit),
            thresholdRule: widget.threshold.flatMap(Self.convertThreshold),
            colourBy: widget.colourBy,
            barOrientation: barOptions.orientation,
            barMode: barOptions.mode,
            categoryBy: barOptions.categoryBy,
            seriesBy: barOptions.seriesBy,
            resolvedWindow: plannedRequest?.window
                ?? plannedDistributionRequest?.window
                ?? plannedBatch?.request.window
                ?? resolvedWindow,
            plannedStep: plannedStep
        )
    }

    private static func resolveEffectiveGroupBy(
        widget: DashboardWidget,
        namedQuery: DashboardNamedQuery?,
        plannedGroupBy: [String]?,
        document: DashboardDocument
    ) -> [String] {
        if !widget.groupBy.isEmpty {
            return widget.groupBy
        }
        if let plannedGroupBy, !plannedGroupBy.isEmpty {
            return plannedGroupBy
        }
        if let namedGroupBy = namedQuery?.groupBy, !namedGroupBy.isEmpty {
            return namedGroupBy
        }
        return Self.fallbackFormulaGroupBy(widget: widget, document: document)
    }

    /// Resolves display raw unit, preferring explicit widget `unit` over returned series `unit`.
    public func effectiveRawUnit(from result: MetricQueryResult) -> String? {
        if let widgetUnit {
            return widgetUnit
        }
        return result.series
            .compactMap(\.unit)
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    /// Resolves formatter unit string honoring explicit widget unit, count dimensionlessness, and rate default.
    public func formatterUnit(
        from result: MetricQueryResult,
        aggregation: MetricAggregation
    ) -> String? {
        if let widgetUnit {
            return widgetUnit
        }
        if aggregation == .count {
            return nil
        }
        let seriesUnit = result.series
            .compactMap(\.unit)
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        if aggregation == .rate && seriesUnit == nil {
            return "per_second"
        }
        return seriesUnit
    }

    /// Resolves ``ObserveChartUnit`` for chart axes and descriptors.
    public func chartUnit(
        from result: MetricQueryResult,
        aggregations: [MetricAggregation]
    ) -> ObserveChartUnit {
        if let widgetUnit {
            return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: widgetUnit, aggregations: [])
        }
        return MetricChartPresentationBuilder.resolveChartUnit(
            rawUnit: effectiveRawUnit(from: result),
            aggregations: aggregations
        )
    }

    /// Resolves the canonical time domain for a metric result and optional widget/board window.
    public func timeDomain(
        from result: MetricQueryResult,
        fallbackDates: [Date] = []
    ) -> ClosedRange<Date> {
        if let resolvedWindow, resolvedWindow.to > resolvedWindow.from {
            return resolvedWindow.from...resolvedWindow.to
        }
        if result.to > result.from {
            return result.from...result.to
        }
        if let resolvedWindow {
            return resolvedWindow.from...resolvedWindow.from.addingTimeInterval(max(result.step, 60))
        }
        return ObserveChartGeometry.xDomain(dates: fallbackDates)
    }

    /// Evaluates configured `colour_by` thresholds with inclusive boundaries (`>=` for above, `<=` for below).
    public func severity(for value: Double) -> ObserveSeverity {
        Self.evaluateSeverity(value, thresholds: colourBy)
    }

    /// Evaluates `colour_by` severity thresholds cleanly, checking critical bounds before warning bounds.
    public static func evaluateSeverity(
        _ value: Double,
        thresholds: DashboardColourThresholds?
    ) -> ObserveSeverity {
        guard let thresholds, value.isFinite else {
            return .neutral
        }
        if let criticalAbove = thresholds.criticalAbove, criticalAbove.isFinite, value >= criticalAbove {
            return .critical
        }
        if let criticalBelow = thresholds.criticalBelow, criticalBelow.isFinite, value <= criticalBelow {
            return .critical
        }
        if let warnAbove = thresholds.warnAbove, warnAbove.isFinite, value >= warnAbove {
            return .warning
        }
        if let warnBelow = thresholds.warnBelow, warnBelow.isFinite, value <= warnBelow {
            return .warning
        }
        return .healthy
    }

    /// Ranks two severities so card chrome reflects the highest urgency state.
    public static func highestSeverity(_ lhs: ObserveSeverity, _ rhs: ObserveSeverity) -> ObserveSeverity {
        severityRank(lhs) >= severityRank(rhs) ? lhs : rhs
    }

    public static func canonicalPercentileOrder(_ aggs: [MetricAggregation]) -> [MetricAggregation] {
        let unique = Set(aggs)
        return percentileOrder.filter { unique.contains($0) }
    }

    internal static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let value else {
            return nil
        }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func resolveNamedQuery(
        widget: DashboardWidget,
        document: DashboardDocument
    ) -> DashboardNamedQuery? {
        guard let queryName = nonEmptyTrimmed(widget.query) else {
            return nil
        }
        return document.queries[queryName]
    }

    private static func resolvePlannedMetricRequest(
        widgetPlan: DashboardWidgetPlan?
    ) -> CanonicalMetricRequest? {
        guard case .executable(let execution) = widgetPlan?.state,
            case .metric(let request) = execution.primaryRequest
        else {
            return nil
        }
        return request
    }

    private static func resolveQuantiles(
        widget: DashboardWidget,
        plannedRequest: CanonicalMetricRequest?
    ) -> [MetricAggregation] {
        if !widget.aggregations.isEmpty {
            return canonicalPercentileOrder(widget.aggregations)
        }
        if let plannedAggs = plannedRequest?.aggregations, plannedAggs.count >= 2 {
            return canonicalPercentileOrder(plannedAggs)
        }
        return defaultQuantileBandAggregations
    }

    private static func severityRank(_ severity: ObserveSeverity) -> Int {
        switch severity {
        case .neutral:
            return 0
        case .healthy:
            return 1
        case .warning:
            return 2
        case .critical:
            return 3
        }
    }

    private static func convertThreshold(_ rule: DashboardThresholdRule) -> ObserveChartThresholdRule? {
        guard rule.value.isFinite else {
            return nil
        }
        let op: ObserveChartThresholdOperator
        switch rule.op {
        case .greaterThan:
            op = .greaterThan
        case .greaterThanOrEqual:
            op = .greaterThanOrEqual
        case .lessThan:
            op = .lessThan
        case .lessThanOrEqual:
            op = .lessThanOrEqual
        case .equal:
            op = .equal
        }
        return ObserveChartThresholdRule(op: op, value: rule.value, label: rule.label, severity: .critical)
    }
}

extension MetricWidgetResolvedConfig {
    /// Resolves formatter unit string for a formula widget, preferring explicit widget unit.
    public func formulaFormatterUnit(aggregation: MetricAggregation) -> String? {
        if let widgetUnit {
            return widgetUnit
        }
        if aggregation == .rate {
            return "per_second"
        }
        return nil
    }

    /// Resolves ``ObserveChartUnit`` for a formula widget's chart axes and descriptors.
    public func formulaChartUnit(aggregation: MetricAggregation) -> ObserveChartUnit {
        if let widgetUnit {
            return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: widgetUnit, aggregations: [])
        }
        return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: nil, aggregations: [aggregation])
    }

    /// Resolves the canonical time domain for a formula result and optional widget/board window.
    public func timeDomain(
        from formulaData: DashboardFormulaWidgetData,
        fallbackDates: [Date] = []
    ) -> ClosedRange<Date> {
        if let resolvedWindow, resolvedWindow.to > resolvedWindow.from {
            return resolvedWindow.from...resolvedWindow.to
        }
        if formulaData.to > formulaData.from {
            return formulaData.from...formulaData.to
        }
        if let resolvedWindow {
            return resolvedWindow.from...resolvedWindow.from.addingTimeInterval(max(formulaData.step, 60))
        }
        return ObserveChartGeometry.xDomain(dates: fallbackDates)
    }

    internal static func resolvePlannedDistributionRequest(
        widgetPlan: DashboardWidgetPlan?
    ) -> CanonicalMetricDistributionRequest? {
        guard case .executable(let execution) = widgetPlan?.state,
            case .metricDistribution(let request) = execution.primaryRequest
        else {
            return nil
        }
        return request
    }

    internal static func resolvePlannedMetricBatch(
        widgetPlan: DashboardWidgetPlan?
    ) -> (request: CanonicalMetricBatchRequest, target: DashboardFormulaTarget?)? {
        guard case .executable(let execution) = widgetPlan?.state,
            case .metricBatch(let request) = execution.primaryRequest
        else {
            return nil
        }
        return (request: request, target: execution.formulaTarget)
    }

    internal static func fallbackFormulaGroupBy(
        widget: DashboardWidget,
        document: DashboardDocument
    ) -> [String] {
        guard let rawFormula = nonEmptyTrimmed(widget.formula) else {
            return []
        }
        let symbols = DashboardFormulaSymbols(document: document)
        let analysis = DashboardFormulaLinter.analyze(rawFormula, symbols: symbols)
        for leafName in analysis.resolvedLeafQueries {
            if let groupBy = document.queries[leafName]?.groupBy, !groupBy.isEmpty {
                return groupBy
            }
        }
        return []
    }
}
