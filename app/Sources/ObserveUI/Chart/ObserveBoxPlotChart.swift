// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import ObserveKit
import SwiftUI

/// Native Swift Charts horizontal box-and-whisker plot comparing grouped DDSketch distributions.
///
/// Renders one horizontal row per group with observed `min`–`max` whiskers and end-caps, an IQR
/// box spanning `p25`–`p75` with minimum visual width for collapsed/skewed distributions, a high-
/// contrast `p50` median indicator, retained group labels with sample counts, unit-formatted ticks,
/// a DDSketch approximation footer, and full `AXChartDescriptor` VoiceOver support.
@MainActor
public struct ObserveBoxPlotChart: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let model: ObserveBoxPlotModel
    public let showAxes: Bool
    public let rowHeight: DashboardRowHeight
    public let isCompactWidth: Bool
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    public init(
        model: ObserveBoxPlotModel,
        showAxes: Bool = true,
        rowHeight: DashboardRowHeight = .medium,
        isCompactWidth: Bool = false,
        accessibilityTitle: String = "Box plot",
        height: CGFloat? = nil
    ) {
        self.model = model
        self.showAxes = showAxes
        self.rowHeight = rowHeight
        self.isCompactWidth = isCompactWidth
        self.accessibilityTitle = accessibilityTitle
        self.chartHeight = height
    }

    public var resolvedXDomain: ClosedRange<Double> {
        ObserveBoxPlotGeometry.xDomain(for: model)
    }

    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveBoxPlotAccessibilityModel {
        ObserveBoxPlotAccessibilityModel(
            title: accessibilityTitle,
            boxPlot: model,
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
        let tickCount = (dynamicTypeSize.isAccessibilitySize || isCompactWidth) ? 3 : 4
        let xTicks = ObserveBoxPlotGeometry.xTicks(for: model, maxTicks: tickCount)

        VStack(alignment: .leading, spacing: verticalSpacing) {
            boxPlotChart(xTicks: xTicks, accessibleModel: accessibleModel)
            approximationFooter
        }
    }

    private func boxPlotChart(
        xTicks: [Double],
        accessibleModel: ObserveBoxPlotAccessibilityModel
    ) -> some View {
        let xDomain = resolvedXDomain
        let groupOrder = model.groups.map(\.id)
        let labelColumnWidth = resolvedLabelColumnWidth

        return Chart {
            ForEach(Array(model.groups.enumerated()), id: \.element.id) { index, group in
                groupMarks(for: group, index: index, in: xDomain)
            }
        }
        .chartXScale(domain: xDomain)
        .chartYScale(domain: groupOrder)
        .chartLegend(.hidden)
        .chartXAxis(showAxes ? .visible : .hidden)
        .chartYAxis(.hidden)
        .chartXAxis { xAxisContent(ticks: xTicks) }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }
        .chartOverlay { proxy in
            boxBorderAndMedianOverlay(proxy: proxy, xDomain: xDomain)
        }
        .chartOverlay { proxy in
            leadingGroupLabelsOverlay(proxy: proxy, labelColumnWidth: labelColumnWidth)
        }
        .padding(.leading, labelColumnWidth > 0 ? labelColumnWidth + ObserveSpacing.sm : 0)
        .frame(height: resolvedChartHeight)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveBoxPlotAXBridge(model: accessibleModel))
    }
}

extension ObserveBoxPlotChart {
    private var verticalSpacing: CGFloat {
        rowHeight == .compact ? ObserveSpacing.xs : ObserveSpacing.sm
    }

    private var boxHeight: CGFloat {
        switch rowHeight {
        case .compact:
            return 12
        case .medium:
            return 16
        case .tall:
            return 20
        }
    }

    private var whiskerCapHeight: CGFloat {
        boxHeight * 0.65
    }

    public func labelMaxWidth(for dynamicTypeSize: DynamicTypeSize) -> CGFloat {
        if dynamicTypeSize.isAccessibilitySize {
            return isCompactWidth ? 116 : 148
        }
        return isCompactWidth ? 112 : 156
    }

