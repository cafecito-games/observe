// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Commit — 409 Conflict Branches & Indeterminate Timeout Reconciliation (#246)")
@MainActor
struct DashboardCommitConflictTests {
    private struct CommitHarness {
        let service: FakeDashboardService
        let session: DashboardEditSession
        let commit: DashboardCommitController
    }
    @Test("HTTP 409 Reload theirs requires confirmation, preserves mine on fetch failure, and replaces atomically")
    func conflict409ReloadTheirsFlow() async throws {
        let rev3 = try ObserveContractFixtures.populatedDashboardRecord()
        let rev4 = try makeRevisedRecord(from: rev3, revision: 4, title: "Teammate Rev 4", updatedBy: "bob")
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: rev3)]),
            recordResponse: .failure(.unreachable(message: "temporary network drop")),
            dryRunResponse: .failure(
                .dashboardConflict(
                    DashboardConflictMetadata(currentRevision: 4, updatedAt: rev4.updatedAt, updatedBy: "bob")
                )
            )
        )
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let session = try DashboardEditSession(publishedRecord: rev3)
        try session.setTitle("My Local Edit")
        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: DashboardCatalogID(source: .published, stableID: rev3.name),
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )

        await commit.beginPublish()
        commit.requestReloadTheirs()
        if case .conflict(let confirming) = commit.phase {
            #expect(confirming.stage == .confirmingReload)
        } else {
            Issue.record("Expected confirmingReload stage")
        }

        await commit.confirmReloadTheirs()
        #expect(session.draft.title == "My Local Edit")
        #expect(session.baselineRevision == 3)

        service.setRecordResponse(.success(rev4))
        commit.requestReloadTheirs()
        await commit.confirmReloadTheirs()
        #expect(session.draft.title == "Teammate Rev 4")
        #expect(session.baselineRevision == 4)
        #expect(!session.isDirty)
    }

    @Test("HTTP 409 Overwrite with mine refetches, re-dry-runs, requires second confirm, and handles repeated 409")
    func conflict409OverwriteWithMineAndRepeatedConflict() async throws {
        let rev3 = try ObserveContractFixtures.populatedDashboardRecord()
        let rev4 = try makeRevisedRecord(from: rev3, revision: 4, title: "Editor B Rev 4", updatedBy: "editor-b")
        let rev5 = try makeRevisedRecord(from: rev3, revision: 5, title: "Editor C Rev 5", updatedBy: "editor-c")
        let harness = try await makeCommitHarness(baseRecord: rev3, editedTitle: "Editor A Final")
        let rev6Mine = try makeRevisedRecord(from: rev3, revision: 6, title: "Editor A Final", updatedBy: "editor-a")

        harness.service.enqueueDryRunResponse(.success(makeOutcome(name: rev3.name, rev: 4, dryRun: true)))
        harness.service.enqueuePublishResponse(
            .failure(.dashboardConflict(DashboardConflictMetadata(currentRevision: 4, updatedBy: "editor-b")))
        )
        await harness.commit.beginPublish()
        await harness.commit.confirmPublish()

        harness.service.enqueueRecordResponse(.success(rev4))
        harness.service.enqueueDryRunResponse(.success(makeOutcome(name: rev3.name, rev: 5, dryRun: true)))
        await harness.commit.beginOverwriteWithMine()
        #expect(harness.service.recordedDryRunRequests.last?.revision == 4)
        #expect(harness.service.publishDashboardCallCount == 1)

        // Second explicit confirmation hits ANOTHER 409 (rev 5) -> returns to choosing with NO silent retry.
        harness.service.enqueuePublishResponse(
            .failure(.dashboardConflict(DashboardConflictMetadata(currentRevision: 5, updatedBy: "editor-c")))
        )
        await harness.commit.confirmOverwriteRevision()
        #expect(harness.service.recordedPublishRequests.last?.revision == 4)
        #expect(harness.service.publishDashboardCallCount == 2)
        guard case .conflict(let secondConflict) = harness.commit.phase else {
            Issue.record("Expected return to conflict choosing")
            return
        }
        #expect(secondConflict.stage == .choosing)
        #expect(secondConflict.metadata.currentRevision == 5)

        // Fresh decision against rev 5 completes cleanly.
        harness.service.enqueueRecordResponse(.success(rev5))
        harness.service.enqueueDryRunResponse(.success(makeOutcome(name: rev3.name, rev: 6, dryRun: true)))
        await harness.commit.beginOverwriteWithMine()
        harness.service.enqueuePublishResponse(.success(makeOutcome(name: rev3.name, rev: 6, dryRun: false)))
        harness.service.enqueueRecordResponse(.success(rev6Mine))
        await harness.commit.confirmOverwriteRevision()
        #expect(harness.service.recordedPublishRequests.last?.revision == 5)
        #expect(harness.session.baselineRevision == 6)
        #expect(!harness.session.isDirty)
    }

    @Test("Ambiguous PUT timeout detects unchanged server state and rejects malformed refetches")
    func indeterminateTimeoutUnchangedAndMalformedRefetch() async throws {
        let rev3 = try ObserveContractFixtures.populatedDashboardRecord()
        let harness = try await makeCommitHarness(baseRecord: rev3, editedTitle: "Timeout Candidate")

        // Unchanged rev 3 on server -> indeterminateOutcome.
        harness.service.enqueueDryRunResponse(.success(makeOutcome(name: rev3.name, rev: 4, dryRun: true)))
        harness.service.enqueuePublishResponse(.failure(.indeterminateWriteOutcome(message: "connection lost")))
        harness.service.enqueueRecordResponse(.success(rev3))
        await harness.commit.beginPublish()
        await harness.commit.confirmPublish()
        if case .indeterminateOutcome(_, let latest) = harness.commit.phase {
            #expect(latest?.revision == 3)
        } else {
            Issue.record("Expected indeterminateOutcome")
        }
        #expect(harness.session.isDirty)

        // Mismatched board identity on refetch -> malformedRefetch (never claims success).
        harness.commit.dismissModalOrBanner()
        let wrongBoard = try DashboardEditSession.makeNewBoard(name: "wrong-board", title: "Wrong")
        let wrongRecord = DashboardRecord(
            name: "wrong-board",
            revision: 4,
            createdAt: Date(),
            updatedAt: Date(),
            updatedBy: "bot",
            document: wrongBoard.baseline.document
        )
        harness.service.enqueueDryRunResponse(.success(makeOutcome(name: rev3.name, rev: 4, dryRun: true)))
        harness.service.enqueuePublishResponse(.failure(.indeterminateWriteOutcome(message: "timeout")))
        harness.service.enqueueRecordResponse(.success(wrongRecord))
        await harness.commit.beginPublish()
        await harness.commit.confirmPublish()
        if case .failure(let failure) = harness.commit.phase {
            #expect(failure.kind == .malformedRefetch)
        } else {
            Issue.record("Expected malformedRefetch failure")
        }
        #expect(harness.session.isDirty)
    }

    @Test("Ambiguous PUT timeout adopts matching canonical JSON regardless of whitespace formatting")
    func indeterminateTimeoutAdoptsCanonicalMatch() async throws {
        let rev3 = try ObserveContractFixtures.populatedDashboardRecord()
        let harness = try await makeCommitHarness(baseRecord: rev3, editedTitle: "Timeout Candidate")
        let candidateJSON = try harness.session.compile().canonicalJSON
        let prettyData = try JSONSerialization.data(
            withJSONObject: try JSONSerialization.jsonObject(with: candidateJSON),
            options: [.prettyPrinted]
        )
        let matchingRev4 = DashboardRecord(
            name: rev3.name,
            revision: 4,
            createdAt: rev3.createdAt,
            updatedAt: Date(),
            updatedBy: "editor-a",
            document: try DashboardDecoder.decodeDocument(from: prettyData)
        )

        harness.service.enqueueDryRunResponse(.success(makeOutcome(name: rev3.name, rev: 4, dryRun: true)))
        harness.service.enqueuePublishResponse(.failure(.indeterminateWriteOutcome(message: "timeout")))
        harness.service.enqueueRecordResponse(.success(matchingRev4))
        await harness.commit.beginPublish()
        await harness.commit.confirmPublish()

        #expect(!harness.session.isDirty)
        #expect(harness.session.baselineRevision == 4)
        if case .succeeded(.published(_, let adopted, _, _)) = harness.commit.phase {
            #expect(adopted.revision == 4)
        } else {
            Issue.record("Expected adopted publish success")
        }
    }

    private func makeCommitHarness(
        baseRecord: DashboardRecord,
        editedTitle: String
    ) async throws -> CommitHarness {
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: baseRecord)]),
            recordResponse: .success(baseRecord)
        )
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()
        let session = try DashboardEditSession(publishedRecord: baseRecord)
        try session.setTitle(editedTitle)
        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: DashboardCatalogID(source: .published, stableID: baseRecord.name),
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )
        return CommitHarness(service: service, session: session, commit: commit)
    }

    private func makeSummary(from record: DashboardRecord) -> DashboardSummary {
        DashboardSummary(
            name: record.name,
            title: record.document.title,
            project: record.document.project,
            revision: record.revision,
            updatedAt: record.updatedAt,
            updatedBy: record.updatedBy,
            widgetCount: record.document.widgetCount
        )
    }

    private func makeOutcome(name: String, rev: Int64, dryRun: Bool) -> DashboardSubmissionOutcome {
        let now = Date(timeIntervalSince1970: 1_765_200_000)
        return DashboardSubmissionOutcome(
            name: name,
            revision: rev,
            isDryRun: dryRun,
            createdAt: now,
            updatedAt: now,
            updatedBy: "editor",
            diff: DashboardDiff()
        )
    }

    private func makeRevisedRecord(
        from base: DashboardRecord,
        revision: Int64,
        title: String,
        updatedBy: String
    ) throws -> DashboardRecord {
        let tempSession = try DashboardEditSession(publishedRecord: base)
        try tempSession.setTitle(title)
        let doc = try DashboardDecoder.decodeDocument(from: try tempSession.compile().canonicalJSON)
        return DashboardRecord(
            name: base.name,
            revision: revision,
            createdAt: base.createdAt,
            updatedAt: Date(),
            updatedBy: updatedBy,
            document: doc
        )
    }
}
