// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

internal enum DashboardWriteTestFixtures {
    internal static let validDocumentJSON = Data(
        (#"{"version":1,"dashboard":"checkout-health","title":"Checkout Health","x_future_top":"keep","#
            + #""sections":[{"id":"overview","title":"Overview","rows":[{"height":"medium","#
            + #""widgets":[{"type":"service_topology","title":"Future","span":12,"x_custom":42}]}]}]}"#).utf8
    )

    internal static func submissionResponseJSON(
        name: String = "checkout-health",
        revision: Int64 = 4,
        dryRun: Bool = false,
        updatedBy: String = "admin"
    ) -> Data {
        let json = """
            {
              "name": "\(name)",
              "revision": \(revision),
              "dry_run": \(dryRun ? "true" : "false"),
              "created_at": "2026-12-08T12:00:00Z",
              "updated_at": "2026-12-09T12:30:00Z",
              "updated_by": "\(updatedBy)",
              "diff": {
                "sections_added": ["payments"],
                "sections_removed": [],
                "widgets_added": [
                  {"section": "payments", "row": 0, "widget": 0, "type": "timeseries", "title": "Latency"}
                ],
                "widgets_removed": [],
                "widgets_changed": [
                  {"section": "overview", "row": 0, "widget": 0, "type": "stat", "title": "Error Rate"}
                ]
              }
            }
            """
        return Data(json.utf8)
    }

    internal static let sampleValidationProblemJSON =
        #"{"title":"Unprocessable Entity","status":422,"detail":"dashboard validation failed with 2 error(s)","#
        + #""validation_errors":[{"section_id":"overview","row_index":0,"widget_index":1,"field":"formula","#
        + #""message":"step mismatch"},{"field":"title","message":"title is required"}]}"#

    internal static let sampleHumaFallback422JSON =
        #"{"title":"Unprocessable Entity","status":422,"detail":"validation failed","#
        + #""errors":[{"location":"body.document.sections","message":"must not be empty"}]}"#

    internal static func binaryJSONResponse(status: Int, data: Data) -> (HTTPResponse, HTTPBody?) {
        var headers = HTTPFields()
        headers[.contentType] = "application/json"
        let response = HTTPResponse(status: HTTPResponse.Status(code: status), headerFields: headers)
        return (response, HTTPBody(data))
    }

    internal static func problemJSONResponse(status: Int, json: String) -> (HTTPResponse, HTTPBody?) {
        var headers = HTTPFields()
        headers[.contentType] = "application/problem+json"
        let response = HTTPResponse(status: HTTPResponse.Status(code: status), headerFields: headers)
        return (response, HTTPBody(Data(json.utf8)))
    }

    internal static func expectBadRequest(statusCode: Int, operation: () async throws -> Void) async {
        do {
            try await operation()
            Issue.record("Expected ObserveError.badRequest(statusCode: \(statusCode))")
        } catch let error as ObserveError {
            guard case .badRequest(let actualStatus, _) = error else {
                Issue.record("Expected ObserveError.badRequest, got \(error)")
                return
            }
            #expect(actualStatus == statusCode)
        } catch {
            Issue.record("Unexpected error \(error)")
        }
    }

    internal static func expectDecodingFailed(_ operation: () async throws -> Void) async {
        do {
            try await operation()
            Issue.record("Expected ObserveError.decodingFailed")
        } catch let error as ObserveError {
            guard case .decodingFailed = error else {
                Issue.record("Expected ObserveError.decodingFailed, got \(error)")
                return
            }
        } catch {
            Issue.record("Unexpected error \(error)")
        }
    }
}

@Suite("Dashboard Write Client Operations")
struct DashboardWriteClientTests {
    @Test("Preserves verbatim raw JSON bytes including unknown widgets and fields in PUT envelope")
    func preservesRawDocumentBytesVerbatimInPutEnvelope() async throws {
        let transport = StubClientTransport { request, _, operationID in
            if operationID == ObservePipelineTransport.putDashboardDryRunOperationID {
                #expect(request.method == .put)
                #expect(request.path == "/v1/dashboards/checkout-health?dry_run=true")
                #expect(request.headerFields[.contentType] == "application/json")
                return DashboardWriteTestFixtures.binaryJSONResponse(
                    status: 200,
                    data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 4, dryRun: true)
                )
            }
            #expect(operationID == Operations.putDashboard.id)
            #expect(request.path == "/v1/dashboards/checkout-health")
            return DashboardWriteTestFixtures.binaryJSONResponse(
                status: 200,
                data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 4, dryRun: false)
            )
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "query-token",
            retryPolicy: .disabled,
            transport: transport
        )

