// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime
import Testing

@testable import ObserveKit

@Suite("ObserveClient Domain Operations")
struct ObserveClientDomainOperationsTests {
    private static let fixedNow = Date(timeIntervalSince1970: 1_765_108_800)

    @Test("Encodes MetricQuery via TimeRange and maps MetricQueryResult")
    func fetchesMetricsWithTimeRange() async throws {
        let transport = StubClientTransport { _, _, _ in
            jsonResponse(status: 200, json: DomainClientPayloads.metricsJSON)
        }
        let client = Self.makeClient(transport: transport)

        let result = try await client.fetchMetrics(
            MetricQuery(
                project: "game-server",
                name: "game.tick.duration_ms",
                timeRange: .last1Hour,
                aggregations: [.p50, .p95],
                whereFilters: ["region": "us-ord", "service": "gameserver"],
                groupBy: ["service"],
                top: 5
            ),
            now: Self.fixedNow
        )

        #expect(result.name == "game.tick.duration_ms")
        #expect(result.step == 60)
        #expect(result.series.count == 1)
        #expect(result.series[0].points[0].value(for: .p95) == 24.5)

        let path = try #require(transport.recordedRequests.first?.request.path)
        let components = try #require(URLComponents(string: "https://observe.example.com" + path))
        let items = components.queryItems ?? []
        #expect(items.first(where: { $0.name == "step" })?.value == "1m0s")
        #expect(items.first(where: { $0.name == "agg" })?.value == "p50,p95")
        #expect(items.filter { $0.name == "where" }.map(\.value) == ["region=us-ord", "service=gameserver"])
        #expect(items.first(where: { $0.name == "from" })?.value != nil)
        #expect(items.first(where: { $0.name == "to" })?.value != nil)
    }

    @Test("Paginates domain LogPage and LogRecord sequences without exposing DTOs")
    func paginatesDomainLogs() async throws {
        let opaqueCursor = "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6Mn0"
        let transport = StubClientTransport { request, _, _ in
            if request.path?.contains("cursor=\(opaqueCursor)") == true {
                return jsonResponse(status: 200, json: DomainClientPayloads.logsPage2JSON)
            }
            return jsonResponse(status: 200, json: DomainClientPayloads.logsPage1JSON)
        }
        let client = Self.makeClient(transport: transport)

        let query = LogQuery(
            project: "1",
            timeRange: .last15Minutes,
            levels: [.warn, .error],
            attributes: ["env": "prod"]
        )
        var bodies: [String] = []
        var levels: [LogLevel] = []
        for try await record in client.logRecords(for: query, now: Self.fixedNow) {
            bodies.append(record.body)
            levels.append(record.level)
        }
        #expect(bodies == ["first-page", "second-page"])
        #expect(levels == [.error, .warn])
    }

    @Test("Rejects blank log cursor before transport")
    func rejectsBlankLogCursorBeforeTransport() async {
        let transport = StubClientTransport { _, _, _ in
            Issue.record("Transport should not be invoked for blank cursor")
            return jsonResponse(status: 500, json: "{}")
        }
        let client = Self.makeClient(transport: transport)
        do {
            _ = try await client.fetchLogs(LogQuery(cursor: "   "), now: Self.fixedNow)
            Issue.record("Expected badRequest error for blank cursor")
        } catch let error as ObserveError {
            guard case .badRequest(let statusCode, _) = error else {
                Issue.record("Expected badRequest, got \(error)")
                return
            }
            #expect(statusCode == 400)
        } catch {
            Issue.record("Unexpected error: \(error)")
        }
        #expect(transport.attemptCount == 0)
    }

    @Test("Downloads attachment preserving bytes, Content-Type, filename, SHA-256, and attachment type")
    func downloadsAttachmentWithHeaders() async throws {
        let expectedBytes = Data([0x4d, 0x44, 0x4d, 0x50, 0x01, 0x02])
        let transport = StubClientTransport { _, _, _ in
            var response = HTTPResponse(status: .ok)
            response.headerFields[.contentType] = "application/json"
            response.headerFields[.contentDisposition] = #"attachment; filename="event.minidump""#
            if let shaHeader = HTTPField.Name("X-Observe-SHA256") {
                response.headerFields[shaHeader] = "abcdef0123456789"
            }
            if let typeHeader = HTTPField.Name("X-Attachment-Type") {
                response.headerFields[typeHeader] = "event.minidump"
            }
            return (response, HTTPBody(expectedBytes))
        }
        let client = Self.makeClient(transport: transport)

        let download = try await client.downloadAttachment(eventID: "evt_1", name: "event.minidump")
        #expect(download.data == expectedBytes)
        #expect(download.filename == "event.minidump")
        #expect(download.contentType == "application/json")
        #expect(download.sha256 == "abcdef0123456789")
        #expect(download.attachmentType == "event.minidump")
    }

