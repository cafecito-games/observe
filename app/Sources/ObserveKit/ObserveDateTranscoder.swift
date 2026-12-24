// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import OpenAPIRuntime

/// RFC 3339 date transcoder compatible with Go's `time.RFC3339Nano` responses and query parameters.
///
/// Decodes RFC 3339 timestamps with or without fractional seconds (1 to 9 fractional digits)
/// as well as numeric Unix epoch seconds, and encodes `Date` values to canonical UTC RFC 3339.
internal struct ObserveDateTranscoder: DateTranscoder, Sendable {
    private static let unixToReferenceDateOffsetSeconds: Int64 = 978_307_200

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
        if let parsed = Self.parseRFC3339(dateString) {
            return parsed
        }
        let trimmed = dateString.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed != dateString, let parsed = Self.parseRFC3339(trimmed) {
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

    internal static func parseRFC3339(_ input: String) -> Date? {
        guard let exact = parseRFC3339Exact(input, allowExtraFractionalDigits: true) else {
            return nil
        }
        let referenceSeconds = exact.unixSeconds - unixToReferenceDateOffsetSeconds
        return Date(
            timeIntervalSinceReferenceDate: Double(referenceSeconds) + Double(exact.nanoseconds) / 1_000_000_000
        )
    }

    internal static func parseRFC3339Exact(
        _ input: String,
        allowExtraFractionalDigits: Bool = false
    ) -> TraceCoverageTimestamp? {
        if let parsed = input.utf8.withContiguousStorageIfAvailable({ buffer in
            parseRFC3339Components(buffer, allowExtraFractionalDigits: allowExtraFractionalDigits)
        }) {
            return parsed
        }
        let copiedBytes = Array(input.utf8)
        return copiedBytes.withUnsafeBufferPointer { buffer in
            parseRFC3339Components(buffer, allowExtraFractionalDigits: allowExtraFractionalDigits)
        }
    }

    private static func parseRFC3339Components(
        _ bytes: UnsafeBufferPointer<UInt8>,
        allowExtraFractionalDigits: Bool
    ) -> TraceCoverageTimestamp? {
        guard
            bytes.count >= 20,
            bytes[4] == 0x2D,
            bytes[7] == 0x2D,
            bytes[10] == 0x54 || bytes[10] == 0x74,
            bytes[13] == 0x3A,
            bytes[16] == 0x3A,
            let year = parseFourDigits(bytes, at: 0),
            let month = parseTwoDigits(bytes, at: 5),
            let day = parseTwoDigits(bytes, at: 8),
            let hour = parseTwoDigits(bytes, at: 11),
            let minute = parseTwoDigits(bytes, at: 14),
            let second = parseTwoDigits(bytes, at: 17),
            month >= 1, month <= 12,
            day >= 1, day <= daysInMonth(year: year, month: month),
            hour <= 23, minute <= 59, second <= 59,
            let (nanoseconds, timezoneIndex) = parseFractionalNanoseconds(
                bytes,
                startingAt: 19,
                allowExtraFractionalDigits: allowExtraFractionalDigits
            ),
            let offsetSeconds = parseTimezoneOffset(bytes, startingAt: timezoneIndex)
        else {
            return nil
        }

        let unixDays = daysFromCivil(year: year, month: month, day: day)
        let localSeconds = unixDays * 86_400 + Int64(hour) * 3_600 + Int64(minute) * 60 + Int64(second)
        return TraceCoverageTimestamp(
            unixSeconds: localSeconds - offsetSeconds,
            nanoseconds: Int32(nanoseconds)
        )
    }

    private static func parseFractionalNanoseconds(
        _ bytes: UnsafeBufferPointer<UInt8>,
        startingAt startIndex: Int,
        allowExtraFractionalDigits: Bool
    ) -> (nanoseconds: Int64, nextIndex: Int)? {
        guard bytes[startIndex] == 0x2E else {
            return (0, startIndex)
        }
        var index = startIndex + 1
        var nanoseconds: Int64 = 0
        var scale: Int64 = 100_000_000
        var digitCount = 0
        while index < bytes.count, let digit = asciiDigit(bytes[index]) {
            if scale > 0 {
                nanoseconds += Int64(digit) * scale
                scale /= 10
            } else if !allowExtraFractionalDigits {
                return nil
            }
            digitCount += 1
            index += 1
        }
        guard digitCount > 0, index < bytes.count else {
            return nil
        }
        return (nanoseconds, index)
    }

    private static func parseTimezoneOffset(
        _ bytes: UnsafeBufferPointer<UInt8>,
        startingAt index: Int
    ) -> Int64? {
        let indicator = bytes[index]
        if indicator == 0x5A || indicator == 0x7A {
            return index + 1 == bytes.count ? 0 : nil
        }
        guard indicator == 0x2B || indicator == 0x2D else {
            return nil
        }
        guard
            index + 6 == bytes.count,
            bytes[index + 3] == 0x3A,
            let offsetHour = parseTwoDigits(bytes, at: index + 1),
            let offsetMinute = parseTwoDigits(bytes, at: index + 4),
            offsetHour <= 23,
            offsetMinute <= 59
        else {
            return nil
        }
        let magnitude = Int64(offsetHour * 3_600 + offsetMinute * 60)
        return indicator == 0x2D ? -magnitude : magnitude
    }

    @inline(__always)
    private static func asciiDigit(_ byte: UInt8) -> Int? {
        guard byte >= 0x30, byte <= 0x39 else {
            return nil
        }
        return Int(byte - 0x30)
    }

    @inline(__always)
    private static func parseTwoDigits(_ bytes: UnsafeBufferPointer<UInt8>, at offset: Int) -> Int? {
        guard let tens = asciiDigit(bytes[offset]), let ones = asciiDigit(bytes[offset + 1]) else {
            return nil
        }
        return tens * 10 + ones
    }

    @inline(__always)
    private static func parseFourDigits(_ bytes: UnsafeBufferPointer<UInt8>, at offset: Int) -> Int? {
        guard
            let thousands = asciiDigit(bytes[offset]),
            let hundreds = asciiDigit(bytes[offset + 1]),
            let tens = asciiDigit(bytes[offset + 2]),
            let ones = asciiDigit(bytes[offset + 3])
        else {
            return nil
        }
        return thousands * 1_000 + hundreds * 100 + tens * 10 + ones
    }

    private static func daysInMonth(year: Int, month: Int) -> Int {
        switch month {
        case 1, 3, 5, 7, 8, 10, 12:
            return 31
        case 4, 6, 9, 11:
            return 30
        case 2:
            let isLeap = (year % 4 == 0 && year % 100 != 0) || (year % 400 == 0)
            return isLeap ? 29 : 28
        default:
            return 0
        }
    }

    private static func daysFromCivil(year: Int, month: Int, day: Int) -> Int64 {
        let adjustedYear = month <= 2 ? year - 1 : year
        let era = (adjustedYear >= 0 ? adjustedYear : adjustedYear - 399) / 400
        let yearOfEra = adjustedYear - era * 400
        let shiftedMonth = month > 2 ? month - 3 : month + 9
        let dayOfYear = (153 * shiftedMonth + 2) / 5 + day - 1
        let dayOfEra = yearOfEra * 365 + yearOfEra / 4 - yearOfEra / 100 + dayOfYear
        return Int64(era) * 146_097 + Int64(dayOfEra) - 719_468
    }
}
