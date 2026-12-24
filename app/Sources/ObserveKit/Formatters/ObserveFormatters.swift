// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Shared Foundation-only numeric formatting helpers used by Observe's domain formatters.
private enum ObserveNumericFormatter {
    static func decimal(
        _ value: Double,
        maxFractionDigits: Int,
        usesGroupingSeparator: Bool = false,
        locale: Locale
    ) -> String {
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = usesGroupingSeparator
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = maxFractionDigits
        return formatter.string(from: NSNumber(value: value)) ?? String(value)
    }

    static func plainNumber(_ value: Double, locale: Locale) -> String {
        let magnitude = abs(value)
        let fractionDigits: Int
        if magnitude >= 100 || abs(value.rounded() - value) < 0.005 {
            fractionDigits = 0
        } else if magnitude >= 10 {
            fractionDigits = 1
        } else {
            fractionDigits = 2
        }
        return decimal(value, maxFractionDigits: fractionDigits, usesGroupingSeparator: true, locale: locale)
    }

    static func compactMagnitude(_ value: Double, locale: Locale) -> String {
        let sign = value < 0 ? "-" : ""
        let suffixes = ["", "k", "M", "B", "T"]
        var scaled = abs(value)
        var unitIndex = 0

        while unitIndex < suffixes.count - 1 {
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
        return "\(sign)\(decimal(scaled, maxFractionDigits: digits, locale: locale))\(suffixes[unitIndex])"
    }

    private static func compactFractionDigits(for scaled: Double, hasSuffix: Bool) -> Int {
        if hasSuffix {
            return scaled >= 100 || abs(scaled.rounded() - scaled) < 0.05 ? 0 : 1
        }
        return scaled >= 10 || abs(scaled.rounded() - scaled) < 0.005 ? 0 : 1
    }
}

/// Formats elapsed durations across nanoseconds (`ns`), microseconds (`µs`), milliseconds (`ms`),
/// seconds (`s`), minutes (`m`), hours (`h`), and days (`d`).
public enum ObserveDurationFormatter: Sendable {
    /// Formats a duration in seconds (for example, `"450ns"`, `"12.5µs"`, `"84ms"`, `"1.25s"`, `"2m 15s"`).
    public static func format(
        seconds: TimeInterval,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard seconds.isFinite else {
            return "—"
        }
        if seconds == 0 {
            return "0s"
        }

        let sign = seconds < 0 ? "-" : ""
        let magnitude = abs(seconds)
        if magnitude < 1 {
            return formatSubSecond(magnitude: magnitude, sign: sign, locale: locale)
        }
        if magnitude < 60 {
            let digits = magnitude >= 10 ? 1 : 2
            let rounded = roundToDigits(magnitude, digits: digits)
            if rounded >= 60 {
                return "\(sign)1m"
            }
            return "\(sign)\(ObserveNumericFormatter.decimal(rounded, maxFractionDigits: digits, locale: locale))s"
        }
        return formatMinutesAndAbove(magnitude: magnitude, sign: sign)
    }

    /// Formats a duration expressed in milliseconds.
    public static func format(
        milliseconds: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        format(seconds: milliseconds / 1_000, locale: locale)
    }

    /// Formats a duration expressed in nanoseconds.
    public static func format(
        nanoseconds: Int64,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        format(seconds: Double(nanoseconds) / 1_000_000_000, locale: locale)
    }

    private static func formatSubSecond(magnitude: Double, sign: String, locale: Locale) -> String {
        if magnitude < 1e-6 {
            let nanoseconds = (magnitude * 1_000_000_000).rounded()
            if nanoseconds >= 1_000 {
                return "\(sign)1µs"
            }
            if nanoseconds == 0 {
                return "0s"
            }
            return "\(sign)\(ObserveNumericFormatter.decimal(nanoseconds, maxFractionDigits: 0, locale: locale))ns"
        }

        let isMicro = magnitude < 1e-3
        let scaled = magnitude * (isMicro ? 1_000_000 : 1_000)
        let digits = subSecondFractionDigits(for: scaled)
        let rounded = roundToDigits(scaled, digits: digits)
        if rounded >= 1_000 {
            return isMicro ? "\(sign)1ms" : "\(sign)1s"
        }
        let suffix = isMicro ? "µs" : "ms"
        return "\(sign)\(ObserveNumericFormatter.decimal(rounded, maxFractionDigits: digits, locale: locale))\(suffix)"
    }

