// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveFeatures
import SwiftUI
import UIKit
import UserNotifications

@main
struct ObserveApp: App {
    @UIApplicationDelegateAdaptor(ObserveAppDelegate.self) private var appDelegate

    var body: some Scene {
        WindowGroup {
            ObserveRootView(pushBridge: appDelegate.pushBridge)
        }
    }
}

/// Application and notification center delegate forwarding APNs device tokens, registration
/// errors, foreground presentation options, and notification taps into ``ObservePushBridge``.
@MainActor
final class ObserveAppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    nonisolated let pushBridge: ObservePushBridge

    override init() {
        self.pushBridge = .shared
        super.init()
    }

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        _ = application
        UNUserNotificationCenter.current().delegate = self

        if let remotePayload = launchOptions?[.remoteNotification] as? [AnyHashable: Any] {
            pushBridge.didReceiveLaunchNotification(remotePayload)
        }
        return true
    }

    func application(
        _ application: UIApplication,
        didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
    ) {
        _ = application
        pushBridge.didRegisterDeviceToken(deviceToken)
    }

    func application(
        _ application: UIApplication,
        didFailToRegisterForRemoteNotificationsWithError error: any Error
    ) {
        _ = application
        pushBridge.didFailToRegisterForRemoteNotifications(error.localizedDescription)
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
