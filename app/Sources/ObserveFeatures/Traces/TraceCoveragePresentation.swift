// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Identifies whether a partial coverage notice scopes trace list rows or contextual facet counts.
public enum TraceCoverageScope: Sendable, Hashable {
    case list
    case facets
}

/// Pure, localized presentation model describing a partial ``TraceQueryCoverage`` interval.
public struct TraceCoverageNoticePresentation: Sendable, Hashable {
    /// Short visible heading rendered alongside an icon (never color-only).
    public let headline: String
    /// Full explanation stating searched window, actual candidate limit, and unsearched history.
    public let message: String
    /// Optional explicit localized endpoint range when the main message uses compact durations.
    public let intervalDetail: String?
    /// Compact truthful scope label for inline summary headers and filter editor buttons.
    public let compactScopeLabel: String
    /// Explicit localized interval text suitable for empty-state copy.
    public let searchedIntervalDescription: String
    /// Complete spoken VoiceOver summary of the partial coverage state.
    public let accessibilityLabel: String

    public init(
        headline: String,
        message: String,
        intervalDetail: String?,
        compactScopeLabel: String,
        searchedIntervalDescription: String,
        accessibilityLabel: String
    ) {
        self.headline = headline
        self.message = message
        self.intervalDetail = intervalDetail
        self.compactScopeLabel = compactScopeLabel
        self.searchedIntervalDescription = searchedIntervalDescription
        self.accessibilityLabel = accessibilityLabel
    }
}

/// Pure formatting and accessibility helpers for ``TraceQueryCoverage`` across list and facet UI.
public enum TraceCoveragePresentation: Sendable {
    /// Authoritative empty-state title when a partial trace list returns zero matching traces.
    public static let emptyPartialTitle = "No matches in the searched interval."

    /// Exhausted-list footer copy appended below the final page of a partial trace list.
    public static let exhaustedPartialFooterText =
        "End of searched interval. Earlier activity wasn’t searched."

    /// Builds a localized presentation model for a partial ``TraceQueryCoverage``, or `nil` when
    /// `coverage` is complete (`isPartial == false`).
    public static func notice(
        for coverage: TraceQueryCoverage,
        scope: TraceCoverageScope,
        locale: Locale = .current,
        timeZone: TimeZone = .current,
        calendar: Calendar = .autoupdatingCurrent
    ) -> TraceCoverageNoticePresentation? {
        guard coverage.isPartial else {
            return nil
        }

        let formatContext = makeFormatContext(
            for: coverage,
            locale: locale,
            timeZone: timeZone,
            calendar: calendar
        )
        let effectiveRange = formatInterval(
            from: coverage.effectiveFromTimestamp,
            to: coverage.effectiveToTimestamp,
            context: formatContext
        )
        let requestedRange = formatInterval(
            from: coverage.requestedFromTimestamp,
            to: coverage.requestedToTimestamp,
            context: formatContext
        )
        return assembleNotice(
            coverage: coverage,
            scope: scope,
            effectiveRange: effectiveRange,
            requestedRange: requestedRange,
            locale: locale
        )
    }

    /// Compact scope label for inline summary headers and filter editor buttons.
    public static func compactScopeLabel(
        for coverage: TraceQueryCoverage,
        locale: Locale = .current,
        timeZone: TimeZone = .current,
        calendar: Calendar = .autoupdatingCurrent
    ) -> String? {
        notice(
            for: coverage,
            scope: .list,
            locale: locale,
            timeZone: timeZone,
            calendar: calendar
        )?.compactScopeLabel
    }

