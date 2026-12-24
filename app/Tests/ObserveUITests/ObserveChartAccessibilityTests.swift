// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import SwiftUI
import Testing

@Suite("ObserveChart AXChartDescriptor Accessibility")
struct ObserveChartAccessibilityTests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseDate = Date(timeIntervalSince1970: 1_765_191_600)  // 2025-12-08 11:00:00 UTC

    @Test("Multi-series line chart generates AXChartDescriptor with distinct series and formatted axes")
    @MainActor
    func multiSeriesAXChartDescriptor() throws {
        let pointsA = makePoints([420, 680, 1284])
        let pointsB = makePoints([510, 520, 531])
        let pointsC = makePoints([305, 310, 303])

        let chart = ObserveChart(
            series: [
                ObserveChartSeries(name: "checkout-api", points: pointsA, delta: .percentage(191, severity: .critical)),
                ObserveChartSeries(name: "search-api", points: pointsB, delta: .percentage(2)),
                ObserveChartSeries(name: "web-bff", points: pointsC, delta: .percentage(-1)),
            ],
            unit: .milliseconds,
            legend: .detailed,
            accessibilityTitle: "API p99 latency"
        )

        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.title == "API p99 latency")
        #expect(descriptor.series.count == 3)
        #expect(descriptor.series[0].isContinuous)
        #expect(descriptor.series[0].name == "checkout-api (solid line)")
        #expect(descriptor.series[1].name == "search-api (dashed line)")
        #expect(descriptor.series[2].name == "web-bff (dotted line)")
        #expect(descriptor.series[0].dataPoints.count == 3)
        #expect(descriptor.summary?.contains("3 series") == true)

        let xAxis = try #require(descriptor.xAxis as? AXNumericDataAxisDescriptor)
        let yAxis = try #require(descriptor.yAxis)
        #expect(xAxis.title == "Time")
        #expect(xAxis.valueDescriptionProvider(0) == "11:00")
        #expect(yAxis.title == "Value (ms)")
        #expect(yAxis.range.upperBound > 1284)
        #expect(yAxis.valueDescriptionProvider(1284) == "1,284 ms")
    }

    @Test("Threshold chart exposes threshold reference series and breaching summary in AXChartDescriptor")
    @MainActor
    func thresholdAXChartDescriptor() throws {
        let chart = ObserveChart(
            name: "api.latency.p99",
            points: makePoints([420, 750, 1284]),
            color: .severityCritical,
            unit: .milliseconds,
            threshold: .above(800, label: "threshold 800 ms"),
            showAreaFill: true
        )

        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.title == "api.latency.p99")
        #expect(descriptor.series.count == 2)
        #expect(descriptor.series[0].name == "api.latency.p99")
        #expect(descriptor.series[1].name == "threshold 800 ms")
        #expect(descriptor.series[1].dataPoints.count == 2)
        #expect(descriptor.series[1].dataPoints.allSatisfy { $0.yValue?.__number == 800 })
        #expect(descriptor.summary?.contains("breaching threshold above 800 ms") == true)
        let yAxis = try #require(descriptor.yAxis)
        #expect(yAxis.range.upperBound > 1284)
    }

    @Test("Area fill chart generates continuous AXChartDescriptor with unit formatting")
    @MainActor
    func areaFillAXChartDescriptor() throws {
        let chart = ObserveChart(
            name: "requests",
            points: makePoints([120, 240, 310]),
            color: .observeAccent,
            unit: .perSecond,
            showAreaFill: true
        )

        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.title == "requests")
        #expect(descriptor.series.count == 1)
        #expect(descriptor.series[0].isContinuous)
        let yAxis = try #require(descriptor.yAxis)
        #expect(yAxis.title == "Value (/s)")
        #expect(yAxis.valueDescriptionProvider(240) == "240/s")
    }

    @Test("Bar histogram generates discrete AXChartDescriptor with bucket severity tags")
    @MainActor
    func histogramAXChartDescriptor() throws {
        let buckets = [
            ObserveChartHistogramBucket(
                id: "b0",
                start: Self.baseDate,
                end: Self.baseDate.addingTimeInterval(3600),
                value: 6,
                tone: .neutral
            ),
            ObserveChartHistogramBucket(
                id: "b1",
                start: Self.baseDate.addingTimeInterval(3600),
                end: Self.baseDate.addingTimeInterval(7200),
                value: 14,
                tone: .severity(.warning)
            ),
            ObserveChartHistogramBucket(
                id: "b2",
                start: Self.baseDate.addingTimeInterval(7200),
                end: Self.baseDate.addingTimeInterval(10800),
                value: 60,
                tone: .severity(.critical)
            ),
        ]

        let chart = ObserveChart.histogram(
            buckets: buckets,
            unit: .count,
            accessibilityTitle: "Events per hour"
        )

        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.title == "Events per hour")
        #expect(descriptor.series.count == 1)
        #expect(descriptor.series[0].isContinuous == false)
        #expect(descriptor.series[0].dataPoints.count == 3)
        #expect(descriptor.series[0].dataPoints[1].label?.contains("warning") == true)
        #expect(descriptor.series[0].dataPoints[2].label?.contains("critical") == true)
        #expect(descriptor.summary?.contains("3 buckets") == true)
        #expect(descriptor.summary?.contains("peak 60") == true)
        #expect(descriptor.summary?.contains("total 80") == true)
        let yAxis = try #require(descriptor.yAxis)
        #expect(yAxis.range.lowerBound == 0)
    }

    @Test("Sparkline exposes AXChartDescriptor with and without threshold")
    @MainActor
    func sparklineAXChartDescriptor() {
        let plainSparkline = ObserveChart.sparkline(
            points: makePoints([12, 18, 42]),
            color: .severityCritical,
            accessibilityTitle: "TimeoutError trend"
        )
        let plainDescriptor = plainSparkline.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(plainDescriptor.title == "TimeoutError trend")
        #expect(plainDescriptor.series.count == 1)
        #expect(plainDescriptor.series[0].isContinuous)
        #expect(plainDescriptor.series[0].dataPoints.count == 3)

        let thresholdSparkline = ObserveChart.sparkline(
            points: makePoints([30, 55, 87]),
            color: .severityCritical,
            threshold: .above(50),
            showAreaFill: true,
            unit: .perMinute,
            accessibilityTitle: "Error log rate"
        )
        let thresholdDescriptor = thresholdSparkline.makeAccessibilityDescriptor(
            timeZone: Self.utc,
            locale: Self.posix
        )
        #expect(thresholdDescriptor.series.count == 2)
        #expect(thresholdDescriptor.summary?.contains("breaching threshold above 50/min") == true)
    }

    // MARK: - Helpers

    private func makePoints(_ values: [Double]) -> [ObserveChartPoint] {
        values.enumerated().map { index, value in
            ObserveChartPoint(
                timestamp: Self.baseDate.addingTimeInterval(Double(index) * 1800),
                value: value
            )
        }
    }
}