    public func resolvedChartHeight(for dynamicTypeSize: DynamicTypeSize) -> CGFloat {
        if let chartHeight {
            return chartHeight
        }
        let perGroupHeight = ObserveBoxPlotGeometry.perGroupRowHeight(
            for: model.groups,
            rowHeight: rowHeight,
            labelMaxWidth: labelMaxWidth(for: dynamicTypeSize),
            dynamicTypeSize: dynamicTypeSize
        )
        let axisChromeHeight = ObserveBoxPlotGeometry.axisChromeHeight(
            showAxes: showAxes,
            dynamicTypeSize: dynamicTypeSize
        )
        let minimumHeight: CGFloat
        switch rowHeight {
        case .compact:
            minimumHeight = 72
        case .medium:
            minimumHeight = 104
        case .tall:
            minimumHeight = 148
        }
        let computed = CGFloat(max(model.groups.count, 1)) * perGroupHeight + axisChromeHeight
        return max(minimumHeight, computed)
    }

    private var labelMaxWidth: CGFloat {
        labelMaxWidth(for: dynamicTypeSize)
    }

    private var resolvedLabelColumnWidth: CGFloat {
        ObserveBoxPlotGeometry.labelColumnWidth(
            for: model.groups,
            labelMaxWidth: labelMaxWidth,
            dynamicTypeSize: dynamicTypeSize
        )
    }

    private var resolvedChartHeight: CGFloat {
        resolvedChartHeight(for: dynamicTypeSize)
    }

    @ChartContentBuilder
    private func groupMarks(
        for group: ObserveBoxPlotGroup,
        index: Int,
        in xDomain: ClosedRange<Double>
    ) -> some ChartContent {
        let color = group.color ?? ObserveColors.chartSeries(at: index)
        let boxBounds = ObserveBoxPlotGeometry.visualBoxBounds(for: group, in: xDomain)

        if group.minValue < boxBounds.lowerBound {
            RuleMark(
                xStart: .value("Min", group.minValue),
                xEnd: .value("p25", boxBounds.lowerBound),
                y: .value("Group", group.id)
            )
            .lineStyle(StrokeStyle(lineWidth: 1.5, lineCap: .round))
            .foregroundStyle(color.opacity(0.8))

            whiskerCapMark(value: group.minValue, groupID: group.id, color: color)
        }

        if group.maxValue > boxBounds.upperBound {
            RuleMark(
                xStart: .value("p75", boxBounds.upperBound),
                xEnd: .value("Max", group.maxValue),
                y: .value("Group", group.id)
            )
            .lineStyle(StrokeStyle(lineWidth: 1.5, lineCap: .round))
            .foregroundStyle(color.opacity(0.8))

            whiskerCapMark(value: group.maxValue, groupID: group.id, color: color)
        }

        RectangleMark(
            xStart: .value("p25", boxBounds.lowerBound),
            xEnd: .value("p75", boxBounds.upperBound),
            y: .value("Group", group.id),
            height: .fixed(boxHeight)
        )
        .foregroundStyle(color.opacity(group.isCollapsedBox ? 0.42 : 0.24))
        .cornerRadius(ObserveRadius.xs)
    }

    private func whiskerCapMark(value: Double, groupID: String, color: Color) -> some ChartContent {
        PointMark(
            x: .value("Whisker", value),
            y: .value("Group", groupID)
        )
        .symbol {
            Capsule()
                .fill(color.opacity(0.9))
                .frame(width: 1.5, height: whiskerCapHeight)
        }
    }

