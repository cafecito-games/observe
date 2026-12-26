// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit
import SwiftData
import SwiftUI

#if os(macOS)
    import AppKit
#endif

/// Tab identifiers for the macOS Settings window (`⌘,`, §4.4).
public enum ObserveSettingsTab: String, Hashable, CaseIterable, Sendable, Identifiable {
    case general
    case servers
    case notifications
    case gitHub

    public var id: String { rawValue }
}

/// App-level multi-window coordinator for macOS (§4.1.4, F9).
///
/// Owns strictly app-scoped state so individual `main` windows stay completely isolated:
/// - Single shared durable `ModelContainer` and `ObserveKeychainStore`
/// - Single `ObservePushBridge` attachment routing notification taps to **exactly one** window
/// - App-scoped `NSApplication.didBecomeActiveNotification` activation & revocation sync
/// - Single-window edit lock per `(serverID, boardID)` with `[Show Window]` focus handoff
/// - Cross-window `.observeProfilesDidChange` synchronization without overwriting other windows'
///   active servers
/// - Dirty-draft `⌘W` window-close and `⌘Q` quit confirmation coordination
@MainActor
@Observable
public final class ObserveMacAppCoordinator {
    public struct EditLockKey: Hashable, Sendable {
        public let serverID: String
        public let boardID: DashboardCatalogID

        public init(serverID: String, boardID: DashboardCatalogID) {
            self.serverID = serverID
            self.boardID = boardID
        }
    }

    @MainActor
    public final class WindowEntry {
        public let windowID: UUID
        public weak var shellStore: ObserveAppShellStore?
        public var lastBecameKeyAt: Date
        internal var keyRecencyOrder: UInt64
        #if os(macOS)
            public weak var nsWindow: NSWindow?
            internal var windowDelegateProxy: ObserveMacWindowCloseProxy?
        #endif

        public init(
            windowID: UUID,
            shellStore: ObserveAppShellStore,
            lastBecameKeyAt: Date = Date(),
            keyRecencyOrder: UInt64 = 0
        ) {
            self.windowID = windowID
            self.shellStore = shellStore
            self.lastBecameKeyAt = lastBecameKeyAt
            self.keyRecencyOrder = keyRecencyOrder
        }
    }

    /// Process-wide coordinator used by `ObserveMacApp` and `ObserveMacAppDelegate`.
    public static let shared = ObserveMacAppCoordinator()

    public let pushBridge: ObservePushBridge
    public let preferencesStore: ObserveShellPreferencesStore
    public let userDefaults: UserDefaults

    /// Selected tab in the macOS Settings window (`⌘,`).
    public var selectedSettingsTab: ObserveSettingsTab = .general
    /// Presents the Help ▸ Keyboard Shortcuts (`⌘/`) sheet when toggled.
    public var isPresentingKeyboardShortcuts: Bool = false
    /// Monotonic token bumped on `.observeProfilesDidChange` so Settings panes refresh reactively.
    public internal(set) var profilesRevision: UUID = UUID()
    /// Optional server version label displayed in the About panel credits line.
    public var connectedServerVersionOverride: String?
    /// Software updater behind the Check for Updates… menu item and the Settings update toggles.
    /// The macOS app target replaces the inert default at launch.
    public var softwareUpdater: any ObserveSoftwareUpdating = ObserveInertSoftwareUpdater()
    /// Active edit lock map: `(serverID, boardID)` → owning window UUID.
    public internal(set) var activeEditLocks: [EditLockKey: UUID] = [:]

