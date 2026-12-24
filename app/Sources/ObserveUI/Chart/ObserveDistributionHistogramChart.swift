// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

/// Native Swift Charts value-distribution histogram rendering adaptive DDSketch bins, unit-formatted
/// value ticks, summary statistics, multi-series legends, and `AXChartDescriptor` VoiceOver support.
@MainActor
public struct ObserveDistributionHistogramChart: View {
    @Environment(\.dynamicTypeSize) internal var dynamicTypeSize
    @State internal var selectedXValue: Double?

    public let model: ObserveDistributionHistogramModel
    public let showAxes: Bool
    public let showSummaryStats: Bool
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    public init(
        model: ObserveDistributionHistogramModel,
        showAxes: Bool = true,
        showSummaryStats: Bool = true,
        accessibilityTitle: String = "Distribution histogram",
        height: CGFloat? = 152
    ) {
        self.model = model
        self.showAxes = showAxes
        self.showSummaryStats = showSummaryStats
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
    }

    public var resolvedXDomain: ClosedRange<Double> {
        ObserveDistributionHistogramGeometry.xDomain(for: model)
    }

    public var resolvedYDomain: ClosedRange<Double> {
        ObserveDistributionHistogramGeometry.yDomain(for: model)
    }

    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveHistogramAccessibilityModel {
        ObserveHistogramAccessibilityModel(
            title: accessibilityTitle,
            histogram: model,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(locale: locale).makeChartDescriptor()
    }

    public var body: some View {
        let accessibleModel = accessibilityModel()
        let tickCount = dynamicTypeSize.isAccessibilitySize ? 3 : 4
        let xTicks = ObserveDistributionHistogramGeometry.xTicks(for: model, maxTicks: tickCount)

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            histogramChart(xTicks: xTicks, accessibleModel: accessibleModel)

            if showSummaryStats {
                summaryStatsStrip
            }

            if model.series.count > 1 {
                legendView
            }
        }
    }

    private func histogramChart(
        xTicks: [Double],
        accessibleModel: ObserveHistogramAccessibilityModel
    ) -> some View {
        let xDomain = resolvedXDomain
        let yDomain = resolvedYDomain

        return Group {
            if model.displayMode == .cdf {
                cdfChart(xTicks: xTicks, xDomain: xDomain, yDomain: yDomain, accessibleModel: accessibleModel)
            } else {
                let bars = ObserveDistributionHistogramGeometry.stackedBars(for: model)
                Chart {
                    barMarks(bars)
                    referenceMarks(in: xDomain)
                }
                .chartXScale(domain: xDomain)
                .chartYScale(domain: yDomain)
                .chartLegend(.hidden)
                .chartXAxis(showAxes ? .visible : .hidden)
                .chartYAxis(showAxes ? .visible : .hidden)
                .chartXAxis { xAxisContent(ticks: xTicks) }
                .chartYAxis { yAxisContent }
                .chartPlotStyle { plotArea in
                    plotArea.clipped()
                }
                .frame(height: chartHeight)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(accessibilityTitle)
                .accessibilityValue(accessibleModel.makeSummary())
                .accessibilityChartDescriptor(ObserveHistogramAXBridge(model: accessibleModel))
            }
        }
    }
}

extension ObserveDistributionHistogramChart {
    private struct SummaryStatItem: Identifiable {
        let id: String
        let label: String
        let accessibilityLabel: String
        let value: String
    }

    @ChartContentBuilder
    private func barMarks(_ bars: [ObserveDistributionHistogramBarSegment]) -> some ChartContent {
        ForEach(bars) { bar in
            let color = bar.color ?? ObserveColors.chartSeries(at: bar.seriesIndex)
            RectangleMark(
                xStart: .value("Lower", bar.visualLower),
                xEnd: .value("Upper", bar.visualUpper),
                yStart: .value("Start", bar.yStart),
                yEnd: .value("Samples", bar.yEnd)
            )
            .foregroundStyle(color)
            .cornerRadius(ObserveRadius.xs)
        }
    }

    @AxisContentBuilder
    internal func xAxisContent(ticks: [Double]) -> some AxisContent {
        AxisMarks(values: ticks) { value in
            if let numericValue = value.as(Double.self) {
                AxisValueLabel {
                    Text(ObserveDistributionHistogramGeometry.formatValueAxisTick(numericValue, unit: model.unit))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                        .lineLimit(1)
                }
            }
        }
    }

    @AxisContentBuilder
    private var yAxisContent: some AxisContent {
        AxisMarks(position: .leading, values: .automatic(desiredCount: 3)) { value in
            AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                .foregroundStyle(Color.observeChartGrid)
            if let numericValue = value.as(Double.self) {
                AxisValueLabel {
                    Text(ObserveChartValueFormatter.formatAxisTick(numericValue, unit: .count))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                }
            }
        }
    }

