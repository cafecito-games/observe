// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Lifecycle — Source-Isolated Delete, On call Reset & Dirty Gating (#247)")
@MainActor
struct DashboardLifecycleDeleteAndOnCallTests {
    @Test("Source-isolated local delete leaves same-name published and built-in boards untouched")
    func sourceIsolatedLocalDelete() async throws {
        let onCallDoc = try DashboardDecoder.decodeDocument(from: BuiltInDashboards.onCallRawJSON)
        let onCallPub = DashboardRecord(
            name: "on-call",
            revision: 2,
            createdAt: Date(),
            updatedAt: Date(),
            updatedBy: "ops",
            document: onCallDoc
        )
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: onCallPub)]),
            recordResponse: .success(onCallPub)
        )
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)
        let localOnCall = try lifecycle.createNewBoard(
            title: "My Local On call",
            storageName: "on-call",
            acknowledgedPublishedCollision: true
        )
        let localEntry = try #require(catalog.entry(for: localOnCall.catalogID))
        try lifecycle.deleteLocalBoard(entry: localEntry)

        #expect(catalog.entry(for: localOnCall.catalogID) == nil)
        #expect(catalog.entry(for: .builtInOnCall) != nil)
        #expect(catalog.entry(for: DashboardCatalogID(source: .published, stableID: "on-call")) != nil)
    }

    @Test("Published delete detects revision drift before and during confirm and re-prompts")
    func publishedDeleteRevisionReconfirmation() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let rev3 = makeSummary(from: pubRecord, revision: 3)
        let rev4 = makeSummary(from: pubRecord, revision: 4, updatedBy: "teammate")
        let rev5 = makeSummary(from: pubRecord, revision: 5, updatedBy: "alice")
        let service = FakeDashboardService(listResponse: .success([rev3]), recordResponse: .success(pubRecord))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)
        let pubEntry = try #require(
            catalog.entry(for: DashboardCatalogID(source: .published, stableID: pubRecord.name))
        )

        service.enqueueListResponse(.success([rev4]))
        await lifecycle.preparePublishedDelete(entry: pubEntry)
        guard case .awaitingConfirmation(let confirmation) = lifecycle.publishedDeletePhase else {
            Issue.record("Expected awaitingConfirmation")
            return
        }
        #expect(confirmation.seenRevision == 3)
        #expect(confirmation.confirmedRevision == 4)
        #expect(confirmation.revisionChangedSinceSeen)

        service.enqueueListResponse(.success([rev5]))
        let firstAttempt = await lifecycle.confirmPublishedDelete(confirmation)
        #expect(!firstAttempt)
        #expect(service.deleteDashboardCallCount == 0)
        guard case .awaitingConfirmation(let reconfirmed) = lifecycle.publishedDeletePhase else {
            Issue.record("Expected reconfirmation on second revision bump")
            return
        }
        #expect(reconfirmed.confirmedRevision == 5)
    }

    @Test("Published delete reconciles ambiguous outcomes without falsely claiming deletion or touching local copy")
    func publishedDeleteAmbiguousReconciliation() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let rev3 = makeSummary(from: pubRecord, revision: 3)
        let service = FakeDashboardService(listResponse: .success([rev3]), recordResponse: .success(pubRecord))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)
        let sameNameLocal = try lifecycle.createNewBoard(
            title: "Local Checkout",
            storageName: pubRecord.name,
            acknowledgedPublishedCollision: true
        )
        let pubID = DashboardCatalogID(source: .published, stableID: pubRecord.name)
        let pubEntry = try #require(catalog.entry(for: pubID))

        service.enqueueListResponse(.success([rev3]))
        await lifecycle.preparePublishedDelete(entry: pubEntry)
        guard case .awaitingConfirmation(let confirmation) = lifecycle.publishedDeletePhase else {
            Issue.record("Expected confirmation")
            return
        }

        // Ambiguous timeout where server still holds the board -> does NOT claim deletion.
        service.enqueueListResponse(.success([rev3]))
        service.enqueueDeleteResponse(.failure(.indeterminateWriteOutcome(message: "timeout")))
        service.enqueueListResponse(.success([rev3]))
        #expect(!(await lifecycle.confirmPublishedDelete(confirmation)))
        if case .stillExistsAfterAmbiguousDelete = lifecycle.publishedDeletePhase {
            #expect(catalog.entry(for: pubID) != nil)
        } else {
            Issue.record("Expected stillExistsAfterAmbiguousDelete")
        }

        // Ambiguous timeout where list + get confirm 404 -> removes ONLY published entry.
        service.enqueueListResponse(.success([rev3]))
        service.enqueueDeleteResponse(.failure(.indeterminateWriteOutcome(message: "timeout")))
        service.enqueueListResponse(.success([]))
        service.enqueueRecordResponse(.failure(.notFound(message: "deleted")))
        #expect(await lifecycle.confirmPublishedDelete(confirmation))
        #expect(catalog.entry(for: pubID) == nil)
        #expect(catalog.entry(for: sameNameLocal.catalogID) != nil)
    }

    @Test("On call override blocks publish/delete and resets cleanly without touching same-name boards")
    func onCallOverrideAndResetPolicy() async throws {
        let onCallPub = try makePublishedOnCallRecord(revision: 1)
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: onCallPub)]),
            recordResponse: .success(onCallPub)
        )
        let repo = FailingLifecycleLocalRepository()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1", dashboardService: service, localRepository: repo)
        await catalog.load()

        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)
        let ordinaryLocal = try lifecycle.createNewBoard(
            title: "Ordinary Local On call",
            storageName: "on-call",
            acknowledgedPublishedCollision: true
        )
        let shipped = try #require(catalog.builtInOnCallEntry)
        #expect(!DashboardLifecycleValidation.isPublishAllowed(for: .builtIn))
        #expect(
            DashboardLifecycleValidation.onCallPublishBlockedMessage == "Duplicate On call to publish a shared board")
        #expect(!DashboardLifecycleValidation.isDeleteAllowed(for: shipped))
        #expect(!DashboardLifecycleValidation.isResetAllowed(for: shipped))

        let editSession = try DashboardEditSession(catalogEntry: shipped)
        try editSession.setTitle("Custom Night Shift")
        _ = try catalog.upsertLocalDashboard(
            stableID: BuiltInDashboards.onCallID,
            rawJSON: try editSession.compile().canonicalJSON,
            isBuiltInOverride: true
        )
        let overridden = try #require(catalog.builtInOnCallEntry)
        #expect(overridden.hasBuiltInOverride)

        repo.failReset = true
        #expect(throws: DashboardLifecycleError.self) { _ = try lifecycle.resetOnCallOverride(entry: overridden) }
        #expect(catalog.builtInOnCallEntry?.hasBuiltInOverride == true)

        repo.failReset = false
        #expect(try lifecycle.resetOnCallOverride(entry: overridden))
        #expect(catalog.builtInOnCallEntry?.hasBuiltInOverride == false)
        #expect(catalog.builtInOnCallEntry?.effectiveDocument == (try BuiltInDashboards.decodeOnCall()))
        #expect(catalog.entry(for: ordinaryLocal.catalogID) != nil)
        #expect(catalog.entry(for: DashboardCatalogID(source: .published, stableID: "on-call")) != nil)
    }

    @Test("Lifecycle mutations are blocked while another edit session is dirty")
    func dirtySessionGatesLifecycleMutations() async throws {
        let service = FakeDashboardService(listResponse: .success([]))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()
        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)
        let onCall = try #require(catalog.builtInOnCallEntry)

        #expect(throws: DashboardLifecycleError.activeDirtyEditSession) {
            _ = try lifecycle.createNewBoard(
                title: "Blocked",
                storageName: "blocked",
                hasActiveDirtyEditSession: true
            )
        }
        #expect(throws: DashboardLifecycleError.activeDirtyEditSession) {
            _ = try lifecycle.duplicateBoard(
                entry: onCall,
                newTitle: "Blocked Copy",
                newStorageName: "blocked-copy",
                hasActiveDirtyEditSession: true
            )
        }
    }

    private func makePublishedOnCallRecord(revision: Int64) throws -> DashboardRecord {
        DashboardRecord(
            name: "on-call",
            revision: revision,
            createdAt: Date(),
            updatedAt: Date(),
            updatedBy: "ops",
            document: try DashboardDecoder.decodeDocument(from: BuiltInDashboards.onCallRawJSON)
        )
    }

    private func makeSummary(
        from record: DashboardRecord,
        revision: Int64? = nil,
        updatedBy: String? = nil
    ) -> DashboardSummary {
        DashboardSummary(
            name: record.name,
            title: record.document.title,
            project: record.document.project,
            revision: revision ?? record.revision,
            updatedAt: record.updatedAt,
            updatedBy: updatedBy ?? record.updatedBy,
            widgetCount: record.document.widgetCount
        )
    }
}
