// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard iPad Edit-Mode Shell — Resizing, Shortcuts, Teardown & UI Smoke (#245)")
@MainActor
struct DashboardEditSceneShellInteractionTests {
    @Test("Split-view compact resize, scene phase transitions, and single-session switching preserve work")
    func resizingScenePhaseAndSingleSessionPolicy() async throws {
        let pubRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let services = FakeObserveServices()
        services.dashboards.setListResponse(.success([makeSummary(from: pubRecord)]))
        services.dashboards.setRecordResponse(.success(pubRecord))
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let pubID = DashboardCatalogID(source: .published, stableID: pubRecord.name)
        let pubEntry = try #require(catalog.entry(for: pubID))
        let onCallEntry = try #require(catalog.builtInOnCallEntry)
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: pubID)
        let scene = DashboardEditSceneController(catalogStore: catalog, services: services.container)

        #expect(scene.enterEditMode(entry: pubEntry, widthMode: .regular, router: router))
        let context = try #require(scene.activeContext)
        try context.session.setTitle("Preserved Across Resize")

        scene.handleWidthModeChange(.compact)
        #expect(scene.isCompactWidthPaused)
        #expect(scene.activeContext?.session.draft.title == "Preserved Across Resize")
        scene.handleWidthModeChange(.regular)
        #expect(!scene.isCompactWidthPaused)

        let firstWidgetID = try #require(context.session.draft.sections[0].rows[0].widgets.first?.id)
        _ = context.canvasController.beginDrag(.widget(firstWidgetID))
        scene.handleScenePhaseChange(.background)
        #expect(context.canvasController.activeDragPayload == nil)
        #expect(context.previewController.activeLogStreamKeys.isEmpty)
        scene.handleScenePhaseChange(.active)

        #expect(!scene.enterEditMode(entry: onCallEntry, widthMode: .regular, router: router))
        #expect(scene.pendingExitDecision == .doneWithChanges(transition: .switchToEdit(.builtInOnCall)))
        scene.chooseDiscardAndExit()
        #expect(scene.activeContext?.activeCatalogID == .builtInOnCall)
    }

    @Test("Layered Escape precedence, keyboard commands, and teardown stream cleanup")
    func layeredEscapeKeyboardCommandsAndTeardown() async throws {
        let logBoardJSON =
            #"{"dashboard":"live-logs","range":"1h","refresh":"30s","sections":[{"id":"logs","#
            + #""rows":[{"height":"tall","widgets":[{"title":"Live Logs","type":"log_stream"}]}],"#
            + #""title":"Logs"}],"title":"Live Logs","version":1}"#
        let logStreamBoard = try DashboardDecoder.decodeDocument(from: Data(logBoardJSON.utf8))
        let services = FakeObserveServices()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()
        let saved = try catalog.upsertLocalDashboard(stableID: "logs-local", document: logStreamBoard)
        let logsID = DashboardCatalogID(source: .local, stableID: saved.stableID)
        let logsEntry = try #require(catalog.entry(for: logsID))
        let router = AppRouter(selectedTab: .dashboards, selectedDashboardID: logsID)
        let scene = DashboardEditSceneController(catalogStore: catalog, services: services.container)

        #expect(scene.handleCommand(.enterEdit, widthMode: .regular, selectedEntry: logsEntry, router: router))
        let context = try #require(scene.activeContext)
        let widgetID = try #require(context.session.draft.sections[0].rows[0].widgets.first?.id)

        #expect(scene.handleCommand(.selectNextEntity, widthMode: .regular, selectedEntry: nil, router: router))
        #expect(context.session.selection != .board)

        _ = context.canvasController.beginDrag(.widget(widgetID))
        scene.openPasteYAMLSheet(initialText: "version: 1")

        #expect(scene.handleCommand(.escape, widthMode: .regular, selectedEntry: nil, router: router))
        #expect(context.canvasController.activeDragPayload == nil)
        #expect(scene.activePasteYAMLController != nil)

        #expect(scene.handleCommand(.escape, widthMode: .regular, selectedEntry: nil, router: router))
        #expect(scene.activePasteYAMLController == nil)

        #expect(scene.handleCommand(.escape, widthMode: .regular, selectedEntry: nil, router: router))
        #expect(!scene.isEditing)
        #expect(context.previewController.activeLogStreamKeys.isEmpty)
        scene.teardownActiveSession()
    }

    @Test("Global local validation count gates Save Local and announces issue changes to VoiceOver")
    func globalLocalValidationGatesCommit() async throws {
        let services = FakeObserveServices()
        let catalog = DashboardCatalogStore(
            serverProfileID: "server-1",
            dashboardService: services.dashboards,
            localRepository: InMemoryLocalDashboardRepository()
        )
        await catalog.load()

        let onCallEntry = try #require(catalog.builtInOnCallEntry)
        let announcer = RecordingEditAnnouncer()
        let scene = DashboardEditSceneController(
            catalogStore: catalog,
            services: services.container,
            announcer: announcer
        )
        #expect(scene.enterEditMode(entry: onCallEntry, widthMode: .regular, router: AppRouter()))
        let context = try #require(scene.activeContext)
        let widgetID = try #require(context.session.draft.sections[0].rows[0].widgets.first?.id)

        scene.setUncommittedControlError("Must be a finite positive number.", for: .widget(widgetID))
        #expect(context.blockingLocalIssueCount == 1)
        #expect(!context.canCommitLocally)
        #expect(!context.commitController.saveLocal(uncommittedControlErrors: context.uncommittedControlErrors))
        #expect(announcer.messages.contains { $0.contains("1 validation issue") })

        scene.navigateToFirstIssue()
        #expect(context.session.selection == .widget(widgetID))

        scene.setUncommittedControlError(nil, for: .widget(widgetID))
        #expect(context.canCommitLocally)
        #expect(announcer.messages.contains("Validation issues resolved"))
    }

    @Test("Unified DashboardPaletteVariablesFooterView and compact pause cover render cleanly")
    func editShellViewsSmokeRender() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "smoke", title: "Smoke Board")
        _ = try session.addVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")
        let footer = DashboardPaletteVariablesFooterView(session: session)
        #expect(renderHostedSize(footer).height > 0)

        let pauseView = DashboardCompactWidthPauseView(
            title: "Smoke Board",
            isDirty: true,
            canSaveLocal: true,
            onSaveLocal: {},
            onDiscardAndView: {}
        )
        #expect(renderHostedSize(pauseView).height > 0)
    }

    private func renderHostedSize<V: View>(_ view: V) -> CGSize {
        let host = UIHostingController(rootView: view)
        return host.sizeThatFits(in: CGSize(width: 400, height: 600))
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
