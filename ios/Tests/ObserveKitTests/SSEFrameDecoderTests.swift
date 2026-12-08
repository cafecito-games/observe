// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("SSEFrameDecoder")
struct SSEFrameDecoderTests {
    @Test("Decodes frames fed one byte at a time across fields, comments, and multi-line data")
    func decodesSingleByteChunkedStream() throws {
        let rawStream = """
            : connected

            event: log
            id: evt-1
            retry: 2500
            data: {"line":1}

            : keepalive

            data: first line
            data: second line

            """
        var decoder = SSEFrameDecoder()
        var events: [SSEEvent] = []

        for byte in rawStream.utf8 {
            events.append(contentsOf: try decoder.feed([byte]))
        }
        events.append(contentsOf: try decoder.finish())

        #expect(events.count == 2)
        #expect(events[0] == SSEEvent(event: "log", data: "{\"line\":1}", id: "evt-1", retryMilliseconds: 2500))
        #expect(
            events[1] == SSEEvent(event: nil, data: "first line\nsecond line", id: "evt-1", retryMilliseconds: 2500)
        )
        #expect(decoder.lastEventID == "evt-1")
        #expect(decoder.lastRetryMilliseconds == 2500)
    }

    @Test("Survives frames split mid-field and mid-UTF-8 multibyte character")
    func survivesMidFieldAndMidUTF8Splits() throws {
        let emojiPayload = "data: {\"body\":\"alert 🔥 日本語 café\"}\n\n"
        let bytes = Array(emojiPayload.utf8)

        // Split deliberately inside "da" / "ta:" and inside the 4-byte 🔥 sequence.
        let splitPoints = [0, 2, 5, 19, 21, 22, 24, 28, bytes.count]
        var decoder = SSEFrameDecoder()
        var events: [SSEEvent] = []

        for index in 0..<(splitPoints.count - 1) {
            let chunk = Array(bytes[splitPoints[index]..<splitPoints[index + 1]])
            events.append(contentsOf: try decoder.feed(chunk))
        }
        events.append(contentsOf: try decoder.finish())

        #expect(events == [SSEEvent(event: nil, data: "{\"body\":\"alert 🔥 日本語 café\"}")])
    }

    @Test("Handles CRLF, LF, and CR line endings including CRLF split across chunk boundaries")
    func handlesMixedAndSplitLineEndings() throws {
        var decoder = SSEFrameDecoder()
        var events: [SSEEvent] = []

        // CRLF split across chunk 1 ('\r') and chunk 2 ('\n') must not produce a premature blank line.
        events.append(contentsOf: try decoder.feed(Data("data: line-one\r".utf8)))
        #expect(events.isEmpty)
        events.append(contentsOf: try decoder.feed(Data("\ndata: line-two\r\n\r".utf8)))
        #expect(events.count == 1)
        #expect(events[0].data == "line-one\nline-two")

        // Leading '\n' completes the previous '\r\n', then CR-only frame follows.
        events.append(contentsOf: try decoder.feed(Data("\ndata: cr-only\r\r".utf8)))
        events.append(contentsOf: try decoder.finish())

        #expect(events.count == 2)
        #expect(events[1].data == "cr-only")
    }

    @Test("Strips leading UTF-8 BOM even when split across individual bytes")
    func stripsSplitUTF8BOM() throws {
        var rawBytes: [UInt8] = [0xEF, 0xBB, 0xBF]
        rawBytes.append(contentsOf: "data: after-bom\n\n".utf8)

        var decoder = SSEFrameDecoder()
        var events: [SSEEvent] = []
        for byte in rawBytes {
            events.append(contentsOf: try decoder.feed([byte]))
        }
        events.append(contentsOf: try decoder.finish())

        #expect(events == [SSEEvent(data: "after-bom")])
    }

    @Test("Flushes unterminated final frame without trailing newline on finish")
    func flushesUnterminatedFinalFrame() throws {
        var decoder = SSEFrameDecoder()
        let duringFeed = try decoder.feed(Data("data: {\"id\":42,\"body\":\"final\"}".utf8))
        #expect(duringFeed.isEmpty)

        let trailing = try decoder.finish()
        #expect(trailing == [SSEEvent(data: "{\"id\":42,\"body\":\"final\"}")])

        // Calling finish again does not duplicate the flushed event.
        #expect(try decoder.finish().isEmpty)
    }

    @Test("Cleanly ignores trailing comment without newline on finish")
    func ignoresTrailingCommentWithoutNewline() throws {
        var decoder = SSEFrameDecoder()
        #expect(try decoder.feed(Data(": connected\n\n: keepalive".utf8)).isEmpty)
        #expect(try decoder.finish().isEmpty)
    }

    @Test("Strips only a single leading space after colon and ignores invalid id/retry fields")
    func stripsSingleSpaceAndValidatesIDAndRetry() throws {
        let payload = """
            id: valid-id
            id: bad\u{0000}id
            retry: abc
            retry: 1500
            data:  preserves-second-space

            """
        var decoder = SSEFrameDecoder()
        let events = try decoder.feed(Data(payload.utf8)) + decoder.finish()

        #expect(events.count == 1)
        #expect(events[0].data == " preserves-second-space")
        #expect(events[0].id == "valid-id")
        #expect(events[0].retryMilliseconds == 1500)
    }

    @Test("Throws decodingFailed when a frame exceeds maxBufferedBytes")
    func enforcesMaximumBufferLimit() {
        var decoder = SSEFrameDecoder(maxBufferedBytes: 32)
        let oversized = Data("data: \(String(repeating: "x", count: 64))\n\n".utf8)

        #expect(throws: ObserveError.self) {
            _ = try decoder.feed(oversized)
        }
    }

    @Test("SSELogRecordDecoder handles records, ignored control events, malformed JSON, and mid-stream errors")
    func decodesLogTailEventsAndMidStreamErrors() throws {
        let validJSON =
            #"{"id":10,"timestamp":"2026-12-08T15:25:14.202888Z","project_id":"1","#
            + #""level":"error","severity":17,"service":"checkout-api","body":"timeout"}"#
        let outcome = try SSELogRecordDecoder.decode(SSEEvent(data: validJSON))
        guard case .record(let record) = outcome else {
            Issue.record("Expected decoded LogRecord")
            return
        }
        #expect(record.recordID == 10)
        #expect(record.level == .error)
        #expect(record.service == "checkout-api")
        #expect(record.body == "timeout")

        let ignored = try SSELogRecordDecoder.decode(SSEEvent(event: "heartbeat", data: "ok"))
        #expect(ignored == .ignored)

        do {
            _ = try SSELogRecordDecoder.decode(
                SSEEvent(event: "error", data: #"{"status":401,"error":"token revoked"}"#)
            )
            Issue.record("Expected unauthorized error")
        } catch let error as ObserveError {
            #expect(error == .unauthorized(statusCode: 401, message: "token revoked"))
            #expect(!error.isRetryable)
        }

        do {
            _ = try SSELogRecordDecoder.decode(
                SSEEvent(event: "error", data: #"{"error":"storage temporarily unavailable"}"#)
            )
            Issue.record("Expected serverError")
        } catch let error as ObserveError {
            #expect(error == .serverError(statusCode: 500, message: "storage temporarily unavailable"))
            #expect(error.isRetryable)
        }

        do {
            _ = try SSELogRecordDecoder.decode(SSEEvent(data: "{not-valid-json"))
            Issue.record("Expected decodingFailed")
        } catch let error as ObserveError {
            guard case .decodingFailed = error else {
                Issue.record("Expected .decodingFailed, got \(error)")
                return
            }
        }
    }
}
