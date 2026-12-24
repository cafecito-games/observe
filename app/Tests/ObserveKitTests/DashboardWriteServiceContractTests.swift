// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

private final class StatefulDashboardServer: Sendable {
    private struct StoredEntry: Sendable {
        var revision: Int64
        var document: Data
        var updatedBy: String
    }

    private struct State: Sendable {
        var boards: [String: StoredEntry] = [:]
        var injectCommitThenTimeout = false
        var injectFormulaStep422 = false
    }

    private let state = LockedValue(State())

    func setInjectCommitThenTimeout(_ enabled: Bool) {
        state.withLock { $0.injectCommitThenTimeout = enabled }
    }

    func setInjectFormulaStep422(_ enabled: Bool) {
        state.withLock { $0.injectFormulaStep422 = enabled }
    }

    func handle(
        request: HTTPRequest,
        bodyData: Data?,
        operationID: String
    ) throws -> (HTTPResponse, HTTPBody?) {
        let path = request.path ?? ""
        switch operationID {
        case "getDashboard":
            return handleGet(name: String(path.dropFirst("/v1/dashboards/".count)))
        case ObservePipelineTransport.putDashboardDryRunOperationID:
            return try handlePut(path: path, bodyData: bodyData, isDryRun: true)
        case Operations.putDashboard.id:
            return try handlePut(path: path, bodyData: bodyData, isDryRun: false)
        case Operations.deleteDashboard.id:
            return handleDelete(name: String(path.dropFirst("/v1/dashboards/".count)))
        default:
            return jsonResponse(status: 404, json: #"{"detail":"unknown route"}"#)
        }
    }

    private func handleGet(name: String) -> (HTTPResponse, HTTPBody?) {
        guard let entry = state.withLock({ $0.boards[name] }) else {
            return jsonResponse(status: 404, json: #"{"detail":"dashboard not found"}"#)
        }
        let docText = String(bytes: entry.document, encoding: .utf8) ?? "{}"
        let recordJSON =
            "{\"name\":\"\(name)\",\"revision\":\(entry.revision),"
            + "\"created_at\":\"2026-12-08T12:00:00Z\",\"updated_at\":\"2026-12-09T12:00:00Z\","
            + "\"updated_by\":\"\(entry.updatedBy)\",\"document\":\(docText)}"
        return jsonResponse(status: 200, json: recordJSON)
    }

    private func handlePut(
        path: String,
        bodyData: Data?,
        isDryRun: Bool
    ) throws -> (HTTPResponse, HTTPBody?) {
        let cleanPath = path.components(separatedBy: "?").first ?? path
        let name = String(cleanPath.dropFirst("/v1/dashboards/".count))
        let decoded = try JSONDecoder().decode(JSONValue.self, from: bodyData ?? Data())
        guard case .object(let envelope) = decoded else {
            return jsonResponse(status: 400, json: #"{"detail":"invalid body"}"#)
        }
        if state.withLock({ $0.injectFormulaStep422 }) {
            let body =
                #"{"title":"Unprocessable Entity","status":422,"detail":"validation failed","#
                + #""validation_errors":[{"section_id":"overview","row_index":0,"widget_index":0,"#
                + #""field":"formula","message":"different steps"}]}"#
            return DashboardWriteTestFixtures.problemJSONResponse(status: 422, json: body)
        }

        let expectedRev: Int64?
        if case .integer(let rev) = envelope["revision"] {
            expectedRev = rev
        } else {
            expectedRev = nil
        }

        let existing = state.withLock { $0.boards[name] }
        if let conflict = conflictResponse(existing: existing, expectedRev: expectedRev) {
            return conflict
        }

        let nextRev = (existing?.revision ?? 0) + 1
        if !isDryRun {
            let docData = try JSONEncoder().encode(envelope["document"] ?? .null)
            let shouldTimeout = state.withLock { state -> Bool in
                state.boards[name] = StoredEntry(revision: nextRev, document: docData, updatedBy: "admin")
                let flag = state.injectCommitThenTimeout
                state.injectCommitThenTimeout = false
                return flag
            }
            if shouldTimeout {
                throw URLError(.timedOut)
            }
        }
        return DashboardWriteTestFixtures.binaryJSONResponse(
            status: 200,
            data: DashboardWriteTestFixtures.submissionResponseJSON(name: name, revision: nextRev, dryRun: isDryRun)
        )
    }

    private func conflictResponse(
        existing: StoredEntry?,
        expectedRev: Int64?
    ) -> (HTTPResponse, HTTPBody?)? {
        if let existing {
            guard expectedRev != existing.revision else { return nil }
            let body =
                "{\"title\":\"Conflict\",\"status\":409,\"detail\":\"revision mismatch\","
                + "\"revision\":\(existing.revision),\"updated_at\":\"2026-12-09T12:00:00Z\","
                + "\"updated_by\":\"\(existing.updatedBy)\"}"
            return DashboardWriteTestFixtures.problemJSONResponse(status: 409, json: body)
        }
        if expectedRev != nil {
            return DashboardWriteTestFixtures.problemJSONResponse(
                status: 409,
                json: #"{"title":"Conflict","status":409,"detail":"missing board","revision":0}"#
            )
        }
        return nil
    }

    private func handleDelete(name: String) -> (HTTPResponse, HTTPBody?) {
        let existed = state.withLock { $0.boards.removeValue(forKey: name) != nil }
        guard existed else {
            return jsonResponse(status: 404, json: #"{"detail":"dashboard not found"}"#)
        }
        return jsonResponse(status: 200, json: "{\"name\":\"\(name)\",\"deleted\":true}")
    }
}

@Suite("Dashboard Write Service and Contract Flows")
struct DashboardWriteServiceContractTests {
    private struct CacheTestFixture {
        let service: LiveDashboardService
        let transport: StubClientTransport
        let writeMode: LockedValue<String>
    }

    @Test("Invalidates caches only on successful publish or delete, never on dry-run or failure")
    func cacheInvalidationPolicyForWriteOperations() async throws {
        let fixture = try makeCacheTestService()
        let service = fixture.service
        let transport = fixture.transport
        let writeMode = fixture.writeMode
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        _ = try await service.listDashboards()
        _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        _ = try await service.getDashboard(name: "future-widgets-board", expectedRevision: 1)
        #expect(transport.attemptCount == 3)

        // Dry-run succeeds -> caches remain warm.
        _ = try await service.dryRunDashboard(name: "checkout-health", revision: 3, document: doc)
        _ = try await service.listDashboards()
        _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(transport.attemptCount == 4)

        // Failed publish (409 and timeout) -> caches remain warm.
        for failureMode in ["409", "timeout"] {
            writeMode.withLock { $0 = failureMode }
            await #expect(throws: ObserveError.self) {
                _ = try await service.publishDashboard(name: "checkout-health", revision: 3, document: doc)
            }
        }
        _ = try await service.listDashboards()
        _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(transport.attemptCount == 6)

        // Successful publish invalidates list + target record, preserving unrelated board.
        writeMode.withLock { $0 = "ok" }
        _ = try await service.publishDashboard(name: "checkout-health", revision: 3, document: doc)
        _ = try await service.getDashboard(name: "future-widgets-board", expectedRevision: 1)
        #expect(transport.attemptCount == 7)
        _ = try await service.listDashboards()
        _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(transport.attemptCount == 9)

        // Failed delete keeps caches warm; successful delete invalidates list + target record.
        writeMode.withLock { $0 = "404" }
        await #expect(throws: ObserveError.notFound(message: "dashboard not found")) {
            _ = try await service.deleteDashboard(name: "checkout-health")
        }
        _ = try await service.listDashboards()
        #expect(transport.attemptCount == 10)

        writeMode.withLock { $0 = "ok" }
        let deleted = try await service.deleteDashboard(name: "checkout-health")
        #expect(deleted == DashboardDeleteConfirmation(name: "checkout-health", deleted: true))
        _ = try await service.listDashboards()
        _ = try await service.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(transport.attemptCount == 13)
    }

    @Test("Stateful contract exercises create, update, dry-run, 409, 422 override, reconciliation, and delete")
    func statefulContractLifecycleEndToEnd() async throws {
        let server = StatefulDashboardServer()
        let transport = StubClientTransport { request, bodyData, operationID in
            try server.handle(request: request, bodyData: bodyData, operationID: operationID)
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "query-token",
            adminToken: "admin-token",
            retryPolicy: .default,
            transport: transport
        )
        let service = LiveDashboardService(client: client, dashboardListTTL: 60, dashboardRecordTTL: 60)
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        let preview = try await service.dryRunDashboard(name: "checkout-health", intent: .create, document: doc)
        #expect(preview.isDryRun && preview.revision == 1)

        let created = try await service.publishDashboard(name: "checkout-health", intent: .create, document: doc)
        #expect(!created.isDryRun && created.revision == 1)
        #expect(try await service.getDashboard(name: "checkout-health", expectedRevision: 1).revision == 1)

        let updatePreview = try await service.dryRunDashboard(
            name: "checkout-health",
            intent: .update(baselineRevision: 1),
            document: doc
        )
        #expect(updatePreview.isDryRun && updatePreview.revision == 2)
        let updated = try await service.publishDashboard(
            name: "checkout-health",
            intent: .update(baselineRevision: 1),
            document: doc
        )
        #expect(updated.revision == 2)

        try await verifyConflictValidationReconciliationAndDelete(service: service, server: server, doc: doc)
    }

    @Test("FakeDashboardService exposes identical async, cancellation, intent, and recording semantics")
    func fakeDashboardServiceWriteParity() async throws {
        let gate = FakeSuspensionGate()
        let fake = try FakeDashboardService.populated(delay: .gate(gate))
        let doc = DashboardWriteTestFixtures.validDocumentJSON

        let cancelledPublish = Task {
            try await fake.publishDashboard(name: "checkout-health", revision: 3, document: doc)
        }
        await gate.waitUntilArrivals(atLeast: 1)
        cancelledPublish.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await cancelledPublish.value
        }

        fake.setDelay(.none)
        let dryRun = try await fake.dryRunDashboard(
            name: "checkout-health",
            intent: .update(baselineRevision: 3),
            document: doc
        )
        #expect(dryRun.isDryRun && dryRun.revision == 4)

        let deleted = try await fake.deleteDashboard(name: "checkout-health")
        #expect(deleted == DashboardDeleteConfirmation(name: "checkout-health", deleted: true))
        #expect(fake.dryRunDashboardCallCount == 1 && fake.deleteDashboardCallCount == 1)

        await DashboardWriteTestFixtures.expectBadRequest(statusCode: 400) {
            _ = try await fake.publishDashboard(
                name: "checkout-health",
                intent: .update(baselineRevision: nil),
                document: doc
            )
        }
        fake.resetRecordedCalls()
        #expect(fake.dryRunDashboardCallCount == 0 && fake.publishDashboardCallCount == 0)
    }

    private func verifyConflictValidationReconciliationAndDelete(
        service: LiveDashboardService,
        server: StatefulDashboardServer,
        doc: Data
    ) async throws {
        for badRevision: Int64? in [1, nil] {
            do {
                _ = try await service.publishDashboard(name: "checkout-health", revision: badRevision, document: doc)
                Issue.record("Expected 409 conflict")
            } catch let error as ObserveError {
                guard case .dashboardConflict(let conflict) = error else {
                    Issue.record("Expected dashboardConflict, got \(error)")
                    return
                }
                #expect(conflict.currentRevision == 2)
            }
        }

        let localClean = DashboardFormulaLinter.analyze("a / b", symbols: DashboardFormulaSymbols(queries: ["a", "b"]))
        #expect(localClean.isLocallyClean)
        server.setInjectFormulaStep422(true)
        do {
            _ = try await service.dryRunDashboard(
                name: "checkout-health",
                intent: .update(baselineRevision: 2),
                document: doc
            )
            Issue.record("Expected server 422 override")
        } catch let error as ObserveError {
            guard case .dashboardValidationFailed(let failure) = error else {
                Issue.record("Expected dashboardValidationFailed, got \(error)")
                return
            }
            #expect(failure.findings.count == 1 && failure.findings[0].field == "formula")
        }
        server.setInjectFormulaStep422(false)

        server.setInjectCommitThenTimeout(true)
        do {
            _ = try await service.publishDashboard(
                name: "checkout-health",
                intent: .update(baselineRevision: 2),
                document: doc
            )
            Issue.record("Expected indeterminateWriteOutcome")
        } catch let error as ObserveError {
            #expect(error.isIndeterminateWriteOutcome)
        }
        await service.invalidateCache()
        #expect(try await service.getDashboard(name: "checkout-health").revision == 3)

        let confirmation = try await service.deleteDashboard(name: "checkout-health")
        #expect(confirmation == DashboardDeleteConfirmation(name: "checkout-health", deleted: true))
        await #expect(throws: ObserveError.notFound(message: "dashboard not found")) {
            _ = try await service.getDashboard(name: "checkout-health")
        }
    }

