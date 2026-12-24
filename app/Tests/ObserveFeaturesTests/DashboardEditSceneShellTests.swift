// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard iPad Edit-Mode Shell — Entry, iPhone Boundary, Exit & Tabs (#245)")
@MainActor
struct DashboardEditSceneShellTests {
    private struct LoadedFixture {
        let services: FakeObserveServices
        let catalog: DashboardCatalogStore
        let id: DashboardCatalogID
        let entry: DashboardCatalogEntry
    }

    @Test("iPhone/compact width never exposes edit controls or edit entry")
    func compactWidthRemainsStrictlyReadOnly() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let fixture = try await makeLoadedFixture(record: pubRecord)
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: fixture.id)
        let scene = DashboardEditSceneController(catalogStore: fixture.catalog, services: fixture.services.container)

        #expect(!DashboardEditSceneController.isEditingAvailable(for: .compact))
        #expect(!DashboardEditSceneController.allowsEditDeepLink(for: .compact))
        #expect(!scene.enterEditMode(entry: fixture.entry, widthMode: .compact, router: router))
        #expect(!scene.isEditing)

        let store = DashboardStore(
            boardID: fixture.id,
            catalogStore: fixture.catalog,
            services: fixture.services.container
        )
        store.syncFromCatalog(triggerExecutionIfChanged: false)
        let compactHeader = DashboardHeaderPresentation.make(
            store: store,
            document: pubRecord.document,
            widthMode: .compact,
            hasGlanceAction: true,
            hasEditAction: true,
            referenceDate: Date()
        )
        #expect(!compactHeader.showsEditAction)
        #expect(!compactHeader.showsGlanceAction)
    }

    @Test("Regular iPad enters edit mode, exits immediately when clean, and restores Stage 3 state")
    func regularEntryCleanExitAndRestoration() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let fixture = try await makeLoadedFixture(record: pubRecord)
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: fixture.id)
        let announcer = RecordingEditAnnouncer()
        let scene = DashboardEditSceneController(
            catalogStore: fixture.catalog,
            services: fixture.services.container,
            announcer: announcer
        )

        #expect(
            scene.enterEditMode(
                entry: fixture.entry,
                widthMode: .regular,
                router: router,
                sidebarVisibility: .all
            )
        )
        #expect(scene.isEditing)
        #expect(announcer.messages.contains { $0.contains("Editing") })

        scene.requestDone()
        #expect(!scene.isEditing)
        #expect(scene.restoredSidebarVisibility == .all)
        #expect(router.selectedDashboardID == fixture.id)
        #expect(fixture.services.dashboards.publishDashboardCallCount == 0)
        #expect(fixture.services.dashboards.dryRunDashboardCallCount == 0)
    }

    @Test("Clean exit restores exact pre-edit sidebar selection even when editing another board via context action")
    func cleanExitRestoresDistinctPreEditSelection() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let fixture = try await makeLoadedFixture(record: pubRecord)
        let onCallEntry = try #require(fixture.catalog.builtInOnCallEntry)

        // Pre-edit state: published dashboard is selected; user opens built-in On call directly via context/VoiceOver.
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: fixture.id)
        let scene = DashboardEditSceneController(
            catalogStore: fixture.catalog,
            services: fixture.services.container
        )

        #expect(
            scene.enterEditMode(
                entry: onCallEntry,
                widthMode: .regular,
                router: router,
                sidebarVisibility: .doubleColumn
            )
        )
        #expect(scene.activeContext?.activeCatalogID == .builtInOnCall)

        // Clean exit restores exact prior selection (published dashboard) and sidebar visibility.
        scene.requestDone()
        #expect(!scene.isEditing)
        #expect(router.sidebarSelection == .dashboard(fixture.id))
        #expect(router.selectedDashboardID == fixture.id)
        #expect(scene.restoredSidebarVisibility == .doubleColumn)
    }

    @Test("Unhydrated or corrupt board fails closed on edit entry and stays read-only")
    func unreadableBoardFailsClosedOnEntry() async {
        let services = FakeObserveServices()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let corruptEntry = DashboardCatalogEntry(
            id: DashboardCatalogID(source: .local, stableID: "broken"),
            dashboardName: "broken",
            title: "Broken",
            documentState: .failed(.decodingFailed(message: "corrupt JSON")),
            localRawJSON: Data("{not json".utf8)
        )
        let scene = DashboardEditSceneController(catalogStore: catalog, services: services.container)
        #expect(!scene.enterEditMode(entry: corruptEntry, widthMode: .regular, router: AppRouter()))
        #expect(!scene.isEditing)
        #expect(scene.entryError != nil)
    }

    @Test("Dirty Done never publishes implicitly; supports Keep Editing, Save on This iPad, and Discard")
    func dirtyExitChoicesAndDiscardConfirmation() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let fixture = try await makeLoadedFixture(record: pubRecord)
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: fixture.id)
        let scene = DashboardEditSceneController(catalogStore: fixture.catalog, services: fixture.services.container)

        #expect(scene.enterEditMode(entry: fixture.entry, widthMode: .regular, router: router))
        let context = try #require(scene.activeContext)
        try context.session.setTitle("Unsaved Title")

        scene.requestDone()
        #expect(scene.isEditing)
        #expect(scene.pendingExitDecision == .doneWithChanges(transition: .returnToViewer))
        #expect(fixture.services.dashboards.publishDashboardCallCount == 0)

        scene.chooseKeepEditing()
        #expect(scene.isEditing)
        #expect(context.session.draft.title == "Unsaved Title")

        scene.requestDiscard()
        #expect(scene.pendingExitDecision == .discardConfirmation)
        scene.confirmDiscard()
        #expect(!scene.isEditing)

        #expect(scene.enterEditMode(entry: fixture.entry, widthMode: .regular, router: router))
        try scene.activeContext?.session.setTitle("Saved Local Via Done")
        scene.requestDone()
        scene.chooseSaveLocalAndExit()
        #expect(!scene.isEditing)
        #expect(fixture.services.dashboards.publishDashboardCallCount == 0)
        #expect(router.selectedDashboardID.source == .local)
        #expect(fixture.catalog.entry(for: router.selectedDashboardID)?.title == "Saved Local Via Done")
    }

    @Test("Board/YAML switching preserves selection and scroll offset and mirrors change counts")
    func boardYAMLTabSwitchingPreservesState() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let fixture = try await makeLoadedFixture(record: pubRecord)
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: fixture.id)
        let scene = DashboardEditSceneController(catalogStore: fixture.catalog, services: fixture.services.container)

        #expect(scene.enterEditMode(entry: fixture.entry, widthMode: .regular, router: router))
        let context = try #require(scene.activeContext)
        let widgetID = try #require(context.session.draft.sections[0].rows[0].widgets.first?.id)
        scene.selectEntity(.widget(widgetID))
        context.canvasScrollOffsetY = 240
        try context.session.setTitle("Tab Switch Title")

        scene.selectTab(.yaml)
        #expect(context.activeTab == .yaml)
        #expect(context.session.selection == .widget(widgetID))
        #expect(context.canvasScrollOffsetY == 240)
        #expect(context.yamlProjectionController.changedItemCount == context.session.changedItemCount)
        #expect(context.yamlProjectionController.yamlText?.contains("Tab Switch Title") == true)

        scene.selectTab(.board)
        #expect(context.activeTab == .board)
        #expect(context.session.selection == .widget(widgetID))
        #expect(context.canvasScrollOffsetY == 240)
    }

    private func makeLoadedFixture(record: DashboardRecord) async throws -> LoadedFixture {
        let services = FakeObserveServices()
        let summary = DashboardSummary(
            name: record.name,
            title: record.document.title,
            project: record.document.project,
            revision: record.revision,
            updatedAt: record.updatedAt,
            updatedBy: record.updatedBy,
            widgetCount: record.document.widgetCount
        )
        services.dashboards.setListResponse(.success([summary]))
        services.dashboards.setRecordResponse(.success(record))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()
        let id = DashboardCatalogID(source: .published, stableID: record.name)
        let entry = try #require(catalog.entry(for: id))
        return LoadedFixture(services: services, catalog: catalog, id: id, entry: entry)
    }
}

@MainActor
internal final class RecordingEditAnnouncer: DashboardAccessibilityAnnouncing {
    var messages: [String] = []
    func announce(_ message: String) {
        messages.append(message)
    }
}
