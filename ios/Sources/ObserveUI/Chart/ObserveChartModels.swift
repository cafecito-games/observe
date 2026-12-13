// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// A single timestamped numeric sample plotted on an `ObserveChart`.
public struct ObserveChartPoint: Sendable, Hashable {
    public let timestamp: Date
    public let value: Double
    /// Original unshifted historical timestamp when this sample belongs to a shifted baseline overlay.
    public let originalTimestamp: Date?

    public init(timestamp: Date, value: Double, originalTimestamp: Date? = nil) {
        self.timestamp = timestamp
        self.value = value
        self.originalTimestamp = originalTimestamp
    }
}

/// Distinct line dash patterns paired with series colors so multi-series charts stay readable without color.
public enum ObserveChartStrokePattern: String, Sendable, CaseIterable, Hashable {
    case solid
    case dashed
    case dotted
    case dashDot
    case denseDash
    case longDashDoubleDot

    /// Dash lengths passed to `StrokeStyle(dash:)`.
    public var dashLengths: [CGFloat] {
        switch self {
        case .solid:
            return []
        case .dashed:
            return [6, 4]
        case .dotted:
            return [2, 4]
        case .dashDot:
            return [8, 3, 2, 3]
        case .denseDash:
            return [4, 2]
        case .longDashDoubleDot:
            return [10, 3, 2, 3, 2, 3]
        }
    }

    /// Creates a SwiftUI `StrokeStyle` for this pattern at the requested line width.
    public func strokeStyle(lineWidth: CGFloat = 2.0) -> StrokeStyle {
        StrokeStyle(
            lineWidth: lineWidth,
            lineCap: .round,
            lineJoin: .round,
            dash: dashLengths
        )
    }

    /// Spoken description of the stroke pattern for VoiceOver users.
    public var accessibilityDescription: String {
        switch self {
        case .solid:
            return "solid line"
        case .dashed:
            return "dashed line"
        case .dotted:
            return "dotted line"
        case .dashDot:
            return "dash-dot line"
        case .denseDash:
            return "short dashed line"
        case .longDashDoubleDot:
            return "long dash double-dot line"
        }
    }

    /// Returns a deterministic stroke pattern for a series index, cycling through all patterns.
    public static func pattern(at index: Int) -> ObserveChartStrokePattern {
        let patterns = Self.allCases
        let safeIndex = ((index % patterns.count) + patterns.count) % patterns.count
        return patterns[safeIndex]
    }
}

/// Optional delta badge displayed alongside a series in a detailed chart legend.
public struct ObserveChartDelta: Sendable, Hashable {
    public let label: String
    public let severity: ObserveSeverity

    public init(label: String, severity: ObserveSeverity = .neutral) {
        self.label = label
        self.severity = severity
    }

    /// Formats a signed percentage delta (for example, `"+191%"`, `"−1%"`, `"0%"`).
    public static func percentage(
        _ percent: Double,
        severity: ObserveSeverity = .neutral,
        fractionDigits: Int = 0
    ) -> ObserveChartDelta {
        let rounded = percent.rounded()
        if abs(percent) < 0.0001 {
            return ObserveChartDelta(label: "0%", severity: severity)
        }
        let sign = percent > 0 ? "+" : "−"
        let magnitude = abs(percent)
        let formatted: String
        if fractionDigits == 0 || abs(magnitude - rounded.magnitude) < 0.0001 {
            formatted = String(format: "%.0f", magnitude)
        } else {
            formatted = String(format: "%.\(fractionDigits)f", magnitude)
        }
        return ObserveChartDelta(label: "\(sign)\(formatted)%", severity: severity)
    }
}

/// A named time-series plotted as a line (with optional area fill and terminal emphasis marker).
public struct ObserveChartSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let points: [ObserveChartPoint]
    public let color: Color?
    public let strokePattern: ObserveChartStrokePattern?
    public let showAreaFill: Bool
    public let showTerminalPoint: Bool
    public let summaryValue: Double?
    public let delta: ObserveChartDelta?

    public init(
        id: String? = nil,
        name: String,
        points: [ObserveChartPoint],
        color: Color? = nil,
        strokePattern: ObserveChartStrokePattern? = nil,
        showAreaFill: Bool = false,
        showTerminalPoint: Bool = false,
        summaryValue: Double? = nil,
        delta: ObserveChartDelta? = nil
    ) {
        self.id = id ?? name
        self.name = name
        self.points = points
        self.color = color
        self.strokePattern = strokePattern
        self.showAreaFill = showAreaFill
        self.showTerminalPoint = showTerminalPoint
        self.summaryValue = summaryValue
        self.delta = delta
    }

    /// The explicit `summaryValue` when set, otherwise the latest sample's value.
    public var resolvedSummaryValue: Double? {
        summaryValue ?? points.sorted(by: { $0.timestamp < $1.timestamp }).last?.value
    }
}

