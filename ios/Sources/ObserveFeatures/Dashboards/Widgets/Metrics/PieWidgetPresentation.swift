// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `pie` dashboard widget.
public struct PieWidgetPresentation: Sendable, Equatable {
    public let slices: [ObservePieSlice]
    public let style: ObservePieStyle
    public let labelMode: ObservePieLabelMode
    public let showTotal: Bool
    public let total: Double
    public let formattedTotal: String
    public let unit: ObserveChartUnit
    public let aggregation: MetricAggregation
    public let totalGroupCount: Int
    public let subtitle: String
    public let accessibilitySummary: String
}

/// Pure presentation builder for grouped proportional `pie` / `donut` dashboard widgets.
///
/// Enforces additive aggregations, validates every group before merging/ranking, rejects
/// negative values, non-finite values, missing aggregations, truncated wire responses, and
/// partial formula gaps, computes exact shares against the complete window total, and applies
/// deterministic top-N + `Other` rollup strictly client-side.
public enum PieWidgetPresentationBuilder: Sendable {
    public static let otherSliceID = "__observe_pie_other__"
    public static let otherSliceLabel = "Other"

    internal struct Candidate: Sendable {
        let id: String
        let label: String
        let value: Double
    }

    internal struct FinalizeInput {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let candidates: [Candidate]
        let aggregation: MetricAggregation
        let formatterUnit: String?
        let chartUnit: ObserveChartUnit
        let subtitle: String
        let locale: Locale
    }

    internal enum CandidateExtractionResult {
        case candidates([Candidate])
        case failure(title: String, message: String)
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<PieWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }
        if widget.showTotal && widget.effectivePieStyle != .donut {
            return .dataError(
                title: "Invalid pie configuration",
                message: "show_total requires pie_style: donut."
            )
        }
        if let truncationError = detectWireTopTruncation(widget: widget, document: document, widgetPlan: widgetPlan) {
            return truncationError
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No pie data", subtitle: "No matching samples in this time range.")
        }

