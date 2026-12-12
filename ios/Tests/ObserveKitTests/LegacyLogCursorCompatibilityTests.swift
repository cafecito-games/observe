// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

/// Shared stub payloads and client construction for the legacy numeric `next_cursor` suites.
internal enum LegacyLogCursorTestSupport {
    internal static let legacyCursor = "1796743514202888000"
    internal static let opaqueCursor = "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6Mn0"

    internal static func makeClient(transport: StubClientTransport) -> ObserveClient {
        ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )
    }

    /// Builds a single-record log page whose `next_cursor` member is the given raw JSON literal,
    /// or is omitted entirely when `cursorLiteral` is `nil`.
    internal static func logPageJSON(cursorLiteral: String?, hasMore: Bool = true) -> String {
        let cursorMember = cursorLiteral.map { #""next_cursor":\#($0),"# } ?? ""
        return """
            {
              "logs": [
                {
                  "id": 2,
                  "timestamp": "2026-12-08T15:25:14.202888Z",
                  "project_id": "uzir",
                  "level": "error",
                  "severity": 17,
                  "body": "legacy-page-1"
                }
              ],
              \(cursorMember)
              "has_more": \(hasMore)
            }
            """
    }

    internal static let legacyFirstPageJSON = logPageJSON(cursorLiteral: legacyCursor)

    internal static let legacyFinalPageJSON = """
        {
          "logs": [
            {
              "id": 1,
              "timestamp": "2026-12-08T15:25:13.202888Z",
              "project_id": "uzir",
              "level": "warn",
              "severity": 13,
              "body": "legacy-page-2"
            }
          ],
          "has_more": false
        }
        """

    internal static let nestedCursorAttributeJSON = """
        {
          "logs": [
            {
              "id": 2,
              "timestamp": "2026-12-08T15:25:14.202888Z",
              "project_id": "uzir",
              "level": "error",
              "severity": 17,
              "body": "legacy-page-1",
              "attributes": {
                "next_cursor": 1796743514202887000,
                "tick": 9002,
                "label": "next_cursor"
              }
            }
          ],
          "next_cursor": 1796743514202888000,
          "has_more": true
        }
        """
}