    private func boxBorderAndMedianOverlay(proxy: ChartProxy, xDomain: ClosedRange<Double>) -> some View {
        GeometryReader { geometry in
            if let plotAnchor = proxy.plotFrame {
                let plotFrame = geometry[plotAnchor]
                Canvas { context, _ in
                    context.clip(to: Path(plotFrame.insetBy(dx: -2, dy: -2)))
                    for (index, group) in model.groups.enumerated() {
                        let color = group.color ?? ObserveColors.chartSeries(at: index)
                        let bounds = ObserveBoxPlotGeometry.visualBoxBounds(for: group, in: xDomain)
                        guard let xStart = proxy.position(forX: bounds.lowerBound),
                            let xEnd = proxy.position(forX: bounds.upperBound),
                            let yCenter = proxy.position(forY: group.id)
                        else {
                            continue
                        }
                        let boxRect = CGRect(
                            x: plotFrame.minX + min(xStart, xEnd),
                            y: plotFrame.minY + yCenter - boxHeight * 0.5,
                            width: max(abs(xEnd - xStart), 1),
                            height: boxHeight
                        )
                        let boxPath = Path(roundedRect: boxRect, cornerRadius: ObserveRadius.xs)
                        context.stroke(boxPath, with: .color(color), lineWidth: 1.25)

                        if let xMedian = proxy.position(forX: group.p50) {
                            let medianHeight = boxHeight + 2
                            let medianRect = CGRect(
                                x: plotFrame.minX + xMedian - 1,
                                y: plotFrame.minY + yCenter - medianHeight * 0.5,
                                width: 2,
                                height: medianHeight
                            )
                            let medianPath = Path(roundedRect: medianRect, cornerRadius: 1)
                            context.fill(medianPath, with: .color(ObserveColors.textPrimary))
                        }
                    }
                }
                .allowsHitTesting(false)
            }
        }
    }

    @AxisContentBuilder
    private func xAxisContent(ticks: [Double]) -> some AxisContent {
        AxisMarks(values: ticks) { value in
            AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                .foregroundStyle(Color.observeChartGrid)
            if let numericValue = value.as(Double.self) {
                AxisValueLabel(
                    anchor: xAxisLabelAnchor(for: value.index, count: ticks.count)
                ) {
                    Text(ObserveDistributionHistogramGeometry.formatValueAxisTick(numericValue, unit: model.unit))
                        .font(ObserveBoxPlotTypography.labelFont)
                        .foregroundStyle(Color.observeTextMuted)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
            }
        }
    }

    private func xAxisLabelAnchor(for index: Int, count: Int) -> UnitPoint {
        guard count > 1 else {
            return .top
        }
        if index == 0 {
            return .topLeading
        }
        if index == count - 1 {
            return .topTrailing
        }
        return .top
    }

    private func leadingGroupLabelsOverlay(
        proxy: ChartProxy,
        labelColumnWidth: CGFloat
    ) -> some View {
        GeometryReader { geometry in
            if labelColumnWidth > 0, let plotAnchor = proxy.plotFrame {
                let plotFrame = geometry[plotAnchor]
                let labelCenterX = plotFrame.minX - ObserveSpacing.sm - labelColumnWidth * 0.5
                ZStack(alignment: .topLeading) {
                    ForEach(model.groups) { group in
                        if let yCenter = proxy.position(forY: group.id) {
                            groupAxisLabel(for: group, width: labelColumnWidth)
                                .position(x: labelCenterX, y: plotFrame.minY + yCenter)
                        }
                    }
                }
                .allowsHitTesting(false)
            }
        }
    }

    private func groupAxisLabel(for group: ObserveBoxPlotGroup, width: CGFloat) -> some View {
        VStack(alignment: .trailing, spacing: ObserveBoxPlotGeometry.groupLabelStackSpacing) {
            Text(group.label)
                .font(ObserveBoxPlotTypography.labelFont)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)

            Text(ObserveBoxPlotGeometry.sampleCountCaption(for: group))
                .font(ObserveBoxPlotTypography.countFont)
                .foregroundStyle(ObserveColors.textTertiary)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(width: width, alignment: .trailing)
    }

    private var approximationFooter: some View {
        let footerText =
            model.approximationLabel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            ? "Whiskers: observed min–max"
            : "\(model.approximationLabel) · Whiskers: observed min–max"

        return Text(footerText)
            .font(ObserveTypography.microLabel)
            .foregroundStyle(ObserveColors.textTertiary)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityHidden(true)
    }
}
