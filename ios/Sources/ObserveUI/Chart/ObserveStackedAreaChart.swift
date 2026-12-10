// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Reusable additive stacked-area chart with gap-preserving segments, distinct top-edge dash patterns,
/// legend, optional threshold line, and VoiceOver / Audio Graphs support.
@MainActor
public struct ObserveStackedAreaChart: View {
    public let series: [ObserveStackedAreaSeries]
    public let unit: ObserveChartUnit
    public let explicitTimeRange: ClosedRange<Date>?
    public let threshold: ObserveChartThresholdRule?
    public let showAxes: Bool
    public let legendStyle: ObserveChartLegendStyle
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    public init(
        series: [ObserveStackedAreaSeries],
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThresholdRule? = nil,
        showAxes: Bool = true,
        legendStyle: ObserveChartLegendStyle? = nil,
        accessibilityTitle: String = "Stacked area",
        height: CGFloat? = 160
    ) {
        self.series = series
        self.unit = unit
        self.explicitTimeRange = timeRange
        self.threshold = threshold
        self.showAxes = showAxes
        self.legendStyle = legendStyle ?? (series.count > 1 ? .compact : .hidden)
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
    }

    public var resolvedXDomain: ClosedRange<Date> {
        ObserveChartGeometry.xDomain(
            dates: series.flatMap { $0.allPoints.map(\.timestamp) },
            explicitRange: explicitTimeRange
        )
    }

    public var resolvedYDomain: ClosedRange<Double> {
        var values = series.flatMap { item in
            item.allPoints.flatMap { [$0.yStart, $0.yEnd] }
        }
        if let threshold, threshold.value.isFinite {
            values.append(threshold.value)
        }
        return ObserveChartGeometry.yDomain(
            values: values,
            threshold: threshold?.directionalThreshold,
            baseline: .zero,
            isHistogram: false
        )
    }

    public func accessibilityModel(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveStackedAreaAccessibilityModel {
        ObserveStackedAreaAccessibilityModel(
            title: accessibilityTitle,
            series: series,
            unit: unit,
            xDomain: resolvedXDomain,
            yDomain: resolvedYDomain,
            threshold: threshold,
            timeZone: timeZone,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(timeZone: timeZone, locale: locale).makeChartDescriptor()
    }

    public var body: some View {
        let model = accessibilityModel()
        let xDomain = resolvedXDomain
        let yDomain = resolvedYDomain
        let duration = xDomain.upperBound.timeIntervalSince(xDomain.lowerBound)
        let xTicks = ObserveChartTimeAxis.tickDates(
            in: xDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration)
        )

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Chart {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    stackedSeriesMarks(item: item, index: index)
                }

                if let threshold, threshold.value.isFinite {
                    RuleMark(y: .value("Threshold", threshold.value))
                        .foregroundStyle(Color.observeChartThresholdRule)
                        .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 4]))
                        .annotation(position: .top, alignment: .trailing, spacing: ObserveSpacing.xxs) {
                            Text(threshold.formattedLabel(unit: unit))
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(Color.observeTextTertiary)
                        }
                }
            }
            .chartXScale(domain: xDomain)
            .chartYScale(domain: yDomain)
            .chartLegend(.hidden)
            .chartXAxis(showAxes ? .visible : .hidden)
            .chartYAxis(showAxes ? .visible : .hidden)
            .chartXAxis {
                AxisMarks(values: xTicks) { value in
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
            .frame(height: chartHeight)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilityTitle)
            .accessibilityValue(model.makeSummary())
            .accessibilityChartDescriptor(ObserveStackedAreaAXBridge(model: model))

            if legendStyle != .hidden, !series.isEmpty {
                legendView
            }
        }
    }

    @ChartContentBuilder
    private func stackedSeriesMarks(item: ObserveStackedAreaSeries, index: Int) -> some ChartContent {
        let color = item.color ?? ObserveColors.chartSeries(at: index)
        let pattern = item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)

        ForEach(item.segments) { segment in
            if segment.points.count == 1, let only = segment.points.first {
                RuleMark(
                    x: .value("Time", only.timestamp),
                    yStart: .value("Start", only.yStart),
                    yEnd: .value("End", only.yEnd)
                )
                .foregroundStyle(color.opacity(0.45))
                .lineStyle(StrokeStyle(lineWidth: 4, lineCap: .butt))

                PointMark(x: .value("Time", only.timestamp), y: .value(item.name, only.yEnd))
                    .foregroundStyle(color)
                    .symbolSize(24)
            } else {
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    AreaMark(
                        x: .value("Time", point.timestamp),
                        yStart: .value("Start", point.yStart),
                        yEnd: .value("End", point.yEnd),
                        series: .value("Area", "\(item.id)::\(segment.id)")
                    )
                    .foregroundStyle(color.opacity(0.28))
                }
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    LineMark(
                        x: .value("Time", point.timestamp),
                        y: .value(item.name, point.yEnd),
                        series: .value("Stroke", "\(item.id)::stroke::\(segment.id)")
                    )
                    .foregroundStyle(color)
                    .lineStyle(pattern.strokeStyle(lineWidth: 1.75))
                }
            }
        }
    }

    private var legendView: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    HStack(spacing: ObserveSpacing.xs) {
                        ObserveChartPatternSwatch(
                            color: item.color ?? ObserveColors.chartSeries(at: index),
                            pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
                        )
                        Text(item.name)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                        if let summaryText = item.formattedSummaryValue {
                            Text(summaryText)
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textPrimary)
                        }
                    }
                }
            }
        }
    }
}
