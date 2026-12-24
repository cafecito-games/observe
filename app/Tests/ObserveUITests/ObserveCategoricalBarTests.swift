// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import Testing

@Suite("Observe Categorical Bar Primitives & Accessibility")
struct ObserveCategoricalBarTests {
    private static let posix = Locale(identifier: "en_US_POSIX")

    private static let sampleEntries: [ObserveCategoricalBarGeometry.RawEntry] = [
        ObserveCategoricalBarGeometry.RawEntry(
            seriesID: "2xx", seriesLabel: "2xx", paletteIndex: 0, value: 3, formattedValue: "3"
        ),
        ObserveCategoricalBarGeometry.RawEntry(
            seriesID: "5xx", seriesLabel: "5xx", paletteIndex: 1, value: 1, formattedValue: "1"
        ),
    ]

    private static let sampleSeries: [ObserveBarSeriesEntry] = [
        ObserveBarSeriesEntry(id: "2xx", label: "2xx", paletteIndex: 0),
        ObserveBarSeriesEntry(id: "5xx", label: "5xx", paletteIndex: 1),
    ]

    @Test("Exact numeric behavior for 3 and 1 in grouped and stacked modes")
    func exactGeometryForGroupedAndStacked() {
        let grouped = ObserveCategoricalBarGeometry.buildCategory(
            id: "api", label: "api", mode: .grouped,
            entries: Self.sampleEntries, formattedTotal: "4", locale: Self.posix
        )
        #expect(grouped.segments.map(\.value) == [3, 1])
        #expect(grouped.segments.map(\.start) == [0, 0])
        #expect(grouped.segments.map(\.end) == [3, 1])
        #expect(!grouped.hasPercentages)
        #expect(ObserveCategoricalBarGeometry.valueDomain(categories: [grouped], mode: .grouped) == 0...3)

        let stacked = ObserveCategoricalBarGeometry.buildCategory(
            id: "api", label: "api", mode: .stacked,
            entries: Self.sampleEntries, formattedTotal: "4", locale: Self.posix
        )
        #expect(stacked.total == 4)
        #expect(stacked.segments.map(\.start) == [0, 3])
        #expect(stacked.segments.map(\.end) == [3, 4])
        #expect(!stacked.hasPercentages)
        #expect(ObserveCategoricalBarGeometry.valueDomain(categories: [stacked], mode: .stacked) == 0...4)
    }

    @Test("Exact 75% and 25% shares for 3 and 1 in stacked_percent mode")
    func exactGeometryForStackedPercent() {
        let percent = ObserveCategoricalBarGeometry.buildCategory(
            id: "api", label: "api", mode: .stackedPercent,
            entries: Self.sampleEntries, formattedTotal: "4", locale: Self.posix
        )
        #expect(percent.total == 4)
        #expect(percent.hasPercentages)
        #expect(percent.segments.map(\.sharePercent) == [75, 25])
        #expect(percent.segments.map(\.formattedSharePercent) == ["75%", "25%"])
        #expect(percent.segments.map(\.start) == [0, 75])
        #expect(percent.segments.map(\.end) == [75, 100])
        #expect(percent.segments.map(\.value) == [3, 1])
        #expect(ObserveCategoricalBarGeometry.valueDomain(categories: [percent], mode: .stackedPercent) == 0...100)
    }

    @Test("All-zero category in stacked_percent emits no segments and no percentages")
    func allZeroCategoryHasNoPercentages() {
        let zeroCategory = makeZeroCategory()
        #expect(!zeroCategory.hasPercentages)
        #expect(zeroCategory.total == 0)
        #expect(zeroCategory.segments.isEmpty)

        let model = ObserveCategoricalBarAccessibilityModel(
            title: "Status shares", orientation: .horizontal, mode: .stackedPercent,
            categories: [zeroCategory], series: Self.sampleSeries,
            unit: .count, categoryAxisTitle: "service", locale: Self.posix
        )
        let summary = model.makeSummary()
        #expect(summary.contains("idle total 0 (no percentages)"))
        #expect(!summary.contains("NaN"))

        let descriptor = model.makeChartDescriptor()
        #expect(descriptor.series.count == 2)
        #expect(descriptor.series.allSatisfy { $0.dataPoints.isEmpty })
    }