    private static func formatMinutesAndAbove(magnitude: Double, sign: String) -> String {
        let totalSeconds = Int64(min(magnitude.rounded(), Double(Int64.max)))
        if totalSeconds < 3_600 {
            let minutes = totalSeconds / 60
            let remainderSeconds = totalSeconds % 60
            return remainderSeconds == 0 ? "\(sign)\(minutes)m" : "\(sign)\(minutes)m \(remainderSeconds)s"
        }

        let totalMinutes = (totalSeconds + 30) / 60
        if totalMinutes < 24 * 60 {
            let hours = totalMinutes / 60
            let remainderMinutes = totalMinutes % 60
            return remainderMinutes == 0 ? "\(sign)\(hours)h" : "\(sign)\(hours)h \(remainderMinutes)m"
        }

        let totalHours = (totalMinutes + 30) / 60
        let days = totalHours / 24
        let remainderHours = totalHours % 24
        return remainderHours == 0 ? "\(sign)\(days)d" : "\(sign)\(days)d \(remainderHours)h"
    }

    private static func subSecondFractionDigits(for value: Double) -> Int {
        if value >= 100 {
            return 0
        }
        return value >= 10 ? 1 : 2
    }

    private static func roundToDigits(_ value: Double, digits: Int) -> Double {
        let factor = pow(10.0, Double(digits))
        return (value * factor).rounded() / factor
    }
}

/// Formats byte quantities across binary units (`B`, `KB`, `MB`, `GB`, `TB`).
public enum ObserveByteSizeFormatter: Sendable {
    /// Formats a signed or unsigned byte count (for example, `"0 B"`, `"512 B"`, `"1.5 KB"`, `"14.2 MB"`).
    public static func format(
        bytes: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard bytes.isFinite else {
            return "—"
        }
        if bytes == 0 {
            return "0 B"
        }

        let sign = bytes < 0 ? "-" : ""
        let units = ["B", "KB", "MB", "GB", "TB"]
        var scaled = abs(bytes)
        var unitIndex = 0

        while unitIndex < units.count - 1 {
            let digits = fractionDigits(for: scaled, unitIndex: unitIndex)
            let factor = pow(10.0, Double(digits))
            let rounded = (scaled * factor).rounded() / factor
            if rounded < 1_024 {
                break
            }
            scaled /= 1_024
            unitIndex += 1
        }

        let digits = fractionDigits(for: scaled, unitIndex: unitIndex)
        let formatted = ObserveNumericFormatter.decimal(scaled, maxFractionDigits: digits, locale: locale)
        return "\(sign)\(formatted) \(units[unitIndex])"
    }

    /// Formats an integer byte count.
    public static func format(
        bytes: Int64,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        format(bytes: Double(bytes), locale: locale)
    }

    private static func fractionDigits(for scaled: Double, unitIndex: Int) -> Int {
        if unitIndex == 0 || scaled >= 100 || abs(scaled.rounded() - scaled) < 0.05 {
            return 0
        }
        return 1
    }
}

/// Formats metric values paired with Observe / Sentry unit strings.
public enum ObserveMetricValueFormatter: Sendable {
    private static let dimensionlessUnits: Set<String> = ["", "none", "1", "count"]

    private static let durationSecondsMultiplier: [String: Double] = [
        "nanosecond": 1e-9,
        "nanoseconds": 1e-9,
        "ns": 1e-9,
        "microsecond": 1e-6,
        "microseconds": 1e-6,
        "us": 1e-6,
        "µs": 1e-6,
        "millisecond": 1e-3,
        "milliseconds": 1e-3,
        "ms": 1e-3,
        "second": 1,
        "seconds": 1,
        "s": 1,
        "minute": 60,
        "minutes": 60,
        "m": 60,
        "min": 60,
        "hour": 3_600,
        "hours": 3_600,
        "h": 3_600,
        "hr": 3_600,
    ]

