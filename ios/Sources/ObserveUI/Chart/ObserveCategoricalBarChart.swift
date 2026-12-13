// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Swift Charts categorical bar chart supporting vertical ranked, grouped, stacked, and 100% stacked
/// layouts in both horizontal and vertical orientations with stable legends and Audio Graphs support.
@MainActor
public struct ObserveCategoricalBarChart: View {
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass

    public let categories: [ObserveBarCategory]
    public let series: [ObserveBarSeriesEntry]
    public let orientation: ObserveBarOrientation
    public let mode: ObserveBarLayoutMode
    public let unit: ObserveChartUnit
    public let categoryAxisTitle: String
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?
    public let isCompactHeight: Bool

    public init(
        categories: [ObserveBarCategory],
        series: [ObserveBarSeriesEntry],
        orientation: ObserveBarOrientation,
        mode: ObserveBarLayoutMode,
        unit: ObserveChartUnit = .count,
        categoryAxisTitle: String = "Category",
        accessibilityTitle: String = "Bar chart",
        height: CGFloat? = 156,
        isCompactHeight: Bool = false
    ) {
        self.categories = categories
        self.series = series
        self.orientation = orientation
        self.mode = mode
        self.unit = unit
        self.categoryAxisTitle = categoryAxisTitle
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
        self.isCompactHeight = isCompactHeight
    }

    public var resolvedValueDomain: ClosedRange<Double> {
        ObserveCategoricalBarGeometry.valueDomain(categories: categories, mode: mode)
    }

    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveCategoricalBarAccessibilityModel {
        ObserveCategoricalBarAccessibilityModel(
            title: accessibilityTitle,
            orientation: orientation,
            mode: mode,
            categories: categories,
            series: series,
            unit: unit,
            categoryAxisTitle: categoryAxisTitle,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(locale: locale).makeChartDescriptor()
    }

    private var isCompactLayout: Bool {
        isCompactHeight || horizontalSizeClass == .compact
    }

    private var categoryLabels: [String] {
        categories.map(\.label)
    }

    private var allSegments: [ObserveBarSegment] {
        categories.flatMap(\.segments)
    }

    private var percentTickValues: [Double] {
        isCompactLayout ? [0, 50, 100] : [0, 25, 50, 75, 100]
    }

    public var body: some View {
        let model = accessibilityModel()

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            configuredChart
                .frame(height: chartHeight)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(accessibilityTitle)
                .accessibilityValue(model.makeSummary())
                .accessibilityChartDescriptor(ObserveCategoricalBarAXBridge(model: model))

            if mode.isMultiSeries, !series.isEmpty {
                legendView
            }
        }
    }

    @ViewBuilder
    private var configuredChart: some View {
        switch orientation {
        case .vertical:
            verticalChart
        case .horizontal:
            horizontalChart
        }
    }

    private var verticalChart: some View {
        let base = Chart {
            verticalMarks
        }
        .chartXScale(domain: categoryLabels)
        .chartYScale(domain: resolvedValueDomain)
        .chartLegend(.hidden)
        .chartXAxis {
            AxisMarks(values: categoryLabels) { value in
                if let label = value.as(String.self) {
                    AxisValueLabel {
                        Text(label)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textMuted)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .frame(maxWidth: isCompactLayout ? 56 : 92)
                    }
                }
            }
        }
        .chartYAxis {
            if mode == .stackedPercent {
                AxisMarks(position: .leading, values: percentTickValues) { value in
                    AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                        .foregroundStyle(Color.observeChartGrid)
                    if let numericValue = value.as(Double.self) {
                        AxisValueLabel {
                            Text(ObserveCategoricalBarGeometry.formatPercent(numericValue))
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textMuted)
                        }
                    }
                }
            } else {
                AxisMarks(position: .leading, values: .automatic(desiredCount: isCompactLayout ? 3 : 4)) { value in
                    AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                        .foregroundStyle(Color.observeChartGrid)
                    if let numericValue = value.as(Double.self) {
                        AxisValueLabel {
                            Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: unit))
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textMuted)
                        }
                    }
                }
            }
        }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }

        return applySeriesStyleScale(to: base)
    }

    private var horizontalChart: some View {
        let base = Chart {
            horizontalMarks
        }
        .chartXScale(domain: resolvedValueDomain)
        .chartYScale(domain: categoryLabels)
        .chartLegend(.hidden)
        .chartYAxis {
            AxisMarks(position: .leading, values: categoryLabels) { value in
                if let label = value.as(String.self) {
                    AxisValueLabel {
                        Text(label)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                            .frame(maxWidth: isCompactLayout ? 72 : 112, alignment: .trailing)
                    }
                }
            }
        }
        .chartXAxis {
            if mode == .stackedPercent {
                AxisMarks(values: percentTickValues) { value in
                    AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                        .foregroundStyle(Color.observeChartGrid)
                    if let numericValue = value.as(Double.self) {
                        AxisValueLabel {
                            Text(ObserveCategoricalBarGeometry.formatPercent(numericValue))
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textMuted)
                        }
                    }
                }
            } else {
                AxisMarks(values: .automatic(desiredCount: isCompactLayout ? 3 : 4)) { value in
                    AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                        .foregroundStyle(Color.observeChartGrid)
                    if let numericValue = value.as(Double.self) {
                        AxisValueLabel {
                            Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: unit))
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textMuted)
                        }
                    }
                }
            }
        }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }

        return applySeriesStyleScale(to: base)
    }
}

