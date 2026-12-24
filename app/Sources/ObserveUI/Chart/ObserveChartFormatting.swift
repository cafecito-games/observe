// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Formats metric values consistently across axes, legends, threshold annotations, and VoiceOver descriptors.
public enum ObserveChartValueFormatter: Sendable {
    /// Formats a full value with its unit (for example, `"1,284 ms"`, `"99.4%"`, `"14.2 KB"`, `"87/min"`).
    public static func formatValue(
        _ value: Double,
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return "—"
        }
        switch unit {
        case .count:
            return formatPlainNumber(value, locale: locale)
        case .milliseconds:
            return "\(formatPlainNumber(value, locale: locale)) ms"
        case .seconds:
            return formatSeconds(value, compact: false, locale: locale)
        case .percent:
            return "\(formatDecimal(value, maxFractionDigits: 2, locale: locale))%"
        case .bytes:
            return formatBytes(value, locale: locale)
        case .perSecond:
            return "\(formatCompactMagnitude(value, locale: locale))/s"
        case .perMinute:
            return "\(formatCompactMagnitude(value, locale: locale))/min"
        case .custom(let suffix):
            let trimmed = suffix.trimmingCharacters(in: .whitespaces)
            return trimmed.isEmpty
                ? formatPlainNumber(value, locale: locale)
                : "\(formatPlainNumber(value, locale: locale)) \(trimmed)"
        }
    }

    /// Formats a compact Y-axis tick label tailored to iPhone screen width (for example, `"1.4k"`, `"700"`, `"0"`).
    public static func formatAxisTick(
        _ value: Double,
        unit: ObserveChartUnit,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return ""
        }
        if abs(value) < 1e-9 {
            return zeroTickLabel(for: unit)
        }
        switch unit {
        case .count, .milliseconds, .custom:
            return formatCompactMagnitude(value, locale: locale)
        case .seconds:
            return formatSeconds(value, compact: true, locale: locale)
        case .percent:
            return "\(formatDecimal(value, maxFractionDigits: 1, locale: locale))%"
        case .bytes:
            return formatBytes(value, locale: locale)
        case .perSecond:
            return "\(formatCompactMagnitude(value, locale: locale))/s"
        case .perMinute:
            return "\(formatCompactMagnitude(value, locale: locale))/m"
        }
    }

    private static func zeroTickLabel(for unit: ObserveChartUnit) -> String {
        switch unit {
        case .percent:
            return "0%"
        case .bytes:
            return "0 B"
        case .seconds:
            return "0s"
        case .count, .milliseconds, .perSecond, .perMinute, .custom:
            return "0"
        }
    }

    private static func formatPlainNumber(_ value: Double, locale: Locale) -> String {
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = true
        let magnitude = abs(value)
        if magnitude >= 100 || abs(value.rounded() - value) < 0.005 {
            formatter.maximumFractionDigits = 0
        } else if magnitude >= 10 {
            formatter.maximumFractionDigits = 1
        } else {
            formatter.maximumFractionDigits = 2
        }
        return formatter.string(from: NSNumber(value: value)) ?? "\(value)"
    }

    private static func formatDecimal(_ value: Double, maxFractionDigits: Int, locale: Locale) -> String {
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = false
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = maxFractionDigits
        return formatter.string(from: NSNumber(value: value)) ?? "\(value)"
    }

    private static func formatCompactMagnitude(_ value: Double, locale: Locale) -> String {
        let sign = value < 0 ? "-" : ""
        let units = ["", "k", "M", "B", "T"]
        var scaled = abs(value)
        var unitIndex = 0

        while unitIndex < units.count - 1 {
            let digits = compactFractionDigits(for: scaled, hasSuffix: unitIndex > 0)
            let factor = pow(10.0, Double(digits))
            let rounded = (scaled * factor).rounded() / factor
            if rounded < 1_000 {
                break
            }
            scaled /= 1_000
            unitIndex += 1
        }

        let digits = compactFractionDigits(for: scaled, hasSuffix: unitIndex > 0)
        return "\(sign)\(formatDecimal(scaled, maxFractionDigits: digits, locale: locale))\(units[unitIndex])"
    }

    private static func compactFractionDigits(for scaled: Double, hasSuffix: Bool) -> Int {
        if hasSuffix {
            return scaled >= 100 || abs(scaled.rounded() - scaled) < 0.05 ? 0 : 1
        }
        return scaled >= 10 || abs(scaled.rounded() - scaled) < 0.005 ? 0 : 1
    }

    private static func formatSeconds(_ value: Double, compact: Bool, locale: Locale) -> String {
        let sign = value < 0 ? "-" : ""
        let magnitude = abs(value)
        let roundedWholeSeconds = magnitude.rounded()

        if roundedWholeSeconds >= 60 {
            let totalSeconds = Int(min(roundedWholeSeconds, Double(Int.max)))
            let minutes = totalSeconds / 60
            let remainderSeconds = totalSeconds % 60
            if remainderSeconds == 0 {
                return "\(sign)\(minutes)m"
            }
            return compact ? "\(sign)\(minutes)m\(remainderSeconds)s" : "\(sign)\(minutes)m \(remainderSeconds)s"
        }
        if magnitude > 0 && (magnitude * 1000).rounded() < 1000 {
            let milliseconds = (magnitude * 1000).rounded()
            return "\(sign)\(formatDecimal(milliseconds, maxFractionDigits: 0, locale: locale))ms"
        }
        let digits = magnitude >= 10 || abs(roundedWholeSeconds - magnitude) < 0.05 ? 0 : 1
        let separator = compact ? "" : " "
        return "\(sign)\(formatDecimal(magnitude, maxFractionDigits: digits, locale: locale))\(separator)s"
    }

    private static func formatBytes(_ value: Double, locale: Locale) -> String {
        let sign = value < 0 ? "-" : ""
        let units = ["B", "KB", "MB", "GB", "TB"]
        var scaled = abs(value)
        var unitIndex = 0

        while unitIndex < units.count - 1 {
            let digits = byteFractionDigits(for: scaled, unitIndex: unitIndex)
            let factor = pow(10.0, Double(digits))
            let rounded = (scaled * factor).rounded() / factor
            if rounded < 1024 {
                break
            }
            scaled /= 1024
            unitIndex += 1
        }

        let digits = byteFractionDigits(for: scaled, unitIndex: unitIndex)
        return "\(sign)\(formatDecimal(scaled, maxFractionDigits: digits, locale: locale)) \(units[unitIndex])"
    }

    private static func byteFractionDigits(for scaled: Double, unitIndex: Int) -> Int {
        if unitIndex == 0 || scaled >= 100 || abs(scaled.rounded() - scaled) < 0.05 {
            return 0
        }
        return 1
    }
}

