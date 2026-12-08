// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@Suite("TimeRange")
struct TimeRangeTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_108_800)

    private struct PresetCase {
        let range: TimeRange
        let expectedDuration: TimeInterval
        let expectedStep: TimeInterval
        let expectedStepString: String
        let expectedLabel: String
    }

    private static let presetCases: [PresetCase] = [
        PresetCase(
            range: .last15Minutes,
            expectedDuration: 15 * 60,
            expectedStep: 10,
            expectedStepString: "10s",
            expectedLabel: "15m"
        ),
        PresetCase(
            range: .last1Hour,
            expectedDuration: 60 * 60,
            expectedStep: 60,
            expectedStepString: "1m0s",
            expectedLabel: "1h"
        ),
        PresetCase(
            range: .last6Hours,
            expectedDuration: 6 * 60 * 60,
            expectedStep: 60,
            expectedStepString: "1m0s",
            expectedLabel: "6h"
        ),
        PresetCase(
            range: .last24Hours,
            expectedDuration: 24 * 60 * 60,
            expectedStep: 5 * 60,
            expectedStepString: "5m0s",
            expectedLabel: "24h"
        ),
        PresetCase(
            range: .last7Days,
            expectedDuration: 7 * 24 * 60 * 60,
            expectedStep: 60 * 60,
            expectedStepString: "1h0m0s",
            expectedLabel: "7d"
        ),
    ]

    @Test("Resolves relative presets to exact from, to, and auto-selected Go step strings")
    func resolvesRelativePresetsWithDefaultStep() {
        #expect(TimeRange.standardPresets.count == Self.presetCases.count)

        for testCase in Self.presetCases {
            let params = testCase.range.queryParameters(now: Self.fixedNow)
            #expect(params.to == Self.fixedNow)
            #expect(params.from == Self.fixedNow.addingTimeInterval(-testCase.expectedDuration))
            #expect(params.duration == testCase.expectedDuration)
            #expect(params.step == testCase.expectedStep)
            #expect(params.stepParameter == testCase.expectedStepString)
            #expect(testCase.range.shortLabel == testCase.expectedLabel)
        }
    }

    @Test("Resolves arbitrary relative durations and selects step across threshold boundaries")
    func resolvesArbitraryRelativeBoundaries() {
        let justOver15m = TimeRange.relative(15 * 60 + 1).queryParameters(now: Self.fixedNow)
        #expect(justOver15m.step == 60)
        #expect(justOver15m.stepParameter == "1m0s")

        let justOver6h = TimeRange.relative(6 * 60 * 60 + 1).queryParameters(now: Self.fixedNow)
        #expect(justOver6h.step == 5 * 60)
        #expect(justOver6h.stepParameter == "5m0s")

        let justOver24h = TimeRange.relative(24 * 60 * 60 + 1).queryParameters(now: Self.fixedNow)
        #expect(justOver24h.step == 60 * 60)
        #expect(justOver24h.stepParameter == "1h0m0s")

        let fiveMinutes = TimeRange.relative(5 * 60).queryParameters(now: Self.fixedNow)
        #expect(fiveMinutes.step == 10)
        #expect(fiveMinutes.stepParameter == "10s")
        #expect(TimeRange.relative(5 * 60).shortLabel == "5m")
        #expect(TimeRange.relative(45).shortLabel == "45s")
    }

    @Test("Resolves absolute ranges, normalizes reversed bounds, and respects step overrides")
    func resolvesAbsoluteRangesAndStepOverrides() {
        let start = Self.fixedNow.addingTimeInterval(-3 * 60 * 60)
        let end = Self.fixedNow.addingTimeInterval(-1 * 60 * 60)
        let range = TimeRange.absolute(from: start, to: end)

        let autoParams = range.queryParameters(now: Self.fixedNow)
        #expect(autoParams.from == start)
        #expect(autoParams.to == end)
        #expect(autoParams.duration == 2 * 60 * 60)
        #expect(autoParams.step == 60)
        #expect(autoParams.stepParameter == "1m0s")
        #expect(range.shortLabel == "Custom")

        let overridden = range.queryParameters(now: Self.fixedNow, step: 90)
        #expect(overridden.step == 90)
        #expect(overridden.stepParameter == "1m30s")

        // Step overrides below the API's 10s minimum are clamped to 10s.
        let clamped = range.queryParameters(now: Self.fixedNow, step: 3)
        #expect(clamped.step == TimeRange.minimumStep)
        #expect(clamped.stepParameter == "10s")

        // Reversed bounds are normalized deterministically.
        let reversed = TimeRange.absolute(from: end, to: start).queryParameters(now: Self.fixedNow)
        #expect(reversed.from == start)
        #expect(reversed.to == end)
    }

    @Test("Formats Go durations accurately across sub-second, minute, hour, and multi-day spans")
    func formatsGoDurations() {
        #expect(TimeRange.formatGoDuration(0) == "0s")
        #expect(TimeRange.formatGoDuration(.nan) == "0s")
        #expect(TimeRange.formatGoDuration(0.000_000_5) == "500ns")
        #expect(TimeRange.formatGoDuration(0.000_25) == "250µs")
        #expect(TimeRange.formatGoDuration(0.5) == "500ms")
        #expect(TimeRange.formatGoDuration(1.5) == "1.5s")
        #expect(TimeRange.formatGoDuration(10) == "10s")
        #expect(TimeRange.formatGoDuration(15) == "15s")
        #expect(TimeRange.formatGoDuration(60) == "1m0s")
        #expect(TimeRange.formatGoDuration(90) == "1m30s")
        #expect(TimeRange.formatGoDuration(300) == "5m0s")
        #expect(TimeRange.formatGoDuration(3_600) == "1h0m0s")
        #expect(TimeRange.formatGoDuration(5_415) == "1h30m15s")
        #expect(TimeRange.formatGoDuration(7 * 24 * 3_600) == "168h0m0s")
        #expect(TimeRange.formatGoDuration(-60) == "-1m0s")
    }

    @Test("Supports Codable and Hashable round trips for both relative and absolute cases")
    func supportsCodableAndHashable() throws {
        let encoder = JSONEncoder()
        let decoder = JSONDecoder()

        let relativeOriginal = TimeRange.last6Hours
        let relativeDecoded = try decoder.decode(TimeRange.self, from: encoder.encode(relativeOriginal))
        #expect(relativeDecoded == relativeOriginal)

        let absoluteOriginal = TimeRange.absolute(
            from: Self.fixedNow.addingTimeInterval(-600),
            to: Self.fixedNow
        )
        let absoluteDecoded = try decoder.decode(TimeRange.self, from: encoder.encode(absoluteOriginal))
        #expect(absoluteDecoded == absoluteOriginal)

        let set: Set<TimeRange> = [relativeOriginal, absoluteOriginal, .last6Hours]
        #expect(set.count == 2)
    }
}
