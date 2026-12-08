// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

/// RFC 3339 date transcoder compatible with Go's `time.RFC3339Nano` responses and query parameters.
///
/// Decodes RFC 3339 timestamps with or without fractional seconds (1 to 9 fractional digits)
/// as well as numeric Unix epoch seconds, and encodes `Date` values to canonical UTC RFC 3339.
internal struct ObserveDateTranscoder: DateTranscoder, Sendable {
    internal func encode(_ date: Date) throws -> String {
        let interval = date.timeIntervalSince1970
        let hasSubsecond = interval.truncatingRemainder(dividingBy: 1) != 0
        if hasSubsecond {
            return date.formatted(
                Date.ISO8601FormatStyle(includingFractionalSeconds: true, timeZone: .gmt)
            )
        }
        return date.formatted(
            Date.ISO8601FormatStyle(includingFractionalSeconds: false, timeZone: .gmt)
        )
    }

    internal func decode(_ dateString: String) throws -> Date {
        let trimmed = dateString.trimmingCharacters(in: .whitespacesAndNewlines)
        if let parsed = Self.parseRFC3339(trimmed) {
            return parsed
        }
        if let epochSeconds = Double(trimmed), epochSeconds.isFinite {
            return Date(timeIntervalSince1970: epochSeconds)
        }
        throw DecodingError.dataCorrupted(
            DecodingError.Context(
                codingPath: [],
                debugDescription: "Invalid RFC 3339 timestamp: \(dateString)"
            )
        )
    }

    private static func parseRFC3339(_ input: String) -> Date? {
        guard !input.isEmpty else {
            return nil
        }

        // Normalize variable-length fractional seconds (e.g. `.5Z`, `.123456789Z`) so
        // Foundation's ISO8601FormatStyle handles Go's RFC3339Nano output reliably.
        if let dotIndex = input.firstIndex(of: ".") {
            let afterDot = input.index(after: dotIndex)
            let fractionEnd =
                input[afterDot...].firstIndex { character in
                    character == "Z" || character == "z" || character == "+" || character == "-"
                } ?? input.endIndex

            let fraction = input[afterDot..<fractionEnd]
            guard !fraction.isEmpty, fraction.allSatisfy(\.isASCII), fraction.allSatisfy(\.isNumber) else {
                return nil
            }

            let basePrefix = input[..<dotIndex]
            let timezoneSuffix = input[fractionEnd...]
            let wholeSecondsString = String(basePrefix) + String(timezoneSuffix)

            guard
                let wholeDate = try? Date.ISO8601FormatStyle(includingFractionalSeconds: false).parse(
                    wholeSecondsString)
            else {
                return nil
            }

            let paddedNanosString = fraction.prefix(9).padding(toLength: 9, withPad: "0", startingAt: 0)
            guard let nanoseconds = Double(paddedNanosString) else {
                return nil
            }
            return wholeDate.addingTimeInterval(nanoseconds / 1_000_000_000)
        }

        return try? Date.ISO8601FormatStyle(includingFractionalSeconds: false).parse(input)
    }
}
