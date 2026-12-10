// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `bar` dashboard widget.
public struct BarWidgetPresentation: Sendable, Equatable {
    public let items: [ObserveHorizontalBarItem]
    public let unit: ObserveChartUnit
    public let aggregation: MetricAggregation
    public let totalSeriesCount: Int
    public let severity: ObserveSeverity
    public let subtitle: String
    public let accessibilitySummary: String
}

/// Pure presentation builder for ranked horizontal `bar` dashboard widgets.
///
/// Ranks bars by descending effective summary value with deterministic tie-breaking by
/// `(displayLabel, canonicalID)`, applies `colour_by` severity thresholds, and respects `top`.
public enum BarWidgetPresentationBuilder: Sendable {
    internal struct Candidate {
        let id: String
        let label: String
        let value: Double
    }

    internal struct CandidateExtraction {
        let candidates: [Candidate]
        let sawNonFinite: Bool
        let sawMissing: Bool
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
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
                message: "Bar widget expected metric, formula, or log data."
            )
        }
    }

    private static func buildFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        locale: Locale
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractCandidates(primary: primary, config: config)
        guard !extracted.candidates.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawMissing: extracted.sawMissing,
                aggregation: config.aggregation
            )
        }

        let ranked = rankCandidates(extracted.candidates)
        let formatterUnit = config.formatterUnit(from: primary, aggregation: config.aggregation)
        let chartUnit = config.chartUnit(from: primary, aggregations: [config.aggregation])
        let built = buildBarItems(ranked: ranked, config: config, unit: formatterUnit, locale: locale)
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let summary = ObserveHorizontalBarAccessibilityModel(
            title: title,
            items: built.items,
            unit: chartUnit,
            locale: locale
        ).makeSummary()

        return .loaded(
            BarWidgetPresentation(
                items: built.items,
                unit: chartUnit,
                aggregation: config.aggregation,
                totalSeriesCount: ranked.count,
                severity: config.colourBy == nil ? .neutral : built.highestSeverity,
                subtitle: MetricWidgetDataExtractor.metadataSubtitle(
                    aggregation: config.aggregation,
                    groupBy: config.groupBy,
                    top: config.top
                ),
                accessibilitySummary: summary
            )
        )
    }

    private static func extractCandidates(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig
    ) -> CandidateExtraction {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        var candidates: [Candidate] = []
        var sawNonFinite = false
        var sawMissing = false

        for item in ordered {
            switch MetricWidgetDataExtractor.summaryValue(for: item.series, aggregation: config.aggregation) {
            case .value(let val):
                candidates.append(Candidate(id: item.canonicalID, label: item.displayLabel, value: val))
            case .nonFinite:
                sawNonFinite = true
            case .missingAggregation:
                sawMissing = true
            case .empty:
                continue
            }
        }
        return CandidateExtraction(candidates: candidates, sawNonFinite: sawNonFinite, sawMissing: sawMissing)
    }

    internal static func rankCandidates(_ candidates: [Candidate]) -> [Candidate] {
        candidates.sorted { lhs, rhs in
            if lhs.value != rhs.value {
                return lhs.value > rhs.value
            }
            if lhs.label != rhs.label {
                return lhs.label < rhs.label
            }
            return lhs.id < rhs.id
        }
    }

    internal static func buildBarItems(
        ranked: [Candidate],
        config: MetricWidgetResolvedConfig,
        unit: String?,
        locale: Locale
    ) -> (items: [ObserveHorizontalBarItem], highestSeverity: ObserveSeverity) {
        let limited = config.top.map { Array(ranked.prefix($0)) } ?? ranked
        var highestSeverity: ObserveSeverity = .neutral
        let items: [ObserveHorizontalBarItem] = limited.enumerated().map { index, entry in
            let severity = config.severity(for: entry.value)
            highestSeverity = MetricWidgetResolvedConfig.highestSeverity(highestSeverity, severity)
            return ObserveHorizontalBarItem(
                id: entry.id,
                rank: index + 1,
                label: entry.label,
                value: entry.value,
                formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                    entry.value,
                    unit: unit,
                    locale: locale
                ),
                severity: severity
            )
        }
        return (items, highestSeverity)
    }

    internal static func failureOrEmpty(
        sawNonFinite: Bool,
        sawMissing: Bool,
        aggregation: MetricAggregation
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        if sawNonFinite {
            return .dataError(
                title: "Invalid metric data",
                message: "Metric response contained non-finite values for '\(aggregation.rawValue)'."
            )
        }
        if sawMissing {
            return .dataError(
                title: "Missing aggregation",
                message: "Metric response did not include requested aggregation '\(aggregation.rawValue)'."
            )
        }
        return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
    }

    private static func buildFromLogs(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        locale: Locale
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }
        let grouped = MetricWidgetDataExtractor.logGroupCounts(from: primary, groupBy: config.groupBy)
        guard !grouped.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let candidates = grouped.map { Candidate(id: $0.label, label: $0.label, value: $0.count) }
        let ranked = rankCandidates(candidates)
        let built = buildBarItems(ranked: ranked, config: config, unit: config.widgetUnit, locale: locale)
        let chartUnit =
            config.widgetUnit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) }
            ?? .count
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let summary = ObserveHorizontalBarAccessibilityModel(
            title: title,
            items: built.items,
            unit: chartUnit,
            locale: locale
        ).makeSummary()

        return .loaded(
            BarWidgetPresentation(
                items: built.items,
                unit: chartUnit,
                aggregation: .count,
                totalSeriesCount: ranked.count,
                severity: config.colourBy == nil ? .neutral : built.highestSeverity,
                subtitle: "logs",
                accessibilitySummary: summary
            )
        )
    }
}
