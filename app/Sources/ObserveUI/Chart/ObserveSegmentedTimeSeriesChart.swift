// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Reusable segmented multi-series line chart preserving bucket gaps, deterministic dash patterns,
/// historical dashed baseline overlays, interactive scrub tooltips, 5-operator threshold lines,
/// and full VoiceOver / Audio Graphs support.
@MainActor
public struct ObserveSegmentedTimeSeriesChart: View {
    public let series: [ObserveSegmentedChartSeries]
    public let baselineSeries: [ObserveBaselineChartSeries]
    public let comparisonLabel: String?
    public let baselineWarning: String?
    public let bucketStep: TimeInterval?
    public let unit: ObserveChartUnit
    public let explicitTimeRange: ClosedRange<Date>?
    public let threshold: ObserveChartThresholdRule?
    public let annotations: [ObserveChartAnnotationCluster]
    public let unavailableAnnotationLabels: [String]
    public let isAnnotationTruncated: Bool
    public let isCompactLayout: Bool
    public let onSelectAnnotationCluster: (@MainActor (ObserveChartAnnotationCluster) -> Void)?
    public let showAxes: Bool
    public let legendStyle: ObserveChartLegendStyle
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?
    public let previewHoverDate: Date?

    @State private var selectedTimestamp: Date?
    #if os(macOS)
        @State private var hoveredTimestamp: Date?
    #endif

    public init(
        series: [ObserveSegmentedChartSeries],
        baselineSeries: [ObserveBaselineChartSeries] = [],
        comparisonLabel: String? = nil,
        baselineWarning: String? = nil,
        bucketStep: TimeInterval? = nil,
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThresholdRule? = nil,
        annotations: [ObserveChartAnnotationCluster] = [],
        unavailableAnnotationLabels: [String] = [],
        isAnnotationTruncated: Bool = false,
        isCompactLayout: Bool = false,
        onSelectAnnotationCluster: (@MainActor (ObserveChartAnnotationCluster) -> Void)? = nil,
        showAxes: Bool = true,
        legendStyle: ObserveChartLegendStyle? = nil,
        accessibilityTitle: String = "Time series",
        height: CGFloat? = 160,
        previewHoverDate: Date? = nil
    ) {
        self.series = series
        self.baselineSeries = baselineSeries
        self.comparisonLabel = comparisonLabel
        self.baselineWarning = baselineWarning
        self.bucketStep = bucketStep
        self.unit = unit
        self.explicitTimeRange = timeRange
        self.threshold = threshold
        self.annotations = annotations
        self.unavailableAnnotationLabels = unavailableAnnotationLabels
        self.isAnnotationTruncated = isAnnotationTruncated
        self.isCompactLayout = isCompactLayout
        self.onSelectAnnotationCluster = onSelectAnnotationCluster
        self.showAxes = showAxes
        self.legendStyle = legendStyle ?? ((series.count > 1 || !baselineSeries.isEmpty) ? .compact : .hidden)
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
        self.previewHoverDate = previewHoverDate
    }

    public var resolvedXDomain: ClosedRange<Date> {
        let dates =
            series.flatMap { $0.allPoints.map(\.timestamp) }
            + baselineSeries.flatMap { $0.allPoints.map(\.timestamp) }
        return ObserveChartGeometry.xDomain(dates: dates, explicitRange: explicitTimeRange)
    }

    public var resolvedYDomain: ClosedRange<Double> {
        var values = series.flatMap { $0.allPoints.map(\.value) }
        values.append(contentsOf: baselineSeries.flatMap { $0.allPoints.map(\.value) })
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

    public func tooltipSnapshot(
        at date: Date,
        step: TimeInterval? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveTimeSeriesTooltipSnapshot? {
        ObserveSegmentedTimeSeriesInspection.tooltipSnapshot(
            for: ObserveSegmentedTimeSeriesInspection.Query(
                selectedDate: date,
                series: series,
                baselineSeries: baselineSeries,
                comparisonLabel: comparisonLabel,
                unit: unit,
                xDomain: resolvedXDomain,
                step: step ?? bucketStep,
                timeZone: timeZone,
                locale: locale
            )
        )
    }

    public func accessibilityModel(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveSegmentedChartAXModel {
        ObserveSegmentedChartAXModel(
            title: accessibilityTitle,
            series: series,
            baselineSeries: baselineSeries,
            comparisonLabel: comparisonLabel,
            baselineWarning: baselineWarning,
            unit: unit,
            xDomain: resolvedXDomain,
            yDomain: resolvedYDomain,
            threshold: threshold,
            annotations: annotations,
            unavailableAnnotationLabels: unavailableAnnotationLabels,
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
        let activeTooltip = selectedTimestamp.flatMap { tooltipSnapshot(at: $0) }
        #if os(macOS)
            let hoverTooltipData: ObserveChartHoverTooltipData? =
                showAxes
                ? (previewHoverDate ?? hoveredTimestamp)
                    .flatMap { tooltipSnapshot(at: $0) }
                    .map(Self.makeHoverTooltipData(from:))
                : nil
        #endif

        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if let activeTooltip {
                tooltipBanner(activeTooltip)
            }

            Chart {
                if let threshold, let directional = threshold.directionalThreshold {
                    thresholdBandMark(threshold: directional, xDomain: xDomain, yDomain: yDomain)
                }
                ForEach(Array(baselineSeries.enumerated()), id: \.element.id) { index, baseline in
                    baselineMarks(baseline: baseline, index: index)
                }
                ForEach(Array(series.enumerated()), id: \.element.id) { index, item in
                    seriesMarks(series: item, index: index)
                }
                ForEach(annotations) { cluster in
                    annotationRuleMark(cluster: cluster, xDomain: xDomain)
                }
                if let threshold, threshold.value.isFinite {
                    thresholdRuleMark(threshold: threshold)
                }
                if let activeTooltip {
                    RuleMark(x: .value("Selected", activeTooltip.selectedTimestamp))
                        .foregroundStyle(Color.observeTextTertiary.opacity(0.6))
                        .lineStyle(StrokeStyle(lineWidth: 1, dash: [3, 3]))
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
            #if !os(macOS)
                .chartXSelection(value: $selectedTimestamp)
            #endif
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
            .accessibilityChartDescriptor(ObserveSegmentedChartAXBridge(model: model))

            if hasAnnotationFooter {
                annotationFooterView(xDomain: xDomain)
            }

            if legendStyle != .hidden, !series.isEmpty {
                legendView
            }
        }
    }
}
