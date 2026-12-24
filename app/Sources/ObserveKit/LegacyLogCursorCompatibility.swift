// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

/// Backward compatibility for `GET /v1/logs` responses produced by servers that predate the
/// opaque keyset pagination cursor and still serialize `next_cursor` as a JSON integer holding
/// Unix nanoseconds.
///
/// The current contract types `next_cursor` as a string, so generated decoding rejects the legacy
/// integer before any domain validation runs and the Logs screen cannot render even its first page.
/// This mirrors `sdk/go/client`'s `decodeWireLogCursor` so both first-party clients accept the same
/// server versions: a non-negative JSON integer that fits in `Int64` becomes its exact decimal
/// string, zero becomes an empty continuation, and every other shape is rejected.
///
/// Normalization is a targeted byte rewrite of the top-level `next_cursor` member only. No other
/// value is reparsed or reserialized, so nanosecond timestamps, record identifiers, and nested log
/// attributes — including an attribute that happens to be named `next_cursor` — survive verbatim.
internal enum LegacyLogCursorCompatibility {
    /// Wire field carrying the log pagination continuation token.
    internal static let cursorFieldName = "next_cursor"

    private static let quotedCursorField = Data("\"\(cursorFieldName)\"".utf8)
    private static let maxReportedTokenLength = 64

    /// Returns `data` with any top-level numeric `next_cursor` replaced by its exact decimal string.
    ///
    /// Returns `data` unchanged when the payload carries no top-level `next_cursor`, when that
    /// member is already a string or `null`, or when the payload is not a well-formed JSON object
    /// (in which case the real decoder produces the authoritative error).
    ///
    /// - Throws: ``DecodingError/dataCorrupted(_:)`` naming `next_cursor` when the member holds a
    ///   negative, fractional, exponent-form, leading-zero, or out-of-range number, or a boolean,
    ///   array, or object.
    internal static func normalizingLogPageCursor(in data: Data) throws -> Data {
        guard data.range(of: quotedCursorField) != nil else {
            return data
        }
        let bytes = [UInt8](data)
        var scanner = TopLevelObjectScanner(bytes: bytes)
        guard let cursorValueRanges = scanner.scanCursorValueRanges(), !cursorValueRanges.isEmpty else {
            return data
        }

        var replacements: [(range: Range<Int>, literal: String)] = []
        for range in cursorValueRanges {
            guard let literal = try normalizedCursorLiteral(bytes: bytes, range: range) else {
                continue
            }
            replacements.append((range, literal))
        }
        guard !replacements.isEmpty else {
            return data
        }

        var normalized = Data()
        normalized.reserveCapacity(bytes.count + replacements.count * 2)
        var copied = bytes.startIndex
        for replacement in replacements {
            normalized.append(contentsOf: bytes[copied..<replacement.range.lowerBound])
            normalized.append(contentsOf: Array(replacement.literal.utf8))
            copied = replacement.range.upperBound
        }
        normalized.append(contentsOf: bytes[copied...])
        return normalized
    }

    /// Returns the JSON string literal replacing a legacy numeric cursor token, or `nil` when the
    /// token is already contract-shaped and must be preserved byte for byte.
    private static func normalizedCursorLiteral(bytes: [UInt8], range: Range<Int>) throws -> String? {
        guard let token = String(bytes: bytes[range], encoding: .utf8) else {
            throw malformedCursorError(token: "non-UTF-8 bytes")
        }
        if token.hasPrefix("\"") || token == "null" {
            return nil
        }
        guard
            !token.isEmpty,
            token.allSatisfy({ $0.isASCII && $0.isNumber }),
            token == "0" || !token.hasPrefix("0"),
            let nanoseconds = Int64(token)
        else {
            throw malformedCursorError(token: token)
        }
        // Zero is the legacy "no older page" sentinel; an empty token fails domain validation when
        // has_more is true and stops pagination otherwise, exactly as a missing cursor does.
        return nanoseconds == 0 ? "\"\"" : "\"\(nanoseconds)\""
    }

    private static func malformedCursorError(token: String) -> DecodingError {
        DecodingError.dataCorrupted(
            DecodingError.Context(
                codingPath: [CursorCodingKey.nextCursor],
                debugDescription: """
                    Expected a string or a non-negative integer no larger than \(Int64.max), \
                    found \(describeToken(token))
                    """
            )
        )
    }

    private static func describeToken(_ token: String) -> String {
        guard token.count > maxReportedTokenLength else {
            return token
        }
        return String(token.prefix(maxReportedTokenLength)) + "..."
    }

    private enum CursorCodingKey: String, CodingKey {
        case nextCursor = "next_cursor"
    }
}

/// Minimal non-recursive JSON reader locating the byte ranges of the top-level `next_cursor`
/// member values of an object payload, without decoding or reserializing any other value.
private struct TopLevelObjectScanner {
    private let bytes: [UInt8]
    private var index: Int

    private enum ASCII {
        static let space: UInt8 = 0x20
        static let tab: UInt8 = 0x09
        static let newline: UInt8 = 0x0A
        static let carriageReturn: UInt8 = 0x0D
        static let quote: UInt8 = 0x22
        static let backslash: UInt8 = 0x5C
        static let colon: UInt8 = 0x3A
        static let comma: UInt8 = 0x2C
        static let objectOpen: UInt8 = 0x7B
        static let objectClose: UInt8 = 0x7D
        static let arrayOpen: UInt8 = 0x5B
        static let arrayClose: UInt8 = 0x5D
    }

