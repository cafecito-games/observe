// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Query time window threaded across telemetry reads and drill-downs.
///
/// `TimeRange` is the single authority that converts a relative or absolute window into
/// Query API `from`, `to`, and Go-formatted `step` parameters.
public enum TimeRange: Sendable, Hashable, Codable {
    /// Sliding window spanning `duration` seconds backward from the evaluation timestamp.
    case relative(TimeInterval)
    /// Fixed inclusive window spanning `from` through `to`.
    case absolute(from: Date, to: Date)

    /// Resolved Query API time parameters for a single request.
    public struct QueryParameters: Sendable, Hashable {
        /// Inclusive window start timestamp.
        public let from: Date
        /// Inclusive window end timestamp.
        public let to: Date
        /// Effective aggregation step duration in seconds (at least ``TimeRange/minimumStep``).
        public let step: TimeInterval
        /// Go duration string accepted by `/v1/metrics/query?step=` (for example, `"1m0s"`).
        public let stepParameter: String

        /// Window span in seconds (`to - from`).
        public var duration: TimeInterval {
            to.timeIntervalSince(from)
        }

        public init(from: Date, to: Date, step: TimeInterval, stepParameter: String) {
            self.from = from
            self.to = to
            self.step = step
            self.stepParameter = stepParameter
        }
    }

    /// Minimum bucket aggregation step accepted by Observe's Query API (`10s`).
    public static let minimumStep: TimeInterval = 10

    /// Last 15 minutes (`15m`).
    public static let last15Minutes: TimeRange = .relative(15 * 60)
    /// Last 1 hour (`1h`).
    public static let last1Hour: TimeRange = .relative(60 * 60)
    /// Last 6 hours (`6h`).
    public static let last6Hours: TimeRange = .relative(6 * 60 * 60)
    /// Last 24 hours (`24h`).
    public static let last24Hours: TimeRange = .relative(24 * 60 * 60)
    /// Last 7 days (`7d`).
    public static let last7Days: TimeRange = .relative(7 * 24 * 60 * 60)

    /// Standard range selector presets ordered from shortest to longest.
    public static let standardPresets: [TimeRange] = [
        .last15Minutes,
        .last1Hour,
        .last6Hours,
        .last24Hours,
        .last7Days,
    ]

    /// Short human-readable label for preset pickers and range badges.
    public var shortLabel: String {
        switch self {
        case .relative(let seconds):
            guard seconds.isFinite, seconds > 0 else {
                return "0s"
            }
            let wholeSeconds = Int(seconds.rounded())
            if wholeSeconds > 86_400 && wholeSeconds % 86_400 == 0 {
                return "\(wholeSeconds / 86_400)d"
            }
            if wholeSeconds % 3_600 == 0 {
                return "\(wholeSeconds / 3_600)h"
            }
            if wholeSeconds % 60 == 0 {
                return "\(wholeSeconds / 60)m"
            }
            return "\(wholeSeconds)s"
        case .absolute:
            return "Custom"
        }
    }

    /// Resolves this time range into concrete `from`, `to`, and `step` Query API parameters.
    ///
    /// - Parameters:
    ///   - now: Reference timestamp used to anchor `.relative` ranges.
    ///   - stepOverride: Optional explicit bucket step in seconds. Values below ``minimumStep``
    ///     are clamped to ``minimumStep`` to match the server contract; `nil` selects a default
    ///     step based on window duration via ``defaultStep(for:)``.
    public func queryParameters(
        now: Date = Date(),
        step stepOverride: TimeInterval? = nil
    ) -> QueryParameters {
        let resolvedFrom: Date
        let resolvedTo: Date

        switch self {
        case .relative(let duration):
            let clampedDuration = (duration.isFinite && duration > 0) ? duration : 0
            resolvedFrom = now.addingTimeInterval(-clampedDuration)
            resolvedTo = now
        case .absolute(let start, let end):
            if start <= end {
                resolvedFrom = start
                resolvedTo = end
            } else {
                resolvedFrom = end
                resolvedTo = start
            }
        }

        let windowDuration = resolvedTo.timeIntervalSince(resolvedFrom)
        let rawStep: TimeInterval
        if let stepOverride, stepOverride.isFinite, stepOverride > 0 {
            rawStep = stepOverride
        } else {
            rawStep = Self.defaultStep(for: windowDuration)
        }
        let effectiveStep = max(rawStep, Self.minimumStep)

        return QueryParameters(
            from: resolvedFrom,
            to: resolvedTo,
            step: effectiveStep,
            stepParameter: Self.formatGoDuration(effectiveStep)
        )
    }