    @ObservationIgnored internal let credentialStore: any CredentialStore
    @ObservationIgnored internal let serviceSessionFactory: any ObserveServiceSessionFactory
    @ObservationIgnored internal let enrollmentClientFactory: any EnrollmentClientFactory
    @ObservationIgnored internal let persistentContainerProvider: () throws -> ModelContainer
    @ObservationIgnored internal var cachedModelContainer: ModelContainer?
    @ObservationIgnored internal var cachedStorageError: String?
    @ObservationIgnored internal var windows: [UUID: WindowEntry] = [:]
    @ObservationIgnored internal var openMainWindowAction: (@MainActor (ObserveWindowRoute?) -> Void)?
    @ObservationIgnored internal var openSettingsWindowAction: (@MainActor () -> Void)?
    @ObservationIgnored internal var pendingQuitWindowIDs: [UUID] = []
    @ObservationIgnored internal var activeQuitPromptWindowID: UUID?
    @ObservationIgnored internal var isTerminationInProgress: Bool = false
    /// Optional hook overriding `NSApp.reply(toApplicationShouldTerminate:)` for deterministic testing.
    @ObservationIgnored public var terminationReplyHandler: (@MainActor (Bool) -> Void)?
    @ObservationIgnored internal var deferredNotificationForNewWindow: AlertPushNotification?
    @ObservationIgnored internal var deferredEnrollmentURLForNewWindow: URL?
    @ObservationIgnored internal var keyRecencyCounter: UInt64 = 0
    @ObservationIgnored internal var lastPushRoutingTask: Task<Void, Never>?
    @ObservationIgnored internal var lastProfileSyncTask: Task<Void, Never>?
    #if os(macOS)
        @ObservationIgnored internal let observerTokenBag = ObserveNotificationTokenBag()
    #endif

    public init(
        modelContainer: ModelContainer? = nil,
        credentialStore: any CredentialStore = ObserveKeychainStore(),
        serviceSessionFactory: any ObserveServiceSessionFactory = LiveObserveServiceSessionFactory(),
        enrollmentClientFactory: any EnrollmentClientFactory = LiveEnrollmentClientFactory(),
        pushBridge: ObservePushBridge = .shared,
        userDefaults: UserDefaults = .standard,
        persistentContainerProvider: @escaping () throws -> ModelContainer = {
            try ObserveModelContainerFactory.makeContainer(inMemory: false)
        }
    ) {
        self.cachedModelContainer = modelContainer
        self.credentialStore = credentialStore
        self.serviceSessionFactory = serviceSessionFactory
        self.enrollmentClientFactory = enrollmentClientFactory
        self.pushBridge = pushBridge
        self.userDefaults = userDefaults
        self.preferencesStore = ObserveShellPreferencesStore(userDefaults: userDefaults)
        self.persistentContainerProvider = persistentContainerProvider

        bindPushBridgeOnce()
        #if os(macOS)
            installAppObservers()
        #endif
    }

    deinit {
        #if os(macOS)
            observerTokenBag.removeAll()
        #endif
    }

    // MARK: - Shared Storage & Profile Store

    /// Opens or returns the shared durable `ModelContainer`, failing closed on storage error.
    public func sharedModelContainer() throws -> ModelContainer {
        if let cachedModelContainer {
            return cachedModelContainer
        }
        do {
            let container = try persistentContainerProvider()
            cachedModelContainer = container
            cachedStorageError = nil
            return container
        } catch {
            cachedStorageError = error.localizedDescription
            throw error
        }
    }

    /// Creates a `ServerProfileStore` backed by the shared `ModelContainer` and `CredentialStore`.
    public func makeProfileStore() throws -> ServerProfileStore {
        let container = try sharedModelContainer()
        return ServerProfileStore(modelContainer: container, credentialStore: credentialStore)
    }

    /// Creates a window-scoped `ObserveAppShellStore` bound to `route`.
    public func makeWindowShellStore(
        windowID: UUID,
        route: ObserveWindowRoute
    ) throws -> ObserveAppShellStore {
        let profileStore = try makeProfileStore()
        let store = ObserveAppShellStore(
            profileStore: profileStore,
            serviceSessionFactory: serviceSessionFactory,
            enrollmentClientFactory: enrollmentClientFactory,
            pushBridge: pushBridge,
            userDefaults: userDefaults,
            initialServerID: route.serverID,
            initialDestination: route.destination,
            isWindowScoped: true,
            attachesToPushBridge: false,
            onDidModifyProfiles: { [weak self] in
                self?.notifyProfilesDidChange(sourceWindowID: windowID)
            }
        )
        registerWindow(id: windowID, shellStore: store)
        return store
    }

    /// Creates an `EnrollmentStore` for Settings ▸ Servers ▸ `+` sheet.
    public func makeSettingsEnrollmentStore() throws -> EnrollmentStore {
        let profileStore = try makeProfileStore()
        return EnrollmentStore(
            enrollmentClientFactory: enrollmentClientFactory,
            profileStore: profileStore
        )
    }

