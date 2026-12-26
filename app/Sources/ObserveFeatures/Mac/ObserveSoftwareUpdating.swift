// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import SwiftUI

/// Seam between the shared macOS menu and Settings UI and the app-target software updater.
///
/// `ObserveFeatures` never links an update framework. The macOS app target supplies the real
/// implementation and installs it on ``ObserveMacAppCoordinator/softwareUpdater``; everything
/// else, including previews and tests, runs against ``ObserveInertSoftwareUpdater``.
@MainActor
public protocol ObserveSoftwareUpdating: AnyObject, Observable {
    /// Whether an updater is running in this process. `false` disables every update control.
    var isUpdaterAvailable: Bool { get }
    /// Whether a user-initiated check can start right now.
    var canCheckForUpdates: Bool { get }
    /// Whether the updater checks for updates on its own schedule.
    var automaticallyChecksForUpdates: Bool { get set }
    /// Whether found updates are downloaded and installed without asking.
    var automaticallyDownloadsUpdates: Bool { get set }
    /// Starts a user-initiated update check.
    func checkForUpdates()
}

/// Updater used when no update framework is running, such as Debug and unsigned builds.
@MainActor
@Observable
public final class ObserveInertSoftwareUpdater: ObserveSoftwareUpdating {
    public let isUpdaterAvailable = false
    public let canCheckForUpdates = false
    public var automaticallyChecksForUpdates: Bool {
        get { false }
        set { _ = newValue }
    }
    public var automaticallyDownloadsUpdates: Bool {
        get { false }
        set { _ = newValue }
    }

    public init() {}

    public func checkForUpdates() {}
}

/// Enablement and actions for the update controls, shared by the application menu item and the
/// Settings pane so both apply the same rules.
@MainActor
public struct ObserveSoftwareUpdateControls {
    private let updater: any ObserveSoftwareUpdating

    public init(updater: any ObserveSoftwareUpdating) {
        self.updater = updater
    }

    /// Whether the application menu's Check for Updates… item is enabled.
    public var isCheckForUpdatesEnabled: Bool {
        updater.isUpdaterAvailable && updater.canCheckForUpdates
    }

    /// Whether the automatic-check toggle can be changed.
    public var isAutomaticCheckToggleEnabled: Bool {
        updater.isUpdaterAvailable
    }

    /// Whether the automatic-install toggle can be changed. It depends on automatic checks.
    public var isAutomaticDownloadToggleEnabled: Bool {
        updater.isUpdaterAvailable && updater.automaticallyChecksForUpdates
    }

    public var automaticallyChecksForUpdates: Bool {
        get { updater.isUpdaterAvailable && updater.automaticallyChecksForUpdates }
        nonmutating set {
            guard updater.isUpdaterAvailable else { return }
            updater.automaticallyChecksForUpdates = newValue
        }
    }

    public var automaticallyDownloadsUpdates: Bool {
        get { isAutomaticDownloadToggleEnabled && updater.automaticallyDownloadsUpdates }
        nonmutating set {
            guard isAutomaticDownloadToggleEnabled else { return }
            updater.automaticallyDownloadsUpdates = newValue
        }
    }

    /// Starts a check when one is allowed; otherwise does nothing.
    public func checkForUpdates() {
        guard isCheckForUpdatesEnabled else { return }
        updater.checkForUpdates()
    }
}

/// Application menu item that starts a user-initiated update check. It is a view so its enabled
/// state follows the updater through Observation.
struct ObserveCheckForUpdatesMenuItem: View {
    let coordinator: ObserveMacAppCoordinator

    var body: some View {
        let controls = ObserveSoftwareUpdateControls(updater: coordinator.softwareUpdater)
        Button("Check for Updates…") {
            controls.checkForUpdates()
        }
        .disabled(!controls.isCheckForUpdatesEnabled)
    }
}
