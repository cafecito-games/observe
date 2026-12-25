// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Reusable shaded quantile-band chart supporting gap-preserving segments, distinct interior line
/// stroke patterns, optional threshold rules, and VoiceOver / Audio Graphs descriptors.
@MainActor
public struct ObserveQuantileBandChart: View {
    public let series: [ObserveQuantileBandSeries]
    public let unit: ObserveChartUnit
    public let explicitTimeRange: ClosedRange<Date>?
    public let threshold: ObserveChartThresholdRule?
    public let showAxes: Bool
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    #if os(macOS)
        @State private var hoveredTimestamp: Date?
    #endif

    public init(
        series: [ObserveQuantileBandSeries],
        unit: ObserveChartUnit = .milliseconds,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThresholdRule? = nil,
        showAxes: Bool = true,
        accessibilityTitle: String = "Quantile band",
        height: CGFloat? = 160
    ) {
        self.series = series
        self.unit = unit
        self.explicitTimeRange = timeRange
        self.threshold = threshold
        self.showAxes = showAxes
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
    }

    public var resolvedXDomain: ClosedRange<Date> {
        ObserveChartGeometry.xDomain(
            dates: series.flatMap(\.allDates),
            explicitRange: explicitTimeRange
        )
    }

    public var resolvedYDomain: ClosedRange<Double> {
        var values = series.flatMap(\.allValues)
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
    ) -> ObserveQuantileBandAccessibilityModel {
        ObserveQuantileBandAccessibilityModel(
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

        #if os(macOS)
            let hoverTooltipData: ObserveChartHoverTooltipData? =
                showAxes
                ? hoveredTimestamp.flatMap { makeQuantileHoverTooltip(at: $0, in: xDomain) }
                : nil
        #endif

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Chart {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    bandMarks(for: item, index: index)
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
            #if os(macOS)
                .chartOverlay { proxy in
                    if showAxes {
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
            .frame(height: chartHeight)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilityTitle)
            .accessibilityValue(model.makeSummary())
            .accessibilityChartDescriptor(ObserveQuantileBandAXBridge(model: model))

            if !series.isEmpty {
                legendView
            }
        }
    }

    @ChartContentBuilder
    private func bandMarks(for item: ObserveQuantileBandSeries, index: Int) -> some ChartContent {
        let baseColor = item.color ?? ObserveColors.chartSeries(at: index)

        ForEach(item.bandSegments) { segment in
            if segment.samples.count == 1, let only = segment.samples.first {
                RuleMark(
                    x: .value("Time", only.timestamp),
                    yStart: .value(item.lowerLabel, only.lower),
                    yEnd: .value(item.upperLabel, only.upper)
                )
                .foregroundStyle(baseColor.opacity(0.45))
                .lineStyle(StrokeStyle(lineWidth: 3, lineCap: .round))
            } else {
                ForEach(Array(segment.samples.enumerated()), id: \.offset) { _, sample in
                    AreaMark(
                        x: .value("Time", sample.timestamp),
                        yStart: .value(item.lowerLabel, sample.lower),
                        yEnd: .value(item.upperLabel, sample.upper),
                        series: .value("Band", "\(item.id)::\(segment.id)")
                    )
                    .foregroundStyle(baseColor.opacity(0.20))
                }
                ForEach(Array(segment.samples.enumerated()), id: \.offset) { _, sample in
                    LineMark(
                        x: .value("Time", sample.timestamp),
                        y: .value(item.upperLabel, sample.upper),
                        series: .value("Upper", "\(item.id)::upper::\(segment.id)")
                    )
                    .foregroundStyle(baseColor.opacity(0.65))
                    .lineStyle(ObserveChartStrokePattern.dotted.strokeStyle(lineWidth: 1.25))
                }
            }
        }

        ForEach(item.lines) { line in
            quantileLineMarks(line: line, seriesID: item.id, color: baseColor)
        }
    }

    @ChartContentBuilder
    private func quantileLineMarks(
        line: ObserveQuantileLine,
        seriesID: String,
        color: Color
    ) -> some ChartContent {
        let lineWidth: CGFloat = line.isPrimary ? 2.2 : 1.5
        let effectiveColor = line.isPrimary ? color : color.opacity(0.8)

        ForEach(line.segments) { segment in
            if segment.points.count == 1, let only = segment.points.first {
                PointMark(x: .value("Time", only.timestamp), y: .value(line.label, only.value))
                    .foregroundStyle(effectiveColor)
                    .symbolSize(line.isPrimary ? 30 : 20)
            } else {
                ForEach(Array(segment.points.enumerated()), id: \.offset) { _, point in
                    LineMark(
                        x: .value("Time", point.timestamp),
                        y: .value(line.label, point.value),
                        series: .value("QuantileLine", "\(seriesID)::\(line.id)::\(segment.id)")
                    )
                    .foregroundStyle(effectiveColor)
                    .lineStyle(line.strokePattern.strokeStyle(lineWidth: lineWidth))
                }
            }
        }
    }
}

extension ObserveQuantileBandChart {
    private var legendView: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    let color = item.color ?? ObserveColors.chartSeries(at: index)
                    HStack(spacing: ObserveSpacing.xs) {
                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                            .fill(color.opacity(0.28))
                            .overlay(
                                RoundedRectangle(cornerRadius: 2, style: .continuous)
                                    .stroke(color.opacity(0.75), lineWidth: 1)
                            )
                            .frame(width: 14, height: 10)
                            .accessibilityHidden(true)

                        Text(
                            series.count > 1
                                ? "\(item.name) (\(item.lowerLabel)–\(item.upperLabel))"
                                : "\(item.lowerLabel)–\(item.upperLabel) band"
                        )
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                    }

                    if series.count == 1 {
                        ForEach(item.lines) { line in
                            HStack(spacing: ObserveSpacing.xs) {
                                ObserveChartPatternSwatch(color: color, pattern: line.strokePattern)
                                Text(line.label)
                                    .font(ObserveTypography.codeCompact)
                                    .foregroundStyle(ObserveColors.textSecondary)
                            }
                        }
                    }
                }
            }
        }
    }
}

