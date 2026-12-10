// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Reusable segmented multi-series line chart preserving bucket gaps, deterministic dash patterns,
/// 5-operator threshold lines, and full VoiceOver / Audio Graphs support.
@MainActor
public struct ObserveSegmentedTimeSeriesChart: View {
    public let series: [ObserveSegmentedChartSeries]
    public let unit: ObserveChartUnit
    public let explicitTimeRange: ClosedRange<Date>?
    public let threshold: ObserveChartThresholdRule?
    public let showAxes: Bool
    public let legendStyle: ObserveChartLegendStyle
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    public init(
        series: [ObserveSegmentedChartSeries],
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThresholdRule? = nil,
        showAxes: Bool = true,
        legendStyle: ObserveChartLegendStyle? = nil,
        accessibilityTitle: String = "Time series",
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
            dates: series.flatMap { $0.allPoints.map(\.timestamp) }, explicitRange: explicitTimeRange)
    }

    public var resolvedYDomain: ClosedRange<Double> {
        var values = series.flatMap { $0.allPoints.map(\.value) }
        if let threshold, threshold.value.isFinite {
            values.append(threshold.value)
        }
        return ObserveChartGeometry.yDomain(
            values: values,
            threshold: threshold?.directionalThreshold,
            baseline: .automatic,
            isHistogram: false
        )
    }

    public func accessibilityModel(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveSegmentedChartAXModel {
        ObserveSegmentedChartAXModel(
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
                if let threshold, let directional = threshold.directionalThreshold {
                    thresholdBandMark(threshold: directional, xDomain: xDomain, yDomain: yDomain)
                }
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    seriesMarks(series: item, index: index)
                }
                if let threshold, threshold.value.isFinite {
                    thresholdRuleMark(threshold: threshold)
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
            .accessibilityChartDescriptor(ObserveSegmentedChartAXBridge(model: model))

            if legendStyle != .hidden, !series.isEmpty {
                legendView
            }
        }
    }

    @ChartContentBuilder
    private func thresholdBandMark(
        threshold: ObserveChartThreshold,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>
    ) -> some ChartContent {
        let clamped = min(max(threshold.value, yDomain.lowerBound), yDomain.upperBound)
        let bandStart = threshold.direction == .above ? clamped : yDomain.lowerBound
        let bandEnd = threshold.direction == .above ? yDomain.upperBound : clamped
        if bandEnd > bandStart {
            RectangleMark(
                xStart: .value("Start", xDomain.lowerBound),
                xEnd: .value("End", xDomain.upperBound),
                yStart: .value("Breach Start", bandStart),
                yEnd: .value("Breach End", bandEnd)
            )
            .foregroundStyle(threshold.severity.color.opacity(0.08))
            .accessibilityHidden(true)
        }
    }

    @ChartContentBuilder
    private func thresholdRuleMark(threshold: ObserveChartThresholdRule) -> some ChartContent {
        RuleMark(y: .value("Threshold", threshold.value))
            .foregroundStyle(Color.observeChartThresholdRule)
            .lineStyle(StrokeStyle(lineWidth: 1, dash: [4, 4]))
            .annotation(position: .top, alignment: .trailing, spacing: ObserveSpacing.xxs) {
                Text(threshold.formattedLabel(unit: unit))
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(Color.observeTextTertiary)
            }
    }

    @ChartContentBuilder
    private func seriesMarks(series item: ObserveSegmentedChartSeries, index: Int) -> some ChartContent {
        let color = item.color ?? ObserveColors.chartSeries(at: index)
        let pattern = item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)

        ForEach(item.segments) { segment in
            if segment.points.count == 1, let only = segment.points.first {
                PointMark(x: .value("Time", only.timestamp), y: .value(item.name, only.value))
                    .foregroundStyle(color)
                    .symbolSize(28)
            } else {
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    LineMark(
                        x: .value("Time", point.timestamp),
                        y: .value(item.name, point.value),
                        series: .value("Series", "\(item.id)::\(segment.id)")
                    )
                    .foregroundStyle(color)
                    .lineStyle(pattern.strokeStyle(lineWidth: 2.0))
                }
            }
        }
    }

    @ViewBuilder
    private var legendView: some View {
        switch legendStyle {
        case .hidden:
            EmptyView()
        case .compact:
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
                                .foregroundStyle(Color.observeTextSecondary)
                        }
                    }
                }
            }
        case .detailed:
            VStack(spacing: ObserveSpacing.xs) {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    let summary =
                        item.formattedSummaryValue
                        ?? item.summaryValue.map { ObserveChartValueFormatter.formatValue($0, unit: unit) }
                    HStack(spacing: ObserveSpacing.sm) {
                        ObserveChartPatternSwatch(
                            color: item.color ?? ObserveColors.chartSeries(at: index),
                            pattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index)
                        )
                        Text(item.name).font(ObserveTypography.code).foregroundStyle(Color.observeTextPrimary)
                            .lineLimit(1)
                        Spacer(minLength: ObserveSpacing.sm)
                        if let summary {
                            Text(summary).font(ObserveTypography.captionSemibold.monospacedDigit())
                                .foregroundStyle(Color.observeTextPrimary)
                        }
                    }
                }
            }
        }
    }
}
