// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveBoxPlotChart`` for VoiceOver and Audio Graphs.
public struct ObserveBoxPlotAccessibilityModel: Sendable {
    public let title: String
    public let boxPlot: ObserveBoxPlotModel
    public let locale: Locale

    public init(
        title: String,
        boxPlot: ObserveBoxPlotModel,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.boxPlot = boxPlot
        self.locale = locale
    }

    /// Spoken VoiceOver summary reporting group count, total sample count, approximation caveat,
    /// unit, and per-group min/p25/median/p75/max statistics.
    public func makeSummary() -> String {
        guard !boxPlot.groups.isEmpty else {
            return "\(title), no distribution groups available."
        }

        let groupCount = boxPlot.groups.count
        let groupWord = groupCount == 1 ? "group" : "groups"
        let sampleWord = boxPlot.totalSampleCount == 1 ? "sample" : "samples"

        var headerParts = [
            title,
            "\(groupCount) \(groupWord)",
            "\(boxPlot.formattedTotalSampleCount) \(sampleWord)",
            "approximate quartiles (\(boxPlot.approximationLabel))",
        ]
        if !boxPlot.unit.unitLabel.isEmpty {
            headerParts.append("unit \(boxPlot.unit.unitLabel)")
        }

        let groupSummaries = boxPlot.groups.map(\.accessibilitySummary).joined(separator: "; ")
        return "\(headerParts.joined(separator: ", ")). \(groupSummaries)."
    }

    /// Generates an `AXChartDescriptor` with a categorical group axis, unit-formatted numeric axis,
    /// and per-group median data points carrying full quartile and whisker summaries.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedUnit = boxPlot.unit
        let capturedLocale = locale
        let valueDomain = ObserveBoxPlotGeometry.xDomain(for: boxPlot)

        let groupAxis = AXCategoricalDataAxisDescriptor(
            title: "Group",
            categoryOrder: boxPlot.groups.map(\.label)
        )

        let valueAxisTitle = capturedUnit.unitLabel.isEmpty ? "Value" : "Value (\(capturedUnit.unitLabel))"
        let valueAxis = AXNumericDataAxisDescriptor(
            title: valueAxisTitle,
            range: valueDomain,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }

        let dataPoints = boxPlot.groups.map { group in
            AXDataPoint(
                x: group.label,
                y: group.p50,
                label: group.accessibilitySummary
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
            xAxis: groupAxis,
            yAxis: valueAxis,
            additionalAxes: [],
            series: [series]
        )
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveBoxPlotChart``.
public struct ObserveBoxPlotAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveBoxPlotAccessibilityModel

    public init(model: ObserveBoxPlotAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
