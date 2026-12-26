// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit
#endif

@MainActor
@Observable
private final class FakeSoftwareUpdater: ObserveSoftwareUpdating {
    var isUpdaterAvailable: Bool
    var canCheckForUpdates: Bool
    var automaticallyChecksForUpdates: Bool
    var automaticallyDownloadsUpdates: Bool
    private(set) var checkForUpdatesCallCount = 0

    init(
        isUpdaterAvailable: Bool = true,
        canCheckForUpdates: Bool = true,
        automaticallyChecksForUpdates: Bool = true,
        automaticallyDownloadsUpdates: Bool = false
    ) {
        self.isUpdaterAvailable = isUpdaterAvailable
        self.canCheckForUpdates = canCheckForUpdates
        self.automaticallyChecksForUpdates = automaticallyChecksForUpdates
        self.automaticallyDownloadsUpdates = automaticallyDownloadsUpdates
    }

    func checkForUpdates() {
        checkForUpdatesCallCount += 1
    }
}

@Suite("Issue #557 — Software update controls")
@MainActor
struct ObserveSoftwareUpdateControlsTests {
    @Test("Check for Updates is enabled only while the updater can start a check")
    func checkForUpdatesEnablementFollowsUpdater() {
        let updater = FakeSoftwareUpdater(canCheckForUpdates: false)
        let controls = ObserveSoftwareUpdateControls(updater: updater)
        #expect(!controls.isCheckForUpdatesEnabled)

        updater.canCheckForUpdates = true
        #expect(controls.isCheckForUpdatesEnabled)
    }

    @Test("Check for Updates starts exactly one check and none while a check cannot start")
    func checkForUpdatesInvokesUpdaterOnce() {
        let updater = FakeSoftwareUpdater()
        let controls = ObserveSoftwareUpdateControls(updater: updater)

        controls.checkForUpdates()
        #expect(updater.checkForUpdatesCallCount == 1)

        updater.canCheckForUpdates = false
        controls.checkForUpdates()
        #expect(updater.checkForUpdatesCallCount == 1)
    }

    @Test("Update toggles read and write the updater's own state")
    func togglesReadAndWriteUpdaterState() {
        let updater = FakeSoftwareUpdater()
        let controls = ObserveSoftwareUpdateControls(updater: updater)
        #expect(controls.automaticallyChecksForUpdates)
        #expect(!controls.automaticallyDownloadsUpdates)

        controls.automaticallyDownloadsUpdates = true
        #expect(updater.automaticallyDownloadsUpdates)
        #expect(controls.automaticallyDownloadsUpdates)

        controls.automaticallyChecksForUpdates = false
        #expect(!updater.automaticallyChecksForUpdates)
        #expect(!controls.automaticallyChecksForUpdates)
    }

    @Test("Automatic install is disabled and reads off while automatic checks are off")
    func automaticDownloadDependsOnAutomaticChecks() {
        let updater = FakeSoftwareUpdater(
            automaticallyChecksForUpdates: false,
            automaticallyDownloadsUpdates: true
        )
        let controls = ObserveSoftwareUpdateControls(updater: updater)
        #expect(controls.isAutomaticCheckToggleEnabled)
        #expect(!controls.isAutomaticDownloadToggleEnabled)
        #expect(!controls.automaticallyDownloadsUpdates)

        controls.automaticallyDownloadsUpdates = false
        #expect(updater.automaticallyDownloadsUpdates, "A disabled toggle must not write through")

        controls.automaticallyChecksForUpdates = true
        #expect(controls.isAutomaticDownloadToggleEnabled)
        #expect(controls.automaticallyDownloadsUpdates)
    }

    @Test("An unavailable updater disables every control and ignores writes")
    func unavailableUpdaterDisablesEverything() {
        let updater = FakeSoftwareUpdater(isUpdaterAvailable: false)
        let controls = ObserveSoftwareUpdateControls(updater: updater)
        #expect(!controls.isCheckForUpdatesEnabled)
        #expect(!controls.isAutomaticCheckToggleEnabled)
        #expect(!controls.isAutomaticDownloadToggleEnabled)
        #expect(!controls.automaticallyChecksForUpdates)

        controls.checkForUpdates()
        controls.automaticallyChecksForUpdates = false
        controls.automaticallyDownloadsUpdates = true
        #expect(updater.checkForUpdatesCallCount == 0)
        #expect(updater.automaticallyChecksForUpdates)
        #expect(!updater.automaticallyDownloadsUpdates)
    }

    @Test("The coordinator defaults to the inert updater, which disables every control")
    func coordinatorDefaultsToInertUpdater() {
        let coordinator = ObserveMacAppCoordinator()
        #expect(coordinator.softwareUpdater is ObserveInertSoftwareUpdater)

        let controls = ObserveSoftwareUpdateControls(updater: coordinator.softwareUpdater)
        #expect(!controls.isCheckForUpdatesEnabled)
        #expect(!controls.isAutomaticCheckToggleEnabled)
        #expect(!controls.isAutomaticDownloadToggleEnabled)

        let replacement = FakeSoftwareUpdater()
        coordinator.softwareUpdater = replacement
        ObserveSoftwareUpdateControls(updater: coordinator.softwareUpdater).checkForUpdates()
        #expect(replacement.checkForUpdatesCallCount == 1)
    }

    @Test("The version footer shows the build number only when it differs from the version")
    func versionFooterOmitsRedundantBuildNumber() {
        #expect(
            ObserveGeneralSettingsPane.formatVersionString(shortVersion: "0.20.0", buildNumber: "0.20.0")
                == "Observe 0.20.0"
        )
        #expect(
            ObserveGeneralSettingsPane.formatVersionString(shortVersion: "0.20.0", buildNumber: "7")
                == "Observe 0.20.0 (7)"
        )
    }

    #if os(macOS)
        @Test("Check for Updates… follows About Observe in the application menu with no key equivalent")
        func checkForUpdatesMenuItemPlacement() throws {
            let menu = ObserveMainMenuAudit.buildReferenceMainMenu(for: .viewer)
            let appMenu = try #require(menu.item(withTitle: "Observe")?.submenu)
            let titles = appMenu.items.map(\.title)
            let aboutIndex = try #require(titles.firstIndex(of: "About Observe"))
            #expect(titles[aboutIndex + 1] == "Check for Updates…")

            let item = try #require(appMenu.item(withTitle: "Check for Updates…"))
            #expect(item.keyEquivalent.isEmpty)
            #expect(ObserveMainMenuAudit.duplicateEnabledShortcuts(in: menu).isEmpty)
        }
    #endif
}
