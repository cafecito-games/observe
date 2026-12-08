// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Active horizontal time window rendered across the trace waterfall track.
///
/// ## Short-Span Visibility & Zoom Design Decision
///
/// On an iPhone screen the timeline track is ~150–170 pt wide. A 3 ms span inside a 1,300 ms trace
/// has a true linear width of `160 * (3 / 1300) ≈ 0.37 pt`, which is sub-pixel and would vanish if
/// drawn naively. Three alternatives were evaluated:
///
/// 1. **Pure minimum bar width clamping (rejected as sole treatment):** Inflating a 0.37 pt bar into
///    a solid 6 pt bar makes a 3 ms span look like ~50 ms, visually distorting latency bottlenecks.
/// 2. **Logarithmic time scale (rejected):** Breaks linear start-offset alignment across parent and
///    sibling spans, making sequential versus parallel execution and critical-path gaps misleading
///    during an incident.
/// 3. **Linear time scale + interactive region zoom + explicit sub-pixel indicator (chosen):**
///    - The timeline always uses an **honest linear scale** over ``TraceTimeViewport``
///      (`[startMilliseconds, endMilliseconds]`), preserving exact offset and duration proportionality.
///    - When a span's exact proportional width falls below ``TraceWaterfallGeometry/minimumSolidBarWidthPoints``
///      (`2.0 pt`) while intersecting the visible viewport, ``TraceWaterfallGeometry`` flags
///      `isSubPixelIndicator = true` and emits a distinct `3.0 pt` marker pin centered on the span's
///      true start offset instead of silently clipping it or pretending it is a wider solid bar.
///    - Every row remains a full-width tap target; tapping a short span and choosing **Focus**
///      (``focused(on:totalDurationMilliseconds:)``) or a zoom preset (`2×`, `5×`, `10×`, `25×`, or
///      dynamic zoom-in) narrows the linear viewport around that span so a 3 ms span in a 1.3 s trace
///      expands cleanly to a full, proportional solid bar while preserving horizontal pan.
public struct TraceTimeViewport: Sendable, Hashable {
    /// Minimum visible time window (in milliseconds) to prevent division by zero on sub-millisecond spans.
    public static let minimumWindowMilliseconds: Double = 0.05

    /// Maximum zoom multiplier allowed for interactive zoom-in steps.
    public static let maximumZoomFactor: Double = 500.0

    public let startMilliseconds: Double
    public let endMilliseconds: Double
    public let totalDurationMilliseconds: Double

    /// Width of the currently visible time slice in milliseconds.
    public var visibleDurationMilliseconds: Double {
        max(endMilliseconds - startMilliseconds, 0)
    }

    /// Active linear magnification relative to the full trace duration (`>= 1.0`).
    public var zoomFactor: Double {
        guard totalDurationMilliseconds > 0, visibleDurationMilliseconds > 0 else {
            return 1.0
        }
        return max(totalDurationMilliseconds / visibleDurationMilliseconds, 1.0)
    }

    /// `true` when zoomed into a sub-window narrower than the full trace duration.
    public var isZoomed: Bool {
        zoomFactor > 1.01
    }

    /// `true` when the viewport can pan earlier toward `0 ms`.
    public var canPanBackward: Bool {
        startMilliseconds > 1e-6
    }

    /// `true` when the viewport can pan later toward `totalDurationMilliseconds`.
    public var canPanForward: Bool {
        endMilliseconds < totalDurationMilliseconds - 1e-6
    }

    public init(
        startMilliseconds: Double,
        endMilliseconds: Double,
        totalDurationMilliseconds: Double
    ) {
        let clampedTotal = totalDurationMilliseconds.isFinite ? max(totalDurationMilliseconds, 0) : 0
        guard clampedTotal > 0 else {
            self.startMilliseconds = 0
            self.endMilliseconds = 0
            self.totalDurationMilliseconds = 0
            return
        }

        let clampedStart = startMilliseconds.isFinite ? min(max(startMilliseconds, 0), clampedTotal) : 0
        let clampedEnd = endMilliseconds.isFinite ? min(max(endMilliseconds, clampedStart), clampedTotal) : clampedTotal
        self.startMilliseconds = clampedStart
        self.endMilliseconds = clampedEnd
        self.totalDurationMilliseconds = clampedTotal
    }

    /// Unzoomed `1×` viewport covering the entire trace (`0...totalDurationMilliseconds`).
    public static func full(totalDurationMilliseconds: Double) -> TraceTimeViewport {
        TraceTimeViewport(
            startMilliseconds: 0,
            endMilliseconds: max(totalDurationMilliseconds, 0),
            totalDurationMilliseconds: max(totalDurationMilliseconds, 0)
        )
    }

    /// Returns a viewport zoomed to `factor` (`>= 1.0`) centered on `centerMilliseconds`,
    /// clamped smoothly to `[0, totalDurationMilliseconds]`.
    public static func zoomed(
        factor: Double,
        aroundCenterMilliseconds centerMilliseconds: Double,
        totalDurationMilliseconds: Double
    ) -> TraceTimeViewport {
        let clampedTotal = totalDurationMilliseconds.isFinite ? max(totalDurationMilliseconds, 0) : 0
        guard clampedTotal > 0 else {
            return .full(totalDurationMilliseconds: 0)
        }
        let clampedFactor = factor.isFinite ? min(max(factor, 1.0), maximumZoomFactor) : 1.0
        if clampedFactor <= 1.0001 {
            return .full(totalDurationMilliseconds: clampedTotal)
        }

        let minWindow = min(clampedTotal, max(minimumWindowMilliseconds, clampedTotal / maximumZoomFactor))
        let targetWindow = max(clampedTotal / clampedFactor, minWindow)
        return centeredViewport(
            centerMilliseconds: centerMilliseconds,
            windowMilliseconds: targetWindow,
            totalDurationMilliseconds: clampedTotal
        )
    }

