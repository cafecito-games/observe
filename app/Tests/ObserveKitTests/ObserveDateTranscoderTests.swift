// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("ObserveDateTranscoder")
struct ObserveDateTranscoderTests {
    private let transcoder = ObserveDateTranscoder()

    @Test("Decodes RFC 3339 timestamps with 0, 1, 3, 6, and 9 fractional digits and offsets")
    func decodesGoRFC3339NanoVariants() throws {
        let whole = try transcoder.decode("2026-12-07T12:00:00Z")
        let oneDigit = try transcoder.decode("2026-12-07T12:00:00.5Z")
        let millis = try transcoder.decode("2026-12-07T12:00:00.125Z")
        let micros = try transcoder.decode("2026-12-07T12:00:00.125000Z")
        let nanos = try transcoder.decode("2026-12-07T12:00:00.125000000Z")
        let withOffset = try transcoder.decode("2026-12-07T14:00:00.125000000+02:00")
        let epochSeconds = try transcoder.decode(String(whole.timeIntervalSince1970))

        #expect(abs(oneDigit.timeIntervalSince(whole) - 0.5) < 0.000_001)
        #expect(abs(millis.timeIntervalSince(whole) - 0.125) < 0.000_001)
        #expect(abs(micros.timeIntervalSince(millis)) < 0.000_001)
        #expect(abs(nanos.timeIntervalSince(millis)) < 0.000_001)
        #expect(abs(withOffset.timeIntervalSince(millis)) < 0.000_001)
        #expect(abs(epochSeconds.timeIntervalSince(whole)) < 0.000_001)
    }

    @Test("Round-trips encoded UTC RFC 3339 timestamps")
    func roundTripsEncodedDates() throws {
        let wholeDate = Date(timeIntervalSince1970: 1_765_108_800)
        let wholeEncoded = try transcoder.encode(wholeDate)
        #expect(wholeEncoded.hasSuffix("Z"))
        let wholeDecoded = try transcoder.decode(wholeEncoded)
        #expect(abs(wholeDecoded.timeIntervalSince(wholeDate)) < 0.001)

        let fractionalDate = Date(timeIntervalSince1970: 1_765_108_800.25)
        let fractionalEncoded = try transcoder.encode(fractionalDate)
        #expect(fractionalEncoded.contains("."))
        let fractionalDecoded = try transcoder.decode(fractionalEncoded)
        #expect(abs(fractionalDecoded.timeIntervalSince(fractionalDate)) < 0.001)
    }

    @Test("Rejects invalid timestamp strings")
    func rejectsInvalidTimestamps() {
        let invalidInputs = [
            "",
            "   ",
            "not-a-timestamp",
            "2026-12-07T12:00:00.abcZ",
            "2026-12-07T12:00:00.Z",
            "2026-12-07T12:00:00",
            "2026-12-07 12:00:00Z",
            "2026-12-07T12:00:00+0200",
            "2026-12-07T12:00:00+24:00",
            "2026-12-07T12:00:00-05:60",
            "2026-12-07T12:00:00Zextra",
            "2026-12-07T24:00:00Z",
            "2026-12-07T12:60:00Z",
            "2026-12-07T12:00:60Z",
            "2026-00-10T00:00:00Z",
            "2026-13-01T00:00:00Z",
            "2026-01-00T00:00:00Z",
            "2026-04-31T00:00:00Z",
            "2025-02-29T00:00:00Z",
            "2100-02-29T00:00:00Z",
            "2026/12/07T12:00:00Z",
            "2026-12-07T12-00-00Z",
        ]

        for invalid in invalidInputs {
            #expect(ObserveDateTranscoder.parseRFC3339(invalid) == nil, "Expected nil for \(invalid)")
            #expect(throws: DecodingError.self) {
                _ = try transcoder.decode(invalid)
            }
        }
    }

    @Test("Parses 1 through 9 fractional digits with full nanosecond precision")
    func parsesAllFractionalDigitLengths() throws {
        let baseDate = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-07T12:00:00Z"))
        let fractionalCases: [(String, Double)] = [
            ("2026-12-07T12:00:00.1Z", 0.1),
            ("2026-12-07T12:00:00.12Z", 0.12),
            ("2026-12-07T12:00:00.123Z", 0.123),
            ("2026-12-07T12:00:00.1234Z", 0.1234),
            ("2026-12-07T12:00:00.12345Z", 0.12345),
            ("2026-12-07T12:00:00.123456Z", 0.123456),
            ("2026-12-07T12:00:00.1234567Z", 0.1234567),
            ("2026-12-07T12:00:00.12345678Z", 0.12345678),
            ("2026-12-07T12:00:00.123456789Z", 0.123456789),
            ("2026-12-07T12:00:00.000000500Z", 0.0000005),
        ]

        for (raw, expectedOffset) in fractionalCases {
            let parsed = try #require(ObserveDateTranscoder.parseRFC3339(raw))
            let actualOffset = parsed.timeIntervalSince(baseDate)
            #expect(abs(actualOffset - expectedOffset) < 1e-6, "Mismatch for \(raw)")
        }
    }

    @Test("Parses timezone offsets, lowercase separators, leap years, and epoch boundaries")
    func parsesOffsetsLeapYearsAndEpochs() throws {
        let utcReference = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-08T15:25:14.203316084Z"))
        let minusFive = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-08T10:25:14.203316084-05:00"))
        let plusFiveThirty = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-08T20:55:14.203316084+05:30"))
        let lowercase = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-08t15:25:14.203316084z"))
        let minusZero = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-08T15:25:14.203316084-00:00"))
        let plusZero = try #require(ObserveDateTranscoder.parseRFC3339("2026-12-08T15:25:14.203316084+00:00"))
        let padded = try transcoder.decode("  2026-12-08T15:25:14.203316084Z  ")

        #expect(abs(minusFive.timeIntervalSince(utcReference)) < 1e-6)
        #expect(abs(plusFiveThirty.timeIntervalSince(utcReference)) < 1e-6)
        #expect(abs(lowercase.timeIntervalSince(utcReference)) < 1e-6)
        #expect(abs(minusZero.timeIntervalSince(utcReference)) < 1e-6)
        #expect(abs(plusZero.timeIntervalSince(utcReference)) < 1e-6)
        #expect(abs(padded.timeIntervalSince(utcReference)) < 1e-6)

        let unixEpoch = try #require(ObserveDateTranscoder.parseRFC3339("1970-01-01T00:00:00Z"))
        #expect(unixEpoch.timeIntervalSince1970 == 0)

        let preEpoch = try #require(ObserveDateTranscoder.parseRFC3339("1969-12-31T23:59:59Z"))
        #expect(preEpoch.timeIntervalSince1970 == -1)

        let leap2024 = try #require(ObserveDateTranscoder.parseRFC3339("2024-02-29T23:59:59Z"))
        let march2024 = try #require(ObserveDateTranscoder.parseRFC3339("2024-03-01T00:00:00Z"))
        #expect(march2024.timeIntervalSince(leap2024) == 1)

        let leap2000 = try #require(ObserveDateTranscoder.parseRFC3339("2000-02-29T00:00:00Z"))
        let march2000 = try #require(ObserveDateTranscoder.parseRFC3339("2000-03-01T00:00:00Z"))
        #expect(march2000.timeIntervalSince(leap2000) == 86_400)
    }
}