#if os(macOS)
    extension ObserveQuantileBandChart {
        internal func makeQuantileHoverTooltip(
            at targetDate: Date,
            in xDomain: ClosedRange<Date>
        ) -> ObserveChartHoverTooltipData? {
            let allDates = series.flatMap(\.allDates)
            guard
                let snappedDate = allDates.min(by: {
                    abs($0.timeIntervalSince(targetDate)) < abs($1.timeIntervalSince(targetDate))
                })
            else {
                return nil
            }
            let rows = series.enumerated().flatMap { index, item in
                quantileTooltipRows(for: item, index: index, snappedDate: snappedDate)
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

        private func quantileTooltipRows(
            for item: ObserveQuantileBandSeries,
            index: Int,
            snappedDate: Date
        ) -> [ObserveChartHoverTooltipRow] {
            let color = item.color ?? ObserveColors.chartSeries(at: index)
            var rows: [ObserveChartHoverTooltipRow] = []
            for line in item.lines {
                let points = line.segments.flatMap(\.points)
                if let nearest = points.min(by: {
                    abs($0.timestamp.timeIntervalSince(snappedDate))
                        < abs($1.timestamp.timeIntervalSince(snappedDate))
                }) {
                    let name = series.count > 1 ? "\(item.name) \(line.label)" : line.label
                    rows.append(
                        ObserveChartHoverTooltipRow(
                            id: "\(item.id)::\(line.id)",
                            color: color,
                            name: name,
                            value: ObserveChartValueFormatter.formatValue(nearest.value, unit: unit)
                        )
                    )
                }
            }
            let bandSamples = item.bandSegments.flatMap(\.samples)
            if let sample = bandSamples.min(by: {
                abs($0.timestamp.timeIntervalSince(snappedDate))
                    < abs($1.timestamp.timeIntervalSince(snappedDate))
            }) {
                let lowText = ObserveChartValueFormatter.formatValue(sample.lower, unit: unit)
                let highText = ObserveChartValueFormatter.formatValue(sample.upper, unit: unit)
                let name =
                    series.count > 1
                    ? "\(item.name) \(item.lowerLabel)–\(item.upperLabel)"
                    : "\(item.lowerLabel)–\(item.upperLabel)"
                rows.append(
                    ObserveChartHoverTooltipRow(
                        id: "\(item.id)::band",
                        color: color.opacity(0.45),
                        name: name,
                        value: "\(lowText) – \(highText)"
                    )
                )
            }
            return rows
        }
    }
#endif
