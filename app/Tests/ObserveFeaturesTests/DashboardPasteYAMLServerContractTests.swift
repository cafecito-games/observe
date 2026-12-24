// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveFeatures
@testable import ObserveKit

/// Stateful in-process HTTP transport mirroring `observe-server`'s `/v1/dashboards/{name}` contract
/// so Paste YAML contract tests run end-to-end through `LiveDashboardService` and `ObserveClient`.
private final class PasteYAMLContractTransport: ClientTransport, Sendable {
    enum Mode: Sendable {
        case success(diffJSON: String)
        case validationError422
        case conflict409(currentRevision: Int64, updatedBy: String)
        case unauthorized401
        case offline
    }

    private static let emptyDiffJSON =
        #"{"sections_added":[],"sections_removed":[],"widgets_added":[],"widgets_removed":[],"widgets_changed":[]}"#

    private struct State: Sendable {
        var mode: Mode = .success(diffJSON: PasteYAMLContractTransport.emptyDiffJSON)
        var storedBoardJSON: Data
        var storedRevision: Int64
        var recordedDryRunPaths: [String] = []
        var recordedRevisions: [Int64?] = []
    }

    private let lock = NSLock()
    private nonisolated(unsafe) var state: State

    init(initialBoardJSON: Data, initialRevision: Int64) {
        self.state = State(storedBoardJSON: initialBoardJSON, storedRevision: initialRevision)
    }

    private func withState<T>(_ body: (inout State) -> T) -> T {
        lock.lock()
        defer { lock.unlock() }
        return body(&state)
    }

    func setMode(_ mode: Mode) {
        withState { $0.mode = mode }
    }

    var storedBoardJSON: Data {
        withState { $0.storedBoardJSON }
    }

    var storedRevision: Int64 {
        withState { $0.storedRevision }
    }

    var recordedDryRunPaths: [String] {
        withState { $0.recordedDryRunPaths }
    }

    var recordedRevisions: [Int64?] {
        withState { $0.recordedRevisions }
    }

    func send(
        _ request: HTTPRequest,
        body: HTTPBody?,
        baseURL: URL,
        operationID: String
    ) async throws -> (HTTPResponse, HTTPBody?) {
        let mode = withState { $0.mode }
        let path = request.path ?? ""

        if case .offline = mode {
            throw URLError(.notConnectedToInternet)
        }
        if case .unauthorized401 = mode {
            return makeJSONResponse(
                status: 401,
                contentType: "application/problem+json",
                body: #"{"detail":"invalid device token"}"#
            )
        }

        let bodyData = try await collectBody(body)
        if request.method == .put {
            return handlePut(path: path, bodyData: bodyData, mode: mode)
        }
        return makeJSONResponse(
            status: 404,
            contentType: "application/problem+json",
            body: #"{"detail":"not found"}"#
        )
    }

    private func handlePut(path: String, bodyData: Data?, mode: Mode) -> (HTTPResponse, HTTPBody?) {
        let revision = extractRevision(from: bodyData)
        withState { current in
            current.recordedDryRunPaths.append(path)
            current.recordedRevisions.append(revision)
        }
        let isDryRun = path.contains("dry_run=true")
        switch mode {
        case .success(let diffJSON):
            return handlePutSuccess(bodyData: bodyData, isDryRun: isDryRun, diffJSON: diffJSON)
        case .validationError422:
            let payload =
                #"{"title":"Unprocessable Entity","status":422,"detail":"dashboard validation failed","#
                + #""validation_errors":["#
                + #"{"section_id":"overview","row_index":0,"widget_index":0,"field":"formula","#
                + #""message":"queries resolve to different steps"},"#
                + #"{"section_id":"overview","row_index":0,"widget_index":1,"field":"span","#
                + #""message":"declared spans sum to 13, exceeding 12 columns"}"#
                + #"]}"#
            return makeJSONResponse(status: 422, contentType: "application/problem+json", body: payload)
        case .conflict409(let currentRevision, let updatedBy):
            let payload =
                "{\"title\":\"Conflict\",\"status\":409,\"detail\":\"dashboard revision mismatch\","
                + "\"revision\":\(currentRevision),\"updated_at\":\"2026-12-09T14:30:00Z\","
                + "\"updated_by\":\"\(updatedBy)\"}"
            return makeJSONResponse(status: 409, contentType: "application/problem+json", body: payload)
        case .unauthorized401, .offline:
            return makeJSONResponse(
                status: 500,
                contentType: "application/problem+json",
                body: #"{"detail":"unexpected"}"#
            )
        }
    }