    @Test("Claims enrollment unauthenticated and maps domain EnrollmentClaim")
    func claimsEnrollment() async throws {
        let transport = StubClientTransport { request, _, operationID in
            #expect(operationID == "claimEnrollment")
            #expect(request.headerFields[.authorization] == nil)
            #expect(request.path == "/v1/enroll/claim")
            return jsonResponse(status: 200, json: DomainClientPayloads.claimJSON)
        }
        let client = Self.makeClient(transport: transport, token: "existing_token_should_not_be_sent")

        let claim = try await client.claimEnrollment(code: "ENROLL-1234", displayName: "On-Call iPhone")
        #expect(claim.deviceID == "dev_9")
        #expect(claim.token == "obs_dev_claimed_secret_token")
        #expect(claim.grants == [.query, .issueStatus, .alertPush])
    }

    @Test("Updates issue status via PATCH and surfaces MappingError as ObserveError.mappingFailed")
    func updatesIssueStatusAndSurfacesMappingFailure() async throws {
        let transport = StubClientTransport { _, _, operationID in
            if operationID == Operations.patchIssue.id {
                return jsonResponse(status: 200, json: DomainClientPayloads.patchedIssueJSON)
            }
            return jsonResponse(status: 200, json: DomainClientPayloads.invalidAlertJSON)
        }
        let client = Self.makeClient(transport: transport)

        let updated = try await client.updateIssueStatus(groupID: "grp_1", status: .resolved)
        #expect(updated.status == .resolved)
        #expect(updated.groupID == "grp_1")

        do {
            _ = try await client.fetchAlerts()
            Issue.record("Expected ObserveError.mappingFailed")
        } catch let error as ObserveError {
            guard case .mappingFailed(let mappingError) = error else {
                Issue.record("Expected .mappingFailed, got \(error)")
                return
            }
            #expect(mappingError.typeName == "AlertState")
            #expect(mappingError.field == "rule_id")
        }
    }

    private static func makeClient(
        transport: StubClientTransport,
        token: String = "obs_dev_token"
    ) -> ObserveClient {
        ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: token,
            retryPolicy: .disabled,
            transport: transport
        )
    }
}

private enum DomainClientPayloads {
    static let metricsJSON = """
        {
          "name": "game.tick.duration_ms",
          "from": "2026-12-07T11:00:00Z",
          "to": "2026-12-07T12:00:00Z",
          "step": 60000000000,
          "resolution": 60000000000,
          "series": [
            {
              "name": "game.tick.duration_ms",
              "type": "distribution",
              "unit": "millisecond",
              "labels": {"service": "gameserver"},
              "points": [
                {"timestamp": "2026-12-07T11:30:00Z", "values": {"p95": 24.5}, "count": 50}
              ]
            }
          ]
        }
        """

    static let logsPage1JSON = """
        {
          "logs": [
            {
              "id": 2,
              "timestamp": "2026-12-07T12:00:00Z",
              "project_id": "1",
              "level": "error",
              "severity": 17,
              "body": "first-page"
            }
          ],
          "next_cursor": "eyJ2IjoxLCJ0IjoxNzk2NzQzNTE0MjAyODg4MDAwLCJpZCI6Mn0",
          "has_more": true
        }
        """

    static let logsPage2JSON = """
        {
          "logs": [
            {
              "timestamp": "2026-12-07T11:59:00Z",
              "project_id": "1",
              "level": "",
              "severity": 13,
              "body": "second-page"
            }
          ],
          "has_more": false
        }
        """

    static let claimJSON = """
        {
          "device_id": "dev_9",
          "display_name": "On-Call iPhone",
          "token": "obs_dev_claimed_secret_token",
          "grants": ["query", "issue-status", "alert-push"],
          "created_at": "2026-12-07T12:00:00Z"
        }
        """

    static let patchedIssueJSON = """
        {
          "group_id": "grp_1",
          "project_id": "1",
          "status": "resolved",
          "level": "error",
          "title": "Crash",
          "first_seen": "2026-12-07T10:00:00Z",
          "last_seen": "2026-12-07T12:00:00Z",
          "event_count": 3,
          "last_event_id": "evt_3"
        }
        """

    static let invalidAlertJSON = """
        {
          "states": [
            {
              "rule_id": "",
              "state": "firing",
              "since": "2026-12-07T12:00:00Z",
              "last_eval": "2026-12-07T12:05:00Z"
            }
          ],
          "history": []
        }
        """
}
