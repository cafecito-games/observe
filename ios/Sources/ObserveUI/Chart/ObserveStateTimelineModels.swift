// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Semantic tones used to render mapped discrete states on an ``ObserveStateTimelineChart``.
public enum ObserveStateTimelineTone: String, Sendable, Hashable, CaseIterable {
    case healthy
    case warning
    case critical
    case info
    case neutral

    /// Primary fill color adapting to light and dark appearance.
    public var fillColor: Color {
        switch self {
        case .healthy:
            return ObserveColors.severityHealthy
        case .warning:
            return ObserveColors.severityWarning
        case .critical:
            return ObserveColors.severityCritical
        case .info:
            return ObserveColors.accent
        case .neutral:
            return ObserveColors.severityNeutral
        }
    }

    /// Tinted surface fill used in badges and selection readouts.
    public var surfaceColor: Color {
        switch self {
        case .healthy:
            return ObserveColors.severityHealthySurface
        case .warning:
            return ObserveColors.severityWarningSurface
        case .critical:
            return ObserveColors.severityCriticalSurface
        case .info:
            return ObserveColors.accentSurface
        case .neutral:
            return ObserveColors.surfaceElevated
        }
    }

    /// Border color paired with ``surfaceColor``.
    public var borderColor: Color {
        switch self {
        case .healthy:
            return ObserveColors.severityHealthyBorder
        case .warning:
            return ObserveColors.severityWarningBorder
        case .critical:
            return ObserveColors.severityCriticalBorder
        case .info:
            return ObserveColors.accentBorder
        case .neutral:
            return ObserveColors.borderDefault
        }
    }

    /// High-contrast foreground color for glyphs drawn on top of ``fillColor``.
    public var indicatorColor: Color {
        ObserveColors.textOnAccent
    }

    /// Non-color visual glyph ensuring grayscale and color-blind distinction across tones.
    public var indicatorGlyph: String {
        switch self {
        case .healthy:
            return "✓"
        case .warning:
            return "▲"
        case .critical:
            return "✕"
        case .info:
            return "◆"
        case .neutral:
            return "•"
        }
    }

    /// Spoken tone description for VoiceOver.
    public var accessibilityLabel: String {
        rawValue
    }
}

/// Pure rule mapping either an exact numeric code or a half-open `[min, max)` threshold band
/// to a labeled, semantically toned state.
public struct ObserveStateTimelineMappingRule: Sendable, Hashable {
    public let label: String
    public let tone: ObserveStateTimelineTone
    public let value: Double?
    public let min: Double?
    public let max: Double?

    public init(
        label: String,
        tone: ObserveStateTimelineTone,
        value: Double? = nil,
        min: Double? = nil,
        max: Double? = nil
    ) {
        self.label = label
        self.tone = tone
        self.value = value
        self.min = min
        self.max = max
    }

    /// Returns `true` when finite `candidate` (with `-0.0` normalized to `0.0`) matches this rule.
    public func matches(_ candidate: Double) -> Bool {
        guard candidate.isFinite else {
            return false
        }
        let normalized = ObserveStateTimelineGeometry.normalizeZero(candidate)
        if let exact = value {
            return exact.isFinite && normalized == ObserveStateTimelineGeometry.normalizeZero(exact)
        }
        guard min != nil || max != nil else {
            return false
        }
        if let minBound = min {
            guard minBound.isFinite, normalized >= ObserveStateTimelineGeometry.normalizeZero(minBound) else {
                return false
            }
        }
        if let maxBound = max {
            guard maxBound.isFinite, normalized < ObserveStateTimelineGeometry.normalizeZero(maxBound) else {
                return false
            }
        }
        return true
    }
}

/// Semantic classification of a contiguous interval on a state timeline row.
public enum ObserveStateTimelineStateKind: Sendable, Hashable {
    case mapped(mappingIndex: Int, label: String, tone: ObserveStateTimelineTone)
    case unknown(rawValue: Double)
    case gap

    /// Human-readable label shown in selection readouts, legends, and accessibility labels.
    public var displayLabel: String {
        switch self {
        case .mapped(_, let label, _):
            return label
        case .unknown(let rawValue):
            return "Unknown (\(ObserveStateTimelineGeometry.formatRawNumber(rawValue)))"
        case .gap:
            return "No data"
        }
    }

    /// Short non-color glyph distinguishing mapped tones, unknown codes, and missing data gaps.
    public var indicatorGlyph: String {
        switch self {
        case .mapped(_, _, let tone):
            return tone.indicatorGlyph
        case .unknown:
            return "?"
        case .gap:
            return "—"
        }
    }

    /// Concise category tag for accessibility speech.
    public var accessibilityCategory: String {
        switch self {
        case .mapped(_, let label, let tone):
            return "\(label) (\(tone.accessibilityLabel))"
        case .unknown(let rawValue):
            return "Unknown state code \(ObserveStateTimelineGeometry.formatRawNumber(rawValue))"
        case .gap:
            return "No data"
        }
    }
}

/// Single timestamped sample fed into ``ObserveStateTimelineGeometry``.
///
/// A `nil` value represents an explicit missing-data gap (for example, a formula divide-by-zero bucket).
/// A non-finite `Double` (`NaN`, `±Inf`) fails closed.
public struct ObserveStateTimelineSample: Sendable, Hashable {
    public let timestamp: Date
    public let value: Double?

    public init(timestamp: Date, value: Double?) {
        self.timestamp = timestamp
        self.value = value
    }
}