    private func handlePutSuccess(
        bodyData: Data?,
        isDryRun: Bool,
        diffJSON: String
    ) -> (HTTPResponse, HTTPBody?) {
        let nextRevision = withState { $0.storedRevision } + 1
        if !isDryRun, let bodyData {
            withState { current in
                current.storedBoardJSON = bodyData
                current.storedRevision = nextRevision
            }
        }
        let payload =
            "{\"name\":\"checkout-health\",\"revision\":\(nextRevision),"
            + "\"dry_run\":\(isDryRun ? "true" : "false"),"
            + "\"created_at\":\"2026-12-08T12:00:00Z\",\"updated_at\":\"2026-12-09T12:00:00Z\","
            + "\"updated_by\":\"device:ipad\",\"diff\":\(diffJSON)}"
        return makeJSONResponse(status: 200, contentType: "application/json", body: payload)
    }

    private func collectBody(_ body: HTTPBody?) async throws -> Data? {
        guard let body else {
            return nil
        }
        return try await Data(collecting: body, upTo: 2 << 20)
    }

    private func extractRevision(from data: Data?) -> Int64? {
        guard let data,
            let decoded = try? JSONDecoder().decode(JSONValue.self, from: data),
            case .object(let envelope) = decoded,
            case .integer(let revision) = envelope["revision"]
        else {
            return nil
        }
        return revision
    }

    private func makeJSONResponse(status: Int, contentType: String, body: String) -> (HTTPResponse, HTTPBody?) {
        var headers = HTTPFields()
        headers[.contentType] = contentType
        let response = HTTPResponse(status: .init(code: status), headerFields: headers)
        return (response, HTTPBody(Data(body.utf8)))
    }
}

@Suite("Dashboard Paste YAML Live-Service Contract Tests")
@MainActor
struct DashboardPasteYAMLServerContractTests {
    private struct ContractHarness {
        let session: DashboardEditSession
        let transport: PasteYAMLContractTransport
        let controller: DashboardPasteYAMLController
    }

    private static let candidateYAML = """
        version: 1
        dashboard: checkout-health
        title: Contract Pasted Board
        sections:
          - id: overview
            title: Overview
            rows:
              - height: medium
                widgets:
                  - type: note
                    title: Operations
                    markdown: Validated through live ObserveClient dry-run.
        """

    private func makeHarness() throws -> ContractHarness {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let transport = PasteYAMLContractTransport(
            initialBoardJSON: record.rawDocumentJSON,
            initialRevision: record.revision
        )
        let client = ObserveClient(
            baseURL: URL(string: "https://observe.example.test")!,
            bearerToken: "test-token",
            retryPolicy: .disabled,
            transport: transport
        )
        let service = LiveDashboardService(client: client)
        let controller = DashboardPasteYAMLController(
            session: session,
            dashboardService: service,
            initialText: Self.candidateYAML
        )
        return ContractHarness(session: session, transport: transport, controller: controller)
    }

