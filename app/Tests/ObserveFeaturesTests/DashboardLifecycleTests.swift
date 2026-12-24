// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Lifecycle — Slugging, Starter Fixture, Create & Duplicate (#247)")
@MainActor
struct DashboardLifecycleTests {
    @Test("Slugging and storage-name grammar enforce Go schema boundaries")
    func sluggingAndNameBoundaries() {
        #expect(DashboardLifecycleValidation.suggestStorageName(from: "Checkout Health!") == "checkout-health")
        #expect(DashboardLifecycleValidation.suggestStorageName(from: "  API_v2 / p99 ") == "api_v2-p99")
        #expect(DashboardLifecycleValidation.suggestStorageName(from: "Café Latency") == "cafe-latency")
        #expect(DashboardLifecycleValidation.suggestStorageName(from: "!!!") == "")

        let longSlug = DashboardLifecycleValidation.suggestStorageName(from: String(repeating: "a", count: 80))
        #expect(longSlug.count == 64)
        #expect(DashboardNameValidator.isValid(longSlug))

        let emptyResult = DashboardLifecycleValidation.validateBoardIdentity(
            title: "   ",
            storageName: "",
            catalogEntries: []
        )
        #expect(emptyResult.titleError != nil)
        #expect(emptyResult.storageNameError != nil)
        #expect(!emptyResult.canSubmit(acknowledgedPublishedCollision: false))

        let invalidNames = ["-invalid", "Checkout", String(repeating: "x", count: 65)]
        for invalidName in invalidNames {
            let result = DashboardLifecycleValidation.validateBoardIdentity(
                title: "Valid Title",
                storageName: invalidName,
                catalogEntries: []
            )
            #expect(result.storageNameError != nil)
        }
    }

    @Test("Canonical starter fixture produces exact golden version-1 JSON and selects starter note")
    func canonicalStarterGoldenJSON() throws {
        let json = try DashboardStarterFixture.makeCanonicalJSON(
            name: "checkout-health",
            title: "Checkout Health"
        )
        let expected =
            #"{"dashboard":"checkout-health","range":"1h","refresh":"30s","sections":["#
            + #"{"id":"overview","rows":[{"height":"medium","widgets":["#
            + #"{"markdown":"Add widgets from the palette.","span":12,"type":"note"}"#
            + #"]}],"title":"Overview"}],"title":"Checkout Health","version":1}"#
        #expect(String(data: json, encoding: .utf8) == expected)

        let fromFactory = try DashboardEditSession.makeNewBoard(
            name: "checkout-health",
            title: "Checkout Health"
        )
        #expect(fromFactory.baseline.canonicalJSON == json)
        #expect(fromFactory.draft.version == 1)
        #expect(fromFactory.draft.range == "1h")
        #expect(fromFactory.draft.refresh == "30s")
        #expect(fromFactory.draft.sections[0].sectionID == "overview")
        #expect(fromFactory.draft.sections[0].rows[0].height == .medium)
        let starterWidgetID = try #require(fromFactory.draft.sections[0].rows[0].widgets.first?.id)
        #expect(fromFactory.selection == .widget(starterWidgetID))
    }