/// Indicates which side of a threshold line constitutes a breach.
public enum ObserveChartThresholdDirection: String, Sendable, Hashable {
    /// Values strictly greater than the threshold breach (for example, latency above 800 ms).
    case above
    /// Values strictly less than the threshold breach (for example, crash-free rate below 99.5%).
    case below
}

/// Horizontal threshold rule with a visually distinguished breaching region.
public struct ObserveChartThreshold: Sendable, Hashable {
    public let value: Double
    public let direction: ObserveChartThresholdDirection
    public let label: String?
    public let severity: ObserveSeverity

    public init(
        value: Double,
        direction: ObserveChartThresholdDirection = .above,
        label: String? = nil,
        severity: ObserveSeverity = .critical
    ) {
        self.value = value
        self.direction = direction
        self.label = label
        self.severity = severity
    }

    /// Creates a threshold breached when values rise above `value`.
    public static func above(
        _ value: Double,
        label: String? = nil,
        severity: ObserveSeverity = .critical
    ) -> ObserveChartThreshold {
        ObserveChartThreshold(value: value, direction: .above, label: label, severity: severity)
    }

    /// Creates a threshold breached when values fall below `value`.
    public static func below(
        _ value: Double,
        label: String? = nil,
        severity: ObserveSeverity = .critical
    ) -> ObserveChartThreshold {
        ObserveChartThreshold(value: value, direction: .below, label: label, severity: severity)
    }

    /// Returns `true` when `sampleValue` lies inside the breaching region.
    public func isBreaching(_ sampleValue: Double) -> Bool {
        switch direction {
        case .above:
            return sampleValue > value
        case .below:
            return sampleValue < value
        }
    }
}

/// Visual tone for an individual histogram bar bucket.
public enum ObserveChartBarTone: Sendable, Hashable {
    case neutral
    case accent
    case severity(ObserveSeverity)
    case custom(Color)

    /// Resolved SwiftUI `Color` for the bar fill.
    public var color: Color {
        switch self {
        case .neutral:
            return .observeChartNeutralBar
        case .accent:
            return .observeAccent
        case .severity(let severity):
            return severity.color
        case .custom(let color):
            return color
        }
    }

    /// Human-readable description appended to accessibility labels when highlighted.
    public var accessibilityTag: String? {
        switch self {
        case .neutral, .accent, .custom:
            return nil
        case .severity(let severity):
            return severity == .neutral ? nil : severity.accessibilityLabel.lowercased()
        }
    }
}

/// A single bar in an event-rate or log-volume histogram.
public struct ObserveChartHistogramBucket: Sendable, Hashable, Identifiable {
    public let id: String
    public let start: Date
    public let end: Date?
    public let value: Double
    public let tone: ObserveChartBarTone
    public let label: String?

    public init(
        id: String? = nil,
        start: Date,
        end: Date? = nil,
        value: Double,
        tone: ObserveChartBarTone = .neutral,
        label: String? = nil
    ) {
        self.id = id ?? String(start.timeIntervalSinceReferenceDate)
        self.start = start
        self.end = end
        self.value = value
        self.tone = tone
        self.label = label
    }
}

/// Unit of measurement used for Y-axis tick formatting, legend values, and accessibility descriptions.
public enum ObserveChartUnit: Sendable, Hashable {
    case count
    case milliseconds
    case seconds
    case percent
    case bytes
    case perSecond
    case perMinute
    case custom(String)

    /// Short display suffix for non-scaled units.
    public var unitLabel: String {
        switch self {
        case .count:
            return ""
        case .milliseconds:
            return "ms"
        case .seconds:
            return "s"
        case .percent:
            return "%"
        case .bytes:
            return "B"
        case .perSecond:
            return "/s"
        case .perMinute:
            return "/min"
        case .custom(let suffix):
            return suffix
        }
    }
}

/// Controls how `ObserveChart` chooses the lower bound of its Y-axis domain.
public enum ObserveChartYBaseline: Sendable, Hashable {
    /// Includes zero when data approaches zero, otherwise fits tightly around the active range.
    case automatic
    /// Anchors non-negative data at zero.
    case zero
    /// Fits the data and threshold range tightly with vertical padding.
    case dataRange
}

/// Legend layout displayed beneath multi-series charts.
public enum ObserveChartLegendStyle: Sendable, Hashable {
    /// No legend is shown.
    case hidden
    /// Horizontal compact chips showing each series' line pattern and name.
    case compact
    /// Vertical rows showing each series' line pattern, name, formatted summary value, and optional delta.
    case detailed
}
