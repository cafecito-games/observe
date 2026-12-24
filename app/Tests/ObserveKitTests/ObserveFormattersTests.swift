// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("Observe Domain Formatters")
struct ObserveFormattersTests {
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let german = Locale(identifier: "de_DE")

    @Test("Formats durations across ns, µs, ms, s, m, h, d and rollover boundaries")
    func formatsDurations() {
        #expect(ObserveDurationFormatter.format(seconds: 0, locale: Self.posix) == "0s")
        #expect(ObserveDurationFormatter.format(seconds: .nan, locale: Self.posix) == "—")
        #expect(ObserveDurationFormatter.format(seconds: .infinity, locale: Self.posix) == "—")
        #expect(ObserveDurationFormatter.format(nanoseconds: 450, locale: Self.posix) == "450ns")
        #expect(ObserveDurationFormatter.format(nanoseconds: 999, locale: Self.posix) == "999ns")
        #expect(ObserveDurationFormatter.format(seconds: 0.000_012_5, locale: Self.posix) == "12.5µs")
        #expect(ObserveDurationFormatter.format(seconds: 0.000_25, locale: Self.posix) == "250µs")
        #expect(ObserveDurationFormatter.format(milliseconds: 4.25, locale: Self.posix) == "4.25ms")
        #expect(ObserveDurationFormatter.format(milliseconds: 84, locale: Self.posix) == "84ms")
        #expect(ObserveDurationFormatter.format(milliseconds: 128.4, locale: Self.posix) == "128ms")
        #expect(ObserveDurationFormatter.format(seconds: 1.25, locale: Self.posix) == "1.25s")
        #expect(ObserveDurationFormatter.format(seconds: 45.2, locale: Self.posix) == "45.2s")
        #expect(ObserveDurationFormatter.format(seconds: 120, locale: Self.posix) == "2m")
        #expect(ObserveDurationFormatter.format(seconds: 135, locale: Self.posix) == "2m 15s")
        #expect(ObserveDurationFormatter.format(seconds: 3_600, locale: Self.posix) == "1h")
        #expect(ObserveDurationFormatter.format(seconds: 5_400, locale: Self.posix) == "1h 30m")
        #expect(ObserveDurationFormatter.format(seconds: 48 * 3_600, locale: Self.posix) == "2d")
        #expect(ObserveDurationFormatter.format(seconds: 52 * 3_600, locale: Self.posix) == "2d 4h")
        #expect(ObserveDurationFormatter.format(milliseconds: -12.5, locale: Self.posix) == "-12.5ms")

        #expect(ObserveDurationFormatter.format(seconds: 0.999_99, locale: Self.posix) == "1s")
        #expect(ObserveDurationFormatter.format(seconds: 59.99, locale: Self.posix) == "1m")
        #expect(ObserveDurationFormatter.format(seconds: 1.25, locale: Self.german) == "1,25s")
    }

    @Test("Formats byte sizes across B, KB, MB, GB, TB with rollover protection")
    func formatsByteSizes() {
        #expect(ObserveByteSizeFormatter.format(bytes: Int64(0), locale: Self.posix) == "0 B")
        #expect(ObserveByteSizeFormatter.format(bytes: Double.nan, locale: Self.posix) == "—")
        #expect(ObserveByteSizeFormatter.format(bytes: Int64(512), locale: Self.posix) == "512 B")
        #expect(ObserveByteSizeFormatter.format(bytes: Int64(1_024), locale: Self.posix) == "1 KB")
        #expect(ObserveByteSizeFormatter.format(bytes: Int64(1_536), locale: Self.posix) == "1.5 KB")
        #expect(ObserveByteSizeFormatter.format(bytes: 14.2 * 1_048_576, locale: Self.posix) == "14.2 MB")
        #expect(ObserveByteSizeFormatter.format(bytes: 2.4 * 1_073_741_824, locale: Self.posix) == "2.4 GB")
        #expect(ObserveByteSizeFormatter.format(bytes: 1.2 * 1_099_511_627_776, locale: Self.posix) == "1.2 TB")
        #expect(ObserveByteSizeFormatter.format(bytes: 1023.99 * 1_024, locale: Self.posix) == "1 MB")
        #expect(ObserveByteSizeFormatter.format(bytes: -2_048.0, locale: Self.posix) == "-2 KB")
        #expect(ObserveByteSizeFormatter.format(bytes: Int64(1_536), locale: Self.german) == "1,5 KB")
    }

    @Test("Formats metric values according to wire unit strings")
    func formatsMetricValuesWithUnits() {
        #expect(ObserveMetricValueFormatter.format(.nan, unit: "ms", locale: Self.posix) == "—")
        #expect(ObserveMetricValueFormatter.format(1_284, unit: nil, locale: Self.posix) == "1,284")
        #expect(ObserveMetricValueFormatter.format(1_284, unit: "none", locale: Self.posix) == "1,284")
        #expect(ObserveMetricValueFormatter.format(42.5, unit: "millisecond", locale: Self.posix) == "42.5ms")
        #expect(ObserveMetricValueFormatter.format(1_500, unit: "ms", locale: Self.posix) == "1.5s")
        #expect(ObserveMetricValueFormatter.format(125, unit: "second", locale: Self.posix) == "2m 5s")
        #expect(ObserveMetricValueFormatter.format(2_048, unit: "byte", locale: Self.posix) == "2 KB")
        #expect(ObserveMetricValueFormatter.format(3.5, unit: "megabyte", locale: Self.posix) == "3.5 MB")
        #expect(ObserveMetricValueFormatter.format(99.4, unit: "percent", locale: Self.posix) == "99.4%")
        #expect(ObserveMetricValueFormatter.format(0.994, unit: "ratio", locale: Self.posix) == "99.4%")
        #expect(ObserveMetricValueFormatter.format(1_400, unit: "per_second", locale: Self.posix) == "1.4k/s")
        #expect(ObserveMetricValueFormatter.format(87, unit: "/min", locale: Self.posix) == "87/min")
        #expect(ObserveMetricValueFormatter.format(142, unit: "players", locale: Self.posix) == "142 players")
    }

    @Test("Formats past relative timestamps deterministically")
    func formatsPastRelativeTimestamps() {
        #expect(Self.formatRelative(-2) == "just now")
        #expect(Self.formatRelative(-12) == "12s ago")
        #expect(Self.formatRelative(-125) == "2m ago")
        #expect(Self.formatRelative(-3 * 3_600) == "3h ago")
        #expect(Self.formatRelative(-2 * 86_400) == "2d ago")
    }

    @Test("Formats future and calendar fallback timestamps deterministically")
    func formatsFutureAndCalendarRelativeTimestamps() {
        #expect(Self.formatRelative(3) == "just now")
        #expect(Self.formatRelative(300) == "in 5m")
        #expect(Self.formatRelative(-10 * 86_400) == "Nov 27")
        #expect(Self.formatRelative(-400 * 86_400) == "Nov 2, 2024")
    }

    private static func formatRelative(_ offsetSeconds: TimeInterval) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        let now = Date(timeIntervalSince1970: 1_765_108_800)
        return ObserveRelativeTimestampFormatter.format(
            now.addingTimeInterval(offsetSeconds),
            relativeTo: now,
            calendar: calendar,
            timeZone: .gmt,
            locale: Self.posix
        )
    }
}
