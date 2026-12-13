// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Charts
import Foundation
import ObserveKit
import SwiftUI

/// Native Swift Charts X/Y scatter plot comparing paired metric time-bucket aggregates.
///
/// Encodes each group with both a deterministic color and distinct point symbol shape, renders
/// independent unit-formatted X and Y axis ticks/titles, supports nearest-point tap/drag
/// inspection (showing full dimensions, bucket timestamp, and formatted X/Y values), surfaces
/// dropped/capped pair notices, adapts tick density and legend layout for compact widths, and
/// exposes full VoiceOver + Audio Graph `AXChartDescriptor` support.
@MainActor
public struct ObserveScatterChart: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let model: ObserveScatterModel
    public let showAxes: Bool
    public let rowHeight: DashboardRowHeight
    public let isCompactWidth: Bool
    public let accessibilityTitle: String
    public let chartHeight: CGFloat?

    @State private var selectedPointID: String?

    private let groupLookup: [String: ObserveScatterGroup]

    public init(
        model: ObserveScatterModel,
        showAxes: Bool = true,
        rowHeight: DashboardRowHeight = .medium,
        isCompactWidth: Bool = false,
        accessibilityTitle: String = "Scatter plot",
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
        ObserveScatterGeometry.xDomain(for: model)
    }

    public var resolvedYDomain: ClosedRange<Double> {
        ObserveScatterGeometry.yDomain(for: model)
    }

    public func resolvedLayoutMetrics(
        for dynamicTypeSize: DynamicTypeSize = .large
    ) -> ObserveScatterLayoutMetrics {
        ObserveScatterLayoutMetrics.resolve(
            rowHeight: rowHeight,
            isCompactWidth: isCompactWidth,
            isAccessibilitySize: dynamicTypeSize.isAccessibilitySize
        )
    }

    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        timeZone: TimeZone = TimeZone(secondsFromGMT: 0) ?? .current
    ) -> ObserveScatterAccessibilityModel {
        ObserveScatterAccessibilityModel(
            title: accessibilityTitle,
            scatter: model,
            locale: locale,
            timeZone: timeZone
        )
    }

    public func makeAccessibilityDescriptor(
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        timeZone: TimeZone = TimeZone(secondsFromGMT: 0) ?? .current
    ) -> AXChartDescriptor {
        accessibilityModel(locale: locale, timeZone: timeZone).makeChartDescriptor()
    }

    public var body: some View {
        let metrics = resolvedLayoutMetrics(for: dynamicTypeSize)
        let accessibleModel = accessibilityModel()
        let selectedPoint = model.points.first { $0.id == selectedPointID }

        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if let selectedPoint {
                selectionDetailView(for: selectedPoint)
            }

            if showAxes {
                Text(axisLabelWithUnit(model.yAxisTitle, unit: model.yUnit))
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .accessibilityHidden(true)
            }

            scatterPlotChart(metrics: metrics, selectedPoint: selectedPoint, accessibleModel: accessibleModel)

            if showAxes {
                HStack {
                    Spacer()
                    Text(axisLabelWithUnit(model.xAxisTitle, unit: model.xUnit))
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                    Spacer()
                }
                .accessibilityHidden(true)
            }

            if model.groups.count > 1 || (model.groups.count == 1 && model.groups[0].label != "All") {
                legendView(useScrollable: metrics.useScrollableLegend)
            }

            if let notice = model.droppedPairsNotice, !notice.isEmpty {
                Text(notice)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityHidden(true)
            }
        }
    }

    private func scatterPlotChart(
        metrics: ObserveScatterLayoutMetrics,
        selectedPoint: ObserveScatterPoint?,
        accessibleModel: ObserveScatterAccessibilityModel
    ) -> some View {
        let xDomain = resolvedXDomain
        let yDomain = resolvedYDomain
        let xTicks = ObserveScatterGeometry.axisTicks(domain: xDomain, maxTicks: metrics.xTickCount)
        let yTicks = ObserveScatterGeometry.axisTicks(domain: yDomain, maxTicks: metrics.yTickCount)

        return Chart {
            ForEach(model.points) { point in
                let group = groupLookup[point.groupID]
                let color = ObserveColors.chartSeries(at: group?.colorIndex ?? 0)
                let symbolShape = (group?.symbol ?? .circle).chartSymbolShape
                let isSelected = point.id == selectedPoint?.id

                PointMark(
                    x: .value(model.xAxisTitle, point.xValue),
                    y: .value(model.yAxisTitle, point.yValue)
                )
                .foregroundStyle(color.opacity(selectedPoint == nil || isSelected ? 0.88 : 0.35))
                .symbol(symbolShape)
                .symbolSize(isSelected ? metrics.pointSymbolSize * 1.9 : metrics.pointSymbolSize)
            }

            if let selectedPoint {
                PointMark(
                    x: .value(model.xAxisTitle, selectedPoint.xValue),
                    y: .value(model.yAxisTitle, selectedPoint.yValue)
                )
                .foregroundStyle(ObserveColors.textPrimary)
                .symbol(.circle)
                .symbolSize(metrics.pointSymbolSize * 2.4)
                .opacity(0.22)
            }
        }
        .chartXScale(domain: xDomain)
        .chartYScale(domain: yDomain)
        .chartLegend(.hidden)
        .chartXAxis(showAxes ? .visible : .hidden)
        .chartYAxis(showAxes ? .visible : .hidden)
        .chartXAxis { xAxisContent(ticks: xTicks) }
        .chartYAxis { yAxisContent(ticks: yTicks) }
        .chartPlotStyle { plotArea in
            plotArea
                .background(ObserveColors.surfaceRecessed.opacity(0.45))
                .clipped()
        }
        .chartOverlay { proxy in
            interactionOverlay(proxy: proxy)
        }
        .frame(height: chartHeight ?? metrics.chartHeight)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveScatterAXBridge(model: accessibleModel))
    }
}