    private func makeCacheTestService() throws -> CacheTestFixture {
        let listData = try ObserveContractFixtures.rawDashboardData(named: "list_populated")
        let recordData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        let otherRecordData = try ObserveContractFixtures.rawDashboardData(named: "record_unknown_widget")
        let writeMode = LockedValue<String>("ok")

        let transport = StubClientTransport { request, _, operationID in
            switch operationID {
            case "listDashboards":
                return DashboardWriteTestFixtures.binaryJSONResponse(status: 200, data: listData)
            case "getDashboard":
                let data = request.path == "/v1/dashboards/future-widgets-board" ? otherRecordData : recordData
                return DashboardWriteTestFixtures.binaryJSONResponse(status: 200, data: data)
            case ObservePipelineTransport.putDashboardDryRunOperationID:
                return DashboardWriteTestFixtures.binaryJSONResponse(
                    status: 200,
                    data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 4, dryRun: true)
                )
            case Operations.putDashboard.id:
                switch writeMode.withLock({ $0 }) {
                case "409":
                    return DashboardWriteTestFixtures.problemJSONResponse(
                        status: 409,
                        json: #"{"detail":"stale","revision":9,"updated_by":"admin"}"#
                    )
                case "timeout":
                    throw URLError(.timedOut)
                default:
                    return DashboardWriteTestFixtures.binaryJSONResponse(
                        status: 200,
                        data: DashboardWriteTestFixtures.submissionResponseJSON(revision: 4, dryRun: false)
                    )
                }
            default:
                if writeMode.withLock({ $0 }) == "404" {
                    return jsonResponse(status: 404, json: #"{"detail":"dashboard not found"}"#)
                }
                return jsonResponse(status: 200, json: #"{"name":"checkout-health","deleted":true}"#)
            }
        }
        let client = ObserveClient(
            baseURL: ObserveTestFixtures.baseURL,
            bearerToken: "token",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LiveDashboardService(client: client, dashboardListTTL: 300, dashboardRecordTTL: 300)
        return CacheTestFixture(service: service, transport: transport, writeMode: writeMode)
    }
}
