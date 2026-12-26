// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import AppKit
import ObserveFeatures
import ObserveKit
import SwiftUI
import UserNotifications

@main
struct ObserveMacApp: App {
    @NSApplicationDelegateAdaptor(ObserveMacAppDelegate.self) private var appDelegate

    var body: some Scene {
        WindowGroup("Observe", id: "main", for: ObserveWindowRoute.self) { $route in
            ObserveRootView(
                coordinator: appDelegate.coordinator,
                windowRoute: $route
            )
            .frame(minWidth: 900, minHeight: 600)
        } defaultValue: {
            ObserveWindowRoute.default
        }
        .defaultSize(width: 1_280, height: 820)
        .windowResizability(.contentMinSize)
        .windowToolbarStyle(.unified(showsTitle: true))
        .commands {
            ObserveCommands(coordinator: appDelegate.coordinator)
        }

        Settings {
            ObserveSettingsView(coordinator: appDelegate.coordinator)
        }
    }
}

/// macOS application and notification center delegate reusing ``ObservePushBridge`` unchanged
/// alongside ``ObserveMacAppCoordinator`` for single-window push routing, Dock reopen, dirty-draft
/// termination sheets, and `observe://` deep links (§4.1.1).
@MainActor
final class ObserveMacAppDelegate: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    nonisolated let pushBridge: ObservePushBridge
    let coordinator: ObserveMacAppCoordinator

    override init() {
        self.pushBridge = .shared
        self.coordinator = .shared
        super.init()
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        UNUserNotificationCenter.current().delegate = self
        installSoftwareUpdater()

        let launchKey = NSApplication.launchUserNotificationUserInfoKey
        if let response = notification.userInfo?[launchKey] as? UNNotificationResponse {
            pushBridge.didReceiveLaunchNotification(
                response.notification.request.content.userInfo
            )
        }

        // Remove AppKit's stock "Use Selection for Find" (⌘E) if injected so ⌘E remains uniquely
        // bound to Dashboard ▸ Edit Dashboard (§4.3.2).
        Task { @MainActor in
            await Task.yield()
            ObserveMainMenuAudit.stripConflictingSystemFindItems(in: NSApp?.mainMenu)
        }
    }

    /// Debug builds are unsigned, so the updater could neither verify nor install anything and
    /// stays inert. Release builds start Sparkle when the bundle carries a feed and a public key.
    private func installSoftwareUpdater() {
        #if !DEBUG
            guard ObserveSparkleSoftwareUpdater.isConfigured(in: .main) else { return }
            coordinator.softwareUpdater = ObserveSparkleSoftwareUpdater()
        #endif
    }

    func application(
        _ application: NSApplication,
        didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
    ) {
        _ = application
        pushBridge.didRegisterDeviceToken(deviceToken)
    }

    func application(
        _ application: NSApplication,
        didFailToRegisterForRemoteNotificationsWithError error: any Error
    ) {
        _ = application
        pushBridge.didFailToRegisterForRemoteNotifications(error.localizedDescription)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        _ = sender
        return false
    }

    func applicationShouldHandleReopen(
        _ sender: NSApplication,
        hasVisibleWindows flag: Bool
    ) -> Bool {
        _ = sender
        if !flag {
            coordinator.openNewMainWindow()
        }
        return true
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        _ = sender
        return coordinator.beginApplicationTermination() ? .terminateNow : .terminateLater
    }

    func application(_ application: NSApplication, open urls: [URL]) {
        _ = application
        for url in urls {
            _ = coordinator.handleIncomingURL(url)
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        _ = center
        _ = notification
        return ObservePushBridge.defaultForegroundPresentationOptions
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        _ = center
        await pushBridge.handleNotificationResponse(response)
    }
}
