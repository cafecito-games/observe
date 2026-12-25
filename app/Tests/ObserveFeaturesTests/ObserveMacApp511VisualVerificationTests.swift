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

    /// Opt-in Retina 2x visual verification renderer for issue #511 (`S511-01` through `S511-19`).
    ///
    /// Inactive unless `OBSERVE_MACOS_511_SCREENS_DIR` is set in the process environment.
    /// Connects to a real local `observe-server` when `OBSERVE_MACOS_511_LIVE_URL`,
    /// `OBSERVE_MACOS_511_LIVE_FP`, and `OBSERVE_MACOS_511_LIVE_TOKEN` are supplied.
    @Suite("Issue #511 Visual Verification Screenshots")
    @MainActor
    struct ObserveMacApp511VisualVerificationTests {
        static let outputDirEnvKey = "OBSERVE_MACOS_511_SCREENS_DIR"

        static func configuredOutputDirectory() -> URL? {
            guard let raw = ProcessInfo.processInfo.environment[outputDirEnvKey] else {
                return nil
            }
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { return nil }
            return URL(fileURLWithPath: trimmed, isDirectory: true)
        }

        @Test("Renders S511-01 through S511-19 Light and Dark Retina PNGs when configured")
        func renderAllIssue511Screenshots() async throws {
            guard let outputDir = Self.configuredOutputDirectory() else {
                return
            }
            try FileManager.default.createDirectory(at: outputDir, withIntermediateDirectories: true)

            let fixture = try await ObserveMacApp511VisualFixtures.makePopulatedFixture()
            defer { fixture.cleanup() }

            for appearance in MacOSVisualAppearance.allCases {
                try await renderMainWindows(fixture: fixture, outputDir: outputDir, appearance: appearance)
                try await renderSidebarAndMenus(fixture: fixture, outputDir: outputDir, appearance: appearance)
                try await renderRefreshAndMultiWindow(
                    fixture: fixture,
                    outputDir: outputDir,
                    appearance: appearance
                )
                try await renderSettingsAndEditMode(
                    fixture: fixture,
                    outputDir: outputDir,
                    appearance: appearance
                )
                try await renderHoverAndEmptyStates(fixture: fixture, outputDir: outputDir, appearance: appearance)
            }

            try await renderSingleAppearanceScreens(fixture: fixture, outputDir: outputDir)
        }
    }

    extension ObserveMacApp511VisualVerificationTests {
        internal func renderMainWindows(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            fixture.primaryShellStore.router.selectDashboard(.builtInOnCall)
            let shell = ObserveMainShellView(
                shellStore: fixture.primaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let shot01 = try await ObserveMacApp511VisualRenderer.renderWindow(
                shell,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 1_280, height: 820),
                    appearance: appearance,
                    title: "On call"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot01,
                to: outputDir.appendingPathComponent("S511-01-\(appearance.suffix).png")
            )

            let shot02 = try await ObserveMacApp511VisualRenderer.renderWindow(
                shell,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 900, height: 600),
                    appearance: appearance,
                    title: "On call"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot02,
                to: outputDir.appendingPathComponent("S511-02-\(appearance.suffix).png")
            )

            if appearance.colorScheme == .light {
                try await renderLargeDisplayWindow(
                    fixture: fixture,
                    shell: shell,
                    outputDir: outputDir,
                    appearance: appearance
                )
            }
        }

        private func renderLargeDisplayWindow<V: View>(
            fixture: Observe511ShellFixture,
            shell: V,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let wideBoardID =
                fixture.primaryShellStore.dashboardSession?.catalogStore.entries
                .first(where: { $0.source == .published })?.id ?? .builtInOnCall
            if let session = fixture.primaryShellStore.dashboardSession {
                fixture.primaryShellStore.router.selectDashboard(wideBoardID)
                let boardStore = session.boardStore(for: wideBoardID)
                boardStore.onAppear()
                await boardStore.refresh()
            }
            let shot03 = try await ObserveMacApp511VisualRenderer.renderWindow(
                shell,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 1_920, height: 1_080),
                    appearance: appearance,
                    title: "Game Server Health"
                )
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot03,
                to: outputDir.appendingPathComponent("S511-03-light.png")
            )
            fixture.primaryShellStore.router.selectDashboard(.builtInOnCall)
        }

        internal func renderSidebarAndMenus(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            try await renderSidebarFocusComparison(
                fixture: fixture,
                outputDir: outputDir,
                appearance: appearance
            )
            try renderSidebarContextMenuCard(outputDir: outputDir, appearance: appearance)
            try renderTimeRangeMenuCard(outputDir: outputDir, appearance: appearance)
        }

        private func renderSidebarFocusComparison(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let context = try #require(fixture.primaryShellStore.makeShellContext())
            let selection = Binding<ObserveSidebarSelection?>(
                get: { .dashboard(.builtInOnCall) },
                set: { _ in }
            )
            let focusedSidebar = DashboardSidebarView(context: context, selection: selection)
                .frame(width: 248, height: 460)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .key)
            let unfocusedSidebar = DashboardSidebarView(context: context, selection: selection)
                .frame(width: 248, height: 460)
                .environment(\.colorScheme, appearance.colorScheme)
                .environment(\.controlActiveState, .inactive)

            let leftImg = try await ObserveMacApp511VisualRenderer.renderWindow(
                focusedSidebar,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 248, height: 460),
                    appearance: appearance,
                    title: "Focused",
                    isFocused: true
                )
            )
            let rightImg = try await ObserveMacApp511VisualRenderer.renderWindow(
                unfocusedSidebar,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 248, height: 460),
                    appearance: appearance,
                    title: "Unfocused",
                    isFocused: false
                )
            )
            let combined04 = try ObserveMacApp511VisualRenderer.composeSideBySide(
                left: leftImg,
                right: rightImg,
                isDark: appearance.colorScheme == .dark
            )
            try MacOSVisualVerificationRenderer.writePNG(
                combined04,
                to: outputDir.appendingPathComponent("S511-04-\(appearance.suffix).png")
            )
        }

        private func renderSidebarContextMenuCard(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let entries: [ObserveRenderedMenuCardView.MenuEntry] = [
                menuItem("Open in New Window"),
                menuDivider(),
                menuItem("Edit Board"),
                menuItem("Duplicate to Local Board…"),
                menuDivider(),
                menuItem("Delete from This Mac…"),
            ]
            let card = ObserveRenderedMenuCardView(
                title: "Sidebar Board Context Menu (Local Board)",
                entries: entries
            )
            .padding(20)
            .background(ObserveColors.backgroundPrimary)
            .environment(\.colorScheme, appearance.colorScheme)

            let shot05 = try ObserveMacApp511VisualRenderer.renderBorderless(
                card,
                size: CGSize(width: 300, height: 240),
                appearance: appearance
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot05,
                to: outputDir.appendingPathComponent("S511-05-\(appearance.suffix).png")
            )
        }

        private func renderTimeRangeMenuCard(
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) throws {
            let entries: [ObserveRenderedMenuCardView.MenuEntry] = [
                menuItem("Last 15 minutes", shortcut: "⌃⌘1"),
                menuItem("Last hour", shortcut: "⌃⌘2", checked: true),
                menuItem("Last 6 hours", shortcut: "⌃⌘3"),
                menuItem("Last 24 hours", shortcut: "⌃⌘4"),
                menuItem("Last 7 days", shortcut: "⌃⌘5"),
                menuDivider(),
                menuItem("Board default (1h)", shortcut: "⌃⌘0"),
            ]
            let card = ObserveRenderedMenuCardView(title: "Time Range Toolbar Menu", entries: entries)
                .padding(20)
                .background(ObserveColors.backgroundPrimary)
                .environment(\.colorScheme, appearance.colorScheme)

            let shot06 = try ObserveMacApp511VisualRenderer.renderBorderless(
                card,
                size: CGSize(width: 300, height: 268),
                appearance: appearance
            )
            try MacOSVisualVerificationRenderer.writePNG(
                shot06,
                to: outputDir.appendingPathComponent("S511-06-\(appearance.suffix).png")
            )
        }

        internal func menuItem(
            _ title: String,
            shortcut: String = "",
            checked: Bool = false
        ) -> ObserveRenderedMenuCardView.MenuEntry {
            .init(
                title: title,
                shortcut: shortcut,
                isEnabled: true,
                isChecked: checked,
                isDivider: false,
                isSubmenu: false
            )
        }

        private func menuDivider() -> ObserveRenderedMenuCardView.MenuEntry {
            .init(
                title: "",
                shortcut: "",
                isEnabled: false,
                isChecked: false,
                isDivider: true,
                isSubmenu: false
            )
        }

        internal func renderRefreshAndMultiWindow(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            try await renderToolbarRefreshShot(fixture: fixture, outputDir: outputDir, appearance: appearance)
            try await renderTwoWindowsShot(fixture: fixture, outputDir: outputDir, appearance: appearance)
        }

        private func renderToolbarRefreshShot(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let boardStore = fixture.primaryShellStore.dashboardSession?.boardStore(for: .builtInOnCall)
            let shellA = ObserveMainShellView(
                shellStore: fixture.primaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let fullRefresh = try await ObserveMacApp511VisualRenderer.renderWindow(
                shellA,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 1_280, height: 820),
                    appearance: appearance,
                    title: "On call",
                    beforeCapture: {
                        boardStore?.isRefreshing = true
                    }
                )
            )
            boardStore?.isRefreshing = false
            let toolbarCrop = try ObserveMacApp511VisualRenderer.crop(
                fullRefresh,
                pointRect: CGRect(x: 248, y: 0, width: 1_032, height: 112)
            )
            try MacOSVisualVerificationRenderer.writePNG(
                toolbarCrop,
                to: outputDir.appendingPathComponent("S511-07-\(appearance.suffix).png")
            )
        }

        private func renderTwoWindowsShot(
            fixture: Observe511ShellFixture,
            outputDir: URL,
            appearance: MacOSVisualAppearance
        ) async throws {
            let shellA = ObserveMainShellView(
                shellStore: fixture.primaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .key)

            let shellB = ObserveMainShellView(
                shellStore: fixture.secondaryShellStore,
                screenRegistry: .default,
                macCoordinator: fixture.coordinator
            )
            .environment(\.colorScheme, appearance.colorScheme)
            .environment(\.controlActiveState, .inactive)

            let winAImg = try await ObserveMacApp511VisualRenderer.renderWindow(
                shellA,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 960, height: 820),
                    appearance: appearance,
                    title: "On call"
                )
            )
            let winBImg = try await ObserveMacApp511VisualRenderer.renderWindow(
                shellB,
                options: Observe511WindowRenderOptions(
                    size: CGSize(width: 960, height: 820),
                    appearance: appearance,
                    title: "Game Server Health",
                    isFocused: false
                )
            )
            let sideBySide = try ObserveMacApp511VisualRenderer.composeSideBySide(
                left: winAImg,
                right: winBImg,
                gapPoints: 16,
                paddingPoints: 16,
                isDark: appearance.colorScheme == .dark
            )
            try MacOSVisualVerificationRenderer.writePNG(
                sideBySide,
                to: outputDir.appendingPathComponent("S511-08-\(appearance.suffix).png")
            )
        }
    }
#endif
