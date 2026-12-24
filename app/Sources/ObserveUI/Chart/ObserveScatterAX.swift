// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveScatterChart`` for VoiceOver and Audio Graphs.
public struct ObserveScatterAccessibilityModel: Sendable {
    public let title: String
    public let scatter: ObserveScatterModel
    public let locale: Locale
    public let timeZone: TimeZone

    public init(
        title: String,
        scatter: ObserveScatterModel,
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        timeZone: TimeZone = TimeZone(secondsFromGMT: 0) ?? .current
    ) {
        self.title = title
        self.scatter = scatter
        self.locale = locale
        self.timeZone = timeZone
    }

    /// Spoken VoiceOver summary reporting point count, group count, axis titles/ranges with units,
    /// and any dropped or capped pair notice.
    public func makeSummary() -> String {
        guard !scatter.points.isEmpty else {
            return "\(title), no paired scatter points available."
        }

        let pointWord = scatter.points.count == 1 ? "point" : "points"
        let groupWord = scatter.groups.count == 1 ? "group" : "groups"

        var parts = [
            title,
            "\(scatter.points.count) paired \(pointWord)",
            "\(scatter.groups.count) \(groupWord)",
        ]

        let xValues = scatter.points.map(\.xValue)
        if let minX = xValues.min(), let maxX = xValues.max() {
            let formattedMinX = scatter.formatXValue(minX, locale: locale)
            let formattedMaxX = scatter.formatXValue(maxX, locale: locale)
            parts.append("\(scatter.xAxisTitle) from \(formattedMinX) to \(formattedMaxX)")
        }

        let yValues = scatter.points.map(\.yValue)
        if let minY = yValues.min(), let maxY = yValues.max() {
            let formattedMinY = scatter.formatYValue(minY, locale: locale)
            let formattedMaxY = scatter.formatYValue(maxY, locale: locale)
            parts.append("\(scatter.yAxisTitle) from \(formattedMinY) to \(formattedMaxY)")
        }

        if let notice = scatter.droppedPairsNotice, !notice.isEmpty {
            parts.append(notice)
        }

        return "\(parts.joined(separator: ", "))."
    }

    /// Generates an `AXChartDescriptor` with quantitative X and Y axes and one non-continuous
    /// `AXDataSeriesDescriptor` per scatter group.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedScatter = scatter
        let capturedLocale = locale
        let capturedTimeZone = timeZone
        let xDomain = ObserveScatterGeometry.xDomain(for: scatter)
        let yDomain = ObserveScatterGeometry.yDomain(for: scatter)

        let xAxisTitle = axisTitleWithUnit(scatter.xAxisTitle, unit: scatter.xUnit)
        let yAxisTitle = axisTitleWithUnit(scatter.yAxisTitle, unit: scatter.yUnit)

        let xAxis = AXNumericDataAxisDescriptor(
            title: xAxisTitle,
            range: xDomain,
            gridlinePositions: []
        ) { value in
            capturedScatter.formatXValue(value, locale: capturedLocale)
        }

        let yAxis = AXNumericDataAxisDescriptor(
            title: yAxisTitle,
            range: yDomain,
            gridlinePositions: []
        ) { value in
            capturedScatter.formatYValue(value, locale: capturedLocale)
        }

        let pointsByGroup = Dictionary(grouping: scatter.points, by: \.groupID)
        let seriesDescriptors: [AXDataSeriesDescriptor] = scatter.groups.map { group in
            let groupPoints = pointsByGroup[group.id] ?? []
            let dataPoints = groupPoints.map { point in
                let detail = capturedScatter.selectionDetail(
                    for: point,
                    locale: capturedLocale,
                    timeZone: capturedTimeZone
                )
                return AXDataPoint(
                    x: point.xValue,
                    y: point.yValue,
                    label: detail.summaryText
                )
            }
            return AXDataSeriesDescriptor(
                name: "\(group.label) (\(group.symbol.accessibilityDescription))",
                isContinuous: false,
                dataPoints: dataPoints
            )
        }

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: seriesDescriptors
        )
    }

    private func axisTitleWithUnit(_ baseTitle: String, unit: ObserveChartUnit) -> String {
        let unitLabel = unit.unitLabel
        return unitLabel.isEmpty ? baseTitle : "\(baseTitle) (\(unitLabel))"
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveScatterChart``.
public struct ObserveScatterAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveScatterAccessibilityModel

    public init(model: ObserveScatterAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
