// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit
#endif

@Suite("Issue #511 — Native macOS Commands, Lifecycle, Glance & Hover")
@MainActor
struct ObserveMacAppLifecycleAndCommandsTests {
    // MARK: - Automated Menu Bar Collision Gate (§4.3.2 P0)

    #if os(macOS)
        @Test("NSApp main menu has zero duplicate enabled key equivalents across all modes")
        func mainMenuHasZeroEnabledShortcutCollisionsAcrossAllModes() {
            let forbidden = Self.forbiddenSystemShortcuts
            let combinations: [(ObserveWindowCommandMode, DashboardSource)] = [
                (.viewer, .builtIn),
                (.viewer, .local),
                (.viewer, .published),
                (.edit, .published),
                (.enrollment, .builtIn),
            ]
            for (mode, boardSource) in combinations {
                let menu = ObserveMainMenuAudit.buildReferenceMainMenu(
                    for: mode,
                    selectedBoardSource: boardSource
                )

                // Inject AppKit's stock "Use Selection for Find" (⌘E) and assert sanitizer strips it.
                if let editSubmenu = menu.item(withTitle: "Edit")?.submenu {
                    let findItem = NSMenuItem(
                        title: "Use Selection for Find",
                        action: nil,
                        keyEquivalent: "e"
                    )
                    findItem.keyEquivalentModifierMask = [.command]
                    findItem.isEnabled = true
                    editSubmenu.addItem(findItem)
                }
                ObserveMainMenuAudit.stripConflictingSystemFindItems(in: menu)

                let duplicates = ObserveMainMenuAudit.duplicateEnabledShortcuts(in: menu)
                #expect(duplicates.isEmpty, "Duplicate enabled shortcuts in \(mode)/\(boardSource): \(duplicates)")

                let enabledItems = ObserveMainMenuAudit.enabledShortcutItems(in: menu)
                for item in enabledItems {
                    #expect(
                        !forbidden.contains(item.combination),
                        "Forbidden shortcut \(item.combination) bound on \(item.menuPath) in \(mode)"
                    )
                }

                assertModeExclusiveBindings(enabledItems: enabledItems, mode: mode)
            }
        }

        @Test("Dashboard Viewer menu enforces Reset vs Delete mutual exclusivity and Server/View menu structure")
        func menuStructureAndResetDeleteMutualExclusivity() throws {
            let onCallMenu = ObserveMainMenuAudit.buildReferenceMainMenu(for: .viewer, selectedBoardSource: .builtIn)
            let onCallDashboard = try #require(onCallMenu.item(withTitle: "Dashboard")?.submenu)
            #expect(onCallDashboard.item(withTitle: "Reset On call to Default…")?.isEnabled == true)
            #expect(onCallDashboard.item(withTitle: "Delete Board…")?.isEnabled == false)

            for deletableSource in [DashboardSource.local, .published] {
                let menu = ObserveMainMenuAudit.buildReferenceMainMenu(
                    for: .viewer,
                    selectedBoardSource: deletableSource
                )
                let dash = try #require(menu.item(withTitle: "Dashboard")?.submenu)
                #expect(dash.item(withTitle: "Reset On call to Default…")?.isEnabled == false)
                #expect(dash.item(withTitle: "Delete Board…")?.isEnabled == true)
            }

            // Server menu carries server radio list + Project submenu (§4.3.1)
            let serverMenu = try #require(onCallMenu.item(withTitle: "Server")?.submenu)
            let prodItem = try #require(serverMenu.item(withTitle: "prod"))
            let stagingItem = try #require(serverMenu.item(withTitle: "staging"))
            #expect(prodItem.state == .on)
            #expect(stagingItem.state == .off)
            let projectSubmenu = try #require(serverMenu.item(withTitle: "Project")?.submenu)
            #expect(projectSubmenu.item(withTitle: "All Projects")?.state == .on)
            #expect(projectSubmenu.item(withTitle: "game-server") != nil)

            // View menu has group separators and places Time Range right after Pause Live Updates
            let viewMenu = try #require(onCallMenu.item(withTitle: "View")?.submenu)
            let pauseIdx = try #require(viewMenu.items.firstIndex { $0.title == "Pause Live Updates" })
            let timeRangeIdx = try #require(viewMenu.items.firstIndex { $0.title == "Time Range" })
            #expect(timeRangeIdx == pauseIdx + 1)
            let hasSeparators = viewMenu.items.contains { $0.isSeparatorItem }
            #expect(hasSeparators)
        }

        private func assertModeExclusiveBindings(
            enabledItems: [ObserveMenuItemRecord],
            mode: ObserveWindowCommandMode
        ) {
            let cmd1 = ObserveMenuKeyCombination(keyEquivalent: "1", modifierMask: [.command])
            let cmdBracket = ObserveMenuKeyCombination(keyEquivalent: "[", modifierMask: [.command])
            let cmd1Titles = enabledItems.filter { $0.combination == cmd1 }.map(\.title)
            let cmdBracketTitles = enabledItems.filter { $0.combination == cmdBracket }.map(\.title)

            switch mode {
            case .viewer:
                #expect(cmd1Titles == ["Dashboards"])
                #expect(cmdBracketTitles == ["Back"])
            case .edit:
                #expect(cmd1Titles == ["Board"])
                #expect(cmdBracketTitles == ["Move Widget Left"])
            case .enrollment:
                #expect(cmd1Titles.isEmpty)
                #expect(cmdBracketTitles.isEmpty)
            }
        }

        private static let forbiddenSystemShortcuts: Set<ObserveMenuKeyCombination> = [
            ObserveMenuKeyCombination(keyEquivalent: "t", modifierMask: [.command]),
            ObserveMenuKeyCombination(keyEquivalent: "g", modifierMask: [.command]),
            ObserveMenuKeyCombination(keyEquivalent: "g", modifierMask: [.command, .shift]),
            ObserveMenuKeyCombination(keyEquivalent: "j", modifierMask: [.command]),
            ObserveMenuKeyCombination(keyEquivalent: "`", modifierMask: [.command]),
            ObserveMenuKeyCombination(keyEquivalent: "d", modifierMask: [.command, .option]),
            ObserveMenuKeyCombination(keyEquivalent: "q", modifierMask: [.command, .control]),
            ObserveMenuKeyCombination(keyEquivalent: "d", modifierMask: [.command, .control]),
            ObserveMenuKeyCombination(keyEquivalent: "3", modifierMask: [.command, .shift]),
            ObserveMenuKeyCombination(keyEquivalent: "4", modifierMask: [.command, .shift]),
            ObserveMenuKeyCombination(keyEquivalent: "5", modifierMask: [.command, .shift]),
            ObserveMenuKeyCombination(keyEquivalent: "?", modifierMask: [.command]),
            ObserveMenuKeyCombination(keyEquivalent: "/", modifierMask: [.command, .shift]),
        ]
    #endif

    // MARK: - Window Activity Monitor & Refresh Semantics (§4.7, F7)

    @Test("ObserveWindowActivityMonitor keeps visible windows live, debounces flaps, and suspends on occlusion/sleep")
    func windowActivityMonitorLifecycle() async throws {
        let monitor = ObserveWindowActivityMonitor(
            initialState: ObserveWindowActivityState(),
            debounceDuration: .milliseconds(40)
        )
        #expect(monitor.effectiveScenePhase == .active)

        // Rapid occlusion flap shorter than debounce window must NOT suspend live polling.
        monitor.handleWindowOcclusionChanged(isVisible: false)
        monitor.handleWindowOcclusionChanged(isVisible: true)
        try await Task.sleep(for: .milliseconds(60))
        #expect(monitor.effectiveScenePhase == .active)

        // Sustained occlusion, miniaturize, app hide, screen sleep, session lock, and system sleep suspend.
        let transitions: [(@MainActor () -> Void, @MainActor () -> Void)] = [
            (
                { monitor.handleWindowOcclusionChanged(isVisible: false) },
                { monitor.handleWindowOcclusionChanged(isVisible: true) }
            ),
            (
                { monitor.handleWindowMiniaturizedChanged(true) },
                { monitor.handleWindowMiniaturizedChanged(false) }
            ),
            (
                { monitor.handleApplicationHiddenChanged(true) },
                { monitor.handleApplicationHiddenChanged(false) }
            ),
            (
                { monitor.handleScreensAsleepChanged(true) },
                { monitor.handleScreensAsleepChanged(false) }
            ),
            (
                { monitor.handleSessionActiveChanged(false) },
                { monitor.handleSessionActiveChanged(true) }
            ),
            (
                { monitor.handleSystemAsleepChanged(true) },
                { monitor.handleSystemAsleepChanged(false) }
            ),
        ]

        for (suspend, resume) in transitions {
            suspend()
            await monitor.flushPendingTransitionForTesting()
            #expect(monitor.effectiveScenePhase == .background)
            resume()
            await monitor.flushPendingTransitionForTesting()
            #expect(monitor.effectiveScenePhase == .active)
        }
    }

    // MARK: - Pause Live Updates (⌥⌘R, P1)

    @Test("DashboardStore Pause Live Updates halts polling, permits manual refresh, and resumes with one fetch")
    func dashboardStorePauseAndResumeLiveUpdates() async throws {
        let fakes = FakeObserveServices()
        let catalog = DashboardCatalogStore(
            serverProfileID: "srv-pause-test",
            dashboardService: fakes.dashboards,
            openLocalRepository: { InMemoryLocalDashboardRepository() }
        )
        await catalog.loadIfNeeded()

        let store = DashboardStore(
            boardID: .builtInOnCall,
            catalogStore: catalog,
            services: fakes.container,
            sleep: { _ in try await Task.sleep(for: .seconds(60)) }
        )
        store.onAppear()
        await store.waitForActiveRefresh()
        #expect(store.isPollingActive)
        #expect(!store.isLiveUpdatesPaused)
        let fetchesBeforePause = fakes.alerts.fetchAlertsCallCount

        store.toggleLiveUpdatesPaused()
        #expect(store.isLiveUpdatesPaused)
        #expect(!store.isPollingActive)
        #expect(store.activeDocument != nil)

        await store.manualRefresh()
        #expect(fakes.alerts.fetchAlertsCallCount > fetchesBeforePause)
        #expect(store.isLiveUpdatesPaused)
        #expect(!store.isPollingActive)

        let fetchesBeforeResume = fakes.alerts.fetchAlertsCallCount
        store.toggleLiveUpdatesPaused()
        await store.waitForActiveRefresh()
        #expect(!store.isLiveUpdatesPaused)
        #expect(store.isPollingActive)
        #expect(fakes.alerts.fetchAlertsCallCount > fetchesBeforeResume)

        store.onDisappear()
    }

    // MARK: - Glance Display-Sleep Assertion (§4.6)

    @Test("DashboardGlanceController balances display-sleep assertions on enter, background, resume, and exit")
    func glanceDisplaySleepAssertionsAreBalanced() async {
        let fakes = FakeObserveServices()
        let catalog = DashboardCatalogStore(
            serverProfileID: "srv-glance-sleep",
            dashboardService: fakes.dashboards,
            openLocalRepository: { InMemoryLocalDashboardRepository() }
        )
        await catalog.loadIfNeeded()

        let store = DashboardStore(
            boardID: .builtInOnCall,
            catalogStore: catalog,
            services: fakes.container,
            sleep: { _ in try await Task.sleep(for: .seconds(60)) }
        )
        let sleepSpy = SpyDisplaySleepController()
        let controller = DashboardGlanceController(
            brightnessController: SpyBrightnessController(),
            displaySleepController: sleepSpy,
            shouldKeepDisplayAwake: { true }
        )

        #expect(controller.enter(store: store, widthMode: .regular))
        #expect(sleepSpy.beginCount == 1)
        #expect(sleepSpy.endCount == 0)

        controller.handleScenePhaseChange(.background)
        #expect(sleepSpy.beginCount == 1)
        #expect(sleepSpy.endCount == 1)

        controller.handleScenePhaseChange(.active)
        #expect(sleepSpy.beginCount == 2)
        #expect(sleepSpy.endCount == 1)

        controller.exit(reason: .keyboardEscape)
        controller.exit(reason: .userClose)
        #expect(sleepSpy.beginCount == 2)
        #expect(sleepSpy.endCount == 2)

        let disabledSpy = SpyDisplaySleepController()
        let disabledController = DashboardGlanceController(
            brightnessController: SpyBrightnessController(),
            displaySleepController: disabledSpy,
            shouldKeepDisplayAwake: { false }
        )
        #expect(disabledController.enter(store: store, widthMode: .regular))
        #expect(disabledSpy.beginCount == 0)
        disabledController.exit(reason: .userClose)
        #expect(disabledSpy.endCount == 0)
    }

    // MARK: - Chart Hover Tooltip Right-Edge Flip Geometry (§4.2.4)
}

