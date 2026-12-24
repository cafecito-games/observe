// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, snapshot-testable presentation model for a loaded `quantile_band` dashboard widget.
public struct QuantileBandWidgetPresentation: Sendable, Equatable {
    public let series: [ObserveQuantileBandSeries]
    public let requestedQuantiles: [MetricAggregation]
    public let primaryLineQuantile: MetricAggregation
    public let unit: ObserveChartUnit
    public let timeDomain: ClosedRange<Date>
    public let threshold: ObserveChartThresholdRule?
    public let subtitle: String
    public let accessibilitySummary: String
}

/// Pure presentation builder for `quantile_band` dashboard widgets.
///
/// Defaults to `p50`/`p90`/`p99` when `aggs` is omitted, shades min-to-max requested quantiles,
/// draws the median (`p50`) or lowest interior line, and preserves gaps whenever any required
/// quantile is missing or non-finite.
public enum QuantileBandWidgetPresentationBuilder: Sendable {
    private struct QuantileSpec {
        let requested: [MetricAggregation]
        let lower: MetricAggregation
        let upper: MetricAggregation
        let primaryLine: MetricAggregation
        let lineQuantiles: [MetricAggregation]
        let step: TimeInterval
    }

    private struct SeriesExtraction {
        let series: ObserveQuantileBandSeries?
        let observedQuantiles: Set<MetricAggregation>
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    private struct BandExtraction {
        let segments: [ObserveQuantileBandSegment]
        let observedQuantiles: Set<MetricAggregation>
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<QuantileBandWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )
        guard let spec = makeSpec(quantiles: config.quantileAggregations, step: 0) else {
            return .dataError(
                title: "Invalid quantile configuration",
                message: "Quantile band requires at least two distinct percentile aggregations."
            )
        }
        guard let data else {
            return .empty(title: "No quantile data", subtitle: "No matching samples in this time range.")
        }
        guard case .metric(let primary, _) = data else {
            return .dataError(
                title: "Incompatible widget data",
                message: "Quantile band widget requires metric telemetry data."
            )
        }
        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No quantile data", subtitle: "No matching samples in this time range.")
        }

