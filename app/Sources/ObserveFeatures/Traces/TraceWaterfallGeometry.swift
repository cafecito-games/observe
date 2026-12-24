// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Visibility state of a span bar relative to the active ``TraceTimeViewport``.
public enum TraceSpanVisibility: Sendable, Hashable {
    case visible
    case beforeViewport
    case afterViewport
}

/// Computed horizontal bar geometry for a single waterfall row on a track of `trackWidthPoints`.
public struct TraceSpanBarGeometry: Sendable, Hashable {
    public let visibility: TraceSpanVisibility
    /// Leading x-coordinate (in points) relative to the timeline track's leading edge.
    public let leadingPoints: Double
    /// True linear proportional width (in points) before any sub-pixel marker substitution.
    public let exactWidthPoints: Double
    /// Rendered visual width (in points): equals `exactWidthPoints` for solid bars or
    /// ``TraceWaterfallGeometry/subPixelMarkerWidthPoints`` when `isSubPixelIndicator == true`.
    public let renderedWidthPoints: Double
    /// `true` when the span is visible in the viewport but its true proportional width is below
    /// ``TraceWaterfallGeometry/minimumSolidBarWidthPoints``, so a distinct marker pin is drawn
    /// rather than silently clipping the span or misrepresenting its width as a wide solid bar.
    public let isSubPixelIndicator: Bool
    /// `true` when the span started prior to the active zoomed viewport's leading edge.
    public let clampedLeadingEdge: Bool
    /// `true` when the span ended beyond the active zoomed viewport's trailing edge.
    public let clampedTrailingEdge: Bool

    public init(
        visibility: TraceSpanVisibility,
        leadingPoints: Double,
        exactWidthPoints: Double,
        renderedWidthPoints: Double,
        isSubPixelIndicator: Bool,
        clampedLeadingEdge: Bool,
        clampedTrailingEdge: Bool
    ) {
        self.visibility = visibility
        self.leadingPoints = leadingPoints
        self.exactWidthPoints = exactWidthPoints
        self.renderedWidthPoints = renderedWidthPoints
        self.isSubPixelIndicator = isSubPixelIndicator
        self.clampedLeadingEdge = clampedLeadingEdge
        self.clampedTrailingEdge = clampedTrailingEdge
    }
}

/// Single labeled tick mark rendered across the waterfall's time ruler.
public struct TraceRulerTick: Sendable, Hashable, Identifiable {
    public let id: Int
    /// Normalized horizontal position in `0.0...1.0`.
    public let fraction: Double
    /// Time offset from trace start in milliseconds.
    public let milliseconds: Double
    /// Formatted ruler label adapted to the active viewport scale.
    public let label: String

    public init(id: Int, fraction: Double, milliseconds: Double, label: String) {
        self.id = id
        self.fraction = fraction
        self.milliseconds = milliseconds
        self.label = label
    }
}

/// Pure geometric calculations for span bars and adaptive time-ruler tick marks.
public enum TraceWaterfallGeometry: Sendable {
    /// Minimum exact linear bar width (in points) drawn as a solid proportional bar.
    /// Spans narrower than this render as an explicit sub-pixel pin marker rather than clipping.
    public static let minimumSolidBarWidthPoints: Double = 2.0

    /// Visual width (in points) of the distinct sub-pixel pin indicator centered on a short span's
    /// true start offset so it remains discoverable before zooming in.
    public static let subPixelMarkerWidthPoints: Double = 3.0

    /// Computes exact proportional bar position, width, visibility, and sub-pixel indicator status
    /// for a span inside `viewport` on a track of `trackWidthPoints`.
    public static func barGeometry(
        offsetMilliseconds: Double,
        durationMilliseconds: Double,
        viewport: TraceTimeViewport,
        trackWidthPoints: Double
    ) -> TraceSpanBarGeometry {
        guard trackWidthPoints.isFinite, trackWidthPoints > 0 else {
            return zeroTrackGeometry()
        }

        let visibleDuration = viewport.visibleDurationMilliseconds
        guard visibleDuration > 0 else {
            return zeroDurationTraceGeometry(trackWidthPoints: trackWidthPoints)
        }

        let spanStart = offsetMilliseconds.isFinite ? max(offsetMilliseconds, 0) : 0
        let spanDuration = durationMilliseconds.isFinite ? max(durationMilliseconds, 0) : 0
        let spanEnd = spanStart + spanDuration

        if spanEnd < viewport.startMilliseconds {
            return offscreenGeometry(visibility: .beforeViewport, leadingPoints: 0)
        }
        if spanStart > viewport.endMilliseconds {
            return offscreenGeometry(visibility: .afterViewport, leadingPoints: trackWidthPoints)
        }

        return visibleBarGeometry(
            spanStart: spanStart,
            spanEnd: spanEnd,
            viewport: viewport,
            trackWidthPoints: trackWidthPoints
        )
    }

