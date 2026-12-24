// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

#if os(macOS)
    import AppKit
#endif

extension ObserveMacAppCoordinator {
    // MARK: - Single-Window Edit Lock (§4.1.4)

    /// Attempts to claim the exclusive edit lock for `(serverID, boardID)` on `windowID`.
    /// Returns `nil` if acquired (or already owned by `windowID`), or an ``ObserveEditLockConflict``
    /// naming the owning window so the caller can present `[Show Window] [Cancel]`.
    @discardableResult
    public func tryAcquireEditLock(
        serverID: String,
        boardID: DashboardCatalogID,
        boardTitle: String,
        windowID: UUID
    ) -> ObserveEditLockConflict? {
        pruneDeallocatedWindows()
        let key = EditLockKey(serverID: serverID, boardID: boardID)
        if let existingOwner = activeEditLocks[key], existingOwner != windowID {
            if windows[existingOwner] != nil {
                return ObserveEditLockConflict(boardTitle: boardTitle, ownerWindowID: existingOwner)
            }
            activeEditLocks.removeValue(forKey: key)
        }
        releaseEditLocks(forWindowID: windowID)
        activeEditLocks[key] = windowID
        return nil
    }

    /// Releases any edit lock currently held by `windowID`.
    public func releaseEditLocks(forWindowID windowID: UUID) {
        activeEditLocks = activeEditLocks.filter { $0.value != windowID }
    }

    /// Brings the window identified by `windowID` to the front and makes it key.
    @discardableResult
    public func focusWindow(id: UUID) -> Bool {
        #if os(macOS)
            guard let window = windows[id]?.nsWindow else {
                return false
            }
            window.deminiaturize(nil)
            window.makeKeyAndOrderFront(nil)
            NSApp?.activate(ignoringOtherApps: true)
            noteWindowBecameKey(id: id)
            return true
        #else
            _ = id
            return false
        #endif
    }

    /// Re-attaches edit lock validation after a window switches servers and recreates `dashboardSession`.
    public func bindEditLock(forWindowID windowID: UUID, shellStore: ObserveAppShellStore) {
        guard let editController = shellStore.dashboardSession?.editSceneController else {
            return
        }
        let serverID = shellStore.activeServer?.id ?? ""
        editController.editLockValidator = { [weak self] boardID, boardTitle in
            self?.tryAcquireEditLock(
                serverID: serverID,
                boardID: boardID,
                boardTitle: boardTitle,
                windowID: windowID
            )
        }
        editController.onReleaseEditLock = { [weak self] in
            self?.releaseEditLocks(forWindowID: windowID)
        }
        editController.onFocusEditLockOwner = { [weak self] ownerWindowID in
            _ = self?.focusWindow(id: ownerWindowID)
        }
    }

    // MARK: - Profile Synchronization (.observeProfilesDidChange)

    /// Notifies all windows and Settings panes that the shared enrolled server list changed.
    public func notifyProfilesDidChange(sourceWindowID: UUID? = nil) {
        profilesRevision = UUID()
        NotificationCenter.default.post(
            name: .observeProfilesDidChange,
            object: self,
            userInfo: sourceWindowID.map { ["sourceWindowID": $0] }
        )
        syncAllWindowsProfiles(excluding: sourceWindowID)
    }

    private func syncAllWindowsProfiles(excluding sourceWindowID: UUID?) {
        pruneDeallocatedWindows()
        let targets = windows.compactMap { windowID, entry -> ObserveAppShellStore? in
            windowID != sourceWindowID ? entry.shellStore : nil
        }
        lastProfileSyncTask = Task {
            for shellStore in targets {
                await shellStore.syncProfilesFromSharedStore()
            }
        }
    }

    // MARK: - Single-Window Push Routing & URL Handling

    /// Routes a push notification tap to **exactly one** window (key window, else most recently key,
    /// else opens a new main window). Never fans out across multiple windows.
    public func routePushNotification(_ notification: AlertPushNotification) {
        #if os(macOS)
            NSApp?.activate(ignoringOtherApps: true)
        #endif
        if let target = preferredTargetWindow(), let shellStore = target.shellStore {
            #if os(macOS)
                target.nsWindow?.deminiaturize(nil)
                target.nsWindow?.makeKeyAndOrderFront(nil)
            #endif
            lastPushRoutingTask = Task {
                await shellStore.handleNotificationOpen(notification)
            }
            return
        }
        deferredNotificationForNewWindow = notification
        openMainWindowAction?(nil)
    }

