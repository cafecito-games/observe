// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import SwiftUI

extension ObserveDistributionHistogramChart {
    internal var isCompactCDFLayout: Bool {
        !showSummaryStats || dynamicTypeSize.isAccessibilitySize || (chartHeight ?? 152) <= 105
    }

    internal var cdfYAxisTicks: [Double] {
        isCompactCDFLayout ? [0.0, 50.0, 100.0] : [0.0, 25.0, 50.0, 75.0, 100.0]
    }

    internal var cdfTooltipMaxHeight: CGFloat {
        isCompactCDFLayout ? 76 : 132
    }

    internal func cdfTooltipRequiresScrolling(for snapshot: ObserveDistributionCDFInspectionSnapshot) -> Bool {
        snapshot.entries.count > (isCompactCDFLayout ? 2 : 4)
    }

    internal func cdfTooltipEntries(
        for snapshot: ObserveDistributionCDFInspectionSnapshot
    ) -> [ObserveDistributionCDFInspectionEntry] {
        snapshot.entries
    }

    internal func cdfChart(
        xTicks: [Double],
        xDomain: ClosedRange<Double>,
        yDomain: ClosedRange<Double>,
        accessibleModel: ObserveHistogramAccessibilityModel
    ) -> some View {
        let vertices = ObserveDistributionHistogramGeometry.cdfPolylineVertices(for: model)
        let inspectionSnapshot = selectedXValue.flatMap { selected in
            ObserveDistributionHistogramGeometry.cdfInspectionSnapshot(at: selected, in: model)
        }
        let midpoint = (xDomain.lowerBound + xDomain.upperBound) * 0.5
        let tooltipAlignment: Alignment =
            (selectedXValue ?? midpoint) <= midpoint ? .topTrailing : .topLeading

        return Chart {
            cdfCurveMarks(vertices)
            referenceMarks(in: xDomain)
            if let selectedX = selectedXValue, selectedX.isFinite {
                let clampedSelection = min(max(selectedX, xDomain.lowerBound), xDomain.upperBound)
                RuleMark(x: .value("Selected", clampedSelection))
                    .foregroundStyle(ObserveColors.accent.opacity(0.75))
                    .lineStyle(StrokeStyle(lineWidth: 1.25, dash: [3, 3]))
            }
        }
        .chartXScale(domain: xDomain)
        .chartYScale(domain: yDomain)
        .chartXSelection(value: $selectedXValue)
        .chartLegend(.hidden)
        .chartXAxis(showAxes ? .visible : .hidden)
        .chartYAxis(showAxes ? .visible : .hidden)
        .chartXAxis { xAxisContent(ticks: xTicks) }
        .chartYAxis { cdfYAxisContent }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }
        .overlay(alignment: tooltipAlignment) {
            if let snapshot = inspectionSnapshot {
                cdfTooltipView(snapshot: snapshot)
                    .padding(ObserveSpacing.xs)
                    .allowsHitTesting(cdfTooltipRequiresScrolling(for: snapshot))
            }
        }
        .frame(height: chartHeight)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveHistogramAXBridge(model: accessibleModel))
    }

    @ChartContentBuilder
    private func cdfCurveMarks(_ vertices: [ObserveDistributionCDFVertex]) -> some ChartContent {
        ForEach(vertices) { vertex in
            let color = vertex.color ?? ObserveColors.chartSeries(at: vertex.seriesIndex)
            LineMark(
                x: .value("Value", vertex.x),
                y: .value("Cumulative", vertex.y),
                series: .value("Series", vertex.seriesID)
            )
            .foregroundStyle(color)
            .lineStyle(StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round))

            if vertex.isPointMarker {
                PointMark(
                    x: .value("Value", vertex.x),
                    y: .value("Cumulative", vertex.y)
                )
                .foregroundStyle(color)
                .symbolSize(36)
            }
        }
    }

    @AxisContentBuilder
    private var cdfYAxisContent: some AxisContent {
        AxisMarks(position: .leading, values: cdfYAxisTicks) { value in
            AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                .foregroundStyle(Color.observeChartGrid)
            if let numericValue = value.as(Double.self) {
                AxisValueLabel {
                    Text(ObserveDistributionHistogramGeometry.formatCumulativePercent(numericValue))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                        .lineLimit(1)
                }
            }
        }
    }

    internal func cdfTooltipView(snapshot: ObserveDistributionCDFInspectionSnapshot) -> some View {
        let entries = cdfTooltipEntries(for: snapshot)
        let isGrouped = entries.count > 1
        let needsScroll = cdfTooltipRequiresScrolling(for: snapshot)
        return Group {
            if needsScroll {
                ScrollView(.vertical, showsIndicators: true) {
                    VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                        ForEach(entries) { entry in
                            cdfTooltipRow(entry: entry, showSeriesName: isGrouped)
                        }
                    }
                }
                .frame(maxHeight: cdfTooltipMaxHeight)
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    ForEach(entries) { entry in
                        cdfTooltipRow(entry: entry, showSeriesName: isGrouped)
                    }
                }
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceElevated.opacity(0.96), in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
    }

    private func cdfTooltipRow(
        entry: ObserveDistributionCDFInspectionEntry,
        showSeriesName: Bool
    ) -> some View {
        let color = entry.color ?? ObserveColors.chartSeries(at: entry.seriesIndex)
        return VStack(alignment: .leading, spacing: 1) {
            HStack(spacing: ObserveSpacing.xs) {
                if showSeriesName {
                    Circle()
                        .fill(color)
                        .frame(width: 6, height: 6)
                    Text(entry.seriesName)
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                }
                Text(entry.binRange)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            Text(
                "\(entry.formattedCumulativePercent) · "
                    + "\(entry.formattedCumulativeCount) cum (\(entry.formattedBinCount) in bin)"
            )
            .font(ObserveTypography.codeCompact.monospacedDigit())
            .foregroundStyle(ObserveColors.textPrimary)
            .lineLimit(1)
            .minimumScaleFactor(0.85)
        }
    }
}
