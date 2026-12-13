// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `treemap` dashboard widget.
public struct TreemapWidgetPresentation: Sendable, Equatable {
    public let roots: [ObserveTreemapNode]
    public let dimensions: [String]
    public let labelMode: ObserveTreemapLabelMode
    public let colourMode: ObserveTreemapColourMode
    public let total: Double
    public let formattedTotal: String
    public let unit: ObserveChartUnit
    public let aggregation: MetricAggregation
    public let leafCount: Int
    public let subtitle: String
    public let accessibilitySummary: String
}

/// Pure presentation builder for hierarchical additive `treemap` dashboard widgets.
///
/// Preserves authored `group_by` order for hierarchy construction, enforces additive aggregations,
/// validates every leaf before merging/ranking, rejects negative values, non-finite values, missing
/// aggregations, truncated wire responses, and partial formula gaps, preserves exact parent totals,
/// and applies deterministic per-parent `top` + `Other` rollups strictly client-side.
public enum TreemapWidgetPresentationBuilder: Sendable {
    public static let unlabeledDisplayLabel = "(unlabeled)"
    public static let unlabeledCanonicalSegment = "\u{0000}unlabeled"
    public static let pathSeparator = "\u{001F}"
    public static let otherNodeToken = "__observe_treemap_other__"
    public static let otherNodeLabel = "Other"

    internal struct PathSegment: Sendable, Hashable {
        let displayName: String
        let canonicalKey: String
    }

    internal struct LeafSample: Sendable {
        let segments: [PathSegment]
        let value: Double
    }

    internal struct FinalizeInput {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let samples: [LeafSample]
        let aggregation: MetricAggregation
        let formatterUnit: String?
        let chartUnit: ObserveChartUnit
        let subtitle: String
        let locale: Locale
    }

    internal enum LeafExtractionResult {
        case samples([LeafSample])
        case failure(title: String, message: String)
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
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

        guard !config.groupBy.isEmpty else {
            return .dataError(
                title: "Invalid treemap configuration",
                message: "Treemap widget requires at least one group_by dimension to define hierarchy levels."
            )
        }

        guard let data else {
            return .empty(title: "No treemap data", subtitle: "No matching samples in this time range.")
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
                message: "Treemap widget expected metric, formula, or log data."
            )
        }
    }

    private static func detectWireTopTruncation(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan?
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation>? {
        if let queryName = MetricWidgetResolvedConfig.nonEmptyTrimmed(widget.query) {
            if let namedTop = document.queries[queryName]?.top, namedTop > 0 {
                return .dataError(
                    title: "Incomplete treemap hierarchy",
                    message:
                        "Referenced query '\(queryName)' sets top; omit top on the query so parent totals "
                        + "and per-parent Other use the complete hierarchy."
                )
            }
        }
        guard case .executable(let execution) = widgetPlan?.state else {
            return nil
        }
        switch execution.primaryRequest {
        case .metric(let request) where request.top != nil:
            return .dataError(
                title: "Incomplete treemap hierarchy",
                message: "Treemap metric request was truncated by wire top and cannot compute exact parent totals."
            )
        case .metricBatch(let batch):
            let primaryName = execution.formulaTarget?.primaryFormulaName
            let primaryFormulaHasTop = batch.formulas.contains { formula in
                (primaryName == nil || formula.name == primaryName) && formula.top != nil
            }
            if execution.formulaTarget?.semanticIdentity?.primarySpec.top != nil || primaryFormulaHasTop {
                return .dataError(
                    title: "Incomplete treemap hierarchy",
                    message: "Treemap formula request was truncated by wire top and cannot compute exact parent totals."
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
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        guard MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) else {
            return invalidAggregationError(for: config.aggregation)
        }
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No treemap data", subtitle: "No matching samples in this time range.")
        }

        switch extractMetricSamples(primary: primary, config: config) {
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .samples(let samples):
            let formatterUnit = config.formatterUnit(from: primary, aggregation: config.aggregation)
            let chartUnit = config.chartUnit(from: primary, aggregations: [config.aggregation])
            return finalizePresentation(
                FinalizeInput(
                    widget: widget,
                    config: config,
                    samples: samples,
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

    private static func extractMetricSamples(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig
    ) -> LeafExtractionResult {
        var samples: [LeafSample] = []
        samples.reserveCapacity(primary.series.count)

        for series in primary.series {
            let segments = makePathSegments(from: series.labels, dimensions: config.groupBy)
            let displayPath = segments.map(\.displayName).joined(separator: " / ")
            switch MetricWidgetDataExtractor.summaryValue(for: series, aggregation: config.aggregation) {
            case .value(let rawValue):
                guard let normalized = validatedLeafValue(rawValue) else {
                    let isNegative = rawValue.isFinite && rawValue < 0
                    return .failure(
                        title: isNegative ? "Negative treemap weight" : "Invalid metric data",
                        message: isNegative
                            ? "Treemap leaf '\(displayPath)' has a negative value and cannot be plotted as an area."
                            : "Metric response contained non-finite values for '\(config.aggregation.rawValue)'."
                    )
                }
                samples.append(LeafSample(segments: segments, value: normalized))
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
        return .samples(samples)
    }
}

extension TreemapWidgetPresentationBuilder {
    internal static func buildFromLogs(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        locale: Locale
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        if let explicitAggregation = widget.aggregation {
            guard MetricWidgetResolvedConfig.additiveAggregations.contains(explicitAggregation) else {
                return invalidAggregationError(for: explicitAggregation)
            }
        }
        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete treemap hierarchy", message: truncatedMessage)
        }
        guard !primary.logs.isEmpty else {
            return .empty(title: "No treemap data", subtitle: "No matching logs in this time range.")
        }

        var samples: [LeafSample] = []
        samples.reserveCapacity(primary.logs.count)
        for record in primary.logs {
            let segments = config.groupBy.map { dimension -> PathSegment in
                let raw = MetricWidgetDataExtractor.optionalLogDimensionValue(for: record, key: dimension)
                return normalizeSegment(raw)
            }
            samples.append(LeafSample(segments: segments, value: 1.0))
        }

        let chartUnit =
            config.widgetUnit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) }
            ?? .count
        var subtitle = "logs · by \(config.groupBy.joined(separator: " / "))"
        if let top = config.top, top > 0 {
            subtitle += " · top \(top)/parent"
        }
        return finalizePresentation(
            FinalizeInput(
                widget: widget,
                config: config,
                samples: samples,
                aggregation: .count,
                formatterUnit: config.widgetUnit,
                chartUnit: chartUnit,
                subtitle: subtitle,
                locale: locale
            )
        )
    }

    internal static func makePathSegments(
        from labels: [String: String],
        dimensions: [String]
    ) -> [PathSegment] {
        dimensions.map { dimension in
            normalizeSegment(labels[dimension])
        }
    }

    internal static func normalizeSegment(_ raw: String?) -> PathSegment {
        guard let raw, !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return PathSegment(displayName: unlabeledDisplayLabel, canonicalKey: unlabeledCanonicalSegment)
        }
        return PathSegment(displayName: raw, canonicalKey: "v:\(raw)")
    }

    internal static func invalidAggregationError(
        for aggregation: MetricAggregation
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        .dataError(
            title: "Invalid treemap aggregation",
            message:
                "Treemap requires an additive aggregation (sum, count, or rate); "
                + "'\(aggregation.rawValue)' is not additive."
        )
    }

    internal static func validatedLeafValue(_ rawValue: Double) -> Double? {
        guard rawValue.isFinite, rawValue >= 0 else {
            return nil
        }
        return rawValue == 0 ? 0.0 : rawValue
    }
}