    /// Routes an incoming `observe://enroll?...` URL to a window currently in enrollment if one
    /// exists, otherwise the key window, otherwise spawns a new window (§3.3).
    @discardableResult
    public func handleIncomingURL(_ url: URL) -> Bool {
        guard PendingEnrollmentDeepLink.parse(url: url) != nil else {
            return false
        }
        pruneDeallocatedWindows()
        let enrollingWindow = windows.values.first { entry in
            if case .enrollment = entry.shellStore?.rootRoute { return true }
            return false
        }
        if let enrollingWindow, let store = enrollingWindow.shellStore {
            _ = focusWindow(id: enrollingWindow.windowID)
            return store.handleIncomingURL(url)
        }
        if let target = preferredTargetWindow(), let store = target.shellStore {
            _ = focusWindow(id: target.windowID)
            return store.handleIncomingURL(url)
        }
        deferredEnrollmentURLForNewWindow = url
        openMainWindowAction?(nil)
        return true
    }

    /// Performs the app-level activation sync (push authorization & revocation probe) ONCE per
    /// `NSApplication.didBecomeActiveNotification`, not once per open window (§4.1.4).
    public func handleApplicationDidBecomeActive() async {
        guard let targetStore = preferredTargetWindow()?.shellStore else {
            return
        }
        await targetStore.handleSceneDidBecomeActive()
    }

    // MARK: - Dirty-Draft Close (⌘W) & Quit (⌘Q) Coordination

    /// Returns all registered windows currently holding unsaved edit changes.
    public func dirtyWindows() -> [WindowEntry] {
        pruneDeallocatedWindows()
        return windows.values
            .filter { $0.shellStore?.dashboardSession?.editSceneController.isEditingDirty == true }
            .sorted { $0.lastBecameKeyAt > $1.lastBecameKeyAt }
    }

    /// Evaluates whether `windowID` may close immediately (`true`) or must present its window-modal
    /// dirty-draft sheet first (`false`).
    public func shouldAllowWindowClose(windowID: UUID) -> Bool {
        guard let entry = windows[windowID],
            let editController = entry.shellStore?.dashboardSession?.editSceneController,
            editController.isEditingDirty
        else {
            return true
        }
        editController.requestWindowCloseDecision { [weak self] outcome in
            guard let self else { return }
            switch outcome {
            case .proceedClose:
                #if os(macOS)
                    self.windows[windowID]?.windowDelegateProxy?.allowNextClose = true
                    self.windows[windowID]?.nsWindow?.performClose(nil)
                #endif
                self.advanceQuitSequenceIfNeeded(afterResolvingWindowID: windowID)
            case .cancelled:
                self.cancelQuitSequenceIfNeeded()
            }
        }
        return false
    }

    /// Coordinates `NSApplicationDelegate.applicationShouldTerminate` for dirty edit drafts (§4.1.4).
    /// Returns `true` to terminate immediately, or `false` if `.terminateLater` must wait.
    public func beginApplicationTermination() -> Bool {
        let dirty = dirtyWindows()
        guard !dirty.isEmpty else {
            return true
        }
        isTerminationInProgress = true
        pendingQuitWindowIDs = dirty.map(\.windowID)
        promptNextDirtyWindowForQuit()
        return false
    }

    internal func promptNextDirtyWindowForQuit() {
        while let nextID = pendingQuitWindowIDs.first {
            guard let entry = windows[nextID],
                let editController = entry.shellStore?.dashboardSession?.editSceneController,
                editController.isEditingDirty
            else {
                pendingQuitWindowIDs.removeFirst()
                continue
            }
            _ = focusWindow(id: nextID)
            _ = shouldAllowWindowClose(windowID: nextID)
            return
        }

        if isTerminationInProgress {
            isTerminationInProgress = false
            #if os(macOS)
                NSApp?.reply(toApplicationShouldTerminate: true)
            #endif
        }
    }