    /// Selects a sensible default bucket step for a window of `duration` seconds.
    ///
    /// Matches Observe's server-side `defaultStepForRange` buckets:
    /// - `<= 15m` -> `10s`
    /// - `<= 6h` -> `1m0s`
    /// - `<= 24h` -> `5m0s`
    /// - `> 24h` -> `1h0m0s`
    public static func defaultStep(for duration: TimeInterval) -> TimeInterval {
        let clamped = (duration.isFinite && duration > 0) ? duration : 0
        if clamped <= 15 * 60 {
            return 10
        }
        if clamped <= 6 * 60 * 60 {
            return 60
        }
        if clamped <= 24 * 60 * 60 {
            return 5 * 60
        }
        return 60 * 60
    }

    /// Formats a duration in seconds using Go's `time.Duration.String()` spelling
    /// (for example, `"10s"`, `"1m0s"`, `"5m0s"`, `"1h0m0s"`, `"1h30m0s"`, `"500ms"`).
    ///
    /// This is the single place in the iOS codebase that formats wire durations for Go's `time.ParseDuration`.
    public static func formatGoDuration(_ seconds: TimeInterval) -> String {
        guard seconds.isFinite else {
            return "0s"
        }
        if seconds == 0 {
            return "0s"
        }

        let isNegative = seconds < 0
        let prefix = isNegative ? "-" : ""
        let magnitude = abs(seconds)
        let nanosecondsDouble = (magnitude * 1_000_000_000).rounded()
        let clampedNanoseconds = min(nanosecondsDouble, Double(Int64.max))
        let totalNanoseconds = Int64(clampedNanoseconds)

        if totalNanoseconds == 0 {
            return "0s"
        }

        let nanosecondPerMicrosecond: Int64 = 1_000
        let nanosecondPerMillisecond: Int64 = 1_000_000
        let nanosecondPerSecond: Int64 = 1_000_000_000

        if totalNanoseconds < nanosecondPerSecond {
            if totalNanoseconds < nanosecondPerMicrosecond {
                return "\(prefix)\(totalNanoseconds)ns"
            }
            if totalNanoseconds < nanosecondPerMillisecond {
                return "\(prefix)\(formatSubUnit(totalNanoseconds, divisor: nanosecondPerMicrosecond))µs"
            }
            return "\(prefix)\(formatSubUnit(totalNanoseconds, divisor: nanosecondPerMillisecond))ms"
        }

        let totalWholeSeconds = totalNanoseconds / nanosecondPerSecond
        let remainderNanoseconds = totalNanoseconds % nanosecondPerSecond

        let hours = totalWholeSeconds / 3_600
        let minutes = (totalWholeSeconds % 3_600) / 60
        let wholeSeconds = totalWholeSeconds % 60

        let secondsString: String
        if remainderNanoseconds == 0 {
            secondsString = "\(wholeSeconds)s"
        } else {
            let fractionPadded = String(format: "%09lld", remainderNanoseconds)
            let trimmedFraction = trimTrailingZeros(fractionPadded)
            secondsString = "\(wholeSeconds).\(trimmedFraction)s"
        }

        if hours > 0 {
            return "\(prefix)\(hours)h\(minutes)m\(secondsString)"
        }
        if minutes > 0 {
            return "\(prefix)\(minutes)m\(secondsString)"
        }
        return "\(prefix)\(secondsString)"
    }

    private static func formatSubUnit(_ totalNanoseconds: Int64, divisor: Int64) -> String {
        let whole = totalNanoseconds / divisor
        let remainder = totalNanoseconds % divisor
        if remainder == 0 {
            return "\(whole)"
        }
        let width = divisor == 1_000 ? 3 : 6
        let fractionPadded = String(format: "%0\(width)lld", remainder)
        let trimmedFraction = trimTrailingZeros(fractionPadded)
        return "\(whole).\(trimmedFraction)"
    }

    private static func trimTrailingZeros(_ digits: String) -> String {
        var endIndex = digits.endIndex
        while endIndex > digits.startIndex {
            let previous = digits.index(before: endIndex)
            if digits[previous] != "0" {
                break
            }
            endIndex = previous
        }
        return String(digits[..<endIndex])
    }
}
