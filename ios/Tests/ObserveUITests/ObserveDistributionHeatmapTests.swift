// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObserveUI Distribution Heatmap Chart")
struct ObserveDistributionHeatmapTests {
    static let posix = Locale(identifier: "en_US_POSIX")
    static let utc = TimeZone(secondsFromGMT: 0)!
    static let baseStart = Date(timeIntervalSince1970: 1_765_200_000)

    @Test(
        "Synthetic spike shifted across consecutive slices lands at exact (sliceIndex, binIndex) on shared boundaries")
    func spikeShiftAcrossSlicesAndSharedBoundaries() throws {
        let model = makeSpikeModel()
        let group = try #require(model.groups.first)

        // Slice 0: peak at bin 1 ([20 ms, 40 ms)), count 50
        #expect(model.cellAppearance(in: group, sliceIndex: 0, binIndex: 0) == .observedZero)
        #expect(model.cellAppearance(in: group, sliceIndex: 0, binIndex: 1) == .observedCount(50, tier: .peak))
        #expect(model.cellAppearance(in: group, sliceIndex: 0, binIndex: 2) == .observedCount(5, tier: .veryLow))

        // Slice 1: missing gap slice
        for binIndex in 0..<model.intervals.count {
            #expect(model.cellAppearance(in: group, sliceIndex: 1, binIndex: binIndex) == .missingSlice)
        }

        // Slice 2: spike shifts up to bin 2 ([40 ms, 60 ms]), count 48
        #expect(model.cellAppearance(in: group, sliceIndex: 2, binIndex: 0) == .observedZero)
        #expect(model.cellAppearance(in: group, sliceIndex: 2, binIndex: 1) == .observedCount(2, tier: .veryLow))
        #expect(model.cellAppearance(in: group, sliceIndex: 2, binIndex: 2) == .observedCount(48, tier: .peak))

        // Verify canvas hit-testing maps bottom-to-top Y correctly:
        // top row -> highest bin (binIndex 2), bottom row -> lowest bin (binIndex 0)
        let canvasSize = CGSize(width: 300, height: 150)
        let topRight = ObserveDistributionHeatmapModel.cellIndices(
            forPoint: CGPoint(x: 250, y: 10),
            in: canvasSize,
            sliceCount: 3,
            binCount: 3
        )
        #expect(topRight?.sliceIndex == 2 && topRight?.binIndex == 2)

        let bottomLeft = ObserveDistributionHeatmapModel.cellIndices(
            forPoint: CGPoint(x: 10, y: 140),
            in: canvasSize,
            sliceCount: 3,
            binCount: 3
        )
        #expect(bottomLeft?.sliceIndex == 0 && bottomLeft?.binIndex == 0)
    }

    @Test("Distinguishes missing slices from observed zero-count cells in tooltips and VoiceOver")
    func missingSliceVsObservedZeroAndTooltipBounds() throws {
        let model = makeSpikeModel()

        // Interior bin uses half-open [lower, upper)
        let interiorZero = try #require(
            model.selection(groupID: "default", sliceIndex: 0, binIndex: 0, timeZone: Self.utc, locale: Self.posix)
        )
        #expect(!interiorZero.isMissingSlice)
        #expect(interiorZero.sampleCount == 0)
        #expect(interiorZero.sliceTotalCount == 55)
        #expect(interiorZero.intensityTier == nil)
        #expect(interiorZero.formattedValueBounds == "[0 ms, 20 ms)")
        #expect(interiorZero.formattedTimeRange == "13:20:00 – 13:21:00")
        let zeroVoiceOver = interiorZero.accessibilityLabel(includeGroupLabel: false, locale: Self.posix)
        #expect(zeroVoiceOver.contains("0 samples (observed) of 55"))
        #expect(!zeroVoiceOver.lowercased().contains("missing"))

