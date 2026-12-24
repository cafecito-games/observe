// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit

    extension ObserveMacApp511VisualVerificationTests {
        internal func renderSingleAppearanceScreens(
            fixture: Observe511ShellFixture,
            outputDir: URL
        ) async throws {
            let light = MacOSVisualAppearance.allCases[0]
            let dark = MacOSVisualAppearance.allCases[1]

            try renderAllMenusSheet(outputDir: outputDir, appearance: light)
            try renderGlanceComparison(fixture: fixture, outputDir: outputDir, appearance: dark)
            try renderShortcutsSheet(outputDir: outputDir, appearance: light)
            try await renderRefreshSemanticsProof(fixture: fixture, outputDir: outputDir, appearance: dark)
            try await renderAboutPanelShot(fixture: fixture, outputDir: outputDir, appearance: light)
        }

        private func renderShortcutsSheet(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let shortcutsView = ObserveKeyboardShortcutsSheet(onDismiss: {})
                .environment(\.colorScheme, .light)
            let shot17 = try ObserveMacApp511VisualRenderer.renderBorderless(
                shortcutsView,
                size: CGSize(width: 760, height: 840),
                appearance: appearance
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot17,
                to: outputDir.appendingPathComponent("S511-17-light.png")
            )
        }

        private func renderAllMenusSheet(outputDir: URL, appearance: MacOSVisualAppearance) throws {
            let onCallMenu = ObserveMainMenuAudit.buildReferenceMainMenu(for: .viewer, selectedBoardSource: .builtIn)
            let localMenu = ObserveMainMenuAudit.buildReferenceMainMenu(for: .viewer, selectedBoardSource: .local)
            let editMenu = ObserveMainMenuAudit.buildReferenceMainMenu(for: .edit, selectedBoardSource: .published)
            #expect(ObserveMainMenuAudit.duplicateEnabledShortcuts(in: onCallMenu).isEmpty)
            #expect(ObserveMainMenuAudit.duplicateEnabledShortcuts(in: localMenu).isEmpty)
            #expect(ObserveMainMenuAudit.duplicateEnabledShortcuts(in: editMenu).isEmpty)

            let cards = collectMenuCards(onCallMenu: onCallMenu, localMenu: localMenu, editMenu: editMenu)
            let columns = [
                GridItem(.fixed(276)), GridItem(.fixed(276)), GridItem(.fixed(276)), GridItem(.fixed(276)),
            ]
            let gridView = LazyVGrid(columns: columns, alignment: .leading, spacing: 16) {
                ForEach(Array(cards.enumerated()), id: \.offset) { _, card in
                    card
                }
            }
            .padding(24)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, .light)

            let shot09 = try ObserveMacApp511VisualRenderer.renderBorderless(
                gridView,
                size: CGSize(width: 1_210, height: 1_560),
                appearance: appearance
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot09,
                to: outputDir.appendingPathComponent("S511-09-light.png")
            )
        }

        private func collectMenuCards(
            onCallMenu: NSMenu,
            localMenu: NSMenu,
            editMenu: NSMenu
        ) -> [ObserveRenderedMenuCardView] {
            var cards: [ObserveRenderedMenuCardView] = []
            for title in ["Observe", "File", "Edit", "View"] {
                appendSubmenuCard(from: onCallMenu, title: title, into: &cards)
            }
            if let viewSub = onCallMenu.item(withTitle: "View")?.submenu {
                appendSubmenuCard(from: viewSub, title: "Time Range", displayTitle: "View ▸ Time Range", into: &cards)
            }
            appendSubmenuCard(
                from: onCallMenu,
                title: "Dashboard",
                displayTitle: "Dashboard (Viewer — On call)",
                into: &cards
            )
            appendSubmenuCard(
                from: localMenu,
                title: "Dashboard",
                displayTitle: "Dashboard (Viewer — Local)",
                into: &cards
            )
            appendSubmenuCard(from: editMenu, title: "Dashboard", displayTitle: "Dashboard (Edit)", into: &cards)
            appendSubmenuCard(from: onCallMenu, title: "Issue", into: &cards)
            appendSubmenuCard(from: onCallMenu, title: "Server", into: &cards)
            if let serverSub = onCallMenu.item(withTitle: "Server")?.submenu {
                appendSubmenuCard(from: serverSub, title: "Project", displayTitle: "Server ▸ Project", into: &cards)
            }
            appendSubmenuCard(from: onCallMenu, title: "Window", into: &cards)
            appendSubmenuCard(from: onCallMenu, title: "Help", into: &cards)
            return cards
        }

        private func appendSubmenuCard(
            from menu: NSMenu,
            title: String,
            displayTitle: String? = nil,
            into cards: inout [ObserveRenderedMenuCardView]
        ) {
            guard let submenu = menu.item(withTitle: title)?.submenu else { return }
            cards.append(.fromNSMenu(submenu, title: displayTitle ?? title))
        }

        private func renderGlanceComparison(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let session = try #require(fixture.primaryShellStore.dashboardSession)
            let boardStore = session.boardStore(for: .builtInOnCall)
            let nav = DashboardNavigationActions(
                router: fixture.primaryShellStore.router,
                openExternalURL: { _ in }
            )

            let normalController = DashboardGlanceController(shouldKeepDisplayAwake: { true })
            _ = normalController.enter(store: boardStore, widthMode: .regular)
            let normalGlance = DashboardGlanceView(
                controller: normalController,
                serverURL: fixture.primaryShellStore.activeServer?.baseURL,
                rendererRegistry: .default,
                navigation: nav
            )
            .environment(\.colorScheme, .dark)
            let normalImg = try ObserveMacApp511VisualRenderer.renderBorderless(
                normalGlance,
                size: CGSize(width: 960, height: 600),
                appearance: appearance
            )
            normalController.exit(reason: .userClose)

            let dimmedController = DashboardGlanceController(shouldKeepDisplayAwake: { true })
            _ = dimmedController.enter(store: boardStore, widthMode: .regular)
            dimmedController.isDimmed = true
            let dimmedGlance = DashboardGlanceView(
                controller: dimmedController,
                serverURL: fixture.primaryShellStore.activeServer?.baseURL,
                rendererRegistry: .default,
                navigation: nav
            )
            .environment(\.colorScheme, .dark)
            let dimmedImg = try ObserveMacApp511VisualRenderer.renderBorderless(
                dimmedGlance,
                size: CGSize(width: 960, height: 600),
                appearance: appearance
            )
            dimmedController.exit(reason: .userClose)

            let combined13 = try ObserveMacApp511VisualRenderer.composeSideBySide(
                left: normalImg,
                right: dimmedImg,
                gapPoints: 20,
                paddingPoints: 20,
                isDark: true
            )
            try MacOSVisualVerificationRenderer.writePNG(
                combined13,
                to: outputDir.appendingPathComponent("S511-13-dark.png")
            )
        }

        private func renderRefreshSemanticsProof(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let logPath = LiveServer511Config.fromEnvironment()?.requestLogPath
            let monitor = ObserveWindowActivityMonitor(debounceDuration: .milliseconds(50))
            let session = try #require(fixture.primaryShellStore.dashboardSession)
            let liveBoardID =
                session.catalogStore.entries.first(where: { $0.source == .published })?.id ?? .builtInOnCall
            fixture.primaryShellStore.router.selectDashboard(liveBoardID)
            let boardStore = session.boardStore(for: liveBoardID)
            boardStore.handleScenePhaseChange(.active)
            boardStore.onAppear()
            await boardStore.waitForActiveRefresh()

            let view = ObserveMainShellView(
                shellStore: fixture.primaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, .dark)
            .environment(\.controlActiveState, .inactive)
            .environment(\.observeEffectiveScenePhase, monitor.effectiveScenePhase)

            let snapT0 = try await ObserveMacApp511VisualRenderer.renderWindow(
                view,
                options: .init(
                    size: CGSize(width: 920, height: 560), appearance: appearance, title: "Active (t = 0s)",
                    isFocused: false)
            )
            boardStore.onAppear()
            let logLines = try await collectLivePollingLogProof(
                monitor: monitor, boardStore: boardStore, logPath: logPath)
            let snapT1 = try await ObserveMacApp511VisualRenderer.renderWindow(
                view,
                options: .init(
                    size: CGSize(width: 920, height: 560), appearance: appearance, title: "Restored (Active)",
                    isFocused: false)
            )
            boardStore.onDisappear()
            fixture.primaryShellStore.router.selectDashboard(.builtInOnCall)
            try writeRefreshSemanticsComposite(
                snapT0: snapT0, snapT1: snapT1, logLines: logLines, outputDir: outputDir, appearance: appearance
            )
        }

        private func writeRefreshSemanticsComposite(
            snapT0: CGImage,
            snapT1: CGImage,
            logLines: [String],
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let topRow = try ObserveMacApp511VisualRenderer.composeSideBySide(
                left: snapT0,
                right: snapT1,
                gapPoints: 16,
                paddingPoints: 16,
                isDark: true
            )
            let logImg = try renderLogProofPanel(lines: logLines, appearance: appearance)
            let stacked = try ObserveMacApp511VisualRenderer.composeGrid(
                images: [topRow, logImg],
                columns: 1,
                gapPoints: 12,
                paddingPoints: 12,
                isDark: true
            )
            try MacOSVisualVerificationRenderer.writePNG(
                stacked,
                to: outputDir.appendingPathComponent("S511-18-dark.png")
            )
        }

        private func collectLivePollingLogProof(
            monitor: ObserveWindowActivityMonitor,
            boardStore: DashboardStore,
            logPath: String?
        ) async throws -> [String] {
            guard let logPath else {
                return ["Live server log path not configured."]
            }
            var lines: [String] = [
                "# Phase 1: Visible unfocused window (effectiveScenePhase == .active, 5s cadence)"
            ]
            try await Task.sleep(for: .seconds(6))
            await boardStore.waitForActiveRefresh()
            let beforeSuspend = readLogLines(at: logPath)
            let beforeCount = beforeSuspend.count
            lines.append(contentsOf: beforeSuspend.suffix(4))

            monitor.handleWindowMiniaturizedChanged(true)
            await monitor.flushPendingTransitionForTesting()
            boardStore.handleScenePhaseChange(monitor.effectiveScenePhase)
            #expect(monitor.effectiveScenePhase == .background)
            #expect(!boardStore.isPollingActive)

            try await Task.sleep(for: .seconds(6))
            let duringCount = readLogLines(at: logPath).count
            lines.append(
                "# Phase 2: Miniaturized for 6s (> 1 full 5s cadence) -> effectiveScenePhase == .background, "
                    + "requests during pause: \(duringCount - beforeCount)"
            )

            monitor.handleWindowMiniaturizedChanged(false)
            await monitor.flushPendingTransitionForTesting()
            boardStore.handleScenePhaseChange(monitor.effectiveScenePhase)
            try await Task.sleep(for: .milliseconds(800))
            await boardStore.waitForActiveRefresh()
            #expect(monitor.effectiveScenePhase == .active)

            let afterRestore = readLogLines(at: logPath)
            let delta = afterRestore.count - duringCount
            lines.append("# Phase 3: Restored -> 1 immediate refresh batch (+\(delta) HTTP requests):")
            lines.append(contentsOf: afterRestore.suffix(min(5, max(1, delta))))
            return lines
        }

        private func renderLogProofPanel(
            lines: [String],
            appearance: MacOSVisualAppearance
        ) throws -> CGImage {
            let panel = VStack(alignment: .leading, spacing: 6) {
                Text("LIVE OBSERVE-SERVER HTTP ACCESS LOG (HTTPS 127.0.0.1:18443)")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(ObserveColors.textTertiary)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    Text(line)
                        .font(.system(size: 11, design: .monospaced))
                        .foregroundStyle(
                            line.hasPrefix("#") ? ObserveColors.accentText : ObserveColors.textPrimary
                        )
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(16)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            .padding(16)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, .dark)

            return try ObserveMacApp511VisualRenderer.renderBorderless(
                panel,
                size: CGSize(width: 1_888, height: 320),
                appearance: appearance
            )
        }

        private func renderAboutPanelShot(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            fixture.coordinator.noteWindowBecameKey(id: fixture.primaryWindowID)
            let creditsLine = fixture.coordinator.aboutPanelCreditsLine()
            let iconURL = URL(fileURLWithPath: #filePath)
                .deletingLastPathComponent()
                .deletingLastPathComponent()
                .deletingLastPathComponent()
                .appendingPathComponent("App/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png")
            let nsImage = NSImage(contentsOf: iconURL)

            let aboutView = VStack(spacing: 10) {
                if let nsImage {
                    Image(nsImage: nsImage)
                        .resizable()
                        .frame(width: 68, height: 68)
                        .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                }
                Text("Observe")
                    .font(.system(size: 16, weight: .bold))
                Text("Version 0.1.0 (1)")
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
                Text(creditsLine)
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                Text("Copyright © 2026 Cafecito Games LLC")
                    .font(.system(size: 10))
                    .foregroundStyle(.tertiary)
                    .padding(.top, 4)
            }
            .padding(.horizontal, 28)
            .padding(.vertical, 24)
            .frame(width: 340, height: 224)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, .light)

            let shot19 = try await ObserveMacApp511VisualRenderer.renderWindow(
                aboutView,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 340, height: 224),
                    appearance: appearance,
                    title: ""
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot19,
                to: outputDir.appendingPathComponent("S511-19-light.png")
            )
        }

        private func readLogLines(at path: String) -> [String] {
            guard let text = try? String(contentsOfFile: path, encoding: .utf8) else {
                return []
            }
            return text.split(separator: "\n").map(String.init)
        }
    }
#endif
