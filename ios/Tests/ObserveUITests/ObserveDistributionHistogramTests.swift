// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObserveUI Distribution Histogram Chart")
struct ObserveDistributionHistogramTests {
    private static let posix = Locale(identifier: "en_US_POSIX")

    @Test("Geometry computes domains, stacked bar heights, and X ticks")
    func geometryAndStacking() {
        let model = makeMultiSeriesModel()

        #expect(!ObserveDistributionHistogramGeometry.isDegenerate(model))
        #expect(ObserveDistributionHistogramGeometry.xDomain(for: model) == 10...30)

        let stacked = ObserveDistributionHistogramGeometry.stackedBars(for: model)
        #expect(stacked.count == 2)
        #expect(stacked[0].yStart == 0 && stacked[0].yEnd == 15)
        #expect(stacked[1].yStart == 15 && stacked[1].yEnd == 40)

        let yDomain = ObserveDistributionHistogramGeometry.yDomain(for: model)
        #expect(yDomain.lowerBound == 0 && yDomain.upperBound >= 44)

        let ticks = ObserveDistributionHistogramGeometry.xTicks(for: model, maxTicks: 4)
        #expect(ticks.count == 4 && ticks.first == 10 && ticks.last == 30)
    }

    @Test("Unit formatting formats degenerate ranges, intervals, and compact axis ticks")
    func unitFormattingHelpers() {
        #expect(
            ObserveDistributionHistogramGeometry.formatValueRange(
                lower: 9,
                upper: 9,
                unit: .milliseconds,
                locale: Self.posix
            ) == "9 ms"
        )
        #expect(
            ObserveDistributionHistogramGeometry.formatValueRange(
                lower: 10,
                upper: 20,
                unit: .milliseconds,
                locale: Self.posix
            ) == "10 ms – 20 ms"
        )
        #expect(
            ObserveDistributionHistogramGeometry.formatValueAxisTick(25, unit: .milliseconds, locale: Self.posix)
                == "25 ms"
        )
        #expect(
            ObserveDistributionHistogramGeometry.formatValueAxisTick(0.5, unit: .seconds, locale: Self.posix)
                == "500ms"
        )
        #expect(
            ObserveDistributionHistogramGeometry.formatValueAxisTick(120, unit: .custom("fps"), locale: Self.posix)
                == "120 fps"
        )
    }

    @Test("Degenerate single-value distribution pads domain cleanly and produces single exact X tick")
    func degenerateSingleValueGeometry() {
        let bin = ObserveDistributionHistogramBin(
            id: "only-0",
            lower: 9,
            upper: 9,
            count: 3,
            formattedRange: "9 ms",
            formattedCount: "3"
        )
        let model = ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "default",
                    name: "tick",
                    totalCount: 3,
                    minValue: 9,
                    maxValue: 9,
                    bins: [bin]
                )
            ],
            unit: .milliseconds,
            valueDomain: 9...9,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 3,
                formattedTotalCount: "3",
                minValue: 9,
                maxValue: 9,
                formattedMin: "9 ms",
                formattedMax: "9 ms"
            )
        )

        #expect(ObserveDistributionHistogramGeometry.isDegenerate(model))
        let domain = ObserveDistributionHistogramGeometry.xDomain(for: model)
        #expect(domain.lowerBound < 9 && domain.upperBound > 9)
        #expect(ObserveDistributionHistogramGeometry.xTicks(for: model) == [9])

        let bars = ObserveDistributionHistogramGeometry.stackedBars(for: model)
        #expect(bars.count == 1 && bars[0].visualLower < 9 && bars[0].visualUpper > 9)
    }

    @Test("AXChartDescriptor exposes numeric axes, discrete bin data points, and hosts cleanly at AX5")
    @MainActor
    func accessibilityDescriptorAndHosting() {
        let chart = ObserveDistributionHistogramChart(
            model: makeAccessibleSingleSeriesModel(),
            accessibilityTitle: "API Latency"
        )
        let descriptor = chart.makeAccessibilityDescriptor(locale: Self.posix)

        #expect(descriptor.title == "API Latency")
        #expect(descriptor.series.count == 1 && !descriptor.series[0].isContinuous)
        #expect(descriptor.series[0].dataPoints.count == 2)
        #expect(descriptor.series[0].dataPoints[0].label == "0 ms – 10 ms: 1 sample")
        #expect(descriptor.series[0].dataPoints[1].label == "10 ms – 20 ms: 9 samples")
        #expect(descriptor.summary?.contains("10 samples across 2 bins") == true)
        #expect(descriptor.summary?.contains("estimated p50 14.4 ms") == true)
        #expect(descriptor.summary?.contains("estimated p99 19.9 ms") == true)

        let iPadHost = UIHostingController(rootView: chart)
        iPadHost.view.frame = CGRect(x: 0, y: 0, width: 500, height: 280)
        iPadHost.view.layoutIfNeeded()
        #expect(iPadHost.view.bounds.width == 500)

        let ax5PhoneHost = UIHostingController(rootView: chart.environment(\.dynamicTypeSize, .accessibility5))
        ax5PhoneHost.view.frame = CGRect(x: 0, y: 0, width: 340, height: 420)
        ax5PhoneHost.view.layoutIfNeeded()
        #expect(ax5PhoneHost.view.bounds.width == 340)
    }

    private func makeMultiSeriesModel() -> ObserveDistributionHistogramModel {
        let binA = ObserveDistributionHistogramBin(
            id: "a-0", lower: 10, upper: 20, count: 15, formattedRange: "10 ms – 20 ms", formattedCount: "15"
        )
        let binB = ObserveDistributionHistogramBin(
            id: "b-0", lower: 10, upper: 20, count: 25, formattedRange: "10 ms – 20 ms", formattedCount: "25"
        )
        return ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "api", name: "api", totalCount: 15, minValue: 10, maxValue: 20, bins: [binA]
                ),
                ObserveDistributionHistogramSeries(
                    id: "worker", name: "worker", totalCount: 25, minValue: 10, maxValue: 20, bins: [binB]
                ),
            ],
            unit: .milliseconds,
            valueDomain: 10...20,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 40,
                formattedTotalCount: "40",
                minValue: 10,
                maxValue: 20,
                formattedMin: "10 ms",
                formattedMax: "20 ms",
                p50: 15,
                p90: 19,
                p99: 19.9,
                formattedP50: "15 ms",
                formattedP90: "19 ms",
                formattedP99: "19.9 ms"
            ),
            threshold: ObserveChartThresholdRule(op: .greaterThan, value: 30, label: "SLO 30 ms")
        )
    }

    private func makeAccessibleSingleSeriesModel() -> ObserveDistributionHistogramModel {
        let bins = [
            ObserveDistributionHistogramBin(
                id: "b-0", lower: 0, upper: 10, count: 1, formattedRange: "0 ms – 10 ms", formattedCount: "1"
            ),
            ObserveDistributionHistogramBin(
                id: "b-1", lower: 10, upper: 20, count: 9, formattedRange: "10 ms – 20 ms", formattedCount: "9"
            ),
        ]
        return ObserveDistributionHistogramModel(
            series: [
                ObserveDistributionHistogramSeries(
                    id: "default", name: "api.latency_ms", totalCount: 10, minValue: 0, maxValue: 20, bins: bins
                )
            ],
            unit: .milliseconds,
            valueDomain: 0...20,
            summary: ObserveDistributionHistogramSummary(
                totalCount: 10,
                formattedTotalCount: "10",
                minValue: 0,
                maxValue: 20,
                formattedMin: "0 ms",
                formattedMax: "20 ms",
                p50: 14.4,
                p90: 18.9,
                p99: 19.9,
                formattedP50: "14.4 ms",
                formattedP90: "18.9 ms",
                formattedP99: "19.9 ms"
            )
        )
    }
}
