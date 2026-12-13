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

    private let groupLookup: [String: ObserveBoxPlotGroup]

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
        self.groupLookup = Dictionary(
            model.groups.map { ($0.id, $0) },
            uniquingKeysWith: { first, _ in first }
        )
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

        return Chart {
            ForEach(Array(model.groups.enumerated()), id: \.element.id) { index, group in
                groupMarks(for: group, index: index, in: xDomain)
            }
        }
        .chartXScale(domain: xDomain)
        .chartYScale(domain: groupOrder)
        .chartLegend(.hidden)
        .chartXAxis(showAxes ? .visible : .hidden)
        .chartYAxis(.visible)
        .chartXAxis { xAxisContent(ticks: xTicks) }
        .chartYAxis { yAxisContent(groupOrder: groupOrder) }
        .chartPlotStyle { plotArea in
            plotArea.clipped()
        }
        .chartOverlay { proxy in
            boxBorderOverlay(proxy: proxy, xDomain: xDomain)
        }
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

        RuleMark(
            xStart: .value("Min", group.minValue),
            xEnd: .value("Max", group.maxValue),
            y: .value("Group", group.id)
        )
        .lineStyle(StrokeStyle(lineWidth: 1.5, lineCap: .round))
        .foregroundStyle(color.opacity(0.8))

        if !group.isCollapsedWhisker {
            whiskerCapMark(value: group.minValue, groupID: group.id, color: color)
            whiskerCapMark(value: group.maxValue, groupID: group.id, color: color)
        }

        BarMark(
            xStart: .value("p25", boxBounds.lowerBound),
            xEnd: .value("p75", boxBounds.upperBound),
            y: .value("Group", group.id),
            height: .fixed(boxHeight)
        )
        .foregroundStyle(color.opacity(group.isCollapsedBox ? 0.42 : 0.24))
        .cornerRadius(ObserveRadius.xs)

        PointMark(
            x: .value("Median", group.p50),
            y: .value("Group", group.id)
        )
        .symbol {
            Capsule()
                .fill(ObserveColors.textPrimary)
                .frame(width: 2, height: boxHeight + 2)
        }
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

    private func boxBorderOverlay(proxy: ChartProxy, xDomain: ClosedRange<Double>) -> some View {
        GeometryReader { geometry in
            if let plotAnchor = proxy.plotFrame {
                let plotFrame = geometry[plotAnchor]
                Canvas { context, _ in
                    context.clip(to: Path(plotFrame))
                    for (index, group) in model.groups.enumerated() {
                        let color = group.color ?? ObserveColors.chartSeries(at: index)
                        let bounds = ObserveBoxPlotGeometry.visualBoxBounds(for: group, in: xDomain)
                        guard let xStart = proxy.position(forX: bounds.lowerBound),
                            let xEnd = proxy.position(forX: bounds.upperBound),
                            let yCenter = proxy.position(forY: group.id)
                        else {
                            continue
                        }
                        let rect = CGRect(
                            x: plotFrame.minX + min(xStart, xEnd),
                            y: plotFrame.minY + yCenter - boxHeight * 0.5,
                            width: max(abs(xEnd - xStart), 4),
                            height: boxHeight
                        )
                        let path = Path(roundedRect: rect, cornerRadius: ObserveRadius.xs)
                        context.stroke(path, with: .color(color), lineWidth: 1.25)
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
                AxisValueLabel {
                    Text(ObserveDistributionHistogramGeometry.formatValueAxisTick(numericValue, unit: model.unit))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
            }
        }
    }

    @AxisContentBuilder
    private func yAxisContent(groupOrder: [String]) -> some AxisContent {
        AxisMarks(position: .leading, values: groupOrder) { value in
            if let groupID = value.as(String.self), let group = groupLookup[groupID] {
                AxisValueLabel {
                    groupAxisLabel(for: group)
                }
            }
        }
    }

    private func groupAxisLabel(for group: ObserveBoxPlotGroup) -> some View {
        VStack(alignment: .trailing, spacing: ObserveBoxPlotGeometry.groupLabelStackSpacing) {
            Text(group.label)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)

            Text(ObserveBoxPlotGeometry.sampleCountCaption(for: group))
                .font(ObserveTypography.microLabel.monospacedDigit())
                .foregroundStyle(ObserveColors.textTertiary)
                .multilineTextAlignment(.trailing)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: labelMaxWidth, alignment: .trailing)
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
