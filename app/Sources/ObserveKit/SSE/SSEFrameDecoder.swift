// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// A single decoded Server-Sent Events (SSE) frame.
public struct SSEEvent: Sendable, Hashable {
    /// Optional `event:` field value (`nil` when omitted by the server).
    public let event: String?
    /// Joined `data:` payload lines separated by `"\n"`.
    public let data: String
    /// Most recent `id:` field value active when this event was dispatched.
    public let id: String?
    /// Most recent valid `retry:` duration in milliseconds, if advertised by the server.
    public let retryMilliseconds: Int?

    public init(
        event: String? = nil,
        data: String,
        id: String? = nil,
        retryMilliseconds: Int? = nil
    ) {
        self.event = event
        self.data = data
        self.id = id
        self.retryMilliseconds = retryMilliseconds
    }
}

/// Incremental byte-oriented WHATWG Server-Sent Events frame decoder.
///
/// Buffers raw bytes per line until a line terminator (`\r\n`, `\n`, or `\r`) arrives so frames
/// split arbitrarily across chunk boundaries—including mid-field names, mid-UTF-8 multibyte
/// sequences, and CRLF pairs split across chunks—decode identically to unchunked streams.
public struct SSEFrameDecoder: Sendable {
    /// Default upper bound (4 MiB) on buffered bytes for a single unfinished SSE frame.
    public static let defaultMaxBufferedBytes = 4 * 1024 * 1024

    private static let utf8BOM: [UInt8] = [0xEF, 0xBB, 0xBF]
    private static let lineFeed: UInt8 = 0x0A
    private static let carriageReturn: UInt8 = 0x0D

    private let maxBufferedBytes: Int
    private var hasCheckedBOM = false
    private var bomPrefixBuffer: [UInt8] = []
    private var lineBuffer: [UInt8] = []
    private var pendingCarriageReturn = false
    private var eventType: String?
    private var dataLines: [String] = []
    private var hasData = false
    private var bufferedEventBytes = 0

    /// Last valid `id:` value observed on this stream.
    public private(set) var lastEventID: String?
    /// Last valid `retry:` value in milliseconds observed on this stream.
    public private(set) var lastRetryMilliseconds: Int?

    public init(maxBufferedBytes: Int = SSEFrameDecoder.defaultMaxBufferedBytes) {
        self.maxBufferedBytes = max(1, maxBufferedBytes)
    }

    /// Feeds raw bytes into the decoder and returns every complete ``SSEEvent`` dispatched.
    public mutating func feed<Bytes: Sequence>(_ bytes: Bytes) throws -> [SSEEvent] where Bytes.Element == UInt8 {
        var events: [SSEEvent] = []
        for byte in bytes {
            if !hasCheckedBOM {
                try consumeLeadingBOMCandidate(byte, into: &events)
            } else {
                try consumeByte(byte, into: &events)
            }
        }
        return events
    }

    /// Convenience overload feeding a `Data` chunk into the decoder.
    public mutating func feed(_ data: Data) throws -> [SSEEvent] {
        try feed([UInt8](data))
    }

    /// Flushes any unterminated trailing line and pending event when the server closes the stream.
    public mutating func finish() throws -> [SSEEvent] {
        var events: [SSEEvent] = []

        if !hasCheckedBOM {
            hasCheckedBOM = true
            let pendingPrefix = bomPrefixBuffer
            bomPrefixBuffer.removeAll(keepingCapacity: false)
            for byte in pendingPrefix {
                try consumeByte(byte, into: &events)
            }
        }

        pendingCarriageReturn = false
        if !lineBuffer.isEmpty {
            try processBufferedLine(into: &events)
        }
        if let trailingEvent = dispatchCurrentEvent() {
            events.append(trailingEvent)
        }
        return events
    }

