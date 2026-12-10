// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import SwiftUI
import Testing

@Suite("ObserveUI Quantile, Stacked Area & Heatmap Primitives")
struct ObserveDashboardMatrixChartTests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseDate = Date(timeIntervalSince1970: 1_765_191_600)

    @Test("Quantile band chart preserves segmented gaps and exposes AXChartDescriptor")
    @MainActor
    func quantileBandChartAccessibility() {
        let t0 = Self.baseDate
        let t1 = Self.baseDate.addingTimeInterval(60)
        let t2 = Self.baseDate.addingTimeInterval(240)
        let bandSegments = [
            ObserveQuantileBandSegment(
                id: "seg-0",
                samples: [
                    ObserveQuantileBandSample(timestamp: t0, lower: 50, upper: 250),
                    ObserveQuantileBandSample(timestamp: t1, lower: 60, upper: 280),
                ]
            ),
            ObserveQuantileBandSegment(
                id: "seg-1",
                samples: [ObserveQuantileBandSample(timestamp: t2, lower: 55, upper: 240)]
            ),
        ]
        let lines = [
            makeQuantileLine(id: "p50", pattern: .solid, primary: true, values: [(t0, 50), (t1, 60)], summary: 60),
            makeQuantileLine(
                id: "p90", pattern: .dashed, primary: false, values: [(t0, 140), (t1, 165)], summary: 165),
        ]
        let series = ObserveQuantileBandSeries(
            id: "latency",
            name: "api.latency_ms",
            lowerLabel: "p50",
            upperLabel: "p99",
            bandSegments: bandSegments,
            lines: lines
        )
        let chart = ObserveQuantileBandChart(
            series: [series],
            unit: .milliseconds,
            timeRange: t0...Self.baseDate.addingTimeInterval(300),
            accessibilityTitle: "Checkout latency"
        )
        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.title == "Checkout latency" && descriptor.series.count == 4)
        #expect(descriptor.series[2].name == "p99 band upper, segment 1" && descriptor.series[2].isContinuous)
        #expect(descriptor.series[3].name == "p99 band upper, segment 2" && !descriptor.series[3].isContinuous)
        #expect(descriptor.summary?.contains("band p50 to p99") == true)
        #expect(descriptor.summary?.contains("p50 60 ms") == true)
    }

    private func makeQuantileLine(
        id: String,
        pattern: ObserveChartStrokePattern,
        primary: Bool,
        values: [(Date, Double)],
        summary: Double
    ) -> ObserveQuantileLine {
        ObserveQuantileLine(
            id: id,
            label: id,
            strokePattern: pattern,
            isPrimary: primary,
            segments: [
                ObserveChartLineSegment(
                    id: "\(id)-seg",
                    points: values.map { ObserveChartPoint(timestamp: $0.0, value: $0.1) }
                )
            ],
            summaryValue: summary
        )
    }

    @Test("Stacked area geometry stacks cumulatively and breaks segments across missing buckets without zeroing")
    @MainActor
    func stackedAreaGeometryAndGaps() {
        let t0 = Self.baseDate
        let t1 = Self.baseDate.addingTimeInterval(60)
        let t2 = Self.baseDate.addingTimeInterval(120)
        let t3 = Self.baseDate.addingTimeInterval(180)

        let stacked = ObserveStackedAreaGeometry.stack(
            inputs: [
                ObserveStackedAreaInputSeries(
                    id: "alpha",
                    name: "alpha",
                    valuesByTimestamp: [t0: 10, t1: 20, t2: 30, t3: 40]
                ),
                ObserveStackedAreaInputSeries(
                    id: "beta",
                    name: "beta",
                    valuesByTimestamp: [t0: 5, t2: .nan, t3: 15]
                ),
            ],
            allKnownTimestamps: [t0, t1, t2, t3],
            bucketStep: 60
        )

        #expect(stacked.count == 2)
        #expect(stacked[0].segments.count == 1 && stacked[0].segments[0].points.count == 4)
        #expect(stacked[1].segments.count == 2)
        #expect(stacked[1].segments[0].points.map(\.yStart) == [10])
        #expect(stacked[1].segments[0].points.map(\.yEnd) == [15])
        #expect(stacked[1].segments[1].points.map(\.yStart) == [40])
        #expect(stacked[1].segments[1].points.map(\.yEnd) == [55])
        #expect(stacked[0].strokePattern != stacked[1].strokePattern)

        let chart = ObserveStackedAreaChart(series: stacked, unit: .perSecond, accessibilityTitle: "Throughput")
        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.series.count == 3)
        #expect(descriptor.series[0].name == "alpha (solid line)" && descriptor.series[0].isContinuous)
        #expect(descriptor.series[1].name == "beta (dashed line), segment 1" && !descriptor.series[1].isContinuous)
        #expect(descriptor.series[2].name == "beta (dashed line), segment 2" && !descriptor.series[2].isContinuous)
        #expect(descriptor.summary?.contains("peak total 55/s") == true)
    }

    @Test("Heatmap intensity tiers preserve monotonic grayscale lightness, distinct glyphs, and AXChartDescriptor")
    @MainActor
    func heatmapGrayscaleMonotonicityAndAccessibility() {
        let tiers = ObserveHeatmapIntensityTier.allCases
        #expect(tiers.count == 5)
        #expect(Set(tiers.map(\.indicatorGlyph)).count == tiers.count)
        #expect(Set(tiers.map(\.accessibilityLabel)).count == tiers.count)

        let darkLightness = tiers.map { $0.rgbColor(for: .dark).perceptualLightness }
        let lightLightness = tiers.map { $0.rgbColor(for: .light).perceptualLightness }
        for index in 1..<tiers.count {
            #expect(darkLightness[index] > darkLightness[index - 1] + 5.0)
            #expect(lightLightness[index] < lightLightness[index - 1] - 5.0)
        }

        let cell = ObserveHeatmapCell(
            rowIndex: 0,
            columnIndex: 0,
            rowLabel: "checkout-api",
            timestamp: Self.baseDate,
            value: 420,
            formattedValue: "420 ms",
            normalizedIntensity: 0.92
        )
        #expect(cell.intensityTier == .peak)
        let domain = Self.baseDate...Self.baseDate.addingTimeInterval(3_600)
        let label = cell.accessibilityLabel(in: domain, timeZone: Self.utc, locale: Self.posix)
        #expect(label.contains("checkout-api") && label.contains("420 ms") && label.contains("peak intensity"))

        let model = ObserveHeatmapModel(
            rows: ["checkout-api"],
            columns: [Self.baseDate],
            cells: [cell],
            minValue: 420,
            maxValue: 420,
            formattedMinValue: "420 ms",
            formattedMaxValue: "420 ms",
            unit: .milliseconds,
            timeDomain: domain,
            totalFiniteCellCount: 1,
            wasTruncated: true,
            truncationNotice: "Truncated to 5000 cell cap"
        )
        let chart = ObserveHeatmapChart(model: model, accessibilityTitle: "Latency heatmap")
        let descriptor = chart.makeAccessibilityDescriptor(timeZone: Self.utc, locale: Self.posix)
        #expect(descriptor.series.count == 1 && descriptor.additionalAxes.count == 1)
        #expect(descriptor.summary?.contains("Truncated to 5000 cell cap") == true)
    }
}
