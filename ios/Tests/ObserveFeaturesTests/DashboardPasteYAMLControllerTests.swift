// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Atomic Paste YAML Controller")
@MainActor
struct DashboardPasteYAMLControllerTests {
    private static let validReplacementYAML = """
        version: 1
        dashboard: checkout-health
        title: Pasted Checkout Board
        future_paste_field: preserved
        sections:
          - id: overview
            title: Overview
            rows:
              - height: medium
                widgets:
                  - type: note
                    title: Runbook
                    markdown: Replaced atomically.
        """

    @Test("Paste YAML rejects unsafe YAML and identity mismatches before dry-run")
    func pasteRejectsLocalYAMLAndIdentityErrors() async throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let priorDraft = session.draft
        let fakeService = FakeDashboardService()
        let controller = DashboardPasteYAMLController(session: session, dashboardService: fakeService)

        let anchorYAML = "version: 1\ndashboard: &id checkout-health\ntitle: Bad\n"
        controller.pastedText = anchorYAML
        await controller.validateCandidate()
        if case .localFailure(let source, _, let findings) = controller.phase {
            #expect(source == .localYAML)
            #expect(source.isLocal)
            #expect(findings.first?.line == 2)
        } else {
            Issue.record("Expected localYAML failure, got \(controller.phase)")
        }
        #expect(controller.pastedText == anchorYAML)
        #expect(!controller.canConfirmReplace)
        #expect(fakeService.dryRunDashboardCallCount == 0)
        #expect(session.draft == priorDraft)

