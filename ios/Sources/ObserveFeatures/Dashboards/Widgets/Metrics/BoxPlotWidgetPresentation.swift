// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `box_plot` dashboard widget.
public struct BoxPlotWidgetPresentation: Sendable, Equatable {
    public let chartModel: ObserveBoxPlotModel
    public let unit: ObserveChartUnit
    public let totalSampleCount: Int64
    public let groupCount: Int
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        chartModel: ObserveBoxPlotModel,
        unit: ObserveChartUnit,
        totalSampleCount: Int64,
        groupCount: Int,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.chartModel = chartModel
        self.unit = unit
        self.totalSampleCount = totalSampleCount
        self.groupCount = groupCount
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for `box_plot` dashboard widgets backed by `GET /v1/metrics/distribution`.
///
/// Consumes only server-computed DDSketch quartiles (`p25`, `p50`, `p75`) and observed `min`/`max`
/// whiskers. Fails closed when quartiles are omitted or violate `min <= p25 <= p50 <= p75 <= max`
/// without ever estimating quartiles from histogram buckets.
public enum BoxPlotWidgetPresentationBuilder: Sendable {
    private struct RankedSeries {
        let series: MetricDistributionSeries
        let displayLabel: String
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<BoxPlotWidgetPresentation> {
        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )

        guard let data else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }
        guard case .metricDistribution(let result) = data else {
            return .dataError(
                title: "Incompatible widget data",
                message: "Box plot widget expected metric distribution data."
            )
        }
        return buildFromDistribution(widget: widget, config: config, result: result, locale: locale)
    }

    private static func buildFromDistribution(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        result: MetricDistributionResult,
        locale: Locale
    ) -> MetricWidgetOutcome<BoxPlotWidgetPresentation> {
        let nonEmptySeries = result.series.filter { $0.count >= 1 }
        guard !nonEmptySeries.isEmpty else {
            return .empty(title: "No distribution data", subtitle: "No matching samples in this time range.")
        }

        let ranked = rankSeries(nonEmptySeries, metricName: result.name, groupBy: config.groupBy, top: config.top)
        if let quartileFailure = validateRankedQuartiles(ranked) {
            return quartileFailure
        }

        let chartUnit = resolveChartUnit(config: config, series: ranked.map(\.series))
        let groups = ranked.compactMap { makeGroup(from: $0, unit: chartUnit, locale: locale) }
        guard !groups.isEmpty else {
            return unavailableDataError
        }

        let globalMin = groups.map(\.minValue).min() ?? 0
        let globalMax = groups.map(\.maxValue).max() ?? globalMin
        let totalSamples = groups.reduce(Int64(0)) { $0 + $1.sampleCount }
        let formattedTotalCount = ObserveDistributionHistogramGeometry.formatSampleCount(totalSamples, locale: locale)
        let approximationLabel = makeApproximationLabel(for: ranked.map(\.series), locale: locale)

        let chartModel = ObserveBoxPlotModel(
            groups: groups,
            unit: chartUnit,
            valueDomain: globalMin...globalMax,
            totalSampleCount: totalSamples,
            formattedTotalSampleCount: formattedTotalCount,
            approximationLabel: approximationLabel
        )

        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let accessibilitySummary = ObserveBoxPlotAccessibilityModel(
            title: title,
            boxPlot: chartModel,
            locale: locale
        ).makeSummary()

        return .loaded(
            BoxPlotWidgetPresentation(
                chartModel: chartModel,
                unit: chartUnit,
                totalSampleCount: totalSamples,
                groupCount: groups.count,
                subtitle: metadataSubtitle(groupBy: config.groupBy, top: config.top),
                accessibilitySummary: accessibilitySummary
            )
        )
    }

    private static var unavailableDataError: MetricWidgetOutcome<BoxPlotWidgetPresentation> {
        .dataError(
            title: "Box plot unavailable",
            message: "Distribution quartiles are missing or out of order (expected min ≤ p25 ≤ p50 ≤ p75 ≤ max)."
        )
    }

    private static func validateRankedQuartiles(
        _ ranked: [RankedSeries]
    ) -> MetricWidgetOutcome<BoxPlotWidgetPresentation>? {
        if ranked.allSatisfy({ !$0.series.hasAnyQuartile }) {
            return .serverSupportRequired(
                DashboardPlaceholderCopy(
                    systemImage: "slider.horizontal.below.rectangle",
                    badgeText: "SERVER SUPPORT",
                    title: "Quartiles unavailable",
                    message:
                        "This server does not expose distribution quartiles (p25, p50, p75) required for box plots."
                )
            )
        }
        guard ranked.allSatisfy(\.series.hasValidMonotoneQuartiles) else {
            return unavailableDataError
        }
        return nil
    }

