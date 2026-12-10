// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Direction of change between the active window and the immediately preceding equal-duration window.
public enum StatDeltaDirection: String, Sendable, Hashable {
    case up
    case down
    case unchanged

    public var systemImage: String {
        switch self {
        case .up:
            return "arrow.up.right"
        case .down:
            return "arrow.down.right"
        case .unchanged:
            return "minus"
        }
    }

    public var accessibilityWord: String {
        switch self {
        case .up:
            return "up"
        case .down:
            return "down"
        case .unchanged:
            return "unchanged"
        }
    }
}

/// Truthful comparison state for `stat` widgets configured with `compare: previous_window`.
public enum StatComparisonPresentation: Sendable, Equatable {
    case delta(StatComparisonDelta)
    case unavailable(label: String)
}

/// Signed absolute and percentage delta computed when both active and previous windows have finite values.
public struct StatComparisonDelta: Sendable, Equatable {
    public let currentValue: Double
    public let previousValue: Double
    public let absoluteDelta: Double
    public let percentDelta: Double?
    public let formattedAbsoluteDelta: String
    public let formattedPercentDelta: String?
    public let direction: StatDeltaDirection
    public let isZeroBaseline: Bool

    public var displayText: String {
        if let formattedPercentDelta {
            return "\(formattedAbsoluteDelta) (\(formattedPercentDelta))"
        }
        if isZeroBaseline {
            return "\(formattedAbsoluteDelta) (from 0)"
        }
        return formattedAbsoluteDelta
    }

    public var accessibilityDescription: String {
        if let formattedPercentDelta {
            return "\(direction.accessibilityWord) \(formattedAbsoluteDelta), \(formattedPercentDelta) vs prior window"
        }
        if isZeroBaseline {
            return "\(direction.accessibilityWord) \(formattedAbsoluteDelta) from zero baseline"
        }
        return "\(direction.accessibilityWord) \(formattedAbsoluteDelta) vs prior window"
    }

    public static func make(
        current: Double,
        previous: Double,
        unit: String?,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> StatComparisonDelta {
        let diff = current - previous
        let epsilon = 1e-12
        let direction: StatDeltaDirection = abs(diff) <= epsilon ? .unchanged : (diff > 0 ? .up : .down)
        let formattedAbsolute = MetricWidgetDataExtractor.formatSignedMetricValue(diff, unit: unit, locale: locale)
        let isZeroBaseline = abs(previous) <= epsilon
        let percent = computePercent(
            current: current,
            previous: previous,
            diff: diff,
            isZeroBaseline: isZeroBaseline,
            locale: locale
        )

        return StatComparisonDelta(
            currentValue: current,
            previousValue: previous,
            absoluteDelta: diff,
            percentDelta: percent.value,
            formattedAbsoluteDelta: formattedAbsolute,
            formattedPercentDelta: percent.formatted,
            direction: direction,
            isZeroBaseline: isZeroBaseline
        )
    }

    private static func computePercent(
        current: Double,
        previous: Double,
        diff: Double,
        isZeroBaseline: Bool,
        locale: Locale
    ) -> (value: Double?, formatted: String?) {
        if isZeroBaseline {
            return abs(current) <= 1e-12 ? (0, "0%") : (nil, nil)
        }
        let computed = (diff / abs(previous)) * 100.0
        guard computed.isFinite else {
            return (nil, nil)
        }
        return (computed, MetricWidgetDataExtractor.formatSignedPercentage(computed, locale: locale))
    }
}

/// Pure, snapshot-testable presentation model for a loaded `stat` dashboard widget.
public struct StatWidgetPresentation: Sendable, Equatable {
    public let value: Double
    public let formattedValue: String
    public let aggregation: MetricAggregation
    public let unit: ObserveChartUnit
    public let severity: ObserveSeverity
    public let comparison: StatComparisonPresentation?
    public let sparklineSegments: [ObserveChartLineSegment]
    public let sparklineTimeDomain: ClosedRange<Date>?
    public let subtitle: String
    public let accessibilitySummary: String

    public var hasSparkline: Bool {
        !sparklineSegments.isEmpty
    }
}