        let otherBoardYAML = """
            version: 1
            dashboard: other-board
            title: Other Board
            sections:
              - id: overview
                title: Overview
                rows:
                  - height: medium
                    widgets:
                      - type: note
                        markdown: Hello
            """
        controller.pastedText = otherBoardYAML
        await controller.validateCandidate()
        if case .localFailure(let source, _, let findings) = controller.phase {
            #expect(source == .localSchema)
            #expect(findings.first?.field == "dashboard")
            #expect(findings.first?.message.contains("Duplicate") == true)
        } else {
            Issue.record("Expected localSchema identity mismatch, got \(controller.phase)")
        }
        #expect(controller.pastedText == otherBoardYAML)
        #expect(fakeService.dryRunDashboardCallCount == 0)
        #expect(session.draft == priorDraft)
    }

    @Test("Paste YAML labels local formula errors separately and blocks dry-run")
    func pasteRejectsLocalFormulaErrorsSeparately() async throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let priorSnapshot = session.lastCompiledSnapshot
        let fakeService = FakeDashboardService()
        let controller = DashboardPasteYAMLController(session: session, dashboardService: fakeService)

        let badFormulaYAML = """
            version: 1
            dashboard: checkout-health
            title: Bad Formula Board
            queries:
              total:
                metric: api.requests
            sections:
              - id: overview
                title: Overview
                rows:
                  - height: compact
                    widgets:
                      - type: stat
                        title: Broken Rate
                        formula: missing_errors / total * 100
                        unit: "%"
            """
        controller.pastedText = badFormulaYAML
        await controller.validateCandidate()

        if case .localFailure(let source, _, let findings) = controller.phase {
            #expect(source == .localFormula)
            #expect(source.displayTitle != DashboardPasteFindingSource.serverValidation.displayTitle)
            #expect(findings.first?.field == "formula")
            #expect(findings.first?.formulaSpan != nil)
        } else {
            Issue.record("Expected localFormula failure, got \(controller.phase)")
        }
        #expect(controller.pastedText == badFormulaYAML)
        #expect(!controller.canConfirmReplace)
        #expect(fakeService.dryRunDashboardCallCount == 0)
        #expect(session.lastCompiledSnapshot == priorSnapshot)
    }

    @Test("Paste YAML requires explicit Replace confirmation and invalidates when text is edited")
    func pasteRequiresConfirmationAndInvalidatesOnEdit() async throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let originalTitle = session.draft.title
        let fakeService = FakeDashboardService()

        let controller = DashboardPasteYAMLController(session: session, dashboardService: fakeService)
        controller.pastedText = Self.validReplacementYAML
        await controller.validateCandidate()

        #expect(fakeService.dryRunDashboardCallCount == 1)
        #expect(fakeService.recordedDryRunRequests.first?.name == "checkout-health")
        #expect(fakeService.recordedDryRunRequests.first?.revision == record.revision)
        #expect(controller.canConfirmReplace)
        #expect(session.draft.title == originalTitle)
        #expect(!session.isDirty)

        controller.pastedText = Self.validReplacementYAML + "# trailing edit\n"
        #expect(!controller.canConfirmReplace)
        #expect(controller.phase == .idle)
        #expect(throws: DashboardEditError.self) {
            try controller.confirmReplace()
        }
        #expect(session.draft.title == originalTitle)

        controller.cancel()
        #expect(session.draft.title == originalTitle)
        #expect(controller.pastedText.contains("Pasted Checkout Board"))
    }

    @Test("Explicit Replace installs candidate atomically, preserves unknown fields, and is idempotent")
    func pasteConfirmReplaceIsAtomicAndIdempotent() async throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let fakeService = FakeDashboardService()
        let controller = DashboardPasteYAMLController(
            session: session,
            dashboardService: fakeService,
            initialText: Self.validReplacementYAML
        )

        await controller.validateCandidate()
        try controller.confirmReplace()

        #expect(session.draft.title == "Pasted Checkout Board")
        #expect(session.baselineRevision == record.revision)
        #expect(session.isDirty)
        #expect(session.draft.unknownFields["future_paste_field"] == .string("preserved"))
        let installedJSON = session.lastCompiledSnapshot.canonicalJSON
        let installedCount = session.changedItemCount

        await controller.validateCandidate()
        try controller.confirmReplace()
        #expect(session.lastCompiledSnapshot.canonicalJSON == installedJSON)
        #expect(session.changedItemCount == installedCount)
    }

    @Test("Paste YAML ignores stale dry-run response when user edits text while request is in flight")
    func pasteDiscardsStaleInFlightDryRun() async throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let gate = FakeSuspensionGate()
        let fakeService = FakeDashboardService()
        fakeService.setDryRunHandler { request in
            try await gate.wait()
            return DashboardSubmissionOutcome(
                name: request.name,
                revision: (request.revision ?? 0) + 1,
                isDryRun: true,
                createdAt: Date(timeIntervalSince1970: 1_765_200_000),
                updatedAt: Date(timeIntervalSince1970: 1_765_200_000),
                updatedBy: "device:ipad",
                diff: DashboardDiff()
            )
        }

        let controller = DashboardPasteYAMLController(
            session: session,
            dashboardService: fakeService,
            initialText: Self.validReplacementYAML
        )
        let validationTask = Task {
            await controller.validateCandidate()
        }
        await gate.waitUntilArrivals()
        #expect(controller.phase.isValidating)

        controller.pastedText = Self.validReplacementYAML.replacingOccurrences(
            of: "Pasted Checkout Board",
            with: "Edited Mid-Flight"
        )
        gate.releaseAll()
        await validationTask.value

        #expect(controller.phase == .idle)
        #expect(!controller.canConfirmReplace)
        #expect(session.draft.title == record.document.title)
    }

    @Test("Paste YAML models redact pasted text and raw JSON in descriptions")
    func pasteModelsRedactSensitiveText() async throws {
        let secret = "TOP_SECRET_QUERY_FILTER_TOKEN_12345"
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let session = try DashboardEditSession(publishedRecord: record)
        let fakeService = FakeDashboardService()
        let controller = DashboardPasteYAMLController(session: session, dashboardService: fakeService)

        controller.pastedText = """
            version: 1
            dashboard: checkout-health
            title: Redaction Check
            sections:
              - id: overview
                title: Overview
                rows:
                  - height: medium
                    widgets:
                      - type: note
                        markdown: "\(secret)"
            """
        await controller.validateCandidate()

        #expect(!String(describing: controller).contains(secret))
        #expect(!String(reflecting: controller).contains(secret))
        if case .validated(let candidate) = controller.phase {
            #expect(!candidate.description.contains(secret))
            #expect(!candidate.debugDescription.contains(secret))
        } else {
            Issue.record("Expected validated candidate.")
        }
    }
}