    internal func advanceQuitSequenceIfNeeded(afterResolvingWindowID windowID: UUID) {
        guard isTerminationInProgress else {
            return
        }
        pendingQuitWindowIDs.removeAll { $0 == windowID }
        promptNextDirtyWindowForQuit()
    }

    internal func cancelQuitSequenceIfNeeded() {
        guard isTerminationInProgress else {
            return
        }
        isTerminationInProgress = false
        pendingQuitWindowIDs.removeAll()
        #if os(macOS)
            NSApp?.reply(toApplicationShouldTerminate: false)
        #endif
    }

    // MARK: - About Panel & Push Bridge (§4.3.1, S511-19)

    /// Builds the credits string surfaced in the standard macOS About panel.
    public func aboutPanelCreditsLine() -> String {
        if let server = preferredTargetWindow()?.shellStore?.activeServer {
            let trimmedVersion = connectedServerVersionOverride?
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if let version = trimmedVersion, !version.isEmpty {
                return "Connected to observe-server \(version) (\(server.displayName))"
            }
            return "Connected to observe-server · \(server.displayName) (\(server.hostDisplay))"
        }
        return "Not connected to an Observe server"
    }

    internal func bindPushBridgeOnce() {
        pushBridge.attach(
            onOpenNotification: { [weak self] notification in
                self?.routePushNotification(notification)
            },
            onReceiveDeviceToken: { [weak self] tokenData in
                guard let self, let store = self.preferredTargetWindow()?.shellStore else {
                    return
                }
                Task {
                    await store.pushCoordinator.handleDeviceToken(tokenData)
                }
            },
            onFailToRegister: { [weak self] errorDescription in
                self?.preferredTargetWindow()?.shellStore?.pushCoordinator
                    .handleRemoteRegistrationFailure(errorDescription)
            }
        )
    }

    #if os(macOS)
        /// Attaches an `NSWindow` reference to a registered window for focus, close-guard, and
        /// DEBUG window-size argument support.
        public func attachNSWindow(_ window: NSWindow, forWindowID windowID: UUID) {
            guard let entry = windows[windowID], entry.nsWindow !== window else {
                return
            }
            entry.nsWindow = window
            let proxy = ObserveMacWindowCloseProxy(
                windowID: windowID,
                previousDelegate: window.delegate,
                coordinator: self
            )
            entry.windowDelegateProxy = proxy
            window.delegate = proxy
            applyDebugWindowSizeIfConfigured(to: window)
        }

        /// Opens the standard macOS About panel with the connected server credits line.
        public func showAboutPanel() {
            let paragraphStyle = NSMutableParagraphStyle()
            paragraphStyle.alignment = .center
            let credits = NSAttributedString(
                string: aboutPanelCreditsLine(),
                attributes: [
                    .font: NSFont.systemFont(ofSize: 11),
                    .foregroundColor: NSColor.secondaryLabelColor,
                    .paragraphStyle: paragraphStyle,
                ]
            )
            NSApp?.orderFrontStandardAboutPanel(options: [.credits: credits])
        }

        internal func installAppObservers() {
            let center = NotificationCenter.default
            observerTokenBag.append(
                center.addObserver(
                    forName: NSApplication.didBecomeActiveNotification,
                    object: nil,
                    queue: .main
                ) { [weak self] _ in
                    Task { @MainActor in
                        await self?.handleApplicationDidBecomeActive()
                    }
                },
                in: center
            )
        }

        private func applyDebugWindowSizeIfConfigured(to window: NSWindow) {
            #if DEBUG
                let args = ProcessInfo.processInfo.arguments
                guard let flagIndex = args.firstIndex(of: "-ObserveWindowSize"),
                    args.indices.contains(flagIndex + 1)
                else {
                    return
                }
                let parts = args[flagIndex + 1].lowercased().split(separator: "x")
                guard parts.count == 2,
                    let width = Double(parts[0]),
                    let height = Double(parts[1]),
                    width >= 600,
                    height >= 400
                else {
                    return
                }
                window.setContentSize(NSSize(width: width, height: height))
                window.center()
            #else
                _ = window
            #endif
        }
    #endif
}
