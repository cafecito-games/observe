// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import Testing

@Suite("TraceWaterfallGeometry Short-Span Zoom & Ruler")
struct TraceWaterfallGeometryTests {
    @Test("Computes exact unzoomed bar offsets and flags a 3ms span in a 1.3s trace as sub-pixel indicator")
    func unzoomedGeometryAndShortSpanMarker() {
        let totalMilliseconds = 1_300.0
        let trackWidth = 160.0
        let viewport = TraceTimeViewport.full(totalDurationMilliseconds: totalMilliseconds)

        // Root span: 0..1300ms fills full track.
        let rootGeometry = TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: 0,
            durationMilliseconds: 1_300,
            viewport: viewport,
            trackWidthPoints: trackWidth
        )
        #expect(rootGeometry.visibility == .visible)
        #expect(abs(rootGeometry.leadingPoints - 0.0) < 0.001)
        #expect(abs(rootGeometry.exactWidthPoints - 160.0) < 0.001)
        #expect(abs(rootGeometry.renderedWidthPoints - 160.0) < 0.001)
        #expect(rootGeometry.isSubPixelIndicator == false)

        // Error span: offset 120ms, duration 1120ms.
        let errorGeometry = TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: 120,
            durationMilliseconds: 1_120,
            viewport: viewport,
            trackWidthPoints: trackWidth
        )
        let expectedErrorLeading = 160.0 * (120.0 / 1_300.0)
        let expectedErrorWidth = 160.0 * (1_120.0 / 1_300.0)
        #expect(errorGeometry.visibility == .visible)
        #expect(abs(errorGeometry.leadingPoints - expectedErrorLeading) < 0.001)
        #expect(abs(errorGeometry.exactWidthPoints - expectedErrorWidth) < 0.001)
        #expect(abs(errorGeometry.renderedWidthPoints - expectedErrorWidth) < 0.001)
        #expect(errorGeometry.isSubPixelIndicator == false)

        // Short 3ms span at offset 1294ms: exact width ~0.369pt < 2.0pt -> explicit sub-pixel pin marker!
        let shortGeometry = TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: 1_294,
            durationMilliseconds: 3,
            viewport: viewport,
            trackWidthPoints: trackWidth
        )
        let expectedShortExactWidth = 160.0 * (3.0 / 1_300.0)
        #expect(shortGeometry.visibility == .visible)
        #expect(abs(shortGeometry.exactWidthPoints - expectedShortExactWidth) < 0.001)
        #expect(shortGeometry.isSubPixelIndicator == true)
        #expect(shortGeometry.renderedWidthPoints == TraceWaterfallGeometry.subPixelMarkerWidthPoints)
        #expect(shortGeometry.leadingPoints >= 0)
        #expect(shortGeometry.leadingPoints + shortGeometry.renderedWidthPoints <= trackWidth)
    }

    @Test("Focusing a 3ms span in a 1.3s trace expands it to a wide proportional solid bar")
    func focusingShortSpanExpandsToSolidProportionalBar() {
        let totalMilliseconds = 1_300.0
        let trackWidth = 160.0

        let focusedViewport = TraceTimeViewport.focused(
            offsetMilliseconds: 1_294,
            durationMilliseconds: 3,
            totalDurationMilliseconds: totalMilliseconds
        )
        #expect(focusedViewport.isZoomed == true)
        #expect(focusedViewport.visibleDurationMilliseconds <= 15.0)
        #expect(focusedViewport.startMilliseconds <= 1_294)
        #expect(focusedViewport.endMilliseconds >= 1_297)

        let shortGeometry = TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: 1_294,
            durationMilliseconds: 3,
            viewport: focusedViewport,
            trackWidthPoints: trackWidth
        )
        #expect(shortGeometry.visibility == .visible)
        #expect(shortGeometry.isSubPixelIndicator == false)
        #expect(shortGeometry.exactWidthPoints >= 35.0)
        #expect(abs(shortGeometry.renderedWidthPoints - shortGeometry.exactWidthPoints) < 0.001)

        // An early span (10..44ms) is clearly flagged as beforeViewport.
        let earlyGeometry = TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: 10,
            durationMilliseconds: 34,
            viewport: focusedViewport,
            trackWidthPoints: trackWidth
        )
        #expect(earlyGeometry.visibility == .beforeViewport)

        // Root span (0..1300ms) spans across the focused window with leading edge clamped.
        let rootGeometry = TraceWaterfallGeometry.barGeometry(
            offsetMilliseconds: 0,
            durationMilliseconds: 1_300,
            viewport: focusedViewport,
            trackWidthPoints: trackWidth
        )
        #expect(rootGeometry.visibility == .visible)
        #expect(rootGeometry.clampedLeadingEdge == true)
        #expect(abs(rootGeometry.renderedWidthPoints - trackWidth) < 0.001)
    }

    @Test("Panning clamps smoothly within trace bounds and preserves visible window width")
    func panningPreservesWindowWidthAndClampsBounds() {
        let zoomed = TraceTimeViewport.zoomed(
            factor: 10.0,
            aroundCenterMilliseconds: 500,
            totalDurationMilliseconds: 1_000
        )
        #expect(abs(zoomed.visibleDurationMilliseconds - 100.0) < 0.001)
        #expect(abs(zoomed.startMilliseconds - 450.0) < 0.001)
        #expect(abs(zoomed.endMilliseconds - 550.0) < 0.001)

        let pannedRight = zoomed.panned(byFraction: 0.5)
        #expect(abs(pannedRight.startMilliseconds - 500.0) < 0.001)
        #expect(abs(pannedRight.endMilliseconds - 600.0) < 0.001)

        let clampedStart = zoomed.panned(byFraction: -20.0)
        #expect(abs(clampedStart.startMilliseconds - 0.0) < 0.001)
        #expect(abs(clampedStart.endMilliseconds - 100.0) < 0.001)
        #expect(clampedStart.canPanBackward == false)
        #expect(clampedStart.canPanForward == true)

        let clampedEnd = zoomed.panned(byFraction: 20.0)
        #expect(abs(clampedEnd.startMilliseconds - 900.0) < 0.001)
        #expect(abs(clampedEnd.endMilliseconds - 1_000.0) < 0.001)
        #expect(clampedEnd.canPanBackward == true)
        #expect(clampedEnd.canPanForward == false)
    }

    @Test("Ruler ticks adapt labels cleanly across full, zoomed millisecond, and microsecond windows")
    func rulerTicksAdaptAcrossScales() {
        let fullViewport = TraceTimeViewport.full(totalDurationMilliseconds: 1_200)
        let fullTicks = TraceWaterfallGeometry.rulerTicks(for: fullViewport)
        #expect(fullTicks.count == 4)
        #expect(fullTicks.first?.label == "0")
        #expect(fullTicks.last?.label == "1.20s")

        let zoomedShortViewport = TraceTimeViewport(
            startMilliseconds: 1_288.0,
            endMilliseconds: 1_300.0,
            totalDurationMilliseconds: 1_300.0
        )
        let zoomedTicks = TraceWaterfallGeometry.rulerTicks(for: zoomedShortViewport)
        #expect(zoomedTicks.count == 4)
        #expect(zoomedTicks.first?.label == "1288.0ms")
        #expect(zoomedTicks.last?.label == "1300.0ms")

        let microViewport = TraceTimeViewport.full(totalDurationMilliseconds: 0.9)
        let microTicks = TraceWaterfallGeometry.rulerTicks(for: microViewport)
        #expect(microTicks.first?.label == "0")
        #expect(microTicks.last?.label == "900µs")
    }
}
