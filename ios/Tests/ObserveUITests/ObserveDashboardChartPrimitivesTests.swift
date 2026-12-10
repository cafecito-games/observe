// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObserveUI Dashboard Chart Primitives")
struct ObserveDashboardChartPrimitivesTests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseDate = Date(timeIntervalSince1970: 1_765_191_600)

    @Test("Threshold rules evaluate exact boundary semantics for all five operators")
    func thresholdRuleBoundarySemantics() {
        let greater = ObserveChartThresholdRule(op: .greaterThan, value: 100)
        #expect(!greater.isTriggered(by: 100) && greater.isTriggered(by: 100.01) && !greater.isTriggered(by: 99.99))
        #expect(greater.directionalThreshold?.direction == .above)

        let greaterEq = ObserveChartThresholdRule(op: .greaterThanOrEqual, value: 100)
        #expect(
            greaterEq.isTriggered(by: 100) && greaterEq.isTriggered(by: 100.01) && !greaterEq.isTriggered(by: 99.99))

        let less = ObserveChartThresholdRule(op: .lessThan, value: 99.5)
        #expect(!less.isTriggered(by: 99.5) && less.isTriggered(by: 99.49) && !less.isTriggered(by: 99.51))
        #expect(less.directionalThreshold?.direction == .below)

        let lessEq = ObserveChartThresholdRule(op: .lessThanOrEqual, value: 99.5)
        #expect(lessEq.isTriggered(by: 99.5) && lessEq.isTriggered(by: 99.49) && !lessEq.isTriggered(by: 99.51))

        let equal = ObserveChartThresholdRule(op: .equal, value: 0)
        #expect(equal.isTriggered(by: 0) && !equal.isTriggered(by: 0.01) && equal.directionalThreshold == nil)
        #expect(!greater.isTriggered(by: .nan) && !greater.isTriggered(by: .infinity))
        #expect(greater.formattedLabel(unit: .milliseconds, locale: Self.posix) == "> 100 ms")
    }

    @Test("Segmented time series preserves gaps and exposes dash patterns in AXChartDescriptor")
    @MainActor
    func segmentedTimeSeriesAccessibility() throws {
        let seriesA = ObserveSegmentedChartSeries(
            id: "api-a",
            name: "api-a",
            segments: [
                ObserveChartLineSegment(
                    id: "s0",
                    points: [
                        ObserveChartPoint(timestamp: Self.baseDate, value: 120),
                        ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(60), value: 150),
                    ]
                ),
                ObserveChartLineSegment(
                    id: "s1",
                    points: [ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(240), value: 210)]
                ),
            ],
            strokePattern: .solid
        )
        let seriesB = ObserveSegmentedChartSeries(
            id: "api-b",
            name: "api-b",
            segments: [
                ObserveChartLineSegment(
                    id: "b0",
                    points: [
                        ObserveChartPoint(timestamp: Self.baseDate, value: 80),
                        ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(240), value: 95),
                    ]
                )
            ],
            strokePattern: .dashed
        )

        let chart = ObserveSegmentedTimeSeriesChart(
            series: [seriesA, seriesB],
            unit: .milliseconds,
            timeRange: Self.baseDate...Self.baseDate.addingTimeInterval(300),
            threshold: ObserveChartThresholdRule(op: .greaterThanOrEqual, value: 200, label: "SLO 200ms"),
            accessibilityTitle: "API latency"
        )
        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.title == "API latency" && descriptor.series.count == 4)
        #expect(descriptor.series[0].name == "api-a (solid line), segment 1" && descriptor.series[0].isContinuous)
        #expect(descriptor.series[1].name == "api-a (solid line), segment 2" && !descriptor.series[1].isContinuous)
        #expect(descriptor.series[2].name == "api-b (dashed line)" && descriptor.series[2].isContinuous)
        #expect(descriptor.series[3].name == "SLO 200ms")
        #expect(try #require(descriptor.yAxis).title == "Value (ms)")
    }

    @Test("Linear meter caps fill at 100% while displaying un-clamped textual overflow percentage")
    @MainActor
    func linearMeterOverflowAndAccessibility() {
        let overflow = ObserveLinearMeterPresentation(
            value: 142,
            target: 100,
            formattedValue: "142 ms",
            formattedTarget: "100 ms",
            severity: .critical,
            locale: Self.posix
        )
        #expect(abs(overflow.ratio - 1.42) < 1e-9 && overflow.fillFraction == 1.0 && overflow.isOverflowing)
        #expect(overflow.formattedRatio == "142%")
        #expect(overflow.accessibilitySummary.contains("142%"))
        #expect(overflow.accessibilitySummary.contains("exceeds target"))

        let normal = ObserveLinearMeterPresentation(
            value: 62.5,
            target: 100,
            formattedValue: "62.5%",
            formattedTarget: "100%",
            severity: .healthy,
            locale: Self.posix
        )
        #expect(!normal.isOverflowing && abs(normal.fillFraction - 0.625) < 1e-9 && normal.formattedRatio == "62.5%")

        let underflow = ObserveLinearMeterPresentation(
            value: -10,
            target: 100,
            formattedValue: "-10",
            formattedTarget: "100",
            severity: .warning,
            locale: Self.posix
        )
        #expect(underflow.fillFraction == 0.0 && underflow.isUnderflowing && underflow.formattedRatio == "-10%")

        let host = UIHostingController(
            rootView: ObserveLinearMeter(presentation: overflow, accessibilityTitle: "Budget")
        )
        host.view.frame = CGRect(x: 0, y: 0, width: 320, height: 120)
        host.view.layoutIfNeeded()
        #expect(host.view.bounds.width == 320)
    }

    @Test("Horizontal bar chart computes proportional fractions and exposes categorical AXChartDescriptor")
    @MainActor
    func horizontalBarChartGeometryAndAccessibility() throws {
        let longLabel = "checkout-payment-authorization-service-us-east-1-production-primary"
        let items = [
            ObserveHorizontalBarItem(
                id: "s1",
                rank: 1,
                label: longLabel,
                value: 840,
                formattedValue: "840 ms",
                severity: .critical
            ),
            ObserveHorizontalBarItem(
                id: "s2",
                rank: 2,
                label: "search-api",
                value: 420,
                formattedValue: "420 ms",
                severity: .warning
            ),
        ]

        let maxMag = ObserveHorizontalBarGeometry.maximumMagnitude(in: items)
        #expect(maxMag == 840)
        #expect(ObserveHorizontalBarGeometry.fillFraction(for: 840, maxMagnitude: maxMag) == 1.0)
        #expect(abs(ObserveHorizontalBarGeometry.fillFraction(for: 420, maxMagnitude: maxMag) - 0.5) < 1e-9)
        #expect(ObserveHorizontalBarGeometry.fillFraction(for: .nan, maxMagnitude: maxMag) == 0)

        let chart = ObserveHorizontalBarChart(items: items, unit: .milliseconds, accessibilityTitle: "Slowest services")
        let descriptor = chart.makeAccessibilityDescriptor(locale: Self.posix)
        let xAxis = try #require(descriptor.xAxis as? AXCategoricalDataAxisDescriptor)
        #expect(xAxis.categoryOrder == [longLabel, "search-api"])
        #expect(descriptor.series.count == 1 && !descriptor.series[0].isContinuous)
        #expect(descriptor.series[0].dataPoints[0].label?.contains("critical") == true)
        #expect(descriptor.summary?.contains(longLabel) == true)
    }
}
