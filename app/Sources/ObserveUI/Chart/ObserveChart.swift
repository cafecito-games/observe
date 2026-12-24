// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

enum ObserveChartContent: Sendable {
    case lines([ObserveChartSeries])
    case histogram([ObserveChartHistogramBucket])
}

/// Unified Swift Charts wrapper owning axes, number formats, severity palette, threshold bands,
/// series dash patterns, legends, and `AXChartDescriptor` accessibility across the entire Observe app.
public struct ObserveChart: View {
    private let content: ObserveChartContent
    private let unit: ObserveChartUnit
    private let explicitTimeRange: ClosedRange<Date>?
    private let threshold: ObserveChartThreshold?
    private let showAreaFill: Bool
    private let showAxes: Bool
    private let legendStyle: ObserveChartLegendStyle
    private let yAxisBaseline: ObserveChartYBaseline
    private let accessibilityTitle: String
    private let chartHeight: CGFloat?
    private let isSparkline: Bool
    private let hoveredTimestampOverride: Date?

    /// Creates a time-series line (or multi-series line) chart with optional threshold, area fill, and legend.
    public init(
        series: [ObserveChartSeries],
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThreshold? = nil,
        showAreaFill: Bool = false,
        showAxes: Bool = true,
        legend: ObserveChartLegendStyle? = nil,
        yAxisBaseline: ObserveChartYBaseline = .automatic,
        accessibilityTitle: String? = nil,
        height: CGFloat? = 180,
        hoveredTimestampOverride: Date? = nil
    ) {
        self.content = .lines(series)
        self.unit = unit
        self.explicitTimeRange = timeRange
        self.threshold = threshold
        self.showAreaFill = showAreaFill
        self.showAxes = showAxes
        self.legendStyle = legend ?? (series.count > 1 ? .detailed : .hidden)
        self.yAxisBaseline = yAxisBaseline
        self.accessibilityTitle = accessibilityTitle ?? series.first?.name ?? "Metric chart"
        self.chartHeight = height
        self.isSparkline = false
        self.hoveredTimestampOverride = hoveredTimestampOverride
    }

    /// Concise single-series initializer for the common alert/metric line + threshold case.
    public init(
        name: String,
        points: [ObserveChartPoint],
        color: Color? = nil,
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        threshold: ObserveChartThreshold? = nil,
        showAreaFill: Bool = false,
        showTerminalPoint: Bool = true,
        showAxes: Bool = true,
        yAxisBaseline: ObserveChartYBaseline = .automatic,
        accessibilityTitle: String? = nil,
        height: CGFloat? = 180
    ) {
        let singleSeries = ObserveChartSeries(
            name: name,
            points: points,
            color: color ?? (threshold?.severity.color ?? .observeAccent),
            strokePattern: .solid,
            showAreaFill: showAreaFill,
            showTerminalPoint: showTerminalPoint
        )
        self.init(
            series: [singleSeries],
            unit: unit,
            timeRange: timeRange,
            threshold: threshold,
            showAreaFill: showAreaFill,
            showAxes: showAxes,
            legend: .hidden,
            yAxisBaseline: yAxisBaseline,
            accessibilityTitle: accessibilityTitle ?? name,
            height: height
        )
    }

    private init(
        content: ObserveChartContent,
        unit: ObserveChartUnit,
        timeRange: ClosedRange<Date>?,
        threshold: ObserveChartThreshold?,
        showAreaFill: Bool,
        showAxes: Bool,
        legendStyle: ObserveChartLegendStyle,
        yAxisBaseline: ObserveChartYBaseline,
        accessibilityTitle: String,
        height: CGFloat?,
        isSparkline: Bool
    ) {
        self.content = content
        self.unit = unit
        self.explicitTimeRange = timeRange
        self.threshold = threshold
        self.showAreaFill = showAreaFill
        self.showAxes = showAxes
        self.legendStyle = legendStyle
        self.yAxisBaseline = yAxisBaseline
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
        self.isSparkline = isSparkline
        self.hoveredTimestampOverride = nil
    }