/// Shared time-axis scale, tick density, and timestamp formatting tailored to iPhone chart widths.
public enum ObserveChartTimeAxis: Sendable {
    /// Formatting granularity chosen automatically from the plotted time window.
    public enum Scale: Sendable, Hashable {
        /// Windows shorter than 5 minutes (`HH:mm:ss`).
        case seconds
        /// Windows from 5 minutes up to 24 hours (`HH:mm`).
        case hoursAndMinutes
        /// Windows from 24 hours up to 48 hours (`EEE HH:mm`).
        case dayAndTime
        /// Multi-day windows (`MMM d`).
        case monthAndDay
    }

    /// Selects the axis label granularity appropriate for `duration`.
    public static func scale(for duration: TimeInterval) -> Scale {
        let clamped = max(duration, 0)
        if clamped < 5 * 60 {
            return .seconds
        }
        if clamped < 24 * 60 * 60 {
            return .hoursAndMinutes
        }
        if clamped < 48 * 60 * 60 {
            return .dayAndTime
        }
        return .monthAndDay
    }

    /// Returns a sensible tick count for iPhone screens (3 ticks when compact or wide labels, 4 otherwise).
    public static func recommendedTickCount(for duration: TimeInterval, compact: Bool = false) -> Int {
        if compact {
            return 3
        }
        switch scale(for: duration) {
        case .seconds, .dayAndTime:
            return 3
        case .hoursAndMinutes, .monthAndDay:
            return 4
        }
    }

    /// Generates evenly spaced tick timestamps across `range` without overcrowding narrow screens.
    public static func tickDates(in range: ClosedRange<Date>, maxTicks: Int) -> [Date] {
        let clampedTicks = max(maxTicks, 1)
        let duration = range.upperBound.timeIntervalSince(range.lowerBound)
        if duration <= 0 || clampedTicks == 1 {
            return [range.lowerBound]
        }
        if clampedTicks == 2 {
            return [range.lowerBound, range.upperBound]
        }
        let step = duration / Double(clampedTicks - 1)
        return (0..<clampedTicks).map { index in
            if index == clampedTicks - 1 {
                return range.upperBound
            }
            return range.lowerBound.addingTimeInterval(step * Double(index))
        }
    }

    /// Formats a tick `date` according to the window duration of `range`.
    public static func formatTick(
        _ date: Date,
        in range: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let duration = range.upperBound.timeIntervalSince(range.lowerBound)
        let formatter = DateFormatter()
        formatter.locale = locale
        formatter.timeZone = timeZone
        switch scale(for: duration) {
        case .seconds:
            formatter.dateFormat = "HH:mm:ss"
        case .hoursAndMinutes:
            formatter.dateFormat = "HH:mm"
        case .dayAndTime:
            formatter.dateFormat = "EEE HH:mm"
        case .monthAndDay:
            formatter.dateFormat = "MMM d"
        }
        return formatter.string(from: date)
    }

    /// Formats a historical baseline timestamp alongside `referenceDate`, including month and day
    /// whenever the historical point falls on a different calendar day (such as `24h` or `168h` shifts).
    public static func formatHistoricalTimestamp(
        _ originalDate: Date,
        comparedTo referenceDate: Date,
        in range: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        if calendar.isDate(originalDate, inSameDayAs: referenceDate) {
            return formatTick(originalDate, in: range, timeZone: timeZone, locale: locale)
        }
        let duration = range.upperBound.timeIntervalSince(range.lowerBound)
        let formatter = DateFormatter()
        formatter.locale = locale
        formatter.timeZone = timeZone
        formatter.dateFormat = scale(for: duration) == .seconds ? "MMM d, HH:mm:ss" : "MMM d, HH:mm"
        return formatter.string(from: originalDate)
    }
}