    /// Creates a `GitHubIntegrationStore` bound to `profileID` for Settings ▸ GitHub.
    public func makeGitHubStore(
        for profileID: String
    ) -> (store: GitHubIntegrationStore, server: ServerProfileSnapshot)? {
        if let existing = activeShellStore(forServerID: profileID) {
            if let server = existing.activeServer, let services = existing.activeServices {
                let store = GitHubIntegrationStore(
                    githubService: services.github,
                    systemService: services.system,
                    authSessionPerformer: existing.gitHubWebAuthSessionPerformer
                )
                return (store, server)
            }
        }
        guard let profileStore = try? makeProfileStore(),
            let profile = try? profileStore.fetchSnapshots().first(where: { $0.id == profileID }),
            let credentials = try? profileStore.loadCredentials(forProfileID: profileID)
        else {
            return nil
        }
        let session = serviceSessionFactory.makeSession(for: profile, credentials: credentials)
        let store = GitHubIntegrationStore(
            githubService: session.container.github,
            systemService: session.container.system,
            authSessionPerformer: SystemGitHubWebAuthSessionPerformer()
        )
        return (store, profile)
    }

    // MARK: - Window Registry

    /// Registers a `main` window with the coordinator and wires its single-window edit lock.
    public func registerWindow(id: UUID, shellStore: ObserveAppShellStore) {
        keyRecencyCounter &+= 1
        let entry = WindowEntry(windowID: id, shellStore: shellStore, keyRecencyOrder: keyRecencyCounter)
        windows[id] = entry
        bindEditLock(forWindowID: id, shellStore: shellStore)

        if let deferredNotification = deferredNotificationForNewWindow {
            deferredNotificationForNewWindow = nil
            Task { await shellStore.handleNotificationOpen(deferredNotification) }
        }
        if let deferredURL = deferredEnrollmentURLForNewWindow {
            deferredEnrollmentURLForNewWindow = nil
            _ = shellStore.handleIncomingURL(deferredURL)
        }
    }

    /// Removes a closed window from the coordinator and releases any edit locks it held.
    public func unregisterWindow(id: UUID) {
        releaseEditLocks(forWindowID: id)
        windows.removeValue(forKey: id)
        advanceQuitSequenceIfNeeded(afterResolvingWindowID: id)
    }

    /// Number of currently tracked live `main` windows.
    public var registeredWindowCount: Int {
        pruneDeallocatedWindows()
        return windows.count
    }

    /// Records SwiftUI's `openWindow` closure so Dock reopen and push/URL routing can spawn windows.
    public func registerWindowOpeners(
        openMainWindow: @escaping @MainActor (ObserveWindowRoute?) -> Void,
        openSettingsWindow: (@MainActor () -> Void)? = nil
    ) {
        self.openMainWindowAction = openMainWindow
        if let openSettingsWindow {
            self.openSettingsWindowAction = openSettingsWindow
        }
    }

    /// Opens the macOS Settings window on `tab`.
    public func openSettings(tab: ObserveSettingsTab) {
        selectedSettingsTab = tab
        if let openSettingsWindowAction {
            openSettingsWindowAction()
            return
        }
        #if os(macOS)
            NSApp?.sendAction(Selector(("showSettingsWindow:")), to: nil, from: nil)
        #endif
    }

    /// Opens a new `main` window (for Dock reopen or File ▸ New Window).
    public func openNewMainWindow(route: ObserveWindowRoute? = nil) {
        openMainWindowAction?(route)
    }

    /// Marks `windowID` as the most recently key window.
    public func noteWindowBecameKey(id: UUID) {
        keyRecencyCounter &+= 1
        windows[id]?.lastBecameKeyAt = Date()
        windows[id]?.keyRecencyOrder = keyRecencyCounter
    }

    /// Returns the preferred target window: actual key `NSWindow`, else most recently key window.
    public func preferredTargetWindow() -> WindowEntry? {
        pruneDeallocatedWindows()
        #if os(macOS)
            if let keyWindow = NSApp?.keyWindow {
                if let matched = windows.values.first(where: { $0.nsWindow === keyWindow }) {
                    return matched
                }
            }
        #endif
        return windows.values.max { $0.keyRecencyOrder < $1.keyRecencyOrder }
    }

    /// Returns any registered window currently connected to `serverID`.
    public func activeShellStore(forServerID serverID: String) -> ObserveAppShellStore? {
        pruneDeallocatedWindows()
        if let preferred = preferredTargetWindow()?.shellStore, preferred.activeServer?.id == serverID {
            return preferred
        }
        return windows.values.compactMap(\.shellStore).first { $0.activeServer?.id == serverID }
    }
}
