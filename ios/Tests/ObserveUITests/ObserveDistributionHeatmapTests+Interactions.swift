// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import SwiftUI
import Testing

extension ObserveDistributionHeatmapTests {
    @Test("Single tap selects an unselected cell, tapping the same cell toggles off, and drag keeps selection")
    func tapSelectionToggleAndDragScrubLifecycle() throws {
        let model = makeSpikeModel()
        let peakCell = try #require(
            model.selection(groupID: "default", sliceIndex: 0, binIndex: 1, timeZone: Self.utc, locale: Self.posix)
        )
        let otherCell = try #require(
            model.selection(groupID: "default", sliceIndex: 2, binIndex: 2, timeZone: Self.utc, locale: Self.posix)
        )
        let missingTop = try #require(
            model.selection(groupID: "default", sliceIndex: 1, binIndex: 2, timeZone: Self.utc, locale: Self.posix)
        )
        let missingBottom = try #require(
            model.selection(groupID: "default", sliceIndex: 1, binIndex: 0, timeZone: Self.utc, locale: Self.posix)
        )

        var state = ObserveDistributionHeatmapGestureState()

        // Tap unselected cell (including repeated onChanged ticks) -> stays selected.
        state.handleChanged(nextSelection: peakCell)
        state.handleChanged(nextSelection: peakCell)
        state.handleEnded(nextSelection: peakCell, isTap: true)
        #expect(state.activeSelection == peakCell)

        // Tap a different cell -> switches selection cleanly.
        state.handleChanged(nextSelection: otherCell)
        state.handleEnded(nextSelection: otherCell, isTap: true)
        #expect(state.activeSelection == otherCell)

        // Tap the SAME already-selected cell -> toggles off cleanly.
        state.handleChanged(nextSelection: otherCell)
        state.handleEnded(nextSelection: otherCell, isTap: true)
        #expect(state.activeSelection == nil)

        // Dragging away and back onto the starting cell (isTap: false) keeps it selected.
        state.select(peakCell)
        state.handleChanged(nextSelection: otherCell)
        state.handleChanged(nextSelection: peakCell)
        state.handleEnded(nextSelection: peakCell, isTap: false)
        #expect(state.activeSelection == peakCell)

        // Tapping a missing slice column selects it; tapping anywhere in the same missing column toggles off.
        state.handleChanged(nextSelection: missingTop)
        state.handleEnded(nextSelection: missingTop, isTap: true)
        #expect(state.activeSelection == missingTop)

        state.handleChanged(nextSelection: missingBottom)
        state.handleEnded(nextSelection: missingBottom, isTap: true)
        #expect(state.activeSelection == nil)
    }

    @Test("Slice tooltip timestamps preserve second precision for 10s steps and date+time on multi-day windows")
    func sliceTimestampPrecisionForShortStepsAndMultiDayWindows() {
        // 10s step inside a 1h window (2026-12-08T12:00:00Z .. 13:00:00Z)
        let hourStart = Date(timeIntervalSince1970: 1_796_731_200)  // 2026-12-08 12:00:00 UTC
        let hourEnd = hourStart.addingTimeInterval(3600)
        let sliceStart = hourStart.addingTimeInterval(10)
        let sliceEnd = hourStart.addingTimeInterval(20)

        let shortStepLabel = ObserveDistributionHeatmapModel.formatSliceTimeRange(
            start: sliceStart,
            end: sliceEnd,
            in: hourStart...hourEnd,
            stepSeconds: 10,
            timeZone: Self.utc,
            locale: Self.posix
        )
        #expect(shortStepLabel == "12:00:10 – 12:00:20")
        // Compact X-axis ticks remain unchanged at HH:mm for a 1h window.
        #expect(
            ObserveChartTimeAxis.formatTick(
                sliceStart, in: hourStart...hourEnd, timeZone: Self.utc, locale: Self.posix)
                == "12:00"
        )

        // Multi-day 7d window (2026-12-01 00:00 UTC .. 2026-12-08 00:00 UTC) with 1h step
        let weekStart = Date(timeIntervalSince1970: 1_796_083_200)  // 2026-12-01 00:00:00 UTC
        let weekEnd = weekStart.addingTimeInterval(7 * 86_400)
        let midDayStart = weekStart.addingTimeInterval(2 * 86_400 + 14 * 3600)  // Dec 3 14:00
        let midDayEnd = midDayStart.addingTimeInterval(3600)  // Dec 3 15:00
        let multiDaySameDay = ObserveDistributionHeatmapModel.formatSliceTimeRange(
            start: midDayStart,
            end: midDayEnd,
            in: weekStart...weekEnd,
            stepSeconds: 3600,
            timeZone: Self.utc,
            locale: Self.posix
        )
        #expect(multiDaySameDay == "Dec 3 14:00 – 15:00")

        let crossMidnightStart = weekStart.addingTimeInterval(2 * 86_400 + 23 * 3600)  // Dec 3 23:00
        let crossMidnightEnd = crossMidnightStart.addingTimeInterval(3600)  // Dec 4 00:00
        let multiDayCrossMidnight = ObserveDistributionHeatmapModel.formatSliceTimeRange(
            start: crossMidnightStart,
            end: crossMidnightEnd,
            in: weekStart...weekEnd,
            stepSeconds: 3600,
            timeZone: Self.utc,
            locale: Self.posix
        )
        #expect(multiDayCrossMidnight == "Dec 3 23:00 – Dec 4 00:00")
    }

    @Test("VoiceOver navigates observed zero-count bins while keeping missing slices distinct")
    func voiceOverNavigatesObservedZeroCountBinsAndKeepsMissingGapsSeparate() throws {
        let model = makeSpikeModel()
        let accessibility = ObserveDistributionHeatmapAccessibilityModel(
            title: "Latency",
            model: model,
            selectedGroupID: "default",
            timeZone: Self.utc,
            locale: Self.posix
        )

        // Observed slice 0 has counts [0, 50, 5]: default focuses peak bin 1.
        let initial = try #require(accessibility.sliceSelection(sliceIndex: 0))
        #expect(initial.binIndex == 1 && initial.sampleCount == 50)

        // Decrement steps down to bin 0 (observed zero-count cell).
        let steppedZero = try #require(
            accessibility.steppedSliceSelection(sliceIndex: 0, currentBinIndex: initial.binIndex, direction: .decrement)
        )
        #expect(steppedZero.binIndex == 0)
        #expect(!steppedZero.isMissingSlice)
        #expect(steppedZero.sampleCount == 0)
        let zeroLabel = steppedZero.accessibilityLabel(includeGroupLabel: false, locale: Self.posix)
        #expect(zeroLabel.contains("[0 ms, 20 ms)"))
        #expect(zeroLabel.contains("0 samples (observed) of 55 in slice"))
        #expect(!zeroLabel.lowercased().contains("missing"))

        // Increment from bin 1 steps up to bin 2 (5 samples).
        let steppedUpper = try #require(
            accessibility.steppedSliceSelection(sliceIndex: 0, currentBinIndex: initial.binIndex, direction: .increment)
        )
        #expect(steppedUpper.binIndex == 2 && steppedUpper.sampleCount == 5)

        // Missing slice 1 is NOT adjustable and reports distinct missing gap label.
        #expect(
            accessibility.steppedSliceSelection(sliceIndex: 1, currentBinIndex: 0, direction: .increment) == nil
        )
        let missingSelection = try #require(accessibility.sliceSelection(sliceIndex: 1))
        #expect(missingSelection.isMissingSlice)
        #expect(
            missingSelection.accessibilityLabel(includeGroupLabel: false, locale: Self.posix)
                .contains("No data (missing slice)")
        )

        // AXChartDescriptor includes all 6 observed cells across slices 0 and 2 (including observed zero cells)
        // and omits missing slice 1 completely.
        let descriptor = accessibility.makeChartDescriptor()
        let points = try #require(descriptor.series.first?.dataPoints)
        #expect(points.count == 6)
        let zeroPoints = points.filter { point in
            point.label?.contains("0 samples (observed)") == true
        }
        #expect(zeroPoints.count == 2)
        #expect(points.allSatisfy { $0.label?.contains("missing slice") == false })
    }

    @Test("Nonempty fractional interval bounds preserve distinct precision instead of collapsing")
    func fractionalIntervalBoundsStayDistinctWithUnits() {
        let halfOpenMs = ObserveDistributionHeatmapInterval.formatIntervalRange(
            lower: 100,
            upper: 100.25,
            isUpperInclusive: false,
            unit: .milliseconds,
            locale: Self.posix
        )
        #expect(halfOpenMs == "[100 ms, 100.25 ms)")

        let closedMs = ObserveDistributionHeatmapInterval.formatIntervalRange(
            lower: 100,
            upper: 100.25,
            isUpperInclusive: true,
            unit: .milliseconds,
            locale: Self.posix
        )
        #expect(closedMs == "[100 ms, 100.25 ms]")

        let groupedMs = ObserveDistributionHeatmapInterval.formatIntervalRange(
            lower: 1_000,
            upper: 1_000.05,
            isUpperInclusive: false,
            unit: .milliseconds,
            locale: Self.posix
        )
        #expect(groupedMs == "[1,000 ms, 1,000.05 ms)")

        let kilobytes = ObserveDistributionHeatmapInterval.formatIntervalRange(
            lower: 102_400,
            upper: 102_656,
            isUpperInclusive: false,
            unit: .bytes,
            locale: Self.posix
        )
        #expect(kilobytes == "[100 KB, 100.25 KB)")

        // Adjacent fractional bins [100, 100.25, 100.75, 101] preserve consistent, non-overlapping endpoints
        // even when rounded endpoints would differ (100.25 -> 100 vs 100.75 -> 101).
        let adjacentIntervals = makeIntervals(boundaries: [100, 100.25, 100.75, 101], unit: .milliseconds)
        #expect(
            adjacentIntervals.map(\.formattedRange) == [
                "[100 ms, 100.25 ms)",
                "[100.25 ms, 100.75 ms)",
                "[100.75 ms, 101 ms]",
            ])

        // Non-terminating / deep-decimal shared byte boundary [1024, 1025, 2048] formats identically
        // across neighbors of different widths and stays distinct from 1 KB.
        let byteIntervals = makeIntervals(boundaries: [1_024, 1_025, 2_048], unit: .bytes)
        let firstBounds = byteIntervals[0].formattedRange.dropFirst().dropLast().components(separatedBy: ", ")
        let secondBounds = byteIntervals[1].formattedRange.dropFirst().dropLast().components(separatedBy: ", ")
        #expect(firstBounds.count == 2 && secondBounds.count == 2)
        #expect(firstBounds[0] == "1 KB" && secondBounds[1] == "2 KB")
        #expect(firstBounds[1] == secondBounds[0] && firstBounds[1] != "1 KB")
    }

    @Test("Refreshing the heatmap model updates matching open selections and clears stale ones")
    func refreshReconcilesOrClearsOpenSelection() throws {
        let initialModel = makeSpikeModel()
        let selectedCell = try #require(
            initialModel.selection(
                groupID: "default", sliceIndex: 0, binIndex: 1, timeZone: Self.utc, locale: Self.posix)
        )
        var state = ObserveDistributionHeatmapGestureState(activeSelection: selectedCell)
        #expect(state.activeSelection?.sampleCount == 50)
        #expect(state.activeSelection?.sliceTotalCount == 55)

        // Refresh 1: same window & boundaries, updated count (50 -> 80) and slice total (55 -> 85).
        let updatedCountsModel = makeRefreshedSpikeModel(
            sliceStartOffset: 0,
            boundaries: [0, 20, 40, 60],
            sliceZeroCounts: [0, 80, 5]
        )
        state.reconcile(with: updatedCountsModel, timeZone: Self.utc, locale: Self.posix)
        #expect(state.activeSelection?.sampleCount == 80)
        #expect(state.activeSelection?.sliceTotalCount == 85)
        #expect(state.activeSelection?.sliceIndex == 0)

        // Refresh 2: boundaries shifted -> open selection must clear instead of displaying stale bounds.
        let shiftedBoundsModel = makeRefreshedSpikeModel(
            sliceStartOffset: 0,
            boundaries: [0, 25, 50, 75],
            sliceZeroCounts: [0, 80, 5]
        )
        state.reconcile(with: shiftedBoundsModel, timeZone: Self.utc, locale: Self.posix)
        #expect(state.activeSelection == nil)

        // Refresh 3: window advanced so selected slice timestamp is no longer present -> clears selection.
        state.select(selectedCell)
        let advancedWindowModel = makeRefreshedSpikeModel(
            sliceStartOffset: 120,
            boundaries: [0, 20, 40, 60],
            sliceZeroCounts: [0, 50, 5]
        )
        state.reconcile(with: advancedWindowModel, timeZone: Self.utc, locale: Self.posix)
        #expect(state.activeSelection == nil)
    }

    @Test("Model refresh arriving mid-tap preserves a newly selected cell with refreshed counts")
    func refreshMidTapPreservesNewSelectionAndStillAllowsSameCellDismiss() throws {
        let initialModel = makeSpikeModel()
        let initialCell = try #require(
            initialModel.selection(
                groupID: "default", sliceIndex: 0, binIndex: 1, timeZone: Self.utc, locale: Self.posix)
        )
        let refreshedModel = makeRefreshedSpikeModel(
            sliceStartOffset: 0,
            boundaries: [0, 20, 40, 60],
            sliceZeroCounts: [0, 82, 5]
        )
        let refreshedCell = try #require(
            refreshedModel.selection(
                groupID: "default",
                sliceIndex: 0,
                binIndex: 1,
                timeZone: Self.utc,
                locale: Self.posix
            )
        )

        // Start from unselected state; pointer down selects initialCell, then a count refresh lands
        // before pointer up -> lifting finger must keep refreshedCell selected (NOT toggle it off).
        var state = ObserveDistributionHeatmapGestureState()
        state.handleChanged(nextSelection: initialCell)
        state.reconcile(with: refreshedModel, timeZone: Self.utc, locale: Self.posix)
        state.handleEnded(nextSelection: refreshedCell, isTap: true)
        #expect(state.activeSelection == refreshedCell)
        #expect(state.activeSelection?.sampleCount == 82)
        #expect(state.activeSelection?.sliceTotalCount == 87)

        // Now tap the already-selected cell with a refresh mid-tap -> must toggle off cleanly.
        let secondRefreshedModel = makeRefreshedSpikeModel(
            sliceStartOffset: 0,
            boundaries: [0, 20, 40, 60],
            sliceZeroCounts: [0, 90, 5]
        )
        let secondRefreshedCell = try #require(
            secondRefreshedModel.selection(
                groupID: "default",
                sliceIndex: 0,
                binIndex: 1,
                timeZone: Self.utc,
                locale: Self.posix
            )
        )
        state.handleChanged(nextSelection: refreshedCell)
        state.reconcile(with: secondRefreshedModel, timeZone: Self.utc, locale: Self.posix)
        state.handleEnded(nextSelection: secondRefreshedCell, isTap: true)
        #expect(state.activeSelection == nil)
    }

    @Test("Multi-group accessibility summary reports the selected group's own peak cell count")
    func multiGroupAccessibilitySummaryReportsSelectedGroupPeak() {
        let model = makeMultiGroupModel()
        #expect(model.maxCellCount == 100)

        let checkoutSummary = ObserveDistributionHeatmapAccessibilityModel(
            title: "API Latency",
            model: model,
            selectedGroupID: "service=checkout",
            timeZone: Self.utc,
            locale: Self.posix
        ).makeSummary()
        #expect(checkoutSummary.contains("group checkout of 2"))
        #expect(checkoutSummary.contains("100 samples, peak cell 100"))

        let paymentsSummary = ObserveDistributionHeatmapAccessibilityModel(
            title: "API Latency",
            model: model,
            selectedGroupID: "service=payments",
            timeZone: Self.utc,
            locale: Self.posix
        ).makeSummary()
        #expect(paymentsSummary.contains("group payments of 2"))
        #expect(paymentsSummary.contains("20 samples, peak cell 20"))
        #expect(!paymentsSummary.contains("peak cell 100"))
    }

    private func makeRefreshedSpikeModel(
        sliceStartOffset: TimeInterval,
        boundaries: [Double],
        sliceZeroCounts: [Int64]
    ) -> ObserveDistributionHeatmapModel {
        let intervals = makeIntervals(boundaries: boundaries, unit: .milliseconds)
        let t0 = Self.baseStart.addingTimeInterval(sliceStartOffset)
        let t1 = t0.addingTimeInterval(60)
        let t2 = t0.addingTimeInterval(120)
        let total = sliceZeroCounts.reduce(0, +)
        let peak = sliceZeroCounts.max() ?? 0
        let group = ObserveDistributionHeatmapGroup(
            id: "default",
            label: "http.latency",
            totalCount: total,
            slices: [
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 0, start: t0, end: t1, totalCount: total, isMissing: false, counts: sliceZeroCounts
                ),
                ObserveDistributionHeatmapSlice(
                    sliceIndex: 1, start: t1, end: t2, totalCount: 0, isMissing: true, counts: nil
                ),
            ]
        )
        return ObserveDistributionHeatmapModel(
            groups: [group],
            boundaries: boundaries,
            intervals: intervals,
            stepSeconds: 60,
            timeDomain: t0...t2,
            unit: .milliseconds,
            rawUnit: "ms",
            maxCellCount: peak,
            totalObservedSliceCount: 1,
            totalMissingSliceCount: 1
        )
    }
}
