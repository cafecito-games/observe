// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit

    extension ObserveMacApp511VisualVerificationTests {
        internal func renderSettingsAndEditMode(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            try await renderSettingsGrid(fixture: fixture, outputDir: outputDir, appearance: appearance)
            try await renderEditModeWindow(fixture: fixture, outputDir: outputDir, appearance: appearance)
        }

        private func renderSettingsGrid(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let profiles = (try? fixture.profileStore.fetchSnapshots()) ?? []
            let paneSize = CGSize(width: 600, height: 520)
            let images = try await renderSettingsPanes(
                fixture: fixture,
                profiles: profiles,
                paneSize: paneSize,
                appearance: appearance
            )
            let grid = try ObserveMacApp511VisualRenderer.composeGrid(
                images: images,
                columns: 2,
                isDark: appearance.colorScheme == .dark
            )
            try MacOSVisualVerificationRenderer.writePNG(
                grid,
                to: outputDir.appendingPathComponent("S511-10-\(appearance.suffix).png")
            )
            if appearance.colorScheme == .light {
                fixture.coordinator.selectedSettingsTab = .general
                let tabbedImg = try await ObserveMacApp511VisualRenderer.renderWindow(
                    ObserveSettingsView(coordinator: fixture.coordinator)
                        .environment(\.colorScheme, .light),
                    options: .init(size: CGSize(width: 600, height: 420), appearance: appearance, title: "General")
                )
                try MacOSVisualVerificationRenderer.writePNG(
                    tabbedImg,
                    to: outputDir.appendingPathComponent("S511-10-tabs-light.png")
                )
            }
        }

        private func renderSettingsPanes(
            fixture: Observe511ShellFixture,
            profiles: [ServerProfileSnapshot],
            paneSize: CGSize,
            appearance: MacOSVisualAppearance
        ) async throws -> [CGImage] {
            let ghStore = await makeGitHubSettingsPreviewStore()
            let serverRows = profiles.map {
                ObserveSettingsServerRow(
                    profile: $0,
                    status: .connected,
                    isDefaultForNewWindows: $0.id == "srv-prod"
                )
            }
            let general = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveGeneralSettingsPane(preferencesStore: fixture.coordinator.preferencesStore)
                    .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "General")
            )
            let servers = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveServersSettingsPane(coordinator: fixture.coordinator, previewRows: serverRows)
                    .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "Servers")
            )
            let notifications = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveNotificationsSettingsPane(
                    coordinator: fixture.coordinator,
                    previewProfiles: profiles,
                    previewPushCoordinator: fixture.primaryShellStore.pushCoordinator
                )
                .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "Notifications")
            )
            let github = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveGitHubSettingsPane(
                    coordinator: fixture.coordinator,
                    previewProfiles: profiles,
                    previewStore: ghStore
                )
                .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "GitHub")
            )
            return [general, servers, notifications, github]
        }

        private func makeGitHubSettingsPreviewStore() async -> GitHubIntegrationStore {
            let fakeGH = FakeGitHubIntegrationService()
            fakeGH.setStatusResponse(
                .success(
                    ObserveGitHubStatus(
                        mode: .app,
                        appConfigured: true,
                        connected: true,
                        appSlug: "observe-prod-bot",
                        appName: "Observe Prod Bot",
                        userLogin: "christian",
                        installationID: 42,
                        accountLogin: "cafecito-games",
                        accountType: "Organization"
                    )
                )
            )
            let fakeSystem = FakeSystemService(
                projectsResponse: .success([
                    ProjectSummary(
                        id: "game-server",
                        slug: "game-server",
                        stripIP: true,
                        allowedOrigins: [],
                        gitHubRepo: "cafecito-games/game-server",
                        gitHubConfigured: true
                    ),
                    ProjectSummary(
                        id: "game-client",
                        slug: "game-client",
                        stripIP: true,
                        allowedOrigins: [],
                        gitHubRepo: nil,
                        gitHubConfigured: false
                    ),
                ])
            )
            let ghStore = GitHubIntegrationStore(
                githubService: fakeGH,
                systemService: fakeSystem,
                authSessionPerformer: FakeGitHubWebAuthSessionPerformer()
            )
            await ghStore.load()
            return ghStore
        }

        private func renderEditModeWindow(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let session = try #require(fixture.primaryShellStore.dashboardSession)
            let targetEntry = try await prepareEditModeForCapture(fixture: fixture, session: session)

            let editShell = ObserveMainShellView(
                shellStore: fixture.primaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let shot11 = try await ObserveMacApp511VisualRenderer.renderWindow(
                editShell,
                options: .init(
                    size: CGSize(width: 1_280, height: 820),
                    appearance: appearance,
                    title: targetEntry.title,
                    settleSeconds: 1.25
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot11,
                to: outputDir.appendingPathComponent("S511-11-\(appearance.suffix).png")
            )

            let shot11Min = try await ObserveMacApp511VisualRenderer.renderWindow(
                editShell,
                options: .init(
                    size: CGSize(width: 1_120, height: 680),
                    appearance: appearance,
                    title: targetEntry.title,
                    settleSeconds: 1.0
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot11Min,
                to: outputDir.appendingPathComponent("S511-11-min-\(appearance.suffix).png")
            )

            if appearance.colorScheme == .light, let editContext = session.editSceneController.activeContext {
                try await renderDirtyDraftSheet(
                    boardTitle: editContext.session.draft.title,
                    parentShot: shot11,
                    outputDir: outputDir,
                    appearance: appearance
                )
            }
            session.editSceneController.chooseDiscardAndExit()
        }

        private func prepareEditModeForCapture(
            fixture: Observe511ShellFixture,
            session: DashboardSessionController
        ) async throws -> DashboardCatalogEntry {
            let targetEntry = try #require(
                session.catalogStore.entries.first(where: { $0.source == .published })
                    ?? session.catalogStore.entries.first
            )
            let entered = session.editSceneController.enterEditMode(
                entry: targetEntry,
                widthMode: .regular,
                router: fixture.primaryShellStore.router
            )
            #expect(entered)
            guard let editContext = session.editSceneController.activeContext else { return targetEntry }
            guard let firstSection = editContext.session.draft.sections.first else { return targetEntry }
            guard let firstWidget = firstSection.rows.first?.widgets.first else { return targetEntry }
            try editContext.session.select(.widget(firstWidget.id))
            editContext.canvasController.setSectionStoredCollapsed(sectionID: firstSection.id, collapsed: true)
            editContext.previewController.scheduleBoardCanvasSync(for: editContext.session)
            try await Task.sleep(for: .milliseconds(650))
            await editContext.previewController.previewStore.waitForActiveRefresh()
            return targetEntry
        }

        private func renderDirtyDraftSheet(
            boardTitle: String,
            parentShot: CGImage,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let sheet = DashboardDirtyDraftExitSheet(
                decision: .doneWithChanges(transition: .closeWindow),
                boardTitle: boardTitle,
                canCommitLocally: true,
                onSaveLocal: {},
                onDiscard: {},
                onCancel: {}
            )
            .background(ObserveColors.surfaceElevated)
            .environment(\.colorScheme, .light)
            .environment(\.controlActiveState, .key)
            let sheetSize = CGSize(width: 440, height: 184)
            let sheetImg = try await ObserveMacApp511VisualRenderer.renderWindow(
                sheet,
                options: .init(
                    size: sheetSize,
                    appearance: appearance,
                    title: "",
                    isFocused: true,
                    isBorderless: true,
                    settleSeconds: 0.25
                )
            )
            let composite = try MacOSVisualVerificationRenderer.compositeSheet(
                sheetImg,
                sheetSize: sheetSize,
                over: parentShot,
                windowSize: CGSize(width: 1_280, height: 820),
                isDark: false
            )
            try MacOSVisualVerificationRenderer.writePNG(
                composite,
                to: outputDir.appendingPathComponent("S511-12-light.png")
            )
        }
    }
#endif