        switch data {
        case .metric(let primary, _):
            return buildFromMetric(widget: widget, config: config, primary: primary, locale: locale)
        case .formula(let formulaData):
            return buildFromFormula(widget: widget, config: config, formulaData: formulaData, locale: locale)
        case .log(let primary, _, _):
            return buildFromLogs(widget: widget, config: config, primary: primary, locale: locale)
        default:
            return .dataError(
                title: "Incompatible widget data",
                message: "Pie widget expected metric, formula, or log data."
            )
        }
    }

    private static func detectWireTopTruncation(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan?
    ) -> MetricWidgetOutcome<PieWidgetPresentation>? {
        if let queryName = MetricWidgetResolvedConfig.nonEmptyTrimmed(widget.query) {
            if let namedTop = document.queries[queryName]?.top, namedTop > 0 {
                return .dataError(
                    title: "Incomplete denominator",
                    message: "Referenced query '\(queryName)' sets top; omit top on the query so shares sum to 100%."
                )
            }
        }
        guard case .executable(let execution) = widgetPlan?.state else {
            return nil
        }
        switch execution.primaryRequest {
        case .metric(let request) where request.top != nil:
            return .dataError(
                title: "Incomplete denominator",
                message: "Pie chart metric request was truncated by wire top and cannot represent 100% shares."
            )
        case .metricBatch(let batch):
            let primaryName = execution.formulaTarget?.primaryFormulaName
            let primaryFormulaHasTop = batch.formulas.contains { formula in
                (primaryName == nil || formula.name == primaryName) && formula.top != nil
            }
            if execution.formulaTarget?.semanticIdentity?.primarySpec.top != nil || primaryFormulaHasTop {
                return .dataError(
                    title: "Incomplete denominator",
                    message: "Pie chart formula request was truncated by wire top and cannot represent 100% shares."
                )
            }
        default:
            break
        }
        return nil
    }

    private static func buildFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        locale: Locale
    ) -> MetricWidgetOutcome<PieWidgetPresentation> {
        guard MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) else {
            return invalidAggregationError(for: config.aggregation)
        }
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No pie data", subtitle: "No matching samples in this time range.")
        }

        switch extractMetricCandidates(primary: primary, config: config) {
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .candidates(let candidates):
            let formatterUnit = config.formatterUnit(from: primary, aggregation: config.aggregation)
            let chartUnit = config.chartUnit(from: primary, aggregations: [config.aggregation])
            return finalizePresentation(
                FinalizeInput(
                    widget: widget,
                    config: config,
                    candidates: candidates,
                    aggregation: config.aggregation,
                    formatterUnit: formatterUnit,
                    chartUnit: chartUnit,
                    subtitle: MetricWidgetDataExtractor.metadataSubtitle(
                        aggregation: config.aggregation,
                        groupBy: config.groupBy,
                        top: config.top
                    ),
                    locale: locale
                )
            )
        }
    }

    private static func extractMetricCandidates(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig
    ) -> CandidateExtractionResult {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        var candidates: [Candidate] = []
        candidates.reserveCapacity(ordered.count)

        for item in ordered {
            switch MetricWidgetDataExtractor.summaryValue(for: item.series, aggregation: config.aggregation) {
            case .value(let rawValue):
                guard let normalized = validatedSliceValue(rawValue, label: item.displayLabel) else {
                    let isNegative = rawValue.isFinite && rawValue < 0
                    return .failure(
                        title: isNegative ? "Negative slice value" : "Invalid metric data",
                        message: isNegative
                            ? "Pie slice '\(item.displayLabel)' has a negative value and cannot be plotted as a share."
                            : "Metric response contained non-finite values for '\(config.aggregation.rawValue)'."
                    )
                }
                candidates.append(Candidate(id: item.canonicalID, label: item.displayLabel, value: normalized))
            case .nonFinite(let agg):
                return .failure(
                    title: "Invalid metric data",
                    message: "Metric response contained non-finite values for '\(agg.rawValue)'."
                )
            case .missingAggregation(let agg):
                return .failure(
                    title: "Missing aggregation",
                    message: "Metric response did not include requested aggregation '\(agg.rawValue)'."
                )
            case .empty:
                continue
            }
        }
        return .candidates(candidates)
    }

    private static func buildFromLogs(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        locale: Locale
    ) -> MetricWidgetOutcome<PieWidgetPresentation> {
        if let explicitAggregation = widget.aggregation {
            guard MetricWidgetResolvedConfig.additiveAggregations.contains(explicitAggregation) else {
                return invalidAggregationError(for: explicitAggregation)
            }
        }
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete denominator", message: truncatedMessage)
        }
        let grouped = MetricWidgetDataExtractor.logGroupCounts(from: primary, groupBy: config.groupBy)
        guard !grouped.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        var candidates: [Candidate] = []
        candidates.reserveCapacity(grouped.count)
        for group in grouped {
            let groupValue = group.count
            guard let normalized = validatedSliceValue(groupValue, label: group.label) else {
                let isNegative = groupValue.isFinite && groupValue < 0
                return .dataError(
                    title: isNegative ? "Negative slice value" : "Invalid log data",
                    message: isNegative
                        ? "Pie slice '\(group.label)' has a negative count."
                        : "Log group count is non-finite."
                )
            }
            candidates.append(Candidate(id: group.label, label: group.label, value: normalized))
        }

        let chartUnit =
            config.widgetUnit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) }
            ?? .count
        var subtitle = "logs"
        if let top = config.top, top > 0 {
            subtitle += " · top \(top)"
        }
        return finalizePresentation(
            FinalizeInput(
                widget: widget,
                config: config,
                candidates: candidates,
                aggregation: .count,
                formatterUnit: config.widgetUnit,
                chartUnit: chartUnit,
                subtitle: subtitle,
                locale: locale
            )
        )
    }

    internal static func invalidAggregationError(
        for aggregation: MetricAggregation
    ) -> MetricWidgetOutcome<PieWidgetPresentation> {
        .dataError(
            title: "Invalid pie aggregation",
            message:
                "Pie chart requires an additive aggregation (sum, count, or rate); "
                + "'\(aggregation.rawValue)' is not additive."
        )
    }

    internal static func validatedSliceValue(_ rawValue: Double, label _: String) -> Double? {
        guard rawValue.isFinite, rawValue >= 0 else {
            return nil
        }
        return rawValue == 0 ? 0.0 : rawValue
    }
}
