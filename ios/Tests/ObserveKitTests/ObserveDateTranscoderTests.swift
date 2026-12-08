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
        #expect(throws: DecodingError.self) {
            _ = try transcoder.decode("not-a-timestamp")
        }
        #expect(throws: DecodingError.self) {
            _ = try transcoder.decode("2026-12-07T12:00:00.abcZ")
        }
    }
}