        let dryRun = try await client.dryRunDashboard(
            name: "checkout-health",
            revision: nil,
            document: DashboardWriteTestFixtures.validDocumentJSON
        )
        #expect(dryRun.isDryRun && dryRun.revision == 4 && dryRun.diff.sectionsAdded == ["payments"])

        let published = try await client.publishDashboard(
            name: "checkout-health",
            revision: 3,
            document: DashboardWriteTestFixtures.validDocumentJSON
        )
        #expect(!published.isDryRun && published.revision == 4)

        let expectedCreate =
            Data("{\"document\":".utf8) + DashboardWriteTestFixtures.validDocumentJSON + Data("}".utf8)
        let expectedUpdate =
            Data("{\"revision\":3,\"document\":".utf8) + DashboardWriteTestFixtures.validDocumentJSON + Data("}".utf8)
        #expect(transport.recordedRequests[0].bodyData == expectedCreate)
        #expect(transport.recordedRequests[1].bodyData == expectedUpdate)
    }

    @Test("Prefers admin token when configured and falls back to query token when absent or cleared")
    func selectsAdminTokenWithQueryTokenFallback() async throws {
        let transport = StubClientTransport { _, _, operationID in
            switch operationID {
            case ObservePipelineTransport.putDashboardDryRunOperationID:
                return DashboardWriteTestFixtures.binaryJSONResponse(
                    status: 200,
                    data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 1, dryRun: true)
                )
            case Operations.putDashboard.id:
                return DashboardWriteTestFixtures.binaryJSONResponse(
                    status: 200,
                    data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 1, dryRun: false)
                )
            default:
                return jsonResponse(status: 200, json: #"{"name":"checkout-health","deleted":true}"#)
            }
        }

        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "query-fallback-token",
            adminToken: "admin-primary-token",
            retryPolicy: .disabled,
            transport: transport
        )
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        #expect(await client.hasAdminToken)
        _ = try await client.dryRunDashboard(name: "checkout-health", revision: nil, document: doc)
        _ = try await client.publishDashboard(name: "checkout-health", revision: nil, document: doc)
        _ = try await client.deleteDashboard(name: "checkout-health")

        await client.clearAdminToken()
        #expect(await !client.hasAdminToken)
        _ = try await client.publishDashboard(name: "checkout-health", revision: 1, document: doc)

        await client.updateAdminToken("rotated-admin-token")
        _ = try await client.deleteDashboard(name: "checkout-health")

        let headers = transport.recordedRequests.map { $0.request.headerFields[.authorization] }
        #expect(
            headers == [
                "Bearer admin-primary-token",
                "Bearer admin-primary-token",
                "Bearer admin-primary-token",
                "Bearer query-fallback-token",
                "Bearer rotated-admin-token",
            ]
        )
    }

    @Test("Rejects invalid name, identity mismatch, missing update revision, and oversized body before network")
    func failsClosedBeforeNetworkOnInvalidInputs() async {
        let transport = StubClientTransport { _, _, _ in
            Issue.record("Transport must not be called for invalid inputs")
            return jsonResponse(status: 500, json: #"{"error":"unexpected"}"#)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: .disabled,
            transport: transport
        )
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        for badName in ["", "   ", "UpperCase", "bad/name", " checkout-health ", String(repeating: "a", count: 65)] {
            await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
                _ = try await client.publishDashboard(name: badName, revision: nil, document: doc)
            }
            await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
                _ = try await client.deleteDashboard(name: badName)
            }
        }
        await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
            _ = try await client.dryRunDashboard(name: "other-board", revision: nil, document: doc)
        }
        for badBody in [Data(), Data("[]".utf8), Data("{bad".utf8), Data(#"{"title":"No Name"}"#.utf8)] {
            await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
                _ = try await client.publishDashboard(name: "checkout-health", revision: nil, document: badBody)
            }
        }
        await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
            _ = try await client.publishDashboard(
                name: "checkout-health",
                intent: .update(baselineRevision: nil),
                document: doc
            )
        }
        await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
            _ = try await client.publishDashboard(name: "checkout-health", revision: 0, document: doc)
        }
        await DashboardWriteTestFixtures.expectBadRequest(statusCode: 413) {
            _ = try await client.publishDashboard(
                name: "checkout-health",
                revision: nil,
                document: doc,
                maxRequestBytes: 32
            )
        }
        #expect(transport.attemptCount == 0)
    }

    @Test("Maps HTTP 409 conflict metadata cleanly without retry")
    func mapsConflictProblemLosslessly() async {
        let conflictBody = """
            {
              "title": "Conflict",
              "status": 409,
              "detail": "dashboard revision mismatch: expected 3, current is 5",
              "revision": 5,
              "updated_at": "2026-12-09T14:00:00Z",
              "updated_by": "device:ipad-pro"
            }
            """
        let transport = StubClientTransport { _, _, _ in
            DashboardWriteTestFixtures.problemJSONResponse(status: 409, json: conflictBody)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: .default,
            transport: transport
        )

        do {
            _ = try await client.publishDashboard(
                name: "checkout-health",
                revision: 3,
                document: DashboardWriteTestFixtures.validDocumentJSON
            )
            Issue.record("Expected dashboardConflict")
        } catch let error as ObserveError {
            #expect(error.isConflict && !error.isRetryable && !error.requiresReenrollment)
            guard case .dashboardConflict(let metadata) = error else {
                Issue.record("Expected .dashboardConflict, got \(error)")
                return
            }
            #expect(metadata.currentRevision == 5)
            #expect(metadata.updatedBy == "device:ipad-pro")
            #expect(metadata.updatedAt != nil)
            #expect(metadata.message?.contains("expected 3, current is 5") == true)
        } catch {
            Issue.record("Unexpected error \(error)")
        }
        #expect(transport.attemptCount == 1)
    }

    @Test("Maps HTTP 422 structured validation_errors and Huma fallback errors without collapsing")
    func mapsValidationProblemsLosslessly() async {
        let useFallback = LockedValue(false)
        let transport = StubClientTransport { _, _, _ in
            let payload =
                useFallback.withLock({ $0 })
                ? DashboardWriteTestFixtures.sampleHumaFallback422JSON
                : DashboardWriteTestFixtures.sampleValidationProblemJSON
            return DashboardWriteTestFixtures.problemJSONResponse(status: 422, json: payload)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: .default,
            transport: transport
        )
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        let structured = await captureValidationFailure {
            _ = try await client.dryRunDashboard(name: "checkout-health", revision: 5, document: doc)
        }
        #expect(structured?.findings.count == 2)
        #expect(
            structured?.findings.first?.formattedDescription
                == "section \"overview\" row 0 widget 1 (formula): step mismatch"
        )
        #expect(structured?.findings.last?.formattedDescription == "title: title is required")

        useFallback.withLock { $0 = true }
        let fallback = await captureValidationFailure {
            _ = try await client.dryRunDashboard(name: "checkout-health", revision: 5, document: doc)
        }
        #expect(
            fallback?.findings
                == [DashboardValidationFinding(field: "body.document.sections", message: "must not be empty")]
        )
        #expect(transport.attemptCount == 2)
    }

    private func captureValidationFailure(
        _ operation: () async throws -> Void
    ) async -> DashboardValidationFailure? {
        do {
            try await operation()
            Issue.record("Expected dashboardValidationFailed")
            return nil
        } catch let error as ObserveError {
            guard case .dashboardValidationFailed(let failure) = error else {
                Issue.record("Expected .dashboardValidationFailed, got \(error)")
                return nil
            }
            return failure
        } catch {
            Issue.record("Unexpected error \(error)")
            return nil
        }
    }
}