/// Contiguous clipped interval in one series row of an ``ObserveStateTimelineModel``.
public struct ObserveStateTimelineInterval: Sendable, Hashable, Identifiable {
    public let id: String
    public let rowIndex: Int
    public let rowLabel: String
    public let start: Date
    public let end: Date
    public let stateKind: ObserveStateTimelineStateKind
    public let sampleCount: Int
    public let minSampleValue: Double?
    public let maxSampleValue: Double?
    public let formattedObservedValue: String?

    public var duration: TimeInterval {
        max(0, end.timeIntervalSince(start))
    }

    public init(
        id: String,
        rowIndex: Int,
        rowLabel: String,
        start: Date,
        end: Date,
        stateKind: ObserveStateTimelineStateKind,
        sampleCount: Int,
        minSampleValue: Double?,
        maxSampleValue: Double?,
        formattedObservedValue: String?
    ) {
        self.id = id
        self.rowIndex = rowIndex
        self.rowLabel = rowLabel
        self.start = start
        self.end = end
        self.stateKind = stateKind
        self.sampleCount = sampleCount
        self.minSampleValue = minSampleValue
        self.maxSampleValue = maxSampleValue
        self.formattedObservedValue = formattedObservedValue
    }

    /// Spoken VoiceOver description reporting series label, state, exact clipped bounds,
    /// exact duration, and observed value(s) when non-gap.
    public func accessibilityLabel(
        in timeDomain: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let startText = ObserveStateTimelineGeometry.formatBoundaryTimestamp(
            start,
            in: timeDomain,
            timeZone: timeZone,
            locale: locale
        )
        let endText = ObserveStateTimelineGeometry.formatBoundaryTimestamp(
            end,
            in: timeDomain,
            timeZone: timeZone,
            locale: locale
        )
        let durationText = ObserveStateTimelineGeometry.formatDuration(duration)
        var parts = [
            rowLabel,
            stateKind.accessibilityCategory,
            "from \(startText) to \(endText)",
            "duration \(durationText)",
        ]
        if let observed = formattedObservedValue, !observed.isEmpty {
            parts.append("value \(observed)")
        }
        return parts.joined(separator: ", ")
    }
}

/// One horizontal timeline track (for one service or grouped series).
public struct ObserveStateTimelineRow: Sendable, Hashable, Identifiable {
    public let id: String
    public let rowIndex: Int
    public let label: String
    public let intervals: [ObserveStateTimelineInterval]

    public init(
        rowIndex: Int,
        label: String,
        intervals: [ObserveStateTimelineInterval]
    ) {
        self.id = "\(rowIndex):\(label)"
        self.rowIndex = rowIndex
        self.label = label
        self.intervals = intervals
    }
}

/// Single legend item for mapped states, unmapped unknown codes, or missing-data gaps.
public struct ObserveStateTimelineLegendItem: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let stateKind: ObserveStateTimelineStateKind

    public init(id: String, label: String, stateKind: ObserveStateTimelineStateKind) {
        self.id = id
        self.label = label
        self.stateKind = stateKind
    }
}

/// Pure, bounded state-timeline model consumed by ``ObserveStateTimelineChart``.
public struct ObserveStateTimelineModel: Sendable, Hashable {
    public static let defaultMaxRows = 64
    public static let defaultMaxIntervals = 5_000

    public let rows: [ObserveStateTimelineRow]
    public let legendItems: [ObserveStateTimelineLegendItem]
    public let timeDomain: ClosedRange<Date>
    public let step: TimeInterval
    public let totalRowCount: Int
    public let totalIntervalCount: Int
    public let wasTruncated: Bool
    public let truncationNotice: String?
    public let unitLabel: String?

    public var renderedIntervalCount: Int {
        rows.reduce(0) { $0 + $1.intervals.count }
    }

    public init(
        rows: [ObserveStateTimelineRow],
        legendItems: [ObserveStateTimelineLegendItem],
        timeDomain: ClosedRange<Date>,
        step: TimeInterval,
        totalRowCount: Int,
        totalIntervalCount: Int,
        wasTruncated: Bool,
        truncationNotice: String?,
        unitLabel: String? = nil
    ) {
        self.rows = rows
        self.legendItems = legendItems
        self.timeDomain = timeDomain
        self.step = step
        self.totalRowCount = totalRowCount
        self.totalIntervalCount = totalIntervalCount
        self.wasTruncated = wasTruncated
        self.truncationNotice = truncationNotice
        self.unitLabel = unitLabel
    }
}

/// Pure testable projection of the interactive selection readout displayed when an operator taps an interval.
public struct ObserveStateTimelineSelectionReadout: Sendable, Equatable {
    public let rowLabel: String
    public let stateLabel: String
    public let stateKind: ObserveStateTimelineStateKind
    public let startText: String
    public let endText: String
    public let durationText: String
    public let observedValueText: String?

    public static func make(
        for interval: ObserveStateTimelineInterval,
        in timeDomain: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveStateTimelineSelectionReadout {
        ObserveStateTimelineSelectionReadout(
            rowLabel: interval.rowLabel,
            stateLabel: interval.stateKind.displayLabel,
            stateKind: interval.stateKind,
            startText: ObserveStateTimelineGeometry.formatBoundaryTimestamp(
                interval.start,
                in: timeDomain,
                timeZone: timeZone,
                locale: locale
            ),
            endText: ObserveStateTimelineGeometry.formatBoundaryTimestamp(
                interval.end,
                in: timeDomain,
                timeZone: timeZone,
                locale: locale
            ),
            durationText: ObserveStateTimelineGeometry.formatDuration(interval.duration),
            observedValueText: interval.formattedObservedValue
        )
    }
}
