// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Charts
import Foundation
import SwiftUI

/// Internal Swift Charts rendering view owned by `ObserveChart`.
struct ObserveChartPlotView: View {
    let content: ObserveChartContent
    let unit: ObserveChartUnit
    let xDomain: ClosedRange<Date>
    let yDomain: ClosedRange<Double>
    let threshold: ObserveChartThreshold?
    let showAreaFill: Bool
    let showAxes: Bool
    let isSparkline: Bool
    let hoveredTimestampOverride: Date?

    #if os(macOS)
        @State private var hoveredTimestamp: Date?
    #endif

    var body: some View {
        let duration = xDomain.upperBound.timeIntervalSince(xDomain.lowerBound)
        let xTickValues = ObserveChartTimeAxis.tickDates(
            in: xDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration, compact: isSparkline)
        )
        #if os(macOS)
            let effectiveHoverDate = hoveredTimestamp ?? hoveredTimestampOverride
            let hoverTooltipData: ObserveChartHoverTooltipData? =
                (!isSparkline && showAxes)
                ? effectiveHoverDate.flatMap { makeLineHoverTooltip(at: $0) }
                : nil
        #endif

        Chart {
            chartMarks
            #if os(macOS)
                if let hoverTooltipData {
                    RuleMark(x: .value("Hovered", hoverTooltipData.snappedDate))
                        .foregroundStyle(Color.observeChartThresholdRule.opacity(0.60))
                        .lineStyle(StrokeStyle(lineWidth: 1))
                }
            #endif
        }
        .chartXScale(domain: xDomain)
        .chartYScale(domain: yDomain)
        .chartLegend(.hidden)
        .chartXAxis(showAxes ? .visible : .hidden)
        .chartYAxis(showAxes ? .visible : .hidden)
        .chartXAxis {
            AxisMarks(values: xTickValues) { value in
                if let date = value.as(Date.self) {
                    AxisValueLabel {
                        Text(ObserveChartTimeAxis.formatTick(date, in: xDomain))
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextMuted)
                    }
                }
            }
        }
        .chartYAxis {
            AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { value in
                AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                    .foregroundStyle(Color.observeChartGrid)
                if let numericValue = value.as(Double.self) {
                    AxisValueLabel {
                        Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: unit))
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(Color.observeTextMuted)
                    }
                }
            }
        }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }
        #if os(macOS)
            .chartOverlay { proxy in
                if !isSparkline && showAxes {
                    ObserveChartHoverOverlay(
                        proxy: proxy,
                        tooltipData: hoverTooltipData,
                        onHoverDateChanged: { date in
                            hoveredTimestamp = date
                        }
                    )
                }
            }
        #endif
    }

    #if os(macOS)
        private func makeLineHoverTooltip(at targetDate: Date) -> ObserveChartHoverTooltipData? {
            guard case .lines(let allSeries) = content else {
                return nil
            }
            let allDates = allSeries.flatMap { $0.points.map(\.timestamp) }
            guard
                let snappedDate = allDates.min(by: {
                    abs($0.timeIntervalSince(targetDate)) < abs($1.timeIntervalSince(targetDate))
                })
            else {
                return nil
            }
            let rows: [ObserveChartHoverTooltipRow] = allSeries.enumerated().compactMap { index, series in
                guard
                    let nearest = series.points.min(by: {
                        abs($0.timestamp.timeIntervalSince(snappedDate))
                            < abs($1.timestamp.timeIntervalSince(snappedDate))
                    })
                else {
                    return nil
                }
                let color = series.color ?? ObserveColors.chartSeries(at: index)
                return ObserveChartHoverTooltipRow(
                    id: series.id,
                    color: color,
                    name: series.name,
                    value: ObserveChartValueFormatter.formatValue(nearest.value, unit: unit)
                )
            }
            guard !rows.isEmpty else {
                return nil
            }
            return ObserveChartHoverTooltipData(
                snappedDate: snappedDate,
                timestampText: ObserveChartTimeAxis.formatTick(snappedDate, in: xDomain),
                rows: rows
            )
        }
    #endif

    @ChartContentBuilder
    private var chartMarks: some ChartContent {
        switch content {
        case .lines(let allSeries):
            if let threshold {
                thresholdBreachBand(threshold: threshold)
            }
            ForEach(Array(allSeries.enumerated()), id: \.element.id) { index, series in
                seriesMarks(series: series, index: index)
            }
            if let threshold {
                thresholdRuleMark(threshold: threshold)
            }
        case .histogram(let buckets):
            histogramMarks(buckets: buckets)
        }
    }

    @ChartContentBuilder
    private func thresholdBreachBand(threshold: ObserveChartThreshold) -> some ChartContent {
        let clampedThreshold = min(max(threshold.value, yDomain.lowerBound), yDomain.upperBound)
        let bandStart = threshold.direction == .above ? clampedThreshold : yDomain.lowerBound
        let bandEnd = threshold.direction == .above ? yDomain.upperBound : clampedThreshold

        if bandEnd > bandStart {
            RectangleMark(
                xStart: .value("Start", xDomain.lowerBound),
                xEnd: .value("End", xDomain.upperBound),
                yStart: .value("Breach Start", bandStart),
                yEnd: .value("Breach End", bandEnd)
            )
            .foregroundStyle(threshold.severity.color.opacity(isSparkline ? 0.06 : 0.08))
            .accessibilityHidden(true)
        }
    }

    @ChartContentBuilder
    private func thresholdRuleMark(threshold: ObserveChartThreshold) -> some ChartContent {
        let ruleMark = RuleMark(y: .value("Threshold", threshold.value))
            .foregroundStyle(Color.observeChartThresholdRule)
            .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 4]))

        if !isSparkline {
            let label =
                threshold.label
                ?? "threshold \(ObserveChartValueFormatter.formatValue(threshold.value, unit: unit))"
            ruleMark.annotation(position: .top, alignment: .trailing, spacing: ObserveSpacing.xxs) {
                Text(label)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(Color.observeTextTertiary)
            }
        } else {
            ruleMark
        }
    }

    @ChartContentBuilder
    private func seriesMarks(series: ObserveChartSeries, index: Int) -> some ChartContent {
        let sortedPoints = series.points.sorted { $0.timestamp < $1.timestamp }
        let color = series.color ?? ObserveColors.chartSeries(at: index)
        let pattern = series.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
        let lineWidth: CGFloat = isSparkline ? 1.7 : 2.0

        if showAreaFill || series.showAreaFill {
            areaFillMarks(series: series, points: sortedPoints, color: color)
        }
        if let threshold {
            breachFillMarks(series: series, points: sortedPoints, threshold: threshold)
        }
        ForEach(Array(sortedPoints.enumerated()), id: \.offset) { _, point in
            LineMark(
                x: .value("Time", point.timestamp),
                y: .value(series.name, point.value),
                series: .value("Series", series.id)
            )
            .foregroundStyle(color)
            .lineStyle(pattern.strokeStyle(lineWidth: lineWidth))
        }
        if series.showTerminalPoint, !isSparkline, let lastPoint = sortedPoints.last {
            PointMark(x: .value("Time", lastPoint.timestamp), y: .value(series.name, lastPoint.value))
                .foregroundStyle(color)
                .symbolSize(34)
        }
    }

    @ChartContentBuilder
    private func areaFillMarks(
        series: ObserveChartSeries,
        points: [ObserveChartPoint],
        color: Color
    ) -> some ChartContent {
        ForEach(Array(points.enumerated()), id: \.offset) { _, point in
            AreaMark(
                x: .value("Time", point.timestamp),
                yStart: .value("Baseline", yDomain.lowerBound),
                yEnd: .value(series.name, point.value),
                series: .value("Series", "\(series.id)-area")
            )
            .foregroundStyle(
                LinearGradient(
                    colors: [color.opacity(0.16), color.opacity(0.02)],
                    startPoint: .top,
                    endPoint: .bottom
                )
            )
        }
    }

    @ChartContentBuilder
    private func breachFillMarks(
        series: ObserveChartSeries,
        points: [ObserveChartPoint],
        threshold: ObserveChartThreshold
    ) -> some ChartContent {
        let breachSegments = ObserveChartGeometry.breachSegments(points: points, threshold: threshold)
        ForEach(breachSegments) { segment in
            ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                AreaMark(
                    x: .value("Time", point.timestamp),
                    yStart: .value("Threshold", min(threshold.value, point.value)),
                    yEnd: .value("Breach", max(threshold.value, point.value)),
                    series: .value("Series", "\(series.id)-breach-\(segment.id)")
                )
                .foregroundStyle(threshold.severity.color.opacity(isSparkline ? 0.16 : 0.22))
            }
        }
    }
}

extension ObserveChartPlotView {
    @ChartContentBuilder
    internal func histogramMarks(buckets: [ObserveChartHistogramBucket]) -> some ChartContent {
        let sortedBuckets = buckets.sorted { $0.start < $1.start }
        ForEach(sortedBuckets) { bucket in
            if let end = bucket.end, end > bucket.start {
                BarMark(
                    xStart: .value("Start", bucket.start),
                    xEnd: .value("End", end),
                    y: .value("Count", bucket.value)
                )
                .foregroundStyle(bucket.tone.color)
                .cornerRadius(ObserveRadius.xs)
            } else {
                BarMark(
                    x: .value("Time", bucket.start),
                    y: .value("Count", bucket.value),
                    width: .ratio(0.74)
                )
                .foregroundStyle(bucket.tone.color)
                .cornerRadius(ObserveRadius.xs)
            }
        }
    }
}