    /// Zooms the viewport directly onto a target span with surrounding context so even a 3 ms span
    /// inside a 1.3 s trace becomes wide, proportional, and comfortably inspectable.
    public static func focused(
        on row: TraceWaterfallRow,
        totalDurationMilliseconds: Double
    ) -> TraceTimeViewport {
        focused(
            offsetMilliseconds: row.offsetMilliseconds,
            durationMilliseconds: row.durationMilliseconds,
            totalDurationMilliseconds: totalDurationMilliseconds
        )
    }

    /// Zooms the viewport directly onto a `[offsetMilliseconds, offsetMilliseconds + durationMilliseconds]`
    /// interval with surrounding context (framing the target span at ~25% of the visible track).
    public static func focused(
        offsetMilliseconds: Double,
        durationMilliseconds: Double,
        totalDurationMilliseconds: Double
    ) -> TraceTimeViewport {
        let clampedTotal = totalDurationMilliseconds.isFinite ? max(totalDurationMilliseconds, 0) : 0
        guard clampedTotal > 0 else {
            return .full(totalDurationMilliseconds: 0)
        }

        let spanDuration = max(durationMilliseconds.isFinite ? durationMilliseconds : 0, 0)
        let spanStart = min(max(offsetMilliseconds.isFinite ? offsetMilliseconds : 0, 0), clampedTotal)
        let spanCenter = min(spanStart + spanDuration / 2.0, clampedTotal)

        let desiredWindow: Double
        if spanDuration > 0 {
            desiredWindow = max(spanDuration * 4.0, minimumWindowMilliseconds)
        } else {
            desiredWindow = max(clampedTotal * 0.02, minimumWindowMilliseconds)
        }

        if desiredWindow >= clampedTotal {
            return .full(totalDurationMilliseconds: clampedTotal)
        }

        let minWindow = min(clampedTotal, max(minimumWindowMilliseconds, clampedTotal / maximumZoomFactor))
        let effectiveWindow = min(clampedTotal, max(desiredWindow, minWindow))
        return centeredViewport(
            centerMilliseconds: spanCenter,
            windowMilliseconds: effectiveWindow,
            totalDurationMilliseconds: clampedTotal
        )
    }

    /// Pans the viewport by a signed fraction of the current visible window width
    /// (for example, `-0.25` pans left by 25%, `+0.25` pans right by 25%).
    public func panned(byFraction fraction: Double) -> TraceTimeViewport {
        guard fraction.isFinite, isZoomed else {
            return self
        }
        return panned(byDeltaMilliseconds: visibleDurationMilliseconds * fraction)
    }

    /// Pans the viewport by a signed delta in milliseconds, preserving exact visible window width.
    public func panned(byDeltaMilliseconds deltaMilliseconds: Double) -> TraceTimeViewport {
        guard deltaMilliseconds.isFinite, totalDurationMilliseconds > 0 else {
            return self
        }
        let window = visibleDurationMilliseconds
        let maxStart = max(totalDurationMilliseconds - window, 0)
        let newStart = min(max(startMilliseconds + deltaMilliseconds, 0), maxStart)
        return TraceTimeViewport(
            startMilliseconds: newStart,
            endMilliseconds: min(newStart + window, totalDurationMilliseconds),
            totalDurationMilliseconds: totalDurationMilliseconds
        )
    }

    private static func centeredViewport(
        centerMilliseconds: Double,
        windowMilliseconds: Double,
        totalDurationMilliseconds: Double
    ) -> TraceTimeViewport {
        let clampedCenter = min(max(centerMilliseconds, 0), totalDurationMilliseconds)
        let halfWindow = windowMilliseconds / 2.0
        var start = clampedCenter - halfWindow
        var end = clampedCenter + halfWindow

        if start < 0 {
            end = min(totalDurationMilliseconds, end - start)
            start = 0
        }
        if end > totalDurationMilliseconds {
            start = max(0, start - (end - totalDurationMilliseconds))
            end = totalDurationMilliseconds
        }

        return TraceTimeViewport(
            startMilliseconds: start,
            endMilliseconds: end,
            totalDurationMilliseconds: totalDurationMilliseconds
        )
    }
}

/// Quick zoom presets surfaced in the waterfall toolbar.
public enum TraceZoomPreset: String, Sendable, CaseIterable, Identifiable {
    case fit
    case x2
    case x5
    case x10
    case x25

    public var id: String {
        rawValue
    }

    public var factor: Double {
        switch self {
        case .fit:
            return 1.0
        case .x2:
            return 2.0
        case .x5:
            return 5.0
        case .x10:
            return 10.0
        case .x25:
            return 25.0
        }
    }

    public var label: String {
        switch self {
        case .fit:
            return "Fit"
        case .x2:
            return "2×"
        case .x5:
            return "5×"
        case .x10:
            return "10×"
        case .x25:
            return "25×"
        }
    }
}