extension ObserveCategoricalBarChart {
    @ViewBuilder
    private func applySeriesStyleScale<Content: View>(to content: Content) -> some View {
        if mode == .grouped, !series.isEmpty {
            content.chartForegroundStyleScale(
                domain: series.map(\.label),
                range: series.map { ObserveColors.chartSeries(at: $0.paletteIndex) }
            )
        } else {
            content
        }
    }

    @ChartContentBuilder
    private var verticalMarks: some ChartContent {
        switch mode {
        case .ranked:
            ForEach(allSegments) { segment in
                BarMark(
                    x: .value(categoryAxisTitle, segment.categoryLabel),
                    y: .value("Value", segment.value)
                )
                .foregroundStyle(rankedFillColor(for: segment.severity))
                .cornerRadius(ObserveRadius.xs)
                .annotation(position: .top, alignment: .center, spacing: ObserveSpacing.xxs) {
                    if !isCompactLayout, let symbol = severitySymbol(for: segment.severity) {
                        Image(systemName: symbol)
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(segment.severity.color)
                    }
                }
            }

        case .grouped:
            ForEach(allSegments) { segment in
                BarMark(
                    x: .value(categoryAxisTitle, segment.categoryLabel),
                    y: .value("Value", segment.value)
                )
                .foregroundStyle(by: .value("Series", segment.seriesLabel))
                .position(by: .value("Series", segment.seriesLabel))
                .cornerRadius(ObserveRadius.xs)
            }

        case .stacked, .stackedPercent:
            ForEach(allSegments) { segment in
                BarMark(
                    x: .value(categoryAxisTitle, segment.categoryLabel),
                    yStart: .value("Start", segment.start),
                    yEnd: .value("End", segment.end)
                )
                .foregroundStyle(ObserveColors.chartSeries(at: segment.paletteIndex))
            }
        }
    }

    @ChartContentBuilder
    private var horizontalMarks: some ChartContent {
        switch mode {
        case .ranked:
            ForEach(allSegments) { segment in
                BarMark(
                    x: .value("Value", segment.value),
                    y: .value(categoryAxisTitle, segment.categoryLabel)
                )
                .foregroundStyle(rankedFillColor(for: segment.severity))
                .cornerRadius(ObserveRadius.xs)
            }

        case .grouped:
            ForEach(allSegments) { segment in
                BarMark(
                    x: .value("Value", segment.value),
                    y: .value(categoryAxisTitle, segment.categoryLabel)
                )
                .foregroundStyle(by: .value("Series", segment.seriesLabel))
                .position(by: .value("Series", segment.seriesLabel))
                .cornerRadius(ObserveRadius.xs)
            }

        case .stacked, .stackedPercent:
            ForEach(allSegments) { segment in
                BarMark(
                    xStart: .value("Start", segment.start),
                    xEnd: .value("End", segment.end),
                    y: .value(categoryAxisTitle, segment.categoryLabel)
                )
                .foregroundStyle(ObserveColors.chartSeries(at: segment.paletteIndex))
            }
        }
    }

    private var legendView: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(series) { entry in
                    HStack(spacing: ObserveSpacing.xs) {
                        ObserveChartPatternSwatch(
                            color: ObserveColors.chartSeries(at: entry.paletteIndex),
                            pattern: entry.strokePattern
                        )
                        Text(entry.label)
                            .font(ObserveTypography.codeCompact)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .lineLimit(1)
                    }
                }
            }
        }
    }

    private func rankedFillColor(for severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.accent : severity.color
    }

    private func severitySymbol(for severity: ObserveSeverity) -> String? {
        switch severity {
        case .critical:
            return "exclamationmark.octagon.fill"
        case .warning:
            return "exclamationmark.triangle.fill"
        case .healthy:
            return "checkmark.circle.fill"
        case .neutral:
            return nil
        }
    }
}