    /// Formats a window duration compactly (`3h 42m`, `24h`, `7d`, `15m`, `45s`, `250ms`), keeping
    /// `24h` as `"24h"` to match ``TimeRange/last24Hours``.
    public static func formatWindowDuration(
        _ seconds: TimeInterval,
        locale: Locale = .current
    ) -> String {
        guard seconds.isFinite else {
            return "—"
        }
        if seconds <= 0 {
            return "0s"
        }
        if seconds < 1 {
            return ObserveDurationFormatter.format(seconds: seconds, locale: locale)
        }
        if seconds < 60 {
            let roundedSeconds = Int64(seconds.rounded())
            return roundedSeconds >= 60 ? "1m" : "\(roundedSeconds)s"
        }

        let totalSeconds = Int64(min(seconds.rounded(), Double(Int64.max)))
        if totalSeconds < 3_600 {
            let minutes = totalSeconds / 60
            let remainderSeconds = totalSeconds % 60
            return remainderSeconds == 0 ? "\(minutes)m" : "\(minutes)m \(remainderSeconds)s"
        }

        let totalMinutes = (totalSeconds + 30) / 60
        if totalMinutes <= 24 * 60 {
            let hours = totalMinutes / 60
            let remainderMinutes = totalMinutes % 60
            return remainderMinutes == 0 ? "\(hours)h" : "\(hours)h \(remainderMinutes)m"
        }

        let totalHours = (totalMinutes + 30) / 60
        let days = totalHours / 24
        let remainderHours = totalHours % 24
        return remainderHours == 0 ? "\(days)d" : "\(days)d \(remainderHours)h"
    }
}

private enum TraceEndpointPrecision {
    case minutes
    case seconds
    case subsecond(digits: Int)
}

private struct TraceTimestampFormatContext {
    let precision: TraceEndpointPrecision
    let includeDate: Bool
    let locale: Locale
    let timeZone: TimeZone
}

extension TraceCoveragePresentation {
    private static func assembleNotice(
        coverage: TraceQueryCoverage,
        scope: TraceCoverageScope,
        effectiveRange: String,
        requestedRange: String,
        locale: Locale
    ) -> TraceCoverageNoticePresentation {
        let formattedLimit = formatInteger(coverage.candidateLimit, locale: locale)
        let effectiveDurationLabel = formatWindowDuration(coverage.effectiveDuration, locale: locale)
        let requestedDurationLabel = formatWindowDuration(coverage.requestedDuration, locale: locale)
        let usesExplicitEndpoints =
            effectiveDurationLabel == requestedDurationLabel || coverage.effectiveDuration <= 0

        let headline = scope == .list ? "Partial time coverage" : "Scoped filter counts"
        let verbPhrase = scope == .list ? "Searched" : "Counts cover"
        let unsearchedSentence =
            scope == .list
            ? "Earlier activity wasn’t searched."
            : "Earlier activity wasn’t counted."

        let scopeSummary: String
        let intervalDetail: String?
        let compactScopeLabel: String
        if usesExplicitEndpoints {
            scopeSummary = "\(verbPhrase) \(effectiveRange) of \(requestedRange)."
            intervalDetail = nil
            compactScopeLabel = effectiveRange
        } else {
            scopeSummary = "\(verbPhrase) \(effectiveDurationLabel) of \(requestedDurationLabel)."
            intervalDetail = "Covered \(effectiveRange)"
            compactScopeLabel = effectiveDurationLabel
        }

        let message = "\(scopeSummary) Reached the \(formattedLimit) trace limit. \(unsearchedSentence)"
        let accessibilityParts = [headline, message, intervalDetail].compactMap { $0 }
        return TraceCoverageNoticePresentation(
            headline: headline,
            message: message,
            intervalDetail: intervalDetail,
            compactScopeLabel: compactScopeLabel,
            searchedIntervalDescription: effectiveRange,
            accessibilityLabel: accessibilityParts.joined(separator: " ")
        )
    }

    private static func makeFormatContext(
        for coverage: TraceQueryCoverage,
        locale: Locale,
        timeZone: TimeZone,
        calendar: Calendar
    ) -> TraceTimestampFormatContext {
        let includeDate = spansMultipleCalendarDays(
            coverage: coverage,
            timeZone: timeZone,
            calendar: calendar
        )
        let precision = resolveEndpointPrecision(
            for: coverage,
            includeDate: includeDate,
            locale: locale,
            timeZone: timeZone
        )
        return TraceTimestampFormatContext(
            precision: precision,
            includeDate: includeDate,
            locale: locale,
            timeZone: timeZone
        )
    }

    private static func formatInteger(_ value: Int64, locale: Locale) -> String {
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        return formatter.string(from: NSNumber(value: value)) ?? String(value)
    }