        let activeSpec = QuantileSpec(
            requested: spec.requested,
            lower: spec.lower,
            upper: spec.upper,
            primaryLine: spec.primaryLine,
            lineQuantiles: spec.lineQuantiles,
            step: primary.step
        )
        return buildFromMetric(widget: widget, config: config, primary: primary, spec: activeSpec, locale: locale)
    }

    /// Selects the median (`p50`) when requested, otherwise the lowest interior quantile.
    public static func resolvePrimaryLineQuantile(quantiles: [MetricAggregation]) -> MetricAggregation {
        if quantiles.contains(.p50) {
            return .p50
        }
        if quantiles.count >= 3 {
            return quantiles[1]
        }
        return quantiles[0]
    }

    private static func makeSpec(quantiles: [MetricAggregation], step: TimeInterval) -> QuantileSpec? {
        guard quantiles.count >= 2, let lower = quantiles.first, let upper = quantiles.last else {
            return nil
        }
        let primaryLine = resolvePrimaryLineQuantile(quantiles: quantiles)
        let interior = quantiles.filter { $0 != lower && $0 != upper }
        var lineQuantiles: [MetricAggregation] = [primaryLine]
        for agg in interior where !lineQuantiles.contains(agg) {
            lineQuantiles.append(agg)
        }
        return QuantileSpec(
            requested: quantiles,
            lower: lower,
            upper: upper,
            primaryLine: primaryLine,
            lineQuantiles: lineQuantiles,
            step: step
        )
    }

    private static func buildFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        spec: QuantileSpec,
        locale: Locale
    ) -> MetricWidgetOutcome<QuantileBandWidgetPresentation> {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        var builtSeries: [ObserveQuantileBandSeries] = []
        var observed: Set<MetricAggregation> = []
        var sawNonFinite = false
        var sawOtherValues = false

        for item in ordered {
            let extracted = extractSeries(item: item, spec: spec)
            observed.formUnion(extracted.observedQuantiles)
            sawNonFinite = sawNonFinite || extracted.sawNonFinite
            sawOtherValues = sawOtherValues || extracted.sawOtherValues
            if let series = extracted.series {
                builtSeries.append(series)
            }
        }

        guard !builtSeries.isEmpty else {
            return missingOrEmpty(
                requested: spec.requested,
                observed: observed,
                sawNonFinite: sawNonFinite,
                sawOtherValues: sawOtherValues
            )
        }

        let chartUnit = config.chartUnit(from: primary, aggregations: spec.requested)
        let timeDomain = config.timeDomain(from: primary, fallbackDates: builtSeries.flatMap(\.allDates))
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let summary = ObserveQuantileBandAccessibilityModel(
            title: title,
            series: builtSeries,
            unit: chartUnit,
            xDomain: timeDomain,
            yDomain: ObserveChartGeometry.yDomain(
                values: builtSeries.flatMap(\.allValues),
                threshold: config.thresholdRule?.directionalThreshold
            ),
            threshold: config.thresholdRule,
            locale: locale
        ).makeSummary()

        return .loaded(
            QuantileBandWidgetPresentation(
                series: builtSeries,
                requestedQuantiles: spec.requested,
                primaryLineQuantile: spec.primaryLine,
                unit: chartUnit,
                timeDomain: timeDomain,
                threshold: config.thresholdRule,
                subtitle: spec.requested.map(\.rawValue).joined(separator: " / "),
                accessibilitySummary: summary
            )
        )
    }

    private static func missingOrEmpty(
        requested: [MetricAggregation],
        observed: Set<MetricAggregation>,
        sawNonFinite: Bool,
        sawOtherValues: Bool
    ) -> MetricWidgetOutcome<QuantileBandWidgetPresentation> {
        if sawNonFinite {
            return .dataError(
                title: "Invalid quantile data",
                message: "Metric response contained non-finite values for requested quantiles."
            )
        }
        let missing = requested.filter { !observed.contains($0) }
        if sawOtherValues || !missing.isEmpty {
            let names = missing.map(\.rawValue).joined(separator: ", ")
            let detail =
                names.isEmpty
                ? "Metric response did not include the required quantiles."
                : "Metric response did not include required quantile(s): \(names)."
            return .dataError(title: "Missing quantiles", message: detail)
        }
        return .empty(title: "No quantile data", subtitle: "No matching samples in this time range.")
    }
}

extension QuantileBandWidgetPresentationBuilder {
    private struct LineExtraction {
        let lines: [ObserveQuantileLine]
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    private static func extractSeries(
        item: MetricOrderedSeries,
        spec: QuantileSpec
    ) -> SeriesExtraction {
        let band = extractBandSegments(item: item, spec: spec)
        let lineResult = extractQuantileLines(item: item, spec: spec)
        let sawNonFinite = band.sawNonFinite || lineResult.sawNonFinite
        let sawOtherValues = band.sawOtherValues || lineResult.sawOtherValues

        guard !band.segments.isEmpty || !lineResult.lines.isEmpty else {
            return SeriesExtraction(
                series: nil,
                observedQuantiles: band.observedQuantiles,
                sawNonFinite: sawNonFinite,
                sawOtherValues: sawOtherValues
            )
        }
        return SeriesExtraction(
            series: ObserveQuantileBandSeries(
                id: item.canonicalID,
                name: item.displayLabel,
                lowerLabel: spec.lower.rawValue,
                upperLabel: spec.upper.rawValue,
                bandSegments: band.segments,
                lines: lineResult.lines,
                color: ObserveColors.chartSeries(at: item.paletteIndex)
            ),
            observedQuantiles: band.observedQuantiles,
            sawNonFinite: sawNonFinite,
            sawOtherValues: sawOtherValues
        )
    }

