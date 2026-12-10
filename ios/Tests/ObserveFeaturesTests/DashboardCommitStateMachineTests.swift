// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Commit — Save Local, Publish Dry-Run, 422 Validation & Auth (#246)")
@MainActor
struct DashboardCommitStateMachineTests {
    @Test("Save on This iPad works offline, updates local ID in place, and forks published cleanly")
    func saveLocalOfflineAndForking() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: pubRecord)]),
            recordResponse: .success(pubRecord),
            dryRunResponse: .failure(.unreachable(message: "offline")),
            publishResponse: .failure(.unreachable(message: "offline"))
        )
        let repo = InMemoryLocalDashboardRepository()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: repo
        )
        await catalog.load()

        let pubID = DashboardCatalogID(source: .published, stableID: pubRecord.name)
        let session = try DashboardEditSession(publishedRecord: pubRecord)
        var selectionUpdates: [DashboardCatalogID] = []
        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: pubID,
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator(),
            makeStableLocalID: { "local-fork-1" },
            onCatalogSelectionUpdated: { selectionUpdates.append($0) }
        )

        try session.setTitle("Offline Scratch Title")
        #expect(commit.saveLocal())
        #expect(service.dryRunDashboardCallCount == 0)
        #expect(service.publishDashboardCallCount == 0)
        #expect(!session.isDirty)
        #expect(selectionUpdates == [DashboardCatalogID(source: .local, stableID: "local-fork-1")])
        #expect(catalog.entry(for: pubID)?.title == pubRecord.document.title)

        try session.setTitle("Updated Local Fork")
        #expect(commit.saveLocal())
        #expect(try repo.fetchDashboards(forServerProfileID: "server-1").count == 1)
        #expect(catalog.entry(for: commit.activeCatalogID)?.title == "Updated Local Fork")
    }

    @Test("Publish always dry-runs first, requires confirmation, refetches, and preserves source-local copy")
    func publishDryRunConfirmRefetchKeepsLocalCopy() async throws {
        let service = FakeDashboardService(listResponse: .success([]))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let created = try DashboardLifecycleController(
            catalogStore: catalog,
            dashboardService: service,
            makeStableLocalID: { "local-board-1" }
        ).createNewBoard(title: "Checkout Overview", storageName: "checkout-overview")
        let session = created.session
        try session.setTitle("Checkout Overview Live")
        let storedRev1 = try makeStoredRecord(from: session, revision: 1, updatedBy: "alice")
        let expectedDiff = DashboardDiff(sectionsAdded: ["overview"])

        service.setDryRunResponse(
            .success(makeOutcome(name: "checkout-overview", rev: 1, dryRun: true, diff: expectedDiff)))
        service.setPublishResponse(
            .success(makeOutcome(name: "checkout-overview", rev: 1, dryRun: false, diff: expectedDiff)))
        service.setRecordResponse(.success(storedRev1))

        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: created.catalogID,
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator()
        )

        await commit.beginPublish()
        #expect(service.dryRunDashboardCallCount == 1)
        #expect(service.publishDashboardCallCount == 0)
        #expect(service.recordedDryRunRequests.first?.revision == nil)
        guard case .awaitingPublishConfirmation(let preview) = commit.phase else {
            Issue.record("Expected awaitingPublishConfirmation")
            return
        }
        #expect(preview.dryRunOutcome.diff == expectedDiff)

        commit.dismissModalOrBanner()
        #expect(service.publishDashboardCallCount == 0)

        await commit.beginPublish()
        await commit.confirmPublish()
        let pubID = DashboardCatalogID(source: .published, stableID: "checkout-overview")
        #expect(service.publishDashboardCallCount == 1)
        #expect(commit.activeCatalogID == pubID)
        #expect(session.baselineRevision == 1)
        #expect(!session.isDirty)
        #expect(catalog.entry(for: created.catalogID) != nil)
    }

    @Test("HTTP 422 publishes nothing, preserves candidate, and retains unrepresented raw finding paths")
    func validation422PreservesAllFindings() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let findings = [
            DashboardValidationFinding(
                sectionID: "overview",
                rowIndex: 0,
                widgetIndex: 0,
                field: "agg",
                message: "invalid aggregation"
            ),
            DashboardValidationFinding(
                field: "future_schema.experimental_flag",
                message: "unsupported flag value"
            ),
        ]
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: pubRecord)]),
            recordResponse: .success(pubRecord),
            dryRunResponse: .failure(.dashboardValidationFailed(DashboardValidationFailure(findings: findings)))
        )
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let session = try DashboardEditSession(publishedRecord: pubRecord)
        try session.setTitle("Candidate With 422")
        let navigator = DashboardValidationFindingNavigator()
        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: DashboardCatalogID(source: .published, stableID: pubRecord.name),
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: navigator
        )

        await commit.beginPublish()
        #expect(service.publishDashboardCallCount == 0)
        #expect(session.draft.title == "Candidate With 422")
        #expect(navigator.mappedFindings.count == 2)
        #expect(!navigator.mappedFindings[1].isRepresentedByControl)
        #expect(navigator.mappedFindings[1].target.rawFieldKey == "future_schema.experimental_flag")
        #expect(navigator.navigateNext(in: session)?.index == 1)
        #expect(navigator.navigatePrevious(in: session)?.index == 0)
    }

    @Test("Auth failures trigger re-enrolment, preserve candidate, allow Save Local, and redact logs")
    func authPinningAndRedaction() async throws {
        let rev3 = try ObserveContractFixtures.populatedDashboardRecord()
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: rev3)]),
            recordResponse: .success(rev3),
            dryRunResponse: .failure(.unauthorized(statusCode: 401, message: "revoked"))
        )
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let session = try DashboardEditSession(publishedRecord: rev3)
        try session.setTitle("Secret Internal Title")
        var reenrollErrors: [ObserveError] = []
        let commit = DashboardCommitController(
            session: session,
            activeCatalogID: DashboardCatalogID(source: .published, stableID: rev3.name),
            catalogStore: catalog,
            dashboardService: service,
            findingNavigator: DashboardValidationFindingNavigator(),
            onReenrollmentRequired: { reenrollErrors.append($0) }
        )

        #expect(!String(describing: commit).contains("Secret Internal Title"))
        #expect(!String(reflecting: commit).contains("Secret Internal Title"))

        await commit.beginPublish()
        #expect(reenrollErrors.count == 1)
        if case .failure(let failure) = commit.phase {
            #expect(failure.kind == .authRequired)
            #expect(failure.requiresReenrollment)
            #expect(failure.canSaveLocal)
        } else {
            Issue.record("Expected authRequired failure")
        }
        #expect(commit.saveLocal())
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

    private func makeOutcome(
        name: String,
        rev: Int64,
        dryRun: Bool,
        diff: DashboardDiff = DashboardDiff()
    ) -> DashboardSubmissionOutcome {
        let now = Date(timeIntervalSince1970: 1_765_200_000)
        return DashboardSubmissionOutcome(
            name: name,
            revision: rev,
            isDryRun: dryRun,
            createdAt: now,
            updatedAt: now,
            updatedBy: "alice",
            diff: diff
        )
    }

    private func makeStoredRecord(
        from session: DashboardEditSession,
        revision: Int64,
        updatedBy: String
    ) throws -> DashboardRecord {
        let json = try session.compile().canonicalJSON
        let doc = try DashboardDecoder.decodeDocument(from: json)
        return DashboardRecord(
            name: session.dashboardName,
            revision: revision,
            createdAt: Date(),
            updatedAt: Date(),
            updatedBy: updatedBy,
            document: doc
        )
    }
}
