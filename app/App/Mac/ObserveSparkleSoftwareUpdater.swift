// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveFeatures
import Sparkle

/// Sparkle-backed updater. Sparkle's `SPUUpdater` owns the persisted settings; this type mirrors
/// them for SwiftUI and forwards changes, so no second copy of the state is stored.
@MainActor
@Observable
final class ObserveSparkleSoftwareUpdater: ObserveSoftwareUpdating {
    let isUpdaterAvailable = true
    private(set) var canCheckForUpdates: Bool

    var automaticallyChecksForUpdates: Bool {
        didSet {
            guard updater.automaticallyChecksForUpdates != automaticallyChecksForUpdates else { return }
            updater.automaticallyChecksForUpdates = automaticallyChecksForUpdates
        }
    }

    var automaticallyDownloadsUpdates: Bool {
        didSet {
            guard updater.automaticallyDownloadsUpdates != automaticallyDownloadsUpdates else { return }
            updater.automaticallyDownloadsUpdates = automaticallyDownloadsUpdates
        }
    }

    @ObservationIgnored private let controller: SPUStandardUpdaterController
    @ObservationIgnored private var observations: [NSKeyValueObservation] = []

    private var updater: SPUUpdater { controller.updater }

    /// Whether `bundle` carries the feed URL and public key Sparkle needs to verify updates.
    static func isConfigured(in bundle: Bundle) -> Bool {
        let feedURL = bundle.object(forInfoDictionaryKey: "SUFeedURL") as? String ?? ""
        let publicKey = bundle.object(forInfoDictionaryKey: "SUPublicEDKey") as? String ?? ""
        return URL(string: feedURL)?.scheme == "https" && !publicKey.isEmpty
    }

    init() {
        let controller = SPUStandardUpdaterController(
            startingUpdater: true,
            updaterDelegate: nil,
            userDriverDelegate: nil
        )
        self.controller = controller
        self.canCheckForUpdates = controller.updater.canCheckForUpdates
        self.automaticallyChecksForUpdates = controller.updater.automaticallyChecksForUpdates
        self.automaticallyDownloadsUpdates = controller.updater.automaticallyDownloadsUpdates

        observations = [
            controller.updater.observe(\.canCheckForUpdates, options: [.new]) { [weak self] _, change in
                guard let value = change.newValue else { return }
                Task { @MainActor in self?.canCheckForUpdates = value }
            },
            controller.updater.observe(\.automaticallyChecksForUpdates, options: [.new]) { [weak self] _, change in
                guard let value = change.newValue else { return }
                Task { @MainActor in
                    guard let self, self.automaticallyChecksForUpdates != value else { return }
                    self.automaticallyChecksForUpdates = value
                }
            },
            controller.updater.observe(\.automaticallyDownloadsUpdates, options: [.new]) { [weak self] _, change in
                guard let value = change.newValue else { return }
                Task { @MainActor in
                    guard let self, self.automaticallyDownloadsUpdates != value else { return }
                    self.automaticallyDownloadsUpdates = value
                }
            },
        ]
    }

    func checkForUpdates() {
        updater.checkForUpdates()
    }
}
