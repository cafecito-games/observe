// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Reusable additive stacked-area chart with optional 100% normalization, gap-preserving segments,
/// distinct top-edge dash patterns, incomplete-coverage banner, interactive bucket inspection,
/// legend, optional threshold line, and VoiceOver / Audio Graphs support.
@MainActor
public struct ObserveStackedAreaChart: View {
    public let series: [ObserveStackedAreaSeries]
    public let unit: ObserveChartUnit
    public let mode: ObserveStackedAreaMode
    public let coverage: ObserveStackedAreaCoverage
    public let zeroTotalTimestamps: Set<Date>
    public let bucketStep: TimeInterval?
    public let expectedSeriesCount: Int?
    public let allowsInteraction: Bool
    public let explicitTimeRange: ClosedRange<Date>?
    public let threshold: ObserveChartThresholdRule?
    public let showAxes: Bool
    public let legendStyle: ObserveChartLegendStyle
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    @State private var selectedTimestamp: Date?
    #if os(macOS)
        @State private var hoveredTimestamp: Date?
    #endif

    public init(
        series: [ObserveStackedAreaSeries],
        unit: ObserveChartUnit = .count,
        mode: ObserveStackedAreaMode = .absolute,
        coverage: ObserveStackedAreaCoverage = .complete,
        zeroTotalTimestamps: Set<Date> = [],
        bucketStep: TimeInterval? = nil,
        expectedSeriesCount: Int? = nil,
        allowsInteraction: Bool = true,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThresholdRule? = nil,
        showAxes: Bool = true,
        legendStyle: ObserveChartLegendStyle? = nil,
        accessibilityTitle: String = "Stacked area",
        height: CGFloat? = 160
    ) {
        self.series = series
        self.unit = unit
        self.mode = mode
        self.coverage = coverage
        self.zeroTotalTimestamps = zeroTotalTimestamps
        self.bucketStep = bucketStep
        self.expectedSeriesCount = expectedSeriesCount
        self.allowsInteraction = allowsInteraction
        self.explicitTimeRange = timeRange
        self.threshold = threshold
        self.showAxes = showAxes
        self.legendStyle = legendStyle ?? (series.count > 1 ? .compact : .hidden)
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
    }

    public var resolvedXDomain: ClosedRange<Date> {
        ObserveChartGeometry.xDomain(
            dates: series.flatMap { $0.allPoints.map(\.timestamp) } + Array(zeroTotalTimestamps),
            explicitRange: explicitTimeRange
        )
    }

    public var resolvedYDomain: ClosedRange<Double> {
        if mode == .percent {
            return 0...100
        }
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
            mode: mode,
            coverage: coverage,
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

    internal var activeInspection: ObserveStackedAreaBucketInspection? {
        guard allowsInteraction, let selectedTimestamp else {
            return nil
        }
        return ObserveStackedAreaGeometry.inspectBucket(
            at: selectedTimestamp,
            in: series,
            mode: mode,
            unit: unit,
            zeroTotalTimestamps: zeroTotalTimestamps,
            bucketStep: bucketStep,
            expectedSeriesCount: expectedSeriesCount
        )
    }

    private var stackSpacing: CGFloat {
        if let chartHeight, chartHeight <= 100 {
            return ObserveSpacing.xs
        }
        return ObserveSpacing.sm
    }

    public var body: some View {
        let model = accessibilityModel()
        let xDomain = resolvedXDomain
        let yDomain = resolvedYDomain

        VStack(alignment: .leading, spacing: stackSpacing) {
            if let notice = coverage.notice {
                coverageBanner(notice)
            }

            if let inspection = activeInspection {
                bucketInspectionBanner(inspection, in: xDomain)
            }

            plotView(model: model, xDomain: xDomain, yDomain: yDomain)

            if legendStyle != .hidden, !series.isEmpty {
                legendView
            }
        }
    }

    @ViewBuilder
    private func plotView(
        model: ObserveStackedAreaAccessibilityModel,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>
    ) -> some View {
        let basePlot = makeStackedChart(model: model, xDomain: xDomain, yDomain: yDomain)
        #if os(macOS)
            basePlot
        #else
            if allowsInteraction {
                basePlot.chartXSelection(value: $selectedTimestamp)
            } else {
                basePlot
            }
        #endif
    }

    private func makeStackedChart(
        model: ObserveStackedAreaAccessibilityModel,
        xDomain: ClosedRange<Date>,
        yDomain: ClosedRange<Double>
    ) -> some View {
        let duration = xDomain.upperBound.timeIntervalSince(xDomain.lowerBound)
        let xTicks = ObserveChartTimeAxis.tickDates(
            in: xDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration)
        )
        #if os(macOS)
            let hoverTooltipData = resolvedHoverTooltip(in: xDomain)
        #endif

        return Chart {
            chartPlotContent()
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
        .chartXAxis { xAxisContent(xTicks: xTicks, xDomain: xDomain) }
        .chartYAxis { yAxisContent() }
        .chartPlotStyle { $0.clipped() }
        #if os(macOS)
            .chartOverlay { proxy in
                if allowsInteraction && showAxes {
                    ObserveChartHoverOverlay(
                        proxy: proxy,
                        tooltipData: hoverTooltipData,
                        onHoverDateChanged: { hoveredTimestamp = $0 }
                    )
                }
            }
        #endif
        .frame(height: chartHeight)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(model.makeSummary())
        .accessibilityChartDescriptor(ObserveStackedAreaAXBridge(model: model))
    }

    #if os(macOS)
        private func resolvedHoverTooltip(
            in xDomain: ClosedRange<Date>
        ) -> ObserveChartHoverTooltipData? {
            guard allowsInteraction && showAxes, let hoveredTimestamp else {
                return nil
            }
            return makeStackedHoverTooltip(at: hoveredTimestamp, in: xDomain)
        }
    #endif

    #if os(macOS)
        private func makeStackedHoverTooltip(
            at date: Date,
            in xDomain: ClosedRange<Date>
        ) -> ObserveChartHoverTooltipData? {
            guard
                let inspection = ObserveStackedAreaGeometry.inspectBucket(
                    at: date,
                    in: series,
                    mode: mode,
                    unit: unit,
                    zeroTotalTimestamps: zeroTotalTimestamps,
                    bucketStep: bucketStep,
                    expectedSeriesCount: expectedSeriesCount
                )
            else {
                return nil
            }
            let rows = inspection.entries.map { entry in
                let displayValue =
                    mode == .percent
                    ? (entry.formattedSharePercent ?? entry.formattedRawValue)
                    : entry.formattedRawValue
                return ObserveChartHoverTooltipRow(
                    id: entry.id,
                    color: entry.color,
                    name: entry.seriesName,
                    value: displayValue
                )
            }
            guard !rows.isEmpty else {
                return nil
            }
            return ObserveChartHoverTooltipData(
                snappedDate: inspection.timestamp,
                timestampText: ObserveChartTimeAxis.formatTick(inspection.timestamp, in: xDomain),
                rows: rows
            )
        }
    #endif
}