    /// Creates a compact, axis-free sparkline suited for alert cards and issue list rows.
    public static func sparkline(
        points: [ObserveChartPoint],
        color: Color = .observeAccent,
        threshold: ObserveChartThreshold? = nil,
        showAreaFill: Bool = false,
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        accessibilityTitle: String = "Trend sparkline",
        height: CGFloat? = 36
    ) -> ObserveChart {
        let series = ObserveChartSeries(
            name: accessibilityTitle,
            points: points,
            color: color,
            strokePattern: .solid,
            showAreaFill: showAreaFill,
            showTerminalPoint: false
        )
        return ObserveChart(
            content: .lines([series]),
            unit: unit,
            timeRange: timeRange,
            threshold: threshold,
            showAreaFill: showAreaFill,
            showAxes: false,
            legendStyle: .hidden,
            yAxisBaseline: .automatic,
            accessibilityTitle: accessibilityTitle,
            height: height,
            isSparkline: true
        )
    }

    /// Creates a bar histogram for event-rate and log-volume distributions, with per-bucket highlight tones.
    public static func histogram(
        buckets: [ObserveChartHistogramBucket],
        unit: ObserveChartUnit = .count,
        timeRange: ClosedRange<Date>? = nil,
        showAxes: Bool = false,
        accessibilityTitle: String = "Event histogram",
        height: CGFloat? = 68
    ) -> ObserveChart {
        ObserveChart(
            content: .histogram(buckets),
            unit: unit,
            timeRange: timeRange,
            threshold: nil,
            showAreaFill: false,
            showAxes: showAxes,
            legendStyle: .hidden,
            yAxisBaseline: .zero,
            accessibilityTitle: accessibilityTitle,
            height: height,
            isSparkline: false
        )
    }

    /// Builds the `ObserveChartAccessibilityModel` backing VoiceOver and Audio Graphs.
    public func accessibilityModel(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveChartAccessibilityModel {
        let accessibleContent: ObserveChartAccessibilityModel.Content
        switch content {
        case .lines(let allSeries):
            accessibleContent = .lines(allSeries)
        case .histogram(let buckets):
            accessibleContent = .histogram(buckets)
        }
        return ObserveChartAccessibilityModel(
            title: accessibilityTitle,
            content: accessibleContent,
            unit: unit,
            xDomain: resolvedXDomain,
            yDomain: resolvedYDomain,
            threshold: threshold,
            timeZone: timeZone,
            locale: locale
        )
    }

    /// Generates the `AXChartDescriptor` exposed by this chart configuration.
    public func makeAccessibilityDescriptor(
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(timeZone: timeZone, locale: locale).makeChartDescriptor()
    }

    public var body: some View {
        let accessibleModel = accessibilityModel()
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ObserveChartPlotView(
                content: content,
                unit: unit,
                xDomain: resolvedXDomain,
                yDomain: resolvedYDomain,
                threshold: threshold,
                showAreaFill: showAreaFill,
                showAxes: showAxes,
                isSparkline: isSparkline,
                hoveredTimestampOverride: hoveredTimestampOverride
            )
            .frame(height: chartHeight)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilityTitle)
            .accessibilityValue(accessibleModel.makeSummary())
            .accessibilityChartDescriptor(ObserveChartAccessibilityRepresentable(model: accessibleModel))

            if case .lines(let allSeries) = content, legendStyle != .hidden, !allSeries.isEmpty {
                ObserveChartLegendView(series: allSeries, unit: unit, style: legendStyle)
            }
        }
    }

    private var resolvedXDomain: ClosedRange<Date> {
        switch content {
        case .lines(let allSeries):
            return ObserveChartGeometry.xDomain(
                dates: allSeries.flatMap { $0.points.map(\.timestamp) },
                explicitRange: explicitTimeRange
            )
        case .histogram(let buckets):
            let dates = buckets.map(\.start) + buckets.compactMap(\.end)
            return ObserveChartGeometry.xDomain(dates: dates, explicitRange: explicitTimeRange)
        }
    }

    private var resolvedYDomain: ClosedRange<Double> {
        switch content {
        case .lines(let allSeries):
            return ObserveChartGeometry.yDomain(
                values: allSeries.flatMap { $0.points.map(\.value) },
                threshold: threshold,
                baseline: yAxisBaseline,
                isHistogram: false
            )
        case .histogram(let buckets):
            return ObserveChartGeometry.yDomain(
                values: buckets.map(\.value),
                threshold: nil,
                baseline: .zero,
                isHistogram: true
            )
        }
    }
}