@Suite("Legacy Numeric Log Cursor Decoding")
struct LegacyLogCursorCompatibilityTests {
    @Test("Decodes a legacy numeric next_cursor into its exact decimal token")
    func decodesLegacyNumericCursor() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: LegacyLogCursorTestSupport.legacyFirstPageJSON)
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        let page = try await client.fetchLogs(LogQuery(project: "uzir", limit: 1))

        #expect(page.hasMore)
        #expect(page.nextCursor == LegacyLogCursorTestSupport.legacyCursor)
        #expect(page.logs.map(\.body) == ["legacy-page-1"])
    }

    @Test("Preserves a modern opaque next_cursor verbatim")
    func preservesOpaqueCursor() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 200,
                json: LegacyLogCursorTestSupport.logPageJSON(
                    cursorLiteral: "\"\(LegacyLogCursorTestSupport.opaqueCursor)\""
                )
            )
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        let page = try await client.fetchLogs(LogQuery(project: "uzir", limit: 1))

        #expect(page.nextCursor == LegacyLogCursorTestSupport.opaqueCursor)
    }

    @Test("Preserves a decimal-looking string next_cursor verbatim")
    func preservesDecimalLookingStringCursor() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(
                status: 200,
                json: LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: #""1796743514202888000""#)
            )
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        let page = try await client.fetchLogs(LogQuery())

        #expect(page.nextCursor == "1796743514202888000")
    }

    @Test("Converts Int64 boundary cursors without losing precision")
    func convertsLargeNumericCursorsExactly() async throws {
        for numericCursor in ["1796743514202888001", "9223372036854775807", "1"] {
            let transport = StubClientTransport { _, _, _ in
                jsonResponse(
                    status: 200,
                    json: LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: numericCursor)
                )
            }
            let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

            let page = try await client.fetchLogs(LogQuery())

            #expect(page.nextCursor == numericCursor)
        }
    }

    @Test("Leaves nested attributes named next_cursor untouched")
    func leavesNestedCursorAttributesUntouched() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: LegacyLogCursorTestSupport.nestedCursorAttributeJSON)
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        let page = try await client.fetchLogs(LogQuery())

        #expect(page.nextCursor == LegacyLogCursorTestSupport.legacyCursor)
        #expect(page.logs.first?.attributes["next_cursor"] == .integer(1_796_743_514_202_887_000))
        #expect(page.logs.first?.attributes["tick"] == .integer(9002))
        #expect(page.logs.first?.attributes["label"] == .string("next_cursor"))
    }

    @Test("Paginates legacy numeric cursors and preserves filters across requests")
    func paginatesLegacyNumericCursors() async throws {
        let transport = StubClientTransport { request, _, _ in
            switch Self.cursor(in: request) {
            case nil:
                return jsonResponse(status: 200, json: LegacyLogCursorTestSupport.legacyFirstPageJSON)
            case LegacyLogCursorTestSupport.legacyCursor:
                return jsonResponse(status: 200, json: LegacyLogCursorTestSupport.legacyFinalPageJSON)
            case .some(let cursor):
                Issue.record("Unexpected cursor \(cursor)")
                return jsonResponse(status: 400, json: #"{"error":"unexpected cursor"}"#)
            }
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        var bodies: [String] = []
        for try await record in client.logRecords(for: LogQuery(project: "uzir", search: "timeout", limit: 1)) {
            bodies.append(record.body)
        }

        #expect(bodies == ["legacy-page-1", "legacy-page-2"])
        let paths = transport.recordedRequests.map { $0.request.path ?? "" }
        #expect(paths.count == 2)
        for path in paths {
            #expect(path.contains("project=uzir"))
            #expect(path.contains("q=timeout"))
            #expect(path.contains("limit=1"))
        }
        #expect(!paths[0].contains("cursor="))
        #expect(paths[1].contains("cursor=\(LegacyLogCursorTestSupport.legacyCursor)"))
    }

    @Test("Stops paginating when a legacy server repeats the same numeric cursor")
    func stopsOnRepeatedLegacyCursor() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: LegacyLogCursorTestSupport.legacyFirstPageJSON)
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        var pages: [LogPage] = []
        for try await page in client.logPages(for: LogQuery()) {
            pages.append(page)
        }

        #expect(pages.count == 2)
        #expect(transport.attemptCount == 2)
    }

    @Test("A failed cursor decode yields no extra records and no further request")
    func failedDecodeDoesNotAdvanceCursor() async throws {
        let transport = StubClientTransport { request, _, _ in
            guard Self.cursor(in: request) != nil else {
                return jsonResponse(status: 200, json: LegacyLogCursorTestSupport.legacyFirstPageJSON)
            }
            return jsonResponse(
                status: 200,
                json: LegacyLogCursorTestSupport.logPageJSON(cursorLiteral: "-5")
            )
        }
        let client = LegacyLogCursorTestSupport.makeClient(transport: transport)

        var bodies: [String] = []
        do {
            for try await record in client.logRecords(for: LogQuery()) {
                bodies.append(record.body)
            }
            Issue.record("Expected a decoding failure on the second page")
        } catch let error as ObserveError {
            guard case .decodingFailed = error else {
                Issue.record("Expected decodingFailed, got \(error)")
                return
            }
        }

        #expect(bodies == ["legacy-page-1"])
        #expect(transport.attemptCount == 2)
    }

    private static func cursor(in request: HTTPRequest) -> String? {
        let components = URLComponents(string: "https://observe.example.com" + (request.path ?? ""))
        return components?.queryItems?.first(where: { $0.name == "cursor" })?.value
    }
}