    private mutating func consumeLeadingBOMCandidate(_ byte: UInt8, into events: inout [SSEEvent]) throws {
        bomPrefixBuffer.append(byte)
        let prefixCount = bomPrefixBuffer.count
        if bomPrefixBuffer[prefixCount - 1] != Self.utf8BOM[prefixCount - 1] {
            hasCheckedBOM = true
            let buffered = bomPrefixBuffer
            bomPrefixBuffer.removeAll(keepingCapacity: false)
            for pendingByte in buffered {
                try consumeByte(pendingByte, into: &events)
            }
            return
        }
        if prefixCount == Self.utf8BOM.count {
            hasCheckedBOM = true
            bomPrefixBuffer.removeAll(keepingCapacity: false)
        }
    }

    private mutating func consumeByte(_ byte: UInt8, into events: inout [SSEEvent]) throws {
        if byte == Self.lineFeed {
            if pendingCarriageReturn {
                pendingCarriageReturn = false
                return
            }
            try processBufferedLine(into: &events)
            return
        }

        if byte == Self.carriageReturn {
            pendingCarriageReturn = true
            try processBufferedLine(into: &events)
            return
        }

        pendingCarriageReturn = false
        lineBuffer.append(byte)
        try enforceBufferLimit()
    }

    private mutating func processBufferedLine(into events: inout [SSEEvent]) throws {
        let line = Self.decodeUTF8Line(lineBuffer)
        lineBuffer.removeAll(keepingCapacity: true)

        if line.isEmpty {
            if let event = dispatchCurrentEvent() {
                events.append(event)
            }
            return
        }

        if line.first == ":" {
            return
        }

        let (fieldName, fieldValue) = Self.parseField(from: line)
        try applyField(name: fieldName, value: fieldValue)
    }

    private mutating func applyField(name: String, value: String) throws {
        switch name {
        case "event":
            eventType = value
            bufferedEventBytes += value.utf8.count
            try enforceBufferLimit()
        case "data":
            dataLines.append(value)
            hasData = true
            bufferedEventBytes += value.utf8.count + 1
            try enforceBufferLimit()
        case "id":
            if !value.contains("\0") {
                lastEventID = value
            }
        case "retry":
            if let milliseconds = Self.parseRetryMilliseconds(value) {
                lastRetryMilliseconds = milliseconds
            }
        default:
            break
        }
    }

    private static func parseField(from line: String) -> (String, String) {
        guard let colonIndex = line.firstIndex(of: ":") else {
            return (line, "")
        }
        let fieldName = String(line[..<colonIndex])
        let valueStart = line.index(after: colonIndex)
        var fieldValue = String(line[valueStart...])
        if fieldValue.first == " " {
            fieldValue.removeFirst()
        }
        return (fieldName, fieldValue)
    }

    private static func parseRetryMilliseconds(_ value: String) -> Int? {
        guard !value.isEmpty, value.allSatisfy(\.isASCII), value.allSatisfy(\.isNumber) else {
            return nil
        }
        return Int(value)
    }

    private static func decodeUTF8Line(_ bytes: [UInt8]) -> String {
        if let valid = String(bytes: bytes, encoding: .utf8) {
            return valid
        }
        var result = ""
        var iterator = bytes.makeIterator()
        var utf8Decoder = UTF8()
        while true {
            switch utf8Decoder.decode(&iterator) {
            case .scalarValue(let scalar):
                result.unicodeScalars.append(scalar)
            case .emptyInput:
                return result
            case .error:
                result.unicodeScalars.append("\u{FFFD}")
            }
        }
    }

    private mutating func dispatchCurrentEvent() -> SSEEvent? {
        defer {
            eventType = nil
            dataLines.removeAll(keepingCapacity: true)
            hasData = false
            bufferedEventBytes = 0
        }

        guard hasData else {
            return nil
        }

        let normalizedEvent = (eventType?.isEmpty == false) ? eventType : nil
        return SSEEvent(
            event: normalizedEvent,
            data: dataLines.joined(separator: "\n"),
            id: lastEventID,
            retryMilliseconds: lastRetryMilliseconds
        )
    }

    private func enforceBufferLimit() throws {
        if lineBuffer.count + bufferedEventBytes > maxBufferedBytes {
            throw ObserveError.decodingFailed(
                message: "SSE frame exceeded maximum buffer size of \(maxBufferedBytes) bytes."
            )
        }
    }
}