    @Test("Dry-run success enables Replace, returns server diff, and never persists on server")
    func contractDryRunSuccessWithoutServerPersistence() async throws {
        let harness = try makeHarness()
        let originalStoredJSON = harness.transport.storedBoardJSON
        let originalStoredRevision = harness.transport.storedRevision
        let originalDraft = harness.session.draft

        let diffJSON =
            #"{"sections_added":[],"sections_removed":["payments-path"],"widgets_added":[],"#
            + #""widgets_removed":[],"widgets_changed":["#
            + #"{"section":"overview","row":0,"widget":0,"type":"note","title":"Operations"}]}"#
        harness.transport.setMode(.success(diffJSON: diffJSON))

        await harness.controller.validateCandidate()

        #expect(harness.transport.recordedDryRunPaths == ["/v1/dashboards/checkout-health?dry_run=true"])
        #expect(harness.transport.recordedRevisions == [originalStoredRevision])
        #expect(harness.controller.canConfirmReplace)
        #expect(harness.session.draft == originalDraft)

        #expect(harness.transport.storedBoardJSON == originalStoredJSON)
        #expect(harness.transport.storedRevision == originalStoredRevision)

        if case .validated(let candidate) = harness.controller.phase {
            #expect(candidate.dryRunOutcome.isDryRun)
            #expect(candidate.dryRunOutcome.diff.sectionsRemoved == ["payments-path"])
            #expect(candidate.dryRunOutcome.diff.widgetsChanged.count == 1)
        } else {
            Issue.record("Expected validated phase after dry-run 200.")
        }

        try harness.controller.confirmReplace()
        #expect(harness.session.draft.title == "Contract Pasted Board")
        #expect(harness.session.isDirty)
        #expect(harness.transport.storedBoardJSON == originalStoredJSON)
        #expect(harness.transport.storedRevision == originalStoredRevision)
    }

    @Test("Server HTTP 422 maps all validation findings separately from local checks and preserves session")
    func contractDryRun422ValidationFailure() async throws {
        let harness = try makeHarness()
        let priorDraft = harness.session.draft
        harness.transport.setMode(.validationError422)

        await harness.controller.validateCandidate()

        if case .serverValidationFailure(_, let findings) = harness.controller.phase {
            #expect(findings.count == 2)
            #expect(findings.allSatisfy { $0.source == .serverValidation && !$0.source.isLocal })
            #expect(findings[0].field == "formula")
            #expect(findings[1].field == "span")
        } else {
            Issue.record("Expected serverValidationFailure for HTTP 422, got \(harness.controller.phase)")
        }
        #expect(!harness.controller.canConfirmReplace)
        #expect(harness.controller.pastedText == Self.candidateYAML)
        #expect(harness.session.draft == priorDraft)
    }

    @Test("Server HTTP 409 surfaces revision drift metadata and preserves session and pasted text")
    func contractDryRun409RevisionDrift() async throws {
        let harness = try makeHarness()
        let priorDraft = harness.session.draft
        harness.transport.setMode(.conflict409(currentRevision: 7, updatedBy: "ci-bot"))

        await harness.controller.validateCandidate()

        if case .serverConflict(let metadata) = harness.controller.phase {
            #expect(metadata.currentRevision == 7)
            #expect(metadata.updatedBy == "ci-bot")
        } else {
            Issue.record("Expected serverConflict for HTTP 409, got \(harness.controller.phase)")
        }
        #expect(!harness.controller.canConfirmReplace)
        #expect(harness.controller.pastedText == Self.candidateYAML)
        #expect(harness.session.draft == priorDraft)
    }

    @Test("Server HTTP 401 surfaces authentication failure and preserves session and pasted text")
    func contractDryRun401AuthFailure() async throws {
        let harness = try makeHarness()
        let priorDraft = harness.session.draft
        harness.transport.setMode(.unauthorized401)

        await harness.controller.validateCandidate()

        if case .serverAuthFailure(let message, let requiresReenrollment) = harness.controller.phase {
            #expect(requiresReenrollment)
            #expect(message.contains("authenticated"))
        } else {
            Issue.record("Expected serverAuthFailure for HTTP 401, got \(harness.controller.phase)")
        }
        #expect(!harness.controller.canConfirmReplace)
        #expect(harness.controller.pastedText == Self.candidateYAML)
        #expect(harness.session.draft == priorDraft)
    }

    @Test("Offline connectivity failure explains Paste requires server connection and preserves session")
    func contractDryRunOfflineConnectivityFailure() async throws {
        let harness = try makeHarness()
        let priorDraft = harness.session.draft
        harness.transport.setMode(.offline)

        await harness.controller.validateCandidate()

        if case .serverConnectivityFailure(let message) = harness.controller.phase {
            #expect(message.contains("server connection"))
        } else {
            Issue.record("Expected serverConnectivityFailure when offline, got \(harness.controller.phase)")
        }
        #expect(!harness.controller.canConfirmReplace)
        #expect(harness.controller.pastedText == Self.candidateYAML)
        #expect(harness.session.draft == priorDraft)
    }
}