extension ObserveMacAppLifecycleAndCommandsTests {
    @Test("ObserveChartHoverTooltipPlacement flips to the left within 16pt of the plot right edge")
    func chartHoverTooltipFlipsNearRightEdge() {
        let midPlot = ObserveChartHoverTooltipPlacement.resolve(
            pointerX: 200,
            plotWidth: 600,
            tooltipWidth: 180
        )
        #expect(!midPlot.isFlippedLeft)
        #expect(midPlot.originX == 210)

        let nearRightEdge = ObserveChartHoverTooltipPlacement.resolve(
            pointerX: 540,
            plotWidth: 600,
            tooltipWidth: 180
        )
        #expect(nearRightEdge.isFlippedLeft)
        #expect(nearRightEdge.originX == 350)
    }

    // MARK: - Preferences Store Glance Display Awake Default (§4.4)

    @Test("ObserveShellPreferencesStore defaults keepDisplayAwakeDuringGlance to true and persists")
    func shellPreferencesKeepDisplayAwakePersistence() {
        let suite = "games.cafecito.observe.test.prefs.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite)!
        defer { defaults.removePersistentDomain(forName: suite) }

        let store = ObserveShellPreferencesStore(userDefaults: defaults)
        #expect(store.loadKeepDisplayAwakeDuringGlance())
        store.saveKeepDisplayAwakeDuringGlance(false)
        #expect(!store.loadKeepDisplayAwakeDuringGlance())
        store.saveKeepDisplayAwakeDuringGlance(true)
        #expect(store.loadKeepDisplayAwakeDuringGlance())
    }

    @Test("ObserveMacAppCoordinator opens a main window when observe://open arrives with no open windows")
    func coordinatorHandlesWidgetOpenURL() throws {
        let coordinator = ObserveMacAppCoordinator()
        var openedRouteCount = 0
        coordinator.openMainWindowAction = { _ in
            openedRouteCount += 1
        }

        let openURL = try #require(URL(string: "observe://open"))
        #expect(coordinator.handleIncomingURL(openURL))
        #expect(openedRouteCount == 1)
    }
}

@MainActor
private final class SpyDisplaySleepController: DashboardDisplaySleepControlling {
    var beginCount = 0
    var endCount = 0

    func beginPreventingDisplaySleep(reason: String) {
        _ = reason
        beginCount += 1
    }

    func endPreventingDisplaySleep() {
        endCount += 1
    }
}

@MainActor
private final class SpyBrightnessController: DashboardBrightnessControlling {
    var brightness: Double = 0.7

    func currentBrightness() -> Double { brightness }

    func setBrightness(_ value: Double) throws {
        brightness = value
    }
}