    @Test("New Board discloses published collisions, rejects duplicate local names, and fails closed on write error")
    func newBoardValidationCollisionsAndPersistence() async throws {
        let publishedRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: publishedRecord)]),
            recordResponse: .success(publishedRecord)
        )
        let repo = FailingLifecycleLocalRepository()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: repo
        )
        await catalog.load()
        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)

        let validation = DashboardLifecycleValidation.validateBoardIdentity(
            title: "Local Fork",
            storageName: publishedRecord.name,
            catalogEntries: catalog.entries
        )
        #expect(validation.requiresCollisionAcknowledgement)
        #expect(!validation.canSubmit(acknowledgedPublishedCollision: false))
        #expect(validation.canSubmit(acknowledgedPublishedCollision: true))

        #expect(throws: DashboardLifecycleError.publishedCollisionNotAcknowledged(name: publishedRecord.name)) {
            _ = try lifecycle.createNewBoard(title: "Local Fork", storageName: publishedRecord.name)
        }

        repo.failUpsert = true
        #expect(throws: DashboardLifecycleError.self) {
            _ = try lifecycle.createNewBoard(
                title: "Local Fork",
                storageName: publishedRecord.name,
                acknowledgedPublishedCollision: true
            )
        }
        #expect(try repo.fetchDashboards(forServerProfileID: "server-1").isEmpty)

        repo.failUpsert = false
        let created = try lifecycle.createNewBoard(
            title: "Local Fork",
            storageName: publishedRecord.name,
            acknowledgedPublishedCollision: true
        )
        #expect(created.catalogID.source == .local)
        #expect(created.session.baselineRevision == nil)
        #expect(throws: DashboardLifecycleError.self) {
            _ = try lifecycle.createNewBoard(
                title: "Another",
                storageName: publishedRecord.name,
                acknowledgedPublishedCollision: true
            )
        }
        #expect(catalog.entry(for: DashboardCatalogID(source: .published, stableID: publishedRecord.name)) != nil)
    }

    @Test("Lossless duplication preserves unknown fields and unsupported widgets across all sources")
    func losslessDuplicationAcrossAllSources() async throws {
        let unknownFieldsRecord = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        let unknownWidgetRecord = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let service = FakeDashboardService(
            listResponse: .success([makeSummary(from: unknownFieldsRecord), makeSummary(from: unknownWidgetRecord)]),
            recordResponse: .success(unknownFieldsRecord)
        )
        service.setRecordHandler { request in
            request.name == unknownWidgetRecord.name ? unknownWidgetRecord : unknownFieldsRecord
        }
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()
        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)

        let fieldsID = DashboardCatalogID(source: .published, stableID: unknownFieldsRecord.name)
        let dupFields = try lifecycle.duplicateBoard(
            entry: try #require(catalog.entry(for: fieldsID)),
            newTitle: "Unknown Fields Clone",
            newStorageName: "unknown-fields-clone"
        )
        #expect(dupFields.catalogID.source == .local && dupFields.session.baselineRevision == nil)
        #expect(dupFields.session.draft.unknownFields == unknownFieldsRecord.document.unknownFields)

        let widgetID = DashboardCatalogID(source: .published, stableID: unknownWidgetRecord.name)
        let dupWidget = try lifecycle.duplicateBoard(
            entry: try #require(catalog.entry(for: widgetID)),
            newTitle: "Unknown Widget Clone",
            newStorageName: "unknown-widget-clone"
        )
        let dupUnsupported = dupWidget.session.draft.sections
            .flatMap(\.rows).flatMap(\.widgets).filter(\.isUnsupported).count
        #expect(dupUnsupported > 0)

        let dupFromOnCall = try lifecycle.duplicateBoard(
            entry: try #require(catalog.builtInOnCallEntry),
            newTitle: "Team On call",
            newStorageName: "team-on-call"
        )
        let localEntry = try #require(catalog.entry(for: dupFromOnCall.catalogID))
        let dupFromLocal = try lifecycle.duplicateBoard(
            entry: localEntry,
            newTitle: "Second Local Copy",
            newStorageName: "second-local-copy"
        )
        #expect(dupFromLocal.catalogID.stableID != localEntry.stableID)
    }

    @Test("Corrupt source fails closed during duplication and creates no partial local record")
    func corruptSourceFailsClosedOnDuplicate() async throws {
        let service = FakeDashboardService(listResponse: .success([]))
        let repo = InMemoryLocalDashboardRepository()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: service,
            localRepository: repo
        )
        await catalog.load()
        let lifecycle = DashboardLifecycleController(catalogStore: catalog, dashboardService: service)

        let corruptEntry = DashboardCatalogEntry(
            id: DashboardCatalogID(source: .local, stableID: "corrupt-1"),
            dashboardName: "corrupt-board",
            title: "Corrupt",
            documentState: .failed(.decodingFailed(message: "corrupt")),
            localRawJSON: Data("{bad json".utf8)
        )
        #expect(throws: DashboardLifecycleError.self) {
            _ = try lifecycle.duplicateBoard(
                entry: corruptEntry,
                newTitle: "Clone Corrupt",
                newStorageName: "clone-corrupt"
            )
        }
        #expect(try repo.fetchDashboards(forServerProfileID: "server-1").isEmpty)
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
}

@MainActor
internal final class FailingLifecycleLocalRepository: LocalDashboardRepository {
    let base = InMemoryLocalDashboardRepository()
    var failUpsert = false
    var failReset = false

    func fetchDashboards(forServerProfileID serverProfileID: String) throws -> [LocalDashboardRecord] {
        try base.fetchDashboards(forServerProfileID: serverProfileID)
    }

    func fetchDashboard(
        serverProfileID: String,
        stableID: String,
        isBuiltInOverride: Bool
    ) throws -> LocalDashboardRecord? {
        try base.fetchDashboard(
            serverProfileID: serverProfileID,
            stableID: stableID,
            isBuiltInOverride: isBuiltInOverride
        )
    }

    func upsertDashboard(
        serverProfileID: String,
        stableID: String,
        rawJSON: Data,
        isBuiltInOverride: Bool,
        now: Date
    ) throws -> LocalDashboardRecord {
        if failUpsert {
            throw LocalDashboardRepositoryError.storageUnavailable(message: "disk full")
        }
        return try base.upsertDashboard(
            serverProfileID: serverProfileID,
            stableID: stableID,
            rawJSON: rawJSON,
            isBuiltInOverride: isBuiltInOverride,
            now: now
        )
    }

    func deleteDashboard(serverProfileID: String, stableID: String) throws {
        try base.deleteDashboard(serverProfileID: serverProfileID, stableID: stableID)
    }

    func resetBuiltInOverride(serverProfileID: String, builtInID: String) throws -> Bool {
        if failReset {
            throw LocalDashboardRepositoryError.storageUnavailable(message: "reset blocked")
        }
        return try base.resetBuiltInOverride(serverProfileID: serverProfileID, builtInID: builtInID)
    }

    func deleteAllDashboards(forServerProfileID serverProfileID: String) throws {
        try base.deleteAllDashboards(forServerProfileID: serverProfileID)
    }
}
