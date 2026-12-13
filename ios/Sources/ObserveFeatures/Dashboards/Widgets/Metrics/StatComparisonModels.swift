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

/// Semantic favorability of a stat comparison delta, independent of `colour_by` threshold severity.
public enum StatDeltaFavorability: String, Sendable, Hashable {
    case favorable
    case unfavorable
    case neutral

    public static func resolve(
        direction: StatDeltaDirection,
        polarity: DashboardTrendPolarity?
    ) -> StatDeltaFavorability {
        guard let polarity else {
            return .neutral
        }
        switch (direction, polarity) {
        case (.unchanged, _):
            return .neutral
        case (.up, .higherIsBetter), (.down, .lowerIsBetter):
            return .favorable
        case (.down, .higherIsBetter), (.up, .lowerIsBetter):
            return .unfavorable
        }
    }

    public var accessibilitySuffix: String? {
        switch self {
        case .favorable:
            return "favorable"
        case .unfavorable:
            return "unfavorable"
        case .neutral:
            return nil
        }
    }
}

/// Pure, snapshot-testable target progress presentation for `stat` widgets with a positive `target`.
public struct StatTargetProgressPresentation: Sendable, Equatable {
    public let currentValue: Double
    public let targetValue: Double
    public let ratio: Double
    public let percent: Double
    public let fillFraction: Double
    public let isAtTarget: Bool
    public let isAboveTarget: Bool
    public let isBelowZero: Bool
    public let formattedTarget: String
    public let formattedPercent: String
    public let displayLabel: String
    public let accessibilityDescription: String

    public init(
        currentValue: Double,
        targetValue: Double,
        ratio: Double,
        percent: Double,
        fillFraction: Double,
        isAtTarget: Bool,
        isAboveTarget: Bool,
        isBelowZero: Bool,
        formattedTarget: String,
        formattedPercent: String,
        displayLabel: String,
        accessibilityDescription: String
    ) {
        self.currentValue = currentValue
        self.targetValue = targetValue
        self.ratio = ratio
        self.percent = percent
        self.fillFraction = fillFraction
        self.isAtTarget = isAtTarget
        self.isAboveTarget = isAboveTarget
        self.isBelowZero = isBelowZero
        self.formattedTarget = formattedTarget
        self.formattedPercent = formattedPercent
        self.displayLabel = displayLabel
        self.accessibilityDescription = accessibilityDescription
    }

    public static func make(
        currentValue: Double,
        targetValue: Double,
        unit: String?,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> StatTargetProgressPresentation? {
        guard currentValue.isFinite, targetValue.isFinite, targetValue > 0 else {
            return nil
        }
        let epsilon = 1e-12
        let ratio = currentValue / targetValue
        let percent = ratio * 100.0
        guard ratio.isFinite, percent.isFinite else {
            return nil
        }
        let fillFraction = min(max(ratio, 0.0), 1.0)
        let isAtTarget = abs(currentValue - targetValue) <= epsilon
        let isAboveTarget = currentValue > targetValue && !isAtTarget
        let isBelowZero = currentValue < 0
        let formattedTarget = MetricWidgetDataExtractor.formatMetricValue(
            targetValue,
            unit: unit,
            locale: locale
        )
        let formattedPercent = formatPercentage(percent, locale: locale)
        let displayLabel = "\(formattedPercent) of \(formattedTarget)"

        var accessibilityParts = ["\(formattedPercent) of \(formattedTarget) target"]
        if isAboveTarget {
            accessibilityParts.append("above target")
        } else if isAtTarget {
            accessibilityParts.append("target met")
        } else if isBelowZero {
            accessibilityParts.append("below zero")
        }

        return StatTargetProgressPresentation(
            currentValue: currentValue,
            targetValue: targetValue,
            ratio: ratio,
            percent: percent,
            fillFraction: fillFraction,
            isAtTarget: isAtTarget,
            isAboveTarget: isAboveTarget,
            isBelowZero: isBelowZero,
            formattedTarget: formattedTarget,
            formattedPercent: formattedPercent,
            displayLabel: displayLabel,
            accessibilityDescription: accessibilityParts.joined(separator: ", ")
        )
    }

    private static func formatPercentage(_ percent: Double, locale: Locale) -> String {
        let normalized = abs(percent) <= 1e-12 ? 0 : percent
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        formatter.minimumFractionDigits = 0
        let magnitude = abs(normalized)
        if magnitude >= 100 || abs(normalized.rounded() - normalized) < 0.05 {
            formatter.maximumFractionDigits = 0
        } else {
            formatter.maximumFractionDigits = 1
        }
        let numberText = formatter.string(from: NSNumber(value: normalized)) ?? String(normalized)
        return "\(numberText)%"
    }
}

/// Truthful comparison state for `stat` widgets configured with `compare` or `compare_offset`.
public enum StatComparisonPresentation: Sendable, Equatable {
    case delta(StatComparisonDelta)
    case unavailable(label: String)
}

/// Signed absolute and percentage delta computed when both active and baseline windows have finite values.
public struct StatComparisonDelta: Sendable, Equatable {
    public let currentValue: Double
    public let previousValue: Double
    public let absoluteDelta: Double
    public let percentDelta: Double?
    public let formattedAbsoluteDelta: String
    public let formattedPercentDelta: String?
    public let direction: StatDeltaDirection
    public let isZeroBaseline: Bool
    public let displayMode: DashboardCompareDisplay
    public let favorability: StatDeltaFavorability
    public let periodLabel: String
    public let accessibilityPeriodLabel: String

