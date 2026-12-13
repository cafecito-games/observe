// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveCalendarHeatmapChart`` for VoiceOver and Audio Graphs.
public struct ObserveCalendarHeatmapAccessibilityModel: Sendable {
    public let title: String
    public let model: ObserveCalendarHeatmapModel

    public init(title: String, model: ObserveCalendarHeatmapModel) {
        self.title = title
        self.model = model
    }

    /// Spoken VoiceOver summary reporting date span, time zone, active/zero/missing day counts, and range.
    public func makeSummary() -> String {
        var parts = [
            "\(title), \(model.firstDay.description) to \(model.lastDay.description) (\(model.timeZoneIdentifier))",
            "\(model.activeDayCount) active, \(model.zeroDayCount) zero, \(model.missingDayCount) no-data days",
        ]
        if let minText = model.formattedMinPositiveValue, let maxText = model.formattedMaxPositiveValue {
            parts.append("positive range \(minText) to \(maxText)")
        }
        return parts.joined(separator: ". ") + "."
    }

    /// Builds an ``AXChartDescriptor`` exposing every observed day as an ordered Audio Graph data point.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let inRange = model.inRangeCells
        let categories = inRange.map(\.dayKey.description)
        let xAxis = AXCategoricalDataAxisDescriptor(
            title: "Date (\(model.timeZoneIdentifier))",
            categoryOrder: categories
        )

        let capturedUnit = model.unit
        let upperBound = max(model.maxPositiveValue ?? 1.0, 1.0)
        let yAxis = AXNumericDataAxisDescriptor(
            title: "Daily activity",
            range: 0...upperBound,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit)
        }

        let dataPoints = inRange.compactMap { cell -> AXDataPoint? in
            guard let numericValue = cell.state.numericValue else {
                return nil
            }
            return AXDataPoint(
                x: cell.dayKey.description,
                y: numericValue,
                label: cell.accessibilityLabel(
                    formattedZero: model.formattedZeroValue,
                    timeZoneIdentifier: model.timeZoneIdentifier
                )
            )
        }

        let series = AXDataSeriesDescriptor(
            name: title,
            isContinuous: false,
            dataPoints: dataPoints
        )

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: [series]
        )
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge exposing ``ObserveCalendarHeatmapAccessibilityModel``.
internal struct ObserveCalendarHeatmapAXBridge: AXChartDescriptorRepresentable {
    let model: ObserveCalendarHeatmapAccessibilityModel

    func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