        // Last bin uses closed [lower, upper]
        let lastBinSpike = try #require(
            model.selection(groupID: "default", sliceIndex: 2, binIndex: 2, timeZone: Self.utc, locale: Self.posix)
        )
        #expect(!lastBinSpike.isMissingSlice)
        #expect(lastBinSpike.sampleCount == 48)
        #expect(lastBinSpike.sliceTotalCount == 50)
        #expect(lastBinSpike.intensityTier == .peak)
        #expect(lastBinSpike.formattedValueBounds == "[40 ms, 60 ms]")
        let spikeVoiceOver = lastBinSpike.accessibilityLabel(includeGroupLabel: false, locale: Self.posix)
        #expect(spikeVoiceOver.contains("[40 ms, 60 ms]"))
        #expect(spikeVoiceOver.contains("48 samples of 50"))
        #expect(spikeVoiceOver.contains("peak intensity"))

        // Missing slice reports nil sampleCount and explicit missing wording
        let missing = try #require(
            model.selection(groupID: "default", sliceIndex: 1, binIndex: 1, timeZone: Self.utc, locale: Self.posix)
        )
        #expect(missing.isMissingSlice)
        #expect(missing.sampleCount == nil)
        #expect(missing.sliceTotalCount == 0)
        #expect(missing.intensityTier == nil)
        let missingVoiceOver = missing.accessibilityLabel(includeGroupLabel: false, locale: Self.posix)
        #expect(missingVoiceOver.contains("No data (missing slice)"))
    }

    @Test("Multi-group model shares boundaries and maxCellCount across groups")
    func multiGroupSharesBoundariesAndIntensityScale() throws {
        let model = makeMultiGroupModel()
        #expect(model.groups.count == 2)
        #expect(model.maxCellCount == 100)

        // Default selection falls back to first (highest-count) group
        #expect(model.group(id: nil)?.id == "service=checkout")
        #expect(model.group(id: "service=payments")?.label == "payments")

        // Count 20 in payments group is normalized against shared maxCellCount 100 -> 0.2 -> .low
        let paymentsSelection = try #require(
            model.selection(
                groupID: "service=payments",
                sliceIndex: 0,
                binIndex: 1,
                timeZone: Self.utc,
                locale: Self.posix
            )
        )
        #expect(paymentsSelection.groupLabel == "payments")
        #expect(paymentsSelection.sampleCount == 20)
        #expect(paymentsSelection.intensityTier == .low)
        #expect(
            paymentsSelection.accessibilityLabel(includeGroupLabel: true, locale: Self.posix)
                .hasPrefix("payments, ")
        )
    }

    @Test("Compact vs regular tick density, AXChartDescriptor axes/summary/points, and SwiftUI hosting")
    @MainActor
    func compactVsRegularAndAccessibilityDescriptor() throws {
        let model = makeMultiGroupModel()
        let compactTicks = model.yAxisTickIndices(isCompact: true)
        let regularTicks = model.yAxisTickIndices(isCompact: false)
        #expect(compactTicks.count <= 4 && compactTicks.first == 0 && compactTicks.last == model.boundaries.count - 1)
        #expect(regularTicks.count <= 6 && regularTicks.first == 0 && regularTicks.last == model.boundaries.count - 1)
        #expect(regularTicks.count >= compactTicks.count)

        let regularChart = ObserveDistributionHeatmapChart(
            model: model,
            isCompact: false,
            chartHeight: 180,
            accessibilityTitle: "API Latency Distribution"
        )
        let descriptor = regularChart.makeAccessibilityDescriptor(
            selectedGroupID: "service=checkout",
            timeZone: Self.utc,
            locale: Self.posix
        )
        #expect(descriptor.title == "API Latency Distribution")
        #expect(descriptor.xAxis.title == "Time")
        #expect(descriptor.yAxis?.title == "Value (ms)")
        #expect(descriptor.additionalAxes.first?.title == "Samples")

        let summary = try #require(descriptor.summary)
        #expect(summary.contains("API Latency Distribution"))
        #expect(summary.contains("group checkout of 2"))
        #expect(summary.contains("1 observed slice, 1 missing slice"))
        #expect(summary.contains("peak cell 100"))

        #expect(descriptor.series.count == 1)
        #expect(descriptor.series[0].dataPoints.count == 7)
        let zeroPointLabel = try #require(descriptor.series[0].dataPoints[0].label)
        #expect(zeroPointLabel.contains("0 samples (observed)"))
        let peakPointLabel = try #require(descriptor.series[0].dataPoints[2].label)
        #expect(peakPointLabel.contains("checkout"))
        #expect(peakPointLabel.contains("100 samples"))
        #expect(peakPointLabel.contains("peak intensity"))

        let iPadHost = UIHostingController(rootView: regularChart)
        iPadHost.view.frame = CGRect(x: 0, y: 0, width: 640, height: 320)
        iPadHost.view.layoutIfNeeded()
        #expect(iPadHost.view.bounds.width == 640)

        let compactChart = ObserveDistributionHeatmapChart(
            model: model,
            isCompact: true,
            chartHeight: 120,
            accessibilityTitle: "API Latency Distribution"
        )
        let compactHost = UIHostingController(
            rootView: compactChart.environment(\.dynamicTypeSize, .accessibility5)
        )
        compactHost.view.frame = CGRect(x: 0, y: 0, width: 340, height: 360)
        compactHost.view.layoutIfNeeded()
        #expect(compactHost.view.bounds.width == 340)
    }

    // MARK: - Fixtures

    func makeSpikeModel() -> ObserveDistributionHeatmapModel {
        let boundaries: [Double] = [0, 20, 40, 60]
        let intervals = makeIntervals(boundaries: boundaries, unit: .milliseconds)
        let t0 = Self.baseStart
        let t1 = t0.addingTimeInterval(60)
        let t2 = t0.addingTimeInterval(120)
        let t3 = t0.addingTimeInterval(180)
        let group = ObserveDistributionHeatmapGroup(
            id: "default",
            label: "http.latency",
            totalCount: 105,
            slices: [
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 0, start: t0, end: t1, totalCount: 55, isMissing: false, counts: [0, 50, 5]
                ),
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 1, start: t1, end: t2, totalCount: 0, isMissing: true, counts: nil
                ),
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 2, start: t2, end: t3, totalCount: 50, isMissing: false, counts: [0, 2, 48]
                ),
            ]
        )
        return ObserveDistributionHeatmapModel(
            groups: [group],
            boundaries: boundaries,
            intervals: intervals,
            stepSeconds: 60,
            timeDomain: t0...t3,
            unit: .milliseconds,
            rawUnit: "ms",
            maxCellCount: 50,
            totalObservedSliceCount: 2,
            totalMissingSliceCount: 1
        )
    }

    func makeMultiGroupModel() -> ObserveDistributionHeatmapModel {
        let boundaries: [Double] = [0, 10, 20, 30, 40, 50, 60, 70]
        let intervals = makeIntervals(boundaries: boundaries, unit: .milliseconds)
        let t0 = Self.baseStart
        let t1 = t0.addingTimeInterval(60)
        let t2 = t0.addingTimeInterval(120)
        let checkout = ObserveDistributionHeatmapGroup(
            id: "service=checkout",
            label: "checkout",
            totalCount: 100,
            slices: [
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 0, start: t0, end: t1, totalCount: 100, isMissing: false,
                    counts: [0, 0, 100, 0, 0, 0, 0]
                ),
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 1, start: t1, end: t2, totalCount: 0, isMissing: true, counts: nil
                ),
            ]
        )
        let payments = ObserveDistributionHeatmapGroup(
            id: "service=payments",
            label: "payments",
            totalCount: 20,
            slices: [
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 0, start: t0, end: t1, totalCount: 20, isMissing: false,
                    counts: [0, 20, 0, 0, 0, 0, 0]
                ),
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 1, start: t1, end: t2, totalCount: 0, isMissing: true, counts: nil
                ),
            ]
        )
        return ObserveDistributionHeatmapModel(
            groups: [checkout, payments],
            boundaries: boundaries,
            intervals: intervals,
            stepSeconds: 60,
            timeDomain: t0...t2,
            unit: .milliseconds,
            rawUnit: "ms",
            maxCellCount: 100,
            totalObservedSliceCount: 2,
            totalMissingSliceCount: 2
        )
    }

    func makeIntervals(boundaries: [Double], unit: ObserveChartUnit) -> [ObserveDistributionHeatmapInterval] {
        let binCount = boundaries.count - 1
        return (0..<binCount).map { binIndex in
            let isLast = binIndex == binCount - 1
            return ObserveDistributionHeatmapInterval(
                binIndex: binIndex,
                lower: boundaries[binIndex],
                upper: boundaries[binIndex + 1],
                isUpperInclusive: isLast,
                formattedRange: ObserveDistributionHeatmapInterval.formatIntervalRange(
                    lower: boundaries[binIndex],
                    upper: boundaries[binIndex + 1],
                    isUpperInclusive: isLast,
                    unit: unit,
                    locale: Self.posix
                )
            )
        }
    }
}