    public init(
        currentValue: Double,
        previousValue: Double,
        absoluteDelta: Double,
        percentDelta: Double?,
        formattedAbsoluteDelta: String,
        formattedPercentDelta: String?,
        direction: StatDeltaDirection,
        isZeroBaseline: Bool,
        displayMode: DashboardCompareDisplay = .both,
        favorability: StatDeltaFavorability = .neutral,
        periodLabel: String = "vs prior",
        accessibilityPeriodLabel: String = "vs prior window"
    ) {
        self.currentValue = currentValue
        self.previousValue = previousValue
        self.absoluteDelta = absoluteDelta
        self.percentDelta = percentDelta
        self.formattedAbsoluteDelta = formattedAbsoluteDelta
        self.formattedPercentDelta = formattedPercentDelta
        self.direction = direction
        self.isZeroBaseline = isZeroBaseline
        self.displayMode = displayMode
        self.favorability = favorability
        self.periodLabel = periodLabel
        self.accessibilityPeriodLabel = accessibilityPeriodLabel
    }

    public var displayText: String {
        switch displayMode {
        case .both:
            if let formattedPercentDelta {
                return "\(formattedAbsoluteDelta) (\(formattedPercentDelta))"
            }
            if isZeroBaseline {
                return "\(formattedAbsoluteDelta) (from 0)"
            }
            return formattedAbsoluteDelta
        case .absolute:
            return formattedAbsoluteDelta
        case .relative:
            if let formattedPercentDelta {
                return formattedPercentDelta
            }
            if isZeroBaseline {
                return "\(formattedAbsoluteDelta) (from 0)"
            }
            return formattedAbsoluteDelta
        }
    }

    public var accessibilityDescription: String {
        let base: String
        switch displayMode {
        case .both:
            if let formattedPercentDelta {
                base =
                    "\(direction.accessibilityWord) \(formattedAbsoluteDelta), "
                    + "\(formattedPercentDelta) \(accessibilityPeriodLabel)"
            } else if isZeroBaseline {
                base =
                    "\(direction.accessibilityWord) \(formattedAbsoluteDelta) "
                    + "from zero baseline \(accessibilityPeriodLabel)"
            } else {
                base = "\(direction.accessibilityWord) \(formattedAbsoluteDelta) \(accessibilityPeriodLabel)"
            }
        case .absolute:
            if isZeroBaseline && formattedPercentDelta == nil {
                base =
                    "\(direction.accessibilityWord) \(formattedAbsoluteDelta) "
                    + "from zero baseline \(accessibilityPeriodLabel)"
            } else {
                base = "\(direction.accessibilityWord) \(formattedAbsoluteDelta) \(accessibilityPeriodLabel)"
            }
        case .relative:
            if let formattedPercentDelta {
                base = "\(direction.accessibilityWord) \(formattedPercentDelta) \(accessibilityPeriodLabel)"
            } else if isZeroBaseline {
                base =
                    "\(direction.accessibilityWord) \(formattedAbsoluteDelta) "
                    + "from zero baseline \(accessibilityPeriodLabel)"
            } else {
                base = "\(direction.accessibilityWord) \(formattedAbsoluteDelta) \(accessibilityPeriodLabel)"
            }
        }
        if let suffix = favorability.accessibilitySuffix {
            return "\(base), \(suffix)"
        }
        return base
    }

    public static func make(
        current: Double,
        previous: Double,
        unit: String?,
        displayMode: DashboardCompareDisplay = .both,
        trendPolarity: DashboardTrendPolarity? = nil,
        periodLabel: String = "vs prior",
        accessibilityPeriodLabel: String = "vs prior window",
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
        let favorability = StatDeltaFavorability.resolve(direction: direction, polarity: trendPolarity)

        return StatComparisonDelta(
            currentValue: current,
            previousValue: previous,
            absoluteDelta: diff,
            percentDelta: percent.value,
            formattedAbsoluteDelta: formattedAbsolute,
            formattedPercentDelta: percent.formatted,
            direction: direction,
            isZeroBaseline: isZeroBaseline,
            displayMode: displayMode,
            favorability: favorability,
            periodLabel: periodLabel,
            accessibilityPeriodLabel: accessibilityPeriodLabel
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
    public let targetProgress: StatTargetProgressPresentation?
    public let comparison: StatComparisonPresentation?
    public let sparklineSegments: [ObserveChartLineSegment]
    public let sparklineTimeDomain: ClosedRange<Date>?
    public let subtitle: String
    public let accessibilitySummary: String

    public init(
        value: Double,
        formattedValue: String,
        aggregation: MetricAggregation,
        unit: ObserveChartUnit,
        severity: ObserveSeverity,
        targetProgress: StatTargetProgressPresentation? = nil,
        comparison: StatComparisonPresentation?,
        sparklineSegments: [ObserveChartLineSegment],
        sparklineTimeDomain: ClosedRange<Date>?,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.value = value
        self.formattedValue = formattedValue
        self.aggregation = aggregation
        self.unit = unit
        self.severity = severity
        self.targetProgress = targetProgress
        self.comparison = comparison
        self.sparklineSegments = sparklineSegments
        self.sparklineTimeDomain = sparklineTimeDomain
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }

    public var hasSparkline: Bool {
        !sparklineSegments.isEmpty
    }
}
