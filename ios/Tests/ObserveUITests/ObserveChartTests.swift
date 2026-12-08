// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveUI
import Testing

@Suite("ObserveChart Formatting & Geometry")
struct ObserveChartTests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseDate = Date(timeIntervalSince1970: 1_765_191_600)  // 2025-12-08 11:00:00 UTC

    @Test("Multi-series stroke patterns have distinct dash lengths and cycle deterministically")
    func distinctStrokePatterns() {
        let patterns = ObserveChartStrokePattern.allCases
        #expect(patterns.count >= 6)

        let dashSignatures = patterns.map(\.dashLengths)
        #expect(Set(dashSignatures).count == patterns.count)

        #expect(ObserveChartStrokePattern.pattern(at: 0) == .solid)
        #expect(ObserveChartStrokePattern.pattern(at: 1) == .dashed)
        #expect(ObserveChartStrokePattern.pattern(at: 2) == .dotted)
        #expect(ObserveChartStrokePattern.pattern(at: patterns.count) == .solid)
        #expect(ObserveChartStrokePattern.pattern(at: -1) == patterns.last)
    }

    @Test("Chart series palette wraps cleanly for arbitrary indices")
    func seriesPaletteWraps() {
        let count = ObserveColorPalette.dark.chartSeries.count
        let darkFirst = ObserveColorPalette.dark.chartSeriesColor(at: 0)
        let darkWrapped = ObserveColorPalette.dark.chartSeriesColor(at: count)
        #expect(darkFirst == darkWrapped)

        let lightThird = ObserveColorPalette.light.chartSeriesColor(at: 2)
        let lightWrapped = ObserveColorPalette.light.chartSeriesColor(at: count + 2)
        #expect(lightThird == lightWrapped)
    }

    @Test("Value formatter produces unit-aware full strings and compact axis labels")
    func valueFormattingAcrossUnits() {
        #expect(ObserveChartValueFormatter.formatValue(1_284, unit: .milliseconds, locale: Self.posix) == "1,284 ms")
        #expect(ObserveChartValueFormatter.formatAxisTick(1_400, unit: .milliseconds, locale: Self.posix) == "1.4k")
        #expect(ObserveChartValueFormatter.formatAxisTick(700, unit: .milliseconds, locale: Self.posix) == "700")
        #expect(ObserveChartValueFormatter.formatAxisTick(0, unit: .milliseconds, locale: Self.posix) == "0")

        #expect(ObserveChartValueFormatter.formatValue(0.45, unit: .seconds, locale: Self.posix) == "450ms")
        #expect(ObserveChartValueFormatter.formatValue(12, unit: .seconds, locale: Self.posix) == "12 s")
        #expect(ObserveChartValueFormatter.formatValue(125, unit: .seconds, locale: Self.posix) == "2m 5s")
        #expect(ObserveChartValueFormatter.formatAxisTick(125, unit: .seconds, locale: Self.posix) == "2m5s")

        #expect(ObserveChartValueFormatter.formatValue(99.42, unit: .percent, locale: Self.posix) == "99.42%")
        #expect(ObserveChartValueFormatter.formatAxisTick(99.5, unit: .percent, locale: Self.posix) == "99.5%")

        #expect(ObserveChartValueFormatter.formatValue(512, unit: .bytes, locale: Self.posix) == "512 B")
        #expect(ObserveChartValueFormatter.formatValue(14_540.8, unit: .bytes, locale: Self.posix) == "14.2 KB")
        #expect(ObserveChartValueFormatter.formatValue(3_145_728, unit: .bytes, locale: Self.posix) == "3 MB")

        #expect(ObserveChartValueFormatter.formatValue(12, unit: .perSecond, locale: Self.posix) == "12/s")
        #expect(ObserveChartValueFormatter.formatValue(1_500, unit: .perSecond, locale: Self.posix) == "1.5k/s")
        #expect(ObserveChartValueFormatter.formatValue(87, unit: .perMinute, locale: Self.posix) == "87/min")
        #expect(ObserveChartValueFormatter.formatAxisTick(87, unit: .perMinute, locale: Self.posix) == "87/m")

        #expect(ObserveChartValueFormatter.formatValue(412, unit: .count, locale: Self.posix) == "412")
        #expect(ObserveChartValueFormatter.formatValue(4.2, unit: .custom("load"), locale: Self.posix) == "4.2 load")
    }

    @Test("Value formatter carries rounding cleanly across unit boundaries")
    func valueFormattingRoundingBoundaries() {
        // Seconds crossing millisecond -> second and second -> minute boundaries.
        #expect(ObserveChartValueFormatter.formatValue(0.9996, unit: .seconds, locale: Self.posix) == "1 s")
        #expect(ObserveChartValueFormatter.formatValue(59.6, unit: .seconds, locale: Self.posix) == "1m")
        #expect(ObserveChartValueFormatter.formatAxisTick(59.6, unit: .seconds, locale: Self.posix) == "1m")
        #expect(ObserveChartValueFormatter.formatValue(119.6, unit: .seconds, locale: Self.posix) == "2m")
        #expect(ObserveChartValueFormatter.formatAxisTick(119.6, unit: .seconds, locale: Self.posix) == "2m")
        #expect(ObserveChartValueFormatter.formatValue(-119.6, unit: .seconds, locale: Self.posix) == "-2m")

        // Compact magnitude carrying 999.6 -> 1k and 999_999.9 -> 1M.
        #expect(ObserveChartValueFormatter.formatAxisTick(999.6, unit: .count, locale: Self.posix) == "1k")
        #expect(ObserveChartValueFormatter.formatAxisTick(999_999.9, unit: .count, locale: Self.posix) == "1M")

        // Bytes carrying 1023.8 B -> 1 KB and 1023.96 KB -> 1 MB.
        #expect(ObserveChartValueFormatter.formatValue(1023.8, unit: .bytes, locale: Self.posix) == "1 KB")
        #expect(ObserveChartValueFormatter.formatValue(1023.96 * 1024, unit: .bytes, locale: Self.posix) == "1 MB")
    }

    @Test("Time axis chooses appropriate scale, tick density, and labels for each window duration")
    func timeAxisAcrossDurations() {
        let shortRange = Self.baseDate...Self.baseDate.addingTimeInterval(120)
        #expect(ObserveChartTimeAxis.scale(for: 120) == .seconds)
        #expect(ObserveChartTimeAxis.recommendedTickCount(for: 120) == 3)
        #expect(
            ObserveChartTimeAxis.formatTick(Self.baseDate, in: shortRange, timeZone: Self.utc, locale: Self.posix)
                == "11:00:00"
        )

        let hourRange = Self.baseDate...Self.baseDate.addingTimeInterval(3600)
        #expect(ObserveChartTimeAxis.scale(for: 3600) == .hoursAndMinutes)
        #expect(ObserveChartTimeAxis.recommendedTickCount(for: 3600) == 4)
        #expect(ObserveChartTimeAxis.recommendedTickCount(for: 3600, compact: true) == 3)
        let hourTicks = ObserveChartTimeAxis.tickDates(in: hourRange, maxTicks: 4)
        #expect(hourTicks.count == 4)
        #expect(hourTicks.first == hourRange.lowerBound)
        #expect(hourTicks.last == hourRange.upperBound)
        #expect(
            ObserveChartTimeAxis.formatTick(hourTicks[1], in: hourRange, timeZone: Self.utc, locale: Self.posix)
                == "11:20"
        )

        let thirtySixHourRange = Self.baseDate...Self.baseDate.addingTimeInterval(36 * 3600)
        #expect(ObserveChartTimeAxis.scale(for: 36 * 3600) == .dayAndTime)
        #expect(ObserveChartTimeAxis.recommendedTickCount(for: 36 * 3600) == 3)
        #expect(
            ObserveChartTimeAxis.formatTick(
                Self.baseDate,
                in: thirtySixHourRange,
                timeZone: Self.utc,
                locale: Self.posix
            ) == "Mon 11:00"
        )

        let weekRange = Self.baseDate...Self.baseDate.addingTimeInterval(7 * 86_400)
        #expect(ObserveChartTimeAxis.scale(for: 7 * 86_400) == .monthAndDay)
        #expect(ObserveChartTimeAxis.recommendedTickCount(for: 7 * 86_400) == 4)
        #expect(
            ObserveChartTimeAxis.formatTick(Self.baseDate, in: weekRange, timeZone: Self.utc, locale: Self.posix)
                == "Dec 8"
        )
    }

    @Test("Delta formatting handles positive, negative, and zero values")
    func deltaFormatting() {
        #expect(ObserveChartDelta.percentage(191, severity: .critical).label == "+191%")
        #expect(ObserveChartDelta.percentage(-1).label == "−1%")
        #expect(ObserveChartDelta.percentage(0).label == "0%")
        #expect(ObserveChartDelta.percentage(2.5, fractionDigits: 1).label == "+2.5%")
    }

    @Test("Threshold breach segments interpolate exact crossing timestamps for above and below thresholds")
    func thresholdBreachInterpolation() throws {
        let points = [
            ObserveChartPoint(timestamp: Self.baseDate, value: 600),
            ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(60), value: 1000),
            ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(120), value: 1200),
            ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(180), value: 400),
        ]

        let segments = ObserveChartGeometry.breachSegments(points: points, threshold: .above(800))
        #expect(segments.count == 1)
        let segment = try #require(segments.first)
        #expect(segment.points.count == 4)
        let firstPoint = try #require(segment.points.first)
        let lastPoint = try #require(segment.points.last)
        #expect(abs(firstPoint.timestamp.timeIntervalSince(Self.baseDate) - 30.0) < 0.001)
        #expect(firstPoint.value == 800)
        #expect(abs(lastPoint.timestamp.timeIntervalSince(Self.baseDate) - 150.0) < 0.001)
        #expect(lastPoint.value == 800)

        let crashPoints = [
            ObserveChartPoint(timestamp: Self.baseDate, value: 99.7),
            ObserveChartPoint(timestamp: Self.baseDate.addingTimeInterval(60), value: 99.3),
        ]
        let belowSegments = ObserveChartGeometry.breachSegments(
            points: crashPoints,
            threshold: .below(99.5, severity: .warning)
        )
        #expect(belowSegments.count == 1)
        #expect(abs(belowSegments[0].points[0].timestamp.timeIntervalSince(Self.baseDate) - 30.0) < 0.001)
        #expect(belowSegments[0].points[1].value == 99.3)
    }

    @Test("Y-axis domain includes threshold headroom and adapts baseline for tight high-band metrics")
    func yDomainBehavior() {
        let latencyDomain = ObserveChartGeometry.yDomain(
            values: [400, 700, 1284],
            threshold: .above(800),
            baseline: .automatic
        )
        #expect(latencyDomain.lowerBound == 0)
        #expect(latencyDomain.upperBound > 1284)

        let crashDomain = ObserveChartGeometry.yDomain(
            values: [99.42, 99.6, 99.82],
            threshold: .below(99.5),
            baseline: .automatic
        )
        #expect(crashDomain.lowerBound > 98.0)
        #expect(crashDomain.lowerBound < 99.42)
        #expect(crashDomain.upperBound > 99.82)

        let safeLatencyDomain = ObserveChartGeometry.yDomain(
            values: [200, 350, 420],
            threshold: .above(800),
            baseline: .automatic
        )
        #expect(safeLatencyDomain.upperBound > 800)

        let histDomain = ObserveChartGeometry.yDomain(values: [5, 22, 60], isHistogram: true)
        #expect(histDomain.lowerBound == 0)
        #expect(histDomain.upperBound > 60)
    }
}
