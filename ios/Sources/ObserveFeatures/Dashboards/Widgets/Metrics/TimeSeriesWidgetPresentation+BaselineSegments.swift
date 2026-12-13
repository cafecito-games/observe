// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TimeSeriesWidgetPresentationBuilder {
    internal static func buildLogBaseline(
        context: BuildContext,
        currentSeries: [ObserveSegmentedChartSeries],
        previousWindow: LogPage?,
        bucketStep: TimeInterval,
        timeDomain: ClosedRange<Date>
    ) -> BaselineResolution {
        let label = comparisonLabel(for: context.widget.compare)
        if let baselineError = context.baselineError {
            return BaselineResolution(
                series: [],
                comparisonLabel: label,
                warning: formatBaselineErrorWarning(baselineError)
            )
        }
        guard let label,
            let previousWindow,
            let windowSpec = resolveBaselineWindow(
                widget: context.widget,
                widgetPlan: context.widgetPlan,
                timeDomain: timeDomain
            )
        else {
            return BaselineResolution(series: [], comparisonLabel: label, warning: nil)
        }
        if previousWindow.hasMore {
            return BaselineResolution(
                series: [],
                comparisonLabel: label,
                warning: "Baseline unavailable: baseline log window was truncated."
            )
        }
        return pairLogBaselines(
            context: context,
            currentSeries: currentSeries,
            previousWindow: previousWindow,
            bucketStep: bucketStep,
            windowSpec: windowSpec
        )
    }

    private static func pairLogBaselines(
        context: BuildContext,
        currentSeries: [ObserveSegmentedChartSeries],
        previousWindow: LogPage,
        bucketStep: TimeInterval,
        windowSpec: BaselineWindowSpec
    ) -> BaselineResolution {
        let label = comparisonLabel(for: context.widget.compare) ?? "Previous window"
        let bucketed = MetricWidgetDataExtractor.bucketedLogSeries(
            from: previousWindow,
            groupBy: context.config.groupBy,
            bucketStep: bucketStep
        )
        let baselineByLabel = Dictionary(
            bucketed.map { ($0.label, $0.points) },
            uniquingKeysWith: { first, _ in first }
        )

        var builtBaselines: [ObserveBaselineChartSeries] = []
        for current in currentSeries {
            guard let rawPoints = baselineByLabel[current.id] else {
                continue
            }
            let segments = extractShiftedLogBaselineSegments(
                from: rawPoints,
                step: bucketStep,
                window: windowSpec,
                seriesIDPrefix: "baseline-\(current.id)"
            )
            guard !segments.isEmpty else {
                continue
            }
            let total = segments.flatMap(\.points).map(\.value).reduce(0, +)
            builtBaselines.append(
                ObserveBaselineChartSeries(
                    id: "baseline::\(current.id)",
                    pairedSeriesID: current.id,
                    name: current.name,
                    comparisonLabel: label,
                    segments: segments,
                    color: current.color,
                    summaryValue: total,
                    formattedSummaryValue: MetricWidgetDataExtractor.formatMetricValue(
                        total,
                        unit: context.config.widgetUnit,
                        locale: context.locale
                    ),
                    windowRange: windowSpec.from...windowSpec.to
                )
            )
        }

        return finalizeBaselineResolution(
            builtBaselines: builtBaselines,
            label: label,
            sawNonFinite: false,
            missingAggName: nil
        )
    }

    internal static func extractShiftedMetricBaselineSegments(
        from series: MetricSeries,
        aggregation: MetricAggregation,
        step: TimeInterval,
        window: BaselineWindowSpec,
        seriesIDPrefix: String
    ) -> MetricSegmentExtraction {
        let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
        let maxGap: TimeInterval? = (step.isFinite && step > 0) ? step * 1.5 : nil
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []
        var sawNonFinite = false
        var sawOtherValues = !series.summary.isEmpty

        func flush() {
            guard !active.isEmpty else {
                return
            }
            segments.append(ObserveChartLineSegment(id: "\(seriesIDPrefix)-seg-\(segments.count)", points: active))
            active.removeAll(keepingCapacity: true)
        }

        for point in sortedPoints where isInBaselineWindow(point.timestamp, window: window) {
            if !point.values.isEmpty {
                sawOtherValues = true
            }
            guard let raw = point.values[aggregation.rawValue] else {
                flush()
                continue
            }
            guard raw.isFinite else {
                sawNonFinite = true
                flush()
                continue
            }
            let aligned = point.timestamp.addingTimeInterval(window.offset)
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: aligned,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                flush()
            }
            active.append(ObserveChartPoint(timestamp: aligned, value: raw, originalTimestamp: point.timestamp))
        }
        flush()
        return MetricSegmentExtraction(segments: segments, sawNonFinite: sawNonFinite, sawOtherValues: sawOtherValues)
    }

    internal static func extractShiftedFormulaBaselineSegments(
        from series: BatchMetricSeries,
        step: TimeInterval,
        window: BaselineWindowSpec,
        seriesIDPrefix: String
    ) -> FormulaSegmentExtraction {
        let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
        let maxGap: TimeInterval? = (step.isFinite && step > 0) ? step * 1.5 : nil
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []
        var sawNonFinite = false

        func flush() {
            guard !active.isEmpty else {
                return
            }
            segments.append(ObserveChartLineSegment(id: "\(seriesIDPrefix)-seg-\(segments.count)", points: active))
            active.removeAll(keepingCapacity: true)
        }

        for point in sortedPoints where isInBaselineWindow(point.timestamp, window: window) {
            guard let raw = point.value else {
                flush()
                continue
            }
            guard raw.isFinite else {
                sawNonFinite = true
                flush()
                continue
            }
            let aligned = point.timestamp.addingTimeInterval(window.offset)
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: aligned,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                flush()
            }
            active.append(ObserveChartPoint(timestamp: aligned, value: raw, originalTimestamp: point.timestamp))
        }
        flush()
        return FormulaSegmentExtraction(segments: segments, sawNonFinite: sawNonFinite)
    }

    internal static func extractShiftedLogBaselineSegments(
        from points: [Date: Double],
        step: TimeInterval,
        window: BaselineWindowSpec,
        seriesIDPrefix: String
    ) -> [ObserveChartLineSegment] {
        let maxGap = step * 1.5
        let sorted = points.sorted { $0.key < $1.key }
        var segments: [ObserveChartLineSegment] = []
        var active: [ObserveChartPoint] = []

        for (timestamp, count) in sorted where isInBaselineWindow(timestamp, window: window) {
            let aligned = timestamp.addingTimeInterval(window.offset)
            let gapExceeded = MetricWidgetDataExtractor.exceedsGap(
                current: aligned,
                previous: active.last?.timestamp,
                maxGap: maxGap
            )
            if gapExceeded {
                segments.append(ObserveChartLineSegment(id: "\(seriesIDPrefix)-seg-\(segments.count)", points: active))
                active.removeAll(keepingCapacity: true)
            }
            active.append(ObserveChartPoint(timestamp: aligned, value: count, originalTimestamp: timestamp))
        }
        if !active.isEmpty {
            segments.append(ObserveChartLineSegment(id: "\(seriesIDPrefix)-seg-\(segments.count)", points: active))
        }
        return segments
    }

    internal static func resolveBaselineMetricSummary(
        for series: MetricSeries,
        aggregation: MetricAggregation
    ) -> (value: Double?, sawNonFinite: Bool) {
        switch MetricWidgetDataExtractor.summaryValue(for: series, aggregation: aggregation) {
        case .value(let val):
            return (val, false)
        case .nonFinite:
            return (nil, true)
        case .missingAggregation, .empty:
            return (nil, false)
        }
    }

    internal static func resolveBaselineFormulaSummary(
        for series: BatchMetricSeries,
        output: BatchMetricOutput,
        aggregation: MetricAggregation,
        windowSeconds: TimeInterval
    ) -> (value: Double?, sawNonFinite: Bool) {
        switch MetricWidgetFormulaAdapter.summaryValue(
            for: series,
            output: output,
            aggregation: aggregation,
            windowSeconds: windowSeconds
        ) {
        case .value(let val):
            return (val, false)
        case .nonFinite:
            return (nil, true)
        case .missingAggregation, .empty:
            return (nil, false)
        }
    }
}