    /// Generates evenly spaced, scale-adapted ruler tick marks across `viewport`.
    public static func rulerTicks(
        for viewport: TraceTimeViewport,
        tickCount: Int = 4,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> [TraceRulerTick] {
        let count = max(tickCount, 2)
        let visibleSpan = viewport.visibleDurationMilliseconds

        guard visibleSpan > 0 else {
            return [
                TraceRulerTick(id: 0, fraction: 0, milliseconds: 0, label: "0"),
                TraceRulerTick(id: 1, fraction: 1, milliseconds: 0, label: "0 ms"),
            ]
        }

        return (0..<count).map { index in
            let fraction = Double(index) / Double(count - 1)
            let milliseconds = viewport.startMilliseconds + visibleSpan * fraction
            let label = formatRulerTick(
                milliseconds,
                visibleSpanMilliseconds: visibleSpan,
                isLeadingTick: index == 0,
                locale: locale
            )
            return TraceRulerTick(
                id: index,
                fraction: fraction,
                milliseconds: milliseconds,
                label: label
            )
        }
    }

    /// Formats a ruler tick offset so labels remain unambiguous across microsecond, millisecond,
    /// and multi-second zoom windows.
    public static func formatRulerTick(
        _ milliseconds: Double,
        visibleSpanMilliseconds: Double,
        isLeadingTick: Bool = false,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard milliseconds.isFinite else {
            return "—"
        }
        let clamped = max(milliseconds, 0)
        if clamped < 1e-6 && isLeadingTick {
            return "0"
        }

        if visibleSpanMilliseconds < 2.0 && clamped < 10.0 {
            let microseconds = clamped * 1_000
            if microseconds >= 100 {
                return "\(Int(microseconds.rounded()))µs"
            }
            return String(format: "%.1fµs", locale: locale, microseconds)
        }

        if visibleSpanMilliseconds < 20.0 {
            return String(format: "%.1fms", locale: locale, clamped)
        }

        if clamped < 1_000 || visibleSpanMilliseconds < 500 {
            return "\(Int(clamped.rounded()))ms"
        }

        let seconds = clamped / 1_000.0
        if visibleSpanMilliseconds < 2_000 {
            return String(format: "%.2fs", locale: locale, seconds)
        }
        return String(format: "%.1fs", locale: locale, seconds)
    }

    // MARK: - Private Geometry Helpers

    private static func zeroTrackGeometry() -> TraceSpanBarGeometry {
        TraceSpanBarGeometry(
            visibility: .visible,
            leadingPoints: 0,
            exactWidthPoints: 0,
            renderedWidthPoints: 0,
            isSubPixelIndicator: false,
            clampedLeadingEdge: false,
            clampedTrailingEdge: false
        )
    }

    private static func zeroDurationTraceGeometry(trackWidthPoints: Double) -> TraceSpanBarGeometry {
        TraceSpanBarGeometry(
            visibility: .visible,
            leadingPoints: 0,
            exactWidthPoints: 0,
            renderedWidthPoints: min(subPixelMarkerWidthPoints, trackWidthPoints),
            isSubPixelIndicator: true,
            clampedLeadingEdge: false,
            clampedTrailingEdge: false
        )
    }

    private static func offscreenGeometry(
        visibility: TraceSpanVisibility,
        leadingPoints: Double
    ) -> TraceSpanBarGeometry {
        TraceSpanBarGeometry(
            visibility: visibility,
            leadingPoints: leadingPoints,
            exactWidthPoints: 0,
            renderedWidthPoints: 0,
            isSubPixelIndicator: false,
            clampedLeadingEdge: visibility == .beforeViewport,
            clampedTrailingEdge: visibility == .afterViewport
        )
    }

    private static func visibleBarGeometry(
        spanStart: Double,
        spanEnd: Double,
        viewport: TraceTimeViewport,
        trackWidthPoints: Double
    ) -> TraceSpanBarGeometry {
        let visibleDuration = viewport.visibleDurationMilliseconds
        let clampedLeading = spanStart < viewport.startMilliseconds
        let clampedTrailing = spanEnd > viewport.endMilliseconds
        let visibleStart = max(spanStart, viewport.startMilliseconds)
        let visibleEnd = min(spanEnd, viewport.endMilliseconds)

        let startFraction = (visibleStart - viewport.startMilliseconds) / visibleDuration
        let endFraction = (visibleEnd - viewport.startMilliseconds) / visibleDuration

        let exactLeading = min(max(startFraction * trackWidthPoints, 0), trackWidthPoints)
        let exactWidth = max((endFraction - startFraction) * trackWidthPoints, 0)

        if exactWidth < minimumSolidBarWidthPoints {
            let markerWidth = min(subPixelMarkerWidthPoints, trackWidthPoints)
            let center = exactLeading + exactWidth / 2.0
            let markerLeading = min(max(center - markerWidth / 2.0, 0), max(trackWidthPoints - markerWidth, 0))
            return TraceSpanBarGeometry(
                visibility: .visible,
                leadingPoints: markerLeading,
                exactWidthPoints: exactWidth,
                renderedWidthPoints: markerWidth,
                isSubPixelIndicator: true,
                clampedLeadingEdge: clampedLeading,
                clampedTrailingEdge: clampedTrailing
            )
        }

        return TraceSpanBarGeometry(
            visibility: .visible,
            leadingPoints: exactLeading,
            exactWidthPoints: exactWidth,
            renderedWidthPoints: min(exactWidth, max(trackWidthPoints - exactLeading, 0)),
            isSubPixelIndicator: false,
            clampedLeadingEdge: clampedLeading,
            clampedTrailingEdge: clampedTrailing
        )
    }
}
