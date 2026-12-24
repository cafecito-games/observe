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
            let paneSize = CGSize(width: 600, height: 420)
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
                options: .init(size: paneSize, appearance: appearance, title: "Settings — General")
            )
            let servers = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveServersSettingsPane(coordinator: fixture.coordinator, previewRows: serverRows)
                    .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "Settings — Servers")
            )
            let notifications = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveNotificationsSettingsPane(
                    coordinator: fixture.coordinator,
                    previewProfiles: profiles,
                    previewPushCoordinator: fixture.primaryShellStore.pushCoordinator
                )
                .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "Settings — Notifications")
            )
            let github = try await ObserveMacApp511VisualRenderer.renderWindow(
                ObserveGitHubSettingsPane(
                    coordinator: fixture.coordinator,
                    previewProfiles: profiles,
                    previewStore: ghStore
                )
                .environment(\.colorScheme, appearance.colorScheme),
                options: .init(size: paneSize, appearance: appearance, title: "Settings — GitHub")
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
            let ghStore = GitHubIntegrationStore(
                githubService: fakeGH,
                systemService: FakeSystemService(),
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
            if let editContext = session.editSceneController.activeContext {
                if let firstWidget = editContext.session.draft.sections.first?.rows.first?.widgets.first {
                    try editContext.session.select(.widget(firstWidget.id))
                    try editContext.session.setTitle("\(targetEntry.title) · Live")
                    editContext.previewController.scheduleBoardCanvasSync(for: editContext.session)
                    try await Task.sleep(for: .milliseconds(650))
                    await editContext.previewController.previewStore.waitForActiveRefresh()
                }
            }

            let editShell = ObserveMainShellView(
                shellStore: fixture.primaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let shot11 = try await ObserveMacApp511VisualRenderer.renderWindow(
                editShell,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 1_280, height: 820),
                    appearance: appearance,
                    title: "\(targetEntry.title) · Live",
                    settleSeconds: 0.75
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot11,
                to: outputDir.appendingPathComponent("S511-11-\(appearance.suffix).png")
            )

            if appearance.colorScheme == .light, let editContext = session.editSceneController.activeContext {
                try renderDirtyDraftSheet(
                    boardTitle: editContext.session.draft.title,
                    parentShot: shot11,
                    outputDir: outputDir,
                    appearance: appearance
                )
            }
            session.editSceneController.chooseDiscardAndExit()
        }

        private func renderDirtyDraftSheet(
            boardTitle: String,
            parentShot: CGImage,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let sheet = DashboardDirtyDraftExitSheet(
                decision: .doneWithChanges(transition: .closeWindow),
                boardTitle: boardTitle,
                canCommitLocally: true,
                onSaveLocal: {},
                onDiscard: {},
                onCancel: {}
            )
            .environment(\.colorScheme, .light)
            let sheetSize = CGSize(width: 440, height: 184)
            let sheetImg = try ObserveMacApp511VisualRenderer.renderBorderless(
                sheet,
                size: sheetSize,
                appearance: appearance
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

        internal func renderHoverAndEmptyStates(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            _ = fixture
            try renderCardHoverShot(outputDir: outputDir, appearance: appearance)
            try renderChartHoverShot(outputDir: outputDir, appearance: appearance)
            try await renderEmptyStatesShot(outputDir: outputDir, appearance: appearance)
        }

        private func renderCardHoverShot(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let card = makeHoverStatCard()
            let menuPopup = ObserveRenderedMenuCardView(
                title: "Card Ellipsis / Context Menu",
                entries: [
                    menuItem("Open in Metrics"),
                    menuItem("Copy Value"),
                ]
            )
            let hoverView = HStack(alignment: .top, spacing: 18) {
                card
                menuPopup
            }
            .padding(24)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, appearance.colorScheme)

            let shot14 = try ObserveMacApp511VisualRenderer.renderBorderless(
                hoverView,
                size: CGSize(width: 670, height: 210),
                appearance: appearance
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot14,
                to: outputDir.appendingPathComponent("S511-14-\(appearance.suffix).png")
            )
        }

        private func makeHoverStatCard() -> some View {
            DashboardWidgetCardShell(
                title: "p99 Tick Duration",
                subtitle: "game-server · node-1",
                severity: .critical,
                menuActions: [
                    DashboardWidgetCardMenuAction(
                        id: "metrics",
                        title: "Open in Metrics",
                        systemImage: ObserveTab.metrics.systemImage,
                        action: {}
                    ),
                    DashboardWidgetCardMenuAction(
                        id: "copy",
                        title: "Copy Value",
                        systemImage: "doc.on.doc",
                        action: {}
                    ),
                ],
                isHoveredOverride: true
            ) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("51.9 ms")
                        .font(.system(size: 32, weight: .semibold).monospacedDigit())
                        .foregroundStyle(ObserveColors.severityCritical)
                    Text("+18.4% vs previous window · Budget 45 ms")
                        .font(.subheadline)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(width: 340, height: 152)
        }

        private func renderChartHoverShot(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let now = Date(timeIntervalSince1970: 1_765_200_000)
            let start = now.addingTimeInterval(-900)
            let valuesA: [Double] = [18, 22, 19, 25, 29, 34, 48, 52, 46, 51, 49, 44]
            let valuesB: [Double] = [14, 15, 16, 17, 19, 21, 23, 25, 24, 26, 22, 20]
            let pointsA = valuesA.enumerated().map { idx, val in
                ObserveChartPoint(timestamp: start.addingTimeInterval(Double(idx) * 75), value: val)
            }
            let pointsB = valuesB.enumerated().map { idx, val in
                ObserveChartPoint(timestamp: start.addingTimeInterval(Double(idx) * 75), value: val)
            }

            let chartCard = DashboardWidgetCardShell(
                title: "Tick Latency p99 by Server",
                subtitle: "game.tick.duration_ms · p99 · Hover near right edge (flipped left)",
                severity: .neutral
            ) {
                ObserveChart(
                    series: [
                        ObserveChartSeries(name: "node-1", points: pointsA),
                        ObserveChartSeries(name: "node-2", points: pointsB),
                    ],
                    unit: .milliseconds,
                    timeRange: start...now,
                    threshold: ObserveChartThreshold(value: 45, label: "Budget", severity: .critical),
                    legend: .compact,
                    height: 188,
                    hoveredTimestampOverride: pointsA[10].timestamp
                )
            }
            .padding(20)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, appearance.colorScheme)

            let shot15 = try ObserveMacApp511VisualRenderer.renderBorderless(
                chartCard,
                size: CGSize(width: 680, height: 310),
                appearance: appearance
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot15,
                to: outputDir.appendingPathComponent("S511-15-\(appearance.suffix).png")
            )
        }

        private func renderEmptyStatesShot(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let emptyView = HStack(spacing: 1) {
                ObserveEmptyStateView(
                    systemImage: "rectangle.grid.2x2",
                    title: "No dashboards yet",
                    subtitle: "Create a local board, or publish one with `observe dashboards apply`.",
                    actionTitle: "New Local Dashboard",
                    onAction: {}
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(ObserveColors.backgroundPrimary)

                ObserveEmptyStateView(
                    systemImage: "sidebar.left",
                    title: "Select a dashboard",
                    subtitle: "Choose a dashboard or Explore view from the sidebar."
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(ObserveColors.backgroundPrimary)

                ObserveEmptyStateView(
                    systemImage: "square.dashed",
                    title: "This board has no widgets",
                    subtitle: "Open edit mode to add metric, alert, log, or trace widgets.",
                    actionTitle: "Edit Board",
                    onAction: {}
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(ObserveColors.backgroundPrimary)
            }
            .background(ObserveColors.borderSubtle)
            .environment(\.colorScheme, appearance.colorScheme)

            let shot16 = try await ObserveMacApp511VisualRenderer.renderWindow(
                emptyView,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 1_280, height: 820),
                    appearance: appearance,
                    title: "Dashboards — Empty States"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot16,
                to: outputDir.appendingPathComponent("S511-16-\(appearance.suffix).png")
            )
        }
    }
#endif