    private static let byteMultiplier: [String: Double] = [
        "byte": 1,
        "bytes": 1,
        "b": 1,
        "kilobyte": 1_024,
        "kilobytes": 1_024,
        "kibibyte": 1_024,
        "kibibytes": 1_024,
        "kb": 1_024,
        "kib": 1_024,
        "megabyte": 1_048_576,
        "megabytes": 1_048_576,
        "mebibyte": 1_048_576,
        "mebibytes": 1_048_576,
        "mb": 1_048_576,
        "mib": 1_048_576,
        "gigabyte": 1_073_741_824,
        "gigabytes": 1_073_741_824,
        "gibibyte": 1_073_741_824,
        "gibibytes": 1_073_741_824,
        "gb": 1_073_741_824,
        "gib": 1_073_741_824,
        "terabyte": 1_099_511_627_776,
        "terabytes": 1_099_511_627_776,
        "tebibyte": 1_099_511_627_776,
        "tebibytes": 1_099_511_627_776,
        "tb": 1_099_511_627_776,
        "tib": 1_099_511_627_776,
    ]

    private static let rateSuffixes: [String: String] = [
        "per_second": "/s",
        "/s": "/s",
        "1/s": "/s",
        "req/s": "/s",
        "per_minute": "/min",
        "/min": "/min",
        "1/min": "/min",
    ]

    /// Formats `value` using the unit semantics implied by `unit` (durations, byte sizes,
    /// percentages, ratios, rates, plain numbers, or custom suffixes).
    public static func format(
        _ value: Double,
        unit: String? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return "—"
        }
        let rawUnit = unit?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let normalized = rawUnit.lowercased()

        if dimensionlessUnits.contains(normalized) {
            return ObserveNumericFormatter.plainNumber(value, locale: locale)
        }
        if let secondsScale = durationSecondsMultiplier[normalized] {
            return ObserveDurationFormatter.format(seconds: value * secondsScale, locale: locale)
        }
        if let bytesScale = byteMultiplier[normalized] {
            return ObserveByteSizeFormatter.format(bytes: value * bytesScale, locale: locale)
        }
        if normalized == "percent" || normalized == "%" {
            return "\(ObserveNumericFormatter.decimal(value, maxFractionDigits: 2, locale: locale))%"
        }
        if normalized == "ratio" {
            return "\(ObserveNumericFormatter.decimal(value * 100, maxFractionDigits: 2, locale: locale))%"
        }
        if let suffix = rateSuffixes[normalized] {
            return "\(ObserveNumericFormatter.compactMagnitude(value, locale: locale))\(suffix)"
        }
        return "\(ObserveNumericFormatter.plainNumber(value, locale: locale)) \(rawUnit)"
    }
}

/// Formats timestamps relative to an injectable reference `now` date
/// (for example, `"just now"`, `"2m ago"`, `"3h ago"`).
public enum ObserveRelativeTimestampFormatter: Sendable {
    /// Formats `date` relative to `now`, falling back to a short calendar date when `date`
    /// is 7 days or more away from `now`.
    public static func format(
        _ date: Date,
        relativeTo now: Date = Date(),
        calendar: Calendar = Calendar(identifier: .gregorian),
        timeZone: TimeZone = .gmt,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let deltaSeconds = now.timeIntervalSince(date)
        let isFuture = deltaSeconds < 0
        let elapsed = abs(deltaSeconds)

        if elapsed < 5 {
            return "just now"
        }

        let wholeSeconds = Int64(elapsed.rounded(.down))
        if wholeSeconds < 60 {
            return isFuture ? "in \(wholeSeconds)s" : "\(wholeSeconds)s ago"
        }

        let minutes = wholeSeconds / 60
        if minutes < 60 {
            return isFuture ? "in \(minutes)m" : "\(minutes)m ago"
        }

        let hours = minutes / 60
        if hours < 24 {
            return isFuture ? "in \(hours)h" : "\(hours)h ago"
        }

        let days = hours / 24
        if days < 7 {
            return isFuture ? "in \(days)d" : "\(days)d ago"
        }

        var configuredCalendar = calendar
        configuredCalendar.timeZone = timeZone

        let formatter = DateFormatter()
        formatter.calendar = configuredCalendar
        formatter.timeZone = timeZone
        formatter.locale = locale
        let sameYear =
            configuredCalendar.component(.year, from: date)
            == configuredCalendar.component(.year, from: now)
        formatter.dateFormat = sameYear ? "MMM d" : "MMM d, yyyy"
        return formatter.string(from: date)
    }
}