    private static func spansMultipleCalendarDays(
        coverage: TraceQueryCoverage,
        timeZone: TimeZone,
        calendar: Calendar
    ) -> Bool {
        var zonedCalendar = calendar
        zonedCalendar.timeZone = timeZone
        let requestedStartDay = zonedCalendar.startOfDay(for: coverage.requestedFrom)
        let effectiveStartDay = zonedCalendar.startOfDay(for: coverage.effectiveFrom)
        let effectiveEndDay = zonedCalendar.startOfDay(for: coverage.effectiveTo)
        return requestedStartDay != effectiveStartDay || effectiveStartDay != effectiveEndDay
    }

    private static func resolveEndpointPrecision(
        for coverage: TraceQueryCoverage,
        includeDate: Bool,
        locale: Locale,
        timeZone: TimeZone
    ) -> TraceEndpointPrecision {
        let candidates: [TraceEndpointPrecision] = [
            .minutes,
            .seconds,
            .subsecond(digits: 3),
            .subsecond(digits: 6),
            .subsecond(digits: 9),
        ]
        for precision in candidates {
            let context = TraceTimestampFormatContext(
                precision: precision,
                includeDate: includeDate,
                locale: locale,
                timeZone: timeZone
            )
            let requestedText = formatTimestamp(coverage.requestedFromTimestamp, context: context)
            let effectiveText = formatTimestamp(coverage.effectiveFromTimestamp, context: context)
            guard effectiveText != requestedText else {
                continue
            }
            if coverage.effectiveFromTimestamp != coverage.effectiveToTimestamp {
                let endText = formatTimestamp(coverage.effectiveToTimestamp, context: context)
                if effectiveText == endText {
                    continue
                }
            }
            return precision
        }
        return .subsecond(digits: 9)
    }

    private static func formatInterval(
        from start: TraceCoverageTimestamp,
        to end: TraceCoverageTimestamp,
        context: TraceTimestampFormatContext
    ) -> String {
        let startText = formatTimestamp(start, context: context)
        let endText = formatTimestamp(end, context: context)
        return start == end ? startText : "\(startText) – \(endText)"
    }

    private static func formatTimestamp(
        _ timestamp: TraceCoverageTimestamp,
        context: TraceTimestampFormatContext
    ) -> String {
        let wholeSecondDate = Date(timeIntervalSince1970: TimeInterval(timestamp.unixSeconds))
        let formatter = DateFormatter()
        formatter.locale = context.locale
        formatter.timeZone = context.timeZone

        switch context.precision {
        case .minutes:
            let template = context.includeDate ? "MMMd jmm" : "jmm"
            formatter.dateFormat = DateFormatter.dateFormat(
                fromTemplate: template,
                options: 0,
                locale: context.locale
            )
            return formatter.string(from: wholeSecondDate)

        case .seconds:
            let template = context.includeDate ? "MMMd jmmss" : "jmmss"
            formatter.dateFormat = DateFormatter.dateFormat(
                fromTemplate: template,
                options: 0,
                locale: context.locale
            )
            return formatter.string(from: wholeSecondDate)

        case .subsecond(let digits):
            let template = context.includeDate ? "MMMd jmmss" : "jmmss"
            let baseFormat =
                DateFormatter.dateFormat(
                    fromTemplate: template,
                    options: 0,
                    locale: context.locale
                ) ?? "HH:mm:ss"
            let separator = context.locale.decimalSeparator ?? "."
            let fraction = formatFractionalNanoseconds(timestamp.nanoseconds, digits: digits)
            if baseFormat.contains("ss") {
                formatter.dateFormat = baseFormat.replacingOccurrences(
                    of: "ss",
                    with: "ss'\(separator)\(fraction)'"
                )
                return formatter.string(from: wholeSecondDate)
            }
            formatter.dateFormat = baseFormat
            return "\(formatter.string(from: wholeSecondDate))\(separator)\(fraction)"
        }
    }

    private static func formatFractionalNanoseconds(_ nanoseconds: Int32, digits: Int) -> String {
        let clamped = max(0, min(Int(nanoseconds), 999_999_999))
        switch digits {
        case 3:
            return String(format: "%03d", clamped / 1_000_000)
        case 6:
            return String(format: "%06d", clamped / 1_000)
        default:
            return String(format: "%09d", clamped)
        }
    }
}
