// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient Log Pagination")
struct ObserveClientPaginationTests {
    @Test("Paginates logs across multiple pages as an AsyncSequence preserving filters")
    func paginatesLogsAcrossMultiplePages() async throws {
        let transport = makeThreePageLogTransport()
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )

        let query = Operations.queryLogs.Input.Query(
            project: "uzir",
            q: "timeout",
            level: ["warn", "error"],
            attr: ["env=prod", "region=eu"],
            limit: 2
        )

        var pages: [Components.Schemas.LogPage] = []
        for try await page in client.logPages(query: query) {
            pages.append(page)
        }

        #expect(pages.count == 3)
        #expect(pages[0].logs.map(\.body) == ["page-1-a", "page-1-b"])
        #expect(pages[1].logs.isEmpty)
        #expect(pages[2].logs.map(\.body) == ["page-3-final"])

        let recordedPaths = transport.recordedRequests.map { $0.request.path ?? "" }
        #expect(recordedPaths.count == 3)
        for path in recordedPaths {
            #expect(path.contains("project=uzir"))
            #expect(path.contains("q=timeout"))
            #expect(path.contains("limit=2"))
        }
        #expect(!recordedPaths[0].contains("cursor="))
        #expect(recordedPaths[1].contains("cursor=cur-page-2"))
        #expect(recordedPaths[2].contains("cursor=cur-page-3"))

        var streamedBodies: [String] = []
        for try await record in client.logRecords(query: query) {
            streamedBodies.append(record.body)
        }
        #expect(streamedBodies == ["page-1-a", "page-1-b", "page-3-final"])
    }

    @Test("Log pagination stops defensively if server does not advance next_cursor")
    func logPaginationGuardsAgainstStuckCursor() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: Self.stuckPageJSON)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )

        var pages: [Components.Schemas.LogPage] = []
        for try await page in client.logPages() {
            pages.append(page)
        }

        #expect(pages.count == 2)
        #expect(transport.attemptCount == 2)
    }

    @Test("Cancelling mid-pagination stops fetching further pages")
    func cancellingMidPaginationStopsFetching() async {
        let page2Started = AsyncSignal()
        let transport = StubClientTransport { request, _, _ in
            if request.path?.contains("cursor=cur-page-2") == true {
                await page2Started.signal()
                try await Task.sleep(for: .seconds(60))
            }
            return jsonResponse(status: 200, json: Self.page1JSON)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )

        let task = Task {
            var count = 0
            for try await _ in client.logPages() {
                count += 1
            }
            return count
        }

        await page2Started.wait()
        task.cancel()

        do {
            _ = try await task.value
            Issue.record("Expected cancellation during page 2")
        } catch let error as ObserveError {
            #expect(error == .cancelled)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }
        #expect(transport.attemptCount == 2)
    }

    @Test("Log pagination terminates iterator cleanly after a mid-stream error")
    func logPaginationTerminatesAfterError() async {
        let transport = StubClientTransport { request, _, _ in
            if request.path?.contains("cursor=cur-page-2") == true {
                return jsonResponse(status: 401, json: #"{"error":"token revoked"}"#)
            }
            return jsonResponse(status: 200, json: Self.page1JSON)
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )

        var iterator = client.logPages().makeAsyncIterator()
        do {
            let first = try await iterator.next()
            #expect(first?.logs.count == 2)
        } catch {
            Issue.record("Unexpected error on page 1: \(error)")
        }

        do {
            _ = try await iterator.next()
            Issue.record("Expected unauthorized error on page 2")
        } catch let error as ObserveError {
            #expect(error == .unauthorized(statusCode: 401, message: "token revoked"))
        } catch {
            Issue.record("Unexpected error on page 2: \(error)")
        }

        // Subsequent calls after an error must return nil without additional network requests.
        do {
            let afterFailure = try await iterator.next()
            #expect(afterFailure == nil)
        } catch {
            Issue.record("Expected nil after terminal error, got \(error)")
        }
        #expect(transport.attemptCount == 2)
    }

    @Test("Breaking out of logRecords early stops fetching subsequent pages")
    func logRecordsStopsFetchingOnEarlyBreak() async throws {
        let transport = makeThreePageLogTransport()
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "obs_dev_token",
            retryPolicy: .disabled,
            transport: transport
        )

        var firstBody: String?
        for try await record in client.logRecords() {
            firstBody = record.body
            break
        }

        #expect(firstBody == "page-1-a")
        #expect(transport.attemptCount == 1)
    }

    private func makeThreePageLogTransport() -> StubClientTransport {
        StubClientTransport { request, _, _ in
            let components = URLComponents(string: "https://observe.example.com" + (request.path ?? ""))
            let cursor = components?.queryItems?.first(where: { $0.name == "cursor" })?.value
            switch cursor {
            case nil:
                return jsonResponse(status: 200, json: Self.page1JSON)
            case "cur-page-2":
                return jsonResponse(status: 200, json: Self.page2EmptyJSON)
            case "cur-page-3":
                return jsonResponse(status: 200, json: Self.page3JSON)
            default:
                Issue.record("Unexpected cursor \(cursor ?? "nil")")
                return jsonResponse(status: 400, json: #"{"error":"unexpected cursor"}"#)
            }
        }
    }

    private static let page1JSON = """
        {
          "logs": [
            {
              "id": 103,
              "timestamp": "2026-12-07T12:03:00Z",
              "project_id": "uzir",
              "level": "error",
              "severity": 17,
              "body": "page-1-a"
            },
            {
              "id": 102,
              "timestamp": "2026-12-07T12:02:00Z",
              "project_id": "uzir",
              "level": "error",
              "severity": 17,
              "body": "page-1-b"
            }
          ],
          "next_cursor": "cur-page-2",
          "has_more": true
        }
        """

    private static let page2EmptyJSON = """
        {
          "logs": [],
          "next_cursor": "cur-page-3",
          "has_more": true
        }
        """

    private static let page3JSON = """
        {
          "logs": [
            {
              "id": 101,
              "timestamp": "2026-12-07T12:01:00Z",
              "project_id": "uzir",
              "level": "warn",
              "severity": 13,
              "body": "page-3-final"
            }
          ],
          "has_more": false
        }
        """

    private static let stuckPageJSON = """
        {
          "logs": [
            {
              "timestamp": "2026-12-07T12:00:00Z",
              "project_id": "uzir",
              "level": "info",
              "severity": 9,
              "body": "stuck"
            }
          ],
          "next_cursor": "cur-stuck",
          "has_more": true
        }
        """
}