    private static func extractQuantileLines(
        item: MetricOrderedSeries,
        spec: QuantileSpec
    ) -> LineExtraction {
        var lines: [ObserveQuantileLine] = []
        var sawNonFinite = false
        var sawOtherValues = false

        for (lineIndex, agg) in spec.lineQuantiles.enumerated() {
            let seg = MetricWidgetDataExtractor.extractSegments(
                from: item.series,
                aggregation: agg,
                step: spec.step,
                seriesIDPrefix: "\(item.canonicalID)-\(agg.rawValue)"
            )
            sawNonFinite = sawNonFinite || seg.sawNonFinite
            sawOtherValues = sawOtherValues || seg.sawOtherValues
            guard !seg.segments.isEmpty else {
                continue
            }
            let isPrimary = agg == spec.primaryLine
            let pattern =
                isPrimary ? ObserveChartStrokePattern.solid : ObserveChartStrokePattern.pattern(at: lineIndex + 1)
            let serverSummary = item.series.summary[agg.rawValue].flatMap { $0.isFinite ? $0 : nil }
            lines.append(
                ObserveQuantileLine(
                    id: "\(item.canonicalID)-\(agg.rawValue)",
                    label: agg.rawValue,
                    strokePattern: pattern,
                    isPrimary: isPrimary,
                    segments: seg.segments,
                    summaryValue: serverSummary ?? seg.segments.last?.points.last?.value
                )
            )
        }
        return LineExtraction(lines: lines, sawNonFinite: sawNonFinite, sawOtherValues: sawOtherValues)
    }

    private static func extractBandSegments(
        item: MetricOrderedSeries,
        spec: QuantileSpec
    ) -> BandExtraction {
        let sortedPoints = item.series.points.sorted { $0.timestamp < $1.timestamp }
        let maxGap: TimeInterval? = (spec.step.isFinite && spec.step > 0) ? spec.step * 1.5 : nil
        var observed: Set<MetricAggregation> = []
        var sawNonFinite = false
        var sawOtherValues = !item.series.summary.isEmpty
        var segments: [ObserveQuantileBandSegment] = []
        var active: [ObserveQuantileBandSample] = []

        func flush() {
            guard !active.isEmpty else {
                return
            }
            segments.append(
                ObserveQuantileBandSegment(id: "\(item.canonicalID)-band-\(segments.count)", samples: active)
            )
            active.removeAll(keepingCapacity: true)
        }

        for point in sortedPoints {
            if !point.values.isEmpty {
                sawOtherValues = true
            }
            let scan = scanPointQuantiles(point: point, requested: spec.requested)
            observed.formUnion(scan.observed)
            sawNonFinite = sawNonFinite || scan.sawNonFinite

            guard hasAllFiniteQuantiles(in: point, requested: spec.requested),
                let lower = point.values[spec.lower.rawValue],
                let upper = point.values[spec.upper.rawValue]
            else {
                flush()
                continue
            }
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: point.timestamp,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                flush()
            }
            active.append(ObserveQuantileBandSample(timestamp: point.timestamp, lower: lower, upper: upper))
        }
        flush()

        return BandExtraction(
            segments: segments,
            observedQuantiles: observed,
            sawNonFinite: sawNonFinite,
            sawOtherValues: sawOtherValues
        )
    }

    private static func hasAllFiniteQuantiles(
        in point: MetricPoint,
        requested: [MetricAggregation]
    ) -> Bool {
        requested.allSatisfy { agg in
            point.values[agg.rawValue]?.isFinite == true
        }
    }

    private static func scanPointQuantiles(
        point: MetricPoint,
        requested: [MetricAggregation]
    ) -> (observed: Set<MetricAggregation>, sawNonFinite: Bool) {
        var observed: Set<MetricAggregation> = []
        var sawNonFinite = false
        for agg in requested {
            if let val = point.values[agg.rawValue] {
                if val.isFinite {
                    observed.insert(agg)
                } else {
                    sawNonFinite = true
                }
            }
        }
        return (observed, sawNonFinite)
    }
}