    private static func makeGroup(
        from rankedItem: RankedSeries,
        unit: ObserveChartUnit,
        locale: Locale
    ) -> ObserveBoxPlotGroup? {
        let series = rankedItem.series
        guard let p25 = series.p25, let p50 = series.p50, let p75 = series.p75 else {
            return nil
        }
        return ObserveBoxPlotGroup(
            id: series.id,
            label: rankedItem.displayLabel,
            sampleCount: series.count,
            formattedSampleCount: ObserveDistributionHistogramGeometry.formatSampleCount(series.count, locale: locale),
            minValue: series.min,
            p25: p25,
            p50: p50,
            p75: p75,
            maxValue: series.max,
            formattedMin: ObserveChartValueFormatter.formatValue(series.min, unit: unit, locale: locale),
            formattedP25: ObserveChartValueFormatter.formatValue(p25, unit: unit, locale: locale),
            formattedP50: ObserveChartValueFormatter.formatValue(p50, unit: unit, locale: locale),
            formattedP75: ObserveChartValueFormatter.formatValue(p75, unit: unit, locale: locale),
            formattedMax: ObserveChartValueFormatter.formatValue(series.max, unit: unit, locale: locale)
        )
    }

    private static func rankSeries(
        _ series: [MetricDistributionSeries],
        metricName: String,
        groupBy: [String],
        top: Int?
    ) -> [RankedSeries] {
        let sorted =
            series
            .map {
                RankedSeries(series: $0, displayLabel: displayLabel(for: $0, metricName: metricName, groupBy: groupBy))
            }
            .sorted { lhs, rhs in
                if lhs.series.count != rhs.series.count {
                    return lhs.series.count > rhs.series.count
                }
                return lhs.displayLabel != rhs.displayLabel
                    ? lhs.displayLabel < rhs.displayLabel
                    : lhs.series.id < rhs.series.id
            }
        if let top, top > 0 {
            return Array(sorted.prefix(top))
        }
        return sorted
    }

    private static func displayLabel(
        for series: MetricDistributionSeries,
        metricName: String,
        groupBy: [String]
    ) -> String {
        guard !series.labels.isEmpty else {
            return metricName
        }
        let matchingKeys = groupBy.filter { series.labels[$0] != nil }
        let remainingKeys = series.labels.keys.filter { !matchingKeys.contains($0) }.sorted()
        let orderedKeys = matchingKeys + remainingKeys
        if orderedKeys.count == 1, let key = orderedKeys.first, let value = series.labels[key] {
            return value
        }
        return orderedKeys.compactMap { key in
            series.labels[key].map { "\(key)=\($0)" }
        }.joined(separator: ", ")
    }

    private static func resolveChartUnit(
        config: MetricWidgetResolvedConfig,
        series: [MetricDistributionSeries]
    ) -> ObserveChartUnit {
        if let widgetUnit = config.widgetUnit {
            return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: widgetUnit, aggregations: [])
        }
        let seriesUnit =
            series
            .compactMap(\.unit)
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return MetricChartPresentationBuilder.resolveChartUnit(rawUnit: seriesUnit, aggregations: [])
    }

    private static func makeApproximationLabel(
        for series: [MetricDistributionSeries],
        locale: Locale
    ) -> String {
        let validAccuracies = series.map(\.relativeAccuracy).filter { $0.isFinite && $0 > 0 }
        guard let first = validAccuracies.first,
            validAccuracies.count == series.count,
            validAccuracies.allSatisfy({ abs($0 - first) < 1e-9 })
        else {
            return "Approx. quartiles (DDSketch)"
        }
        let percentage = first * 100
        let formattedPercent = formatAccuracyPercentage(percentage, locale: locale)
        return "Approx. quartiles (DDSketch ±\(formattedPercent)%)"
    }

    private static func formatAccuracyPercentage(_ percentage: Double, locale: Locale) -> String {
        let rounded = percentage.rounded()
        if abs(percentage - rounded) < 1e-6 {
            return "\(Int(rounded))"
        }
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = 2
        return formatter.string(from: NSNumber(value: percentage)) ?? String(format: "%.2f", percentage)
    }

    private static func metadataSubtitle(groupBy: [String], top: Int?) -> String {
        var parts = ["box plot"]
        if !groupBy.isEmpty {
            parts.append("by \(groupBy.joined(separator: ", "))")
        }
        if let top, top > 0 {
            parts.append("top \(top)")
        }
        return parts.joined(separator: " · ")
    }
}