extension ObserveScatterChart {
    private func interactionOverlay(proxy: ChartProxy) -> some View {
        GeometryReader { geometry in
            Rectangle()
                .fill(.clear)
                .contentShape(Rectangle())
                .gesture(
                    DragGesture(minimumDistance: 0)
                        .onChanged { value in
                            selectNearestPoint(at: value.location, proxy: proxy, geometry: geometry)
                        }
                )
        }
    }

    private func selectNearestPoint(
        at location: CGPoint,
        proxy: ChartProxy,
        geometry: GeometryProxy
    ) {
        guard let plotAnchor = proxy.plotFrame else {
            return
        }
        let plotFrame = geometry[plotAnchor]
        let plotLocation = CGPoint(
            x: location.x - plotFrame.minX,
            y: location.y - plotFrame.minY
        )

        var pointLocations: [String: CGPoint] = [:]
        pointLocations.reserveCapacity(model.points.count)
        for point in model.points {
            if let position = proxy.position(for: (x: point.xValue, y: point.yValue)) {
                pointLocations[point.id] = position
            }
        }

        selectedPointID =
            ObserveScatterGeometry.nearestPoint(
                in: model.points,
                targetLocation: plotLocation,
                pointLocations: pointLocations
            )?.id
    }

    private func selectionDetailView(for point: ObserveScatterPoint) -> some View {
        let detail = model.selectionDetail(for: point)
        let group = groupLookup[point.groupID]
        let color = ObserveColors.chartSeries(at: group?.colorIndex ?? 0)
        let symbolName = (group?.symbol ?? .circle).systemImageName

        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                Image(systemName: symbolName)
                    .font(.caption2)
                    .foregroundStyle(color)
                Text(detail.groupLabel)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: ObserveSpacing.xs)
                Text(detail.formattedTimestamp)
                    .font(ObserveTypography.microLabel.monospacedDigit())
                    .foregroundStyle(ObserveColors.textTertiary)
                Button {
                    selectedPointID = nil
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear selected point")
            }

            if detail.dimensionEntries.count > 1 {
                Text(detail.dimensionEntries.joined(separator: " · "))
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HStack(spacing: ObserveSpacing.md) {
                Text("\(model.xAxisTitle): \(detail.formattedXValue)")
                    .font(ObserveTypography.microLabel.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
                Text("\(model.yAxisTitle): \(detail.formattedYValue)")
                    .font(ObserveTypography.microLabel.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceElevated, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
    }

    @ViewBuilder
    private func legendView(useScrollable: Bool) -> some View {
        if useScrollable {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: ObserveSpacing.sm) {
                    legendItems
                }
            }
        } else {
            LazyVGrid(
                columns: [GridItem(.adaptive(minimum: 112), alignment: .leading)],
                alignment: .leading,
                spacing: ObserveSpacing.xs
            ) {
                legendItems
            }
        }
    }

    private var legendItems: some View {
        ForEach(model.groups) { group in
            HStack(spacing: ObserveSpacing.xxs) {
                Image(systemName: group.symbol.systemImageName)
                    .font(.system(size: 8, weight: .semibold))
                    .foregroundStyle(ObserveColors.chartSeries(at: group.colorIndex))
                Text(group.label)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            .accessibilityHidden(true)
        }
    }

    @AxisContentBuilder
    private func xAxisContent(ticks: [Double]) -> some AxisContent {
        AxisMarks(position: .bottom, values: ticks) { value in
            AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                .foregroundStyle(Color.observeChartGrid)
            if let numericValue = value.as(Double.self) {
                AxisValueLabel {
                    Text(model.formatXAxisTick(numericValue))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
            }
        }
    }

    @AxisContentBuilder
    private func yAxisContent(ticks: [Double]) -> some AxisContent {
        AxisMarks(position: .leading, values: ticks) { value in
            AxisGridLine(stroke: StrokeStyle(lineWidth: 1))
                .foregroundStyle(Color.observeChartGrid)
            if let numericValue = value.as(Double.self) {
                AxisValueLabel {
                    Text(model.formatYAxisTick(numericValue))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(Color.observeTextMuted)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
            }
        }
    }

    private func axisLabelWithUnit(_ title: String, unit: ObserveChartUnit) -> String {
        let unitLabel = unit.unitLabel
        return unitLabel.isEmpty ? title : "\(title) (\(unitLabel))"
    }
}
