// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("Legacy Numeric Log Cursor Fail-Closed Contract")
struct LegacyLogCursorValidationTests {
    @Test("Treats a numeric zero, null, missing, or blank cursor as the final page")
    func treatsEmptyCursorFormsAsFinalPage() async throws {
        let finalPageBodies = [
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: "0", hasMore: false),
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: "null", hasMore: false),
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: nil, hasMore: false),
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: #""   ""#, hasMore: false),
        ]

        for json in finalPageBodies {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(status: 200, json: json)
            }
            let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

            var pages: [LogPage] = []
            for try await page in client.logPages(for: LogQuery()) {
                pages.append(page)
            }

            #expect(pages.count == 1)
            #expect(pages.first?.nextCursor == nil)
            #expect(transport.attemptCount == 1)
        }
    }

    @Test("Fails domain validation when has_more is true but the numeric cursor is zero")
    func failsValidationForZeroCursorWithMoreResults() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: "0"))
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        do {
            _ = try await client.fetchLogs(LogQuery())
            Issue.record("Expected a mapping failure for a zero cursor with has_more true")
        } catch let error as ObserveError {
            #expect(
                error
                    == .mappingFailed(
                        type: "LogPage", field: "next_cursor", reason: "has_more is true but next_cursor is empty"))
        }
        #expect(transport.attemptCount == 1)
    }

    @Test("Rejects malformed numeric cursors with a decoding error naming next_cursor")
    func rejectsMalformedNumericCursors() async throws {
        let malformedLiterals = [
            "-1",
            "1796743514202888000.5",
            "1.79674351420288e+18",
            "1e3",
            "9223372036854775808",
            "true",
            "[1796743514202888000]",
            #"{"t":1796743514202888000}"#,
        ]

        for literal in malformedLiterals {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(
                    status: 200,
                    json: LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: literal)
                )
            }
            let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

            do {
                _ = try await client.fetchLogs(LogQuery())
                Issue.record("Expected a decoding failure for next_cursor literal \(literal)")
            } catch let error as ObserveError {
                guard case .decodingFailed(let message) = error else {
                    Issue.record("Expected decodingFailed for \(literal), got \(error)")
                    continue
                }
                #expect(message.contains("next_cursor"))
            }
            #expect(transport.attemptCount == 1)
        }
    }

    @Test("Preserves error classification for non-success responses carrying a numeric cursor")
    func preservesErrorClassificationForFailures() async throws {
        for status in [401, 403] {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(
                    status: status,
                    json: #"{"error":"denied","next_cursor":1796743514202888000}"#
                )
            }
            let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

            do {
                _ = try await client.fetchLogs(LogQuery())
                Issue.record("Expected an error for status \(status)")
            } catch let error as ObserveError {
                #expect(error == .unauthorized(statusCode: status, message: "denied"))
            }
        }
    }

    @Test("A numeric trace next_cursor still fails to decode")
    func numericTraceCursorStillFails() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 200,
                json: #"{"traces":[],"next_cursor":1796743514202888000,"has_more":true}"#
            )
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        do {
            _ = try await client.fetchTraces()
            Issue.record("Expected a decoding failure for a numeric trace cursor")
        } catch let error as ObserveError {
            guard case .decodingFailed = error else {
                Issue.record("Expected decodingFailed, got \(error)")
                return
            }
        }
    }

    @Test("Both committed paged log fixtures decode to their own continuation token")
    func bothPagedFixturesDecode() throws {
        let modern = try ObserveContractFixtures.populatedPagedLogs()
        let legacy = try ObserveContractFixtures.populatedLegacyPagedLogs()

        #expect(modern.nextCursor == LegacyLogCursorTestSupport.opaqueCursor)
        #expect(legacy.nextCursor == LegacyLogCursorTestSupport.legacyCursor)
        #expect(legacy.hasMore)
        #expect(legacy.logs.map(\.body) == modern.logs.map(\.body))
        #expect(legacy.logs.first?.attributes == modern.logs.first?.attributes)
    }

    @Test("Normalization is idempotent for a replayed legacy payload")
    func normalizationIsIdempotent() throws {
        let data = Data(LegacyLogCursorTestSupport.legacyFirstPageJSON.utf8)
        let once = try LegacyLogCursorCompatibility.normalizingLogPageCursor(in: data)
        let twice = try LegacyLogCursorCompatibility.normalizingLogPageCursor(in: once)

        #expect(once != data)
        #expect(once == twice)
    }

    @Test("Leaves payloads without a legacy top-level cursor byte-identical")
    func leavesUnrelatedPayloadsUnchanged() throws {
        let samples = [
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: nil, hasMore: false),
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: #""cur-page-2""#),
            LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: "null", hasMore: false),
            #"{"logs":[],"has_more":false}"#,
            #"[{"next_cursor":17}]"#,
            #"not json at all"#,
        ]

        for sample in samples {
            let data = Data(sample.utf8)
            #expect(try LegacyLogCursorCompatibility.normalizingLogPageCursor(in: data) == data)
        }
    }
}