    @ChartContentBuilder
    internal func referenceMarks(in xDomain: ClosedRange<Double>) -> some ChartContent {
        let span = max(xDomain.upperBound - xDomain.lowerBound, 0)
        let thresholdValue = model.threshold?.value

        if !ObserveDistributionHistogramGeometry.isDegenerate(model), span > 0 {
            if let p50 = model.summary.p50, shouldAnnotate(p50, avoiding: [thresholdValue], span: span) {
                quantileRuleMark(
                    value: p50, label: "p50", color: ObserveColors.textTertiary.opacity(0.65), dash: [3, 3])
            }
            let p99Avoid = [model.summary.p50, thresholdValue]
            if let p99 = model.summary.p99, shouldAnnotate(p99, avoiding: p99Avoid, span: span) {
                quantileRuleMark(value: p99, label: "p99", color: ObserveColors.accent.opacity(0.7), dash: [2, 2])
            }
        }

        if let threshold = model.threshold, threshold.value.isFinite {
            RuleMark(x: .value("Threshold", threshold.value))
                .foregroundStyle(Color.observeChartThresholdRule)
                .lineStyle(StrokeStyle(lineWidth: 1.25, dash: [4, 4]))
                .annotation(position: .top, alignment: .trailing, spacing: ObserveSpacing.xxs) {
                    Text(threshold.formattedLabel(unit: model.unit))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextTertiary)
                }
        }
    }

    private func quantileRuleMark(value: Double, label: String, color: Color, dash: [CGFloat]) -> some ChartContent {
        RuleMark(x: .value(label, value))
            .foregroundStyle(color)
            .lineStyle(StrokeStyle(lineWidth: 1, dash: dash))
            .annotation(position: .top, alignment: .center, spacing: ObserveSpacing.xxs) {
                Text(label)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
    }

    private func shouldAnnotate(_ value: Double, avoiding others: [Double?], span: Double) -> Bool {
        guard value.isFinite else {
            return false
        }
        return others.allSatisfy { other in
            guard let other, other.isFinite else {
                return true
            }
            return abs(value - other) >= span * 0.14
        }
    }

    private var summaryStatsStrip: some View {
        let minColumnWidth: CGFloat = dynamicTypeSize.isAccessibilitySize ? 124 : 68
        let columns = [GridItem(.adaptive(minimum: minColumnWidth), spacing: ObserveSpacing.xs, alignment: .leading)]

        return LazyVGrid(columns: columns, alignment: .leading, spacing: ObserveSpacing.xs) {
            ForEach(makeSummaryStatItems()) { item in
                VStack(alignment: .leading, spacing: 1) {
                    Text(item.label)
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                    Text(item.value)
                        .font(ObserveTypography.codeCompact.monospacedDigit())
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
                .accessibilityElement(children: .combine)
                .accessibilityLabel("\(item.accessibilityLabel): \(item.value)")
            }
        }
    }

    private func makeSummaryStatItems() -> [SummaryStatItem] {
        let summary = model.summary
        var items = [
            SummaryStatItem(
                id: "count", label: "SAMPLES", accessibilityLabel: "Samples", value: summary.formattedTotalCount),
            SummaryStatItem(id: "min", label: "MIN", accessibilityLabel: "Minimum", value: summary.formattedMin),
        ]
        if let formattedP50 = summary.formattedP50 {
            items.append(
                SummaryStatItem(id: "p50", label: "P50", accessibilityLabel: "Estimated p50", value: formattedP50))
        }
        if let formattedP90 = summary.formattedP90 {
            items.append(
                SummaryStatItem(id: "p90", label: "P90", accessibilityLabel: "Estimated p90", value: formattedP90))
        }
        if let formattedP99 = summary.formattedP99 {
            items.append(
                SummaryStatItem(id: "p99", label: "P99", accessibilityLabel: "Estimated p99", value: formattedP99))
        }
        items.append(
            SummaryStatItem(id: "max", label: "MAX", accessibilityLabel: "Maximum", value: summary.formattedMax))
        return items
    }

    private var legendView: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.md) {
                ForEach(Array(model.series.enumerated()), id: \.element.id) { index, item in
                    legendItem(item, index: index)
                }
            }
        }
    }

    private func legendItem(_ item: ObserveDistributionHistogramSeries, index: Int) -> some View {
        let color = item.color ?? ObserveColors.chartSeries(at: index)
        let countText = ObserveDistributionHistogramGeometry.formatSampleCount(item.totalCount)
        return HStack(spacing: ObserveSpacing.xs) {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(color)
                .frame(width: 10, height: 10)
                .accessibilityHidden(true)

            Text("\(item.name) (\(countText))")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(item.name), \(countText) \(item.totalCount == 1 ? "sample" : "samples")")
    }
}