    @Test("Mixed positive and zero-total categories preserve exact summary wording")
    func mixedPositiveAndZeroCategorySummary() {
        let positive = ObserveCategoricalBarGeometry.buildCategory(
            id: "api", label: "api", mode: .stackedPercent,
            entries: Self.sampleEntries, formattedTotal: "4", locale: Self.posix
        )
        let model = ObserveCategoricalBarAccessibilityModel(
            title: "Status shares", orientation: .vertical, mode: .stackedPercent,
            categories: [positive, makeZeroCategory()], series: Self.sampleSeries,
            unit: .count, categoryAxisTitle: "service", locale: Self.posix
        )
        let summary = model.makeSummary()
        #expect(summary.contains("api total 4"))
        #expect(summary.contains("2xx 75% (3)"))
        #expect(summary.contains("5xx 25% (1)"))
        #expect(summary.contains("idle total 0 (no percentages)"))
    }

    @Test("AXChartDescriptor preserves axis order, units, and stable series across orientations and heights")
    @MainActor
    func accessibilityChartDescriptorsAcrossOrientationsAndHeights() {
        let percentCategory = ObserveCategoricalBarGeometry.buildCategory(
            id: "api", label: "api", mode: .stackedPercent,
            entries: Self.sampleEntries, formattedTotal: "4", locale: Self.posix
        )

        for orientation in [ObserveBarOrientation.horizontal, ObserveBarOrientation.vertical] {
            for (height, isCompact) in [(CGFloat(108), true), (CGFloat(228), false)] {
                let chart = ObserveCategoricalBarChart(
                    categories: [percentCategory], series: Self.sampleSeries,
                    orientation: orientation, mode: .stackedPercent, unit: .count,
                    categoryAxisTitle: "service", accessibilityTitle: "Request shares",
                    height: height, isCompactHeight: isCompact
                )
                let descriptor = chart.makeAccessibilityDescriptor(locale: Self.posix)
                #expect(descriptor.title == "Request shares")
                #expect(descriptor.summary?.contains("\(orientation.rawValue) 100% stacked") == true)
                #expect(descriptor.series.map(\.name) == ["2xx", "5xx"])
                #expect(descriptor.series[0].dataPoints[0].yValue != nil)
                #expect(descriptor.series[0].dataPoints[0].label?.contains("75% (3 of 4)") == true)
                #expect(descriptor.series[1].dataPoints[0].yValue != nil)
                #expect(descriptor.series[1].dataPoints[0].label?.contains("25% (1 of 4)") == true)

                let xAxis = descriptor.xAxis as? AXCategoricalDataAxisDescriptor
                #expect(xAxis?.categoryOrder == ["api"])
                let yAxis = descriptor.yAxis
                #expect(yAxis?.range.lowerBound == 0 && yAxis?.range.upperBound == 100)
                #expect(yAxis?.valueDescriptionProvider(75) == "75%")
            }
        }
    }

    private func makeZeroCategory() -> ObserveBarCategory {
        let zeroEntries = [
            ObserveCategoricalBarGeometry.RawEntry(
                seriesID: "2xx", seriesLabel: "2xx", paletteIndex: 0, value: -0.0, formattedValue: "0"
            ),
            ObserveCategoricalBarGeometry.RawEntry(
                seriesID: "5xx", seriesLabel: "5xx", paletteIndex: 1, value: 0, formattedValue: "0"
            ),
        ]
        return ObserveCategoricalBarGeometry.buildCategory(
            id: "idle", label: "idle", mode: .stackedPercent,
            entries: zeroEntries, formattedTotal: "0", locale: Self.posix
        )
    }
}
