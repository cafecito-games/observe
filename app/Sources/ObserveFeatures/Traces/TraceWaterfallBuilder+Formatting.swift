// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TraceWaterfallBuilder {
    /// Extracts the optional `span_id` embedded in an ``EventRecord``'s `payload.contexts.trace` object.
    public static func extractEventSpanID(from event: EventRecord) -> String? {
        guard
            let contexts = event.payload["contexts"]?.objectValue,
            let traceContext = contexts["trace"]?.objectValue,
            let rawSpanID = traceContext["span_id"]?.stringValue
        else {
            return nil
        }
        return trimmedNonEmpty(rawSpanID)
    }

    /// Abbreviates a trace or span identifier for compact monospace headers (`4f2a91be…c81`).
    public static func abbreviatedTraceID(_ traceID: String) -> String {
        let trimmed = traceID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard trimmed.count > 12 else {
            return trimmed
        }
        return "\(trimmed.prefix(8))…\(trimmed.suffix(3))"
    }

    /// Formats a millisecond duration compactly for waterfall rows (for example, `"1284 ms"`, `"3.4 ms"`, `"450 µs"`).
    public static func formatRowDuration(
        milliseconds: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard milliseconds.isFinite else {
            return "—"
        }
        let clamped = max(milliseconds, 0)
        if clamped == 0 {
            return "0 ms"
        }
        if clamped < 1 {
            return ObserveDurationFormatter.format(milliseconds: clamped, locale: locale)
        }
        if clamped >= 100 {
            return "\(Int(clamped.rounded())) ms"
        }
        if clamped >= 10 {
            let rounded = (clamped * 10).rounded() / 10
            if rounded == rounded.rounded() {
                return "\(Int(rounded)) ms"
            }
            return String(format: "%.1f ms", locale: locale, rounded)
        }
        let rounded = (clamped * 100).rounded() / 100
        if rounded == rounded.rounded() {
            return "\(Int(rounded)) ms"
        }
        return String(format: "%.2f ms", locale: locale, rounded)
    }

    /// Formats a hero trace duration matching the Trace header mockup (for example, `"1,284 ms"` or `"8.12 ms"`).
    public static func formatHeroDuration(
        milliseconds: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard milliseconds.isFinite else {
            return "—"
        }
        let clamped = max(milliseconds, 0)
        if clamped >= 10_000 {
            return ObserveDurationFormatter.format(milliseconds: clamped, locale: locale)
        }
        if clamped >= 100 {
            let formatter = NumberFormatter()
            formatter.locale = locale
            formatter.numberStyle = .decimal
            formatter.usesGroupingSeparator = true
            formatter.maximumFractionDigits = 0
            let formatted = formatter.string(from: NSNumber(value: clamped.rounded())) ?? "\(Int(clamped.rounded()))"
            return "\(formatted) ms"
        }
        return ObserveDurationFormatter.format(milliseconds: clamped, locale: locale)
    }

    /// Formats a correlated event timestamp with wall-clock time (`HH:mm:ss`) and relative recency
    /// (for example, `"13:29:50 · 2m ago"` within 7 days, or `"Dec 8 · 13:29:50"` when 7+ days away).
    public static func formatEventTimestamp(
        _ date: Date,
        relativeTo now: Date = Date(),
        calendar: Calendar = Calendar(identifier: .gregorian),
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        var configuredCalendar = calendar
        configuredCalendar.timeZone = timeZone

        let timeFormatter = DateFormatter()
        timeFormatter.calendar = configuredCalendar
        timeFormatter.timeZone = timeZone
        timeFormatter.locale = locale
        timeFormatter.dateFormat = "HH:mm:ss"
        let clockText = timeFormatter.string(from: date)

        let relativeText = ObserveRelativeTimestampFormatter.format(
            date,
            relativeTo: now,
            calendar: configuredCalendar,
            timeZone: timeZone,
            locale: locale
        )

        let elapsedDays = abs(now.timeIntervalSince(date)) / 86_400
        if elapsedDays >= 7 {
            return "\(relativeText) · \(clockText)"
        }
        return "\(clockText) · \(relativeText)"
    }
}