    init(bytes: [UInt8]) {
        self.bytes = bytes
        self.index = bytes.startIndex
    }

    /// Returns the value byte ranges of every top-level `next_cursor` member, or `nil` when the
    /// payload is not a single well-formed JSON object.
    mutating func scanCursorValueRanges() -> [Range<Int>]? {
        skipWhitespace()
        guard current == ASCII.objectOpen else {
            return nil
        }
        index += 1

        var ranges: [Range<Int>] = []
        skipWhitespace()
        if current == ASCII.objectClose {
            index += 1
            return atEndIgnoringWhitespace() ? ranges : nil
        }

        while true {
            skipWhitespace()
            guard current == ASCII.quote, let keyRange = skipString() else {
                return nil
            }
            skipWhitespace()
            guard current == ASCII.colon else {
                return nil
            }
            index += 1
            skipWhitespace()
            let valueStart = index
            guard skipValue() else {
                return nil
            }
            if matchesCursorField(keyRange) {
                ranges.append(valueStart..<index)
            }
            skipWhitespace()
            if current == ASCII.comma {
                index += 1
                continue
            }
            if current == ASCII.objectClose {
                index += 1
                return atEndIgnoringWhitespace() ? ranges : nil
            }
            return nil
        }
    }

    private var current: UInt8? {
        index < bytes.endIndex ? bytes[index] : nil
    }

    private mutating func skipWhitespace() {
        while let byte = current, Self.isWhitespace(byte) {
            index += 1
        }
    }

    private static func isWhitespace(_ byte: UInt8) -> Bool {
        byte == ASCII.space || byte == ASCII.tab || byte == ASCII.newline || byte == ASCII.carriageReturn
    }

    private mutating func atEndIgnoringWhitespace() -> Bool {
        skipWhitespace()
        return index == bytes.endIndex
    }

    /// Consumes a string literal starting at the opening quote and returns the range of its
    /// contents, excluding both quotes.
    private mutating func skipString() -> Range<Int>? {
        guard current == ASCII.quote else {
            return nil
        }
        index += 1
        let contentStart = index
        while let byte = current {
            if byte == ASCII.backslash {
                index += 2
                continue
            }
            if byte == ASCII.quote {
                let contentEnd = index
                index += 1
                return contentStart..<min(contentEnd, bytes.endIndex)
            }
            index += 1
        }
        return nil
    }

    /// Consumes one JSON value, leaving `index` just past its last byte.
    private mutating func skipValue() -> Bool {
        guard let byte = current else {
            return false
        }
        if byte == ASCII.quote {
            return skipString() != nil
        }
        if byte == ASCII.objectOpen || byte == ASCII.arrayOpen {
            return skipContainer()
        }
        return skipScalarToken()
    }

    private mutating func skipContainer() -> Bool {
        var depth = 0
        while let byte = current {
            switch byte {
            case ASCII.objectOpen, ASCII.arrayOpen:
                depth += 1
                index += 1
            case ASCII.objectClose, ASCII.arrayClose:
                depth -= 1
                index += 1
                if depth == 0 {
                    return true
                }
                if depth < 0 {
                    return false
                }
            case ASCII.quote:
                guard skipString() != nil else {
                    return false
                }
            default:
                index += 1
            }
        }
        return false
    }

    /// Consumes a number, `true`, `false`, or `null` token up to the next structural byte.
    private mutating func skipScalarToken() -> Bool {
        let start = index
        while let byte = current, !Self.isTokenTerminator(byte) {
            index += 1
        }
        return index > start
    }

    private static func isTokenTerminator(_ byte: UInt8) -> Bool {
        byte == ASCII.comma || byte == ASCII.objectClose || byte == ASCII.arrayClose || isWhitespace(byte)
    }

    private func matchesCursorField(_ keyRange: Range<Int>) -> Bool {
        let fieldBytes = Array(LegacyLogCursorCompatibility.cursorFieldName.utf8)
        guard keyRange.count == fieldBytes.count else {
            return false
        }
        return Array(bytes[keyRange]) == fieldBytes
    }
}

/// `ClientTransport` decorator rewriting the legacy numeric `next_cursor` of successful
/// `GET /v1/logs` responses into the contract's string form before generated decoding runs.
///
/// Scoped to `queryLogs` successes so trace pagination, live SSE frames, and error payloads keep
/// their existing decoding and classification behavior.
internal struct LegacyLogCursorTransport: ClientTransport, Sendable {
    private let underlying: any ClientTransport

    internal init(underlying: any ClientTransport) {
        self.underlying = underlying
    }

    internal func send(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        let (response, responseBody) = try await underlying.send(
            request,
            body: body,
            baseURL: baseURL,
            operationID: operationID
        )
        guard operationID == Operations.queryLogs.id,
            (200..<300).contains(response.status.code),
            let responseBody
        else {
            return (response, responseBody)
        }

        // Generated decoding already buffers this exact payload to decode it, so collecting it
        // here imposes no response ceiling the client did not already have.
        let data = try await Data(collecting: responseBody, upTo: .max)
        let normalized = try LegacyLogCursorCompatibility.normalizingLogPageCursor(in: data)
        guard normalized != data else {
            return (response, HTTPBody(data))
        }
        var rewritten = response
        if rewritten.headerFields[.contentLength] != nil {
            rewritten.headerFields[.contentLength] = String(normalized.count)
        }
        return (rewritten, HTTPBody(normalized))
    }
}
