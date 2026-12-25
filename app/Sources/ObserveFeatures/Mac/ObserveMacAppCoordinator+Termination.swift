// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

#if os(macOS)
    import AppKit
#endif

extension ObserveMacAppCoordinator {
    // MARK: - Dirty-Draft Close (⌘W) & Quit (⌘Q) Coordination

    /// Returns all registered windows currently holding unsaved edit changes.
    public func dirtyWindows() -> [WindowEntry] {
        pruneDeallocatedWindows()
        return windows.values
            .filter { isWindowEditingDirty($0.windowID) }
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
                self.cancelQuitSequenceIfNeeded(forWindowID: windowID)
            }
        }
        return false
    }

    /// Coordinates `NSApplicationDelegate.applicationShouldTerminate` for dirty edit drafts (§4.1.4).
    /// Returns `true` to terminate immediately, or `false` if `.terminateLater` must wait.
    public func beginApplicationTermination() -> Bool {
        if isTerminationInProgress {
            if let activeID = activeQuitPromptWindowID, isWindowEditingDirty(activeID) {
                _ = focusWindow(id: activeID)
                return false
            }
            promptNextDirtyWindowForQuit()
            return false
        }
        let dirty = dirtyWindows()
        guard !dirty.isEmpty else {
            return true
        }
        isTerminationInProgress = true
        activeQuitPromptWindowID = nil
        pendingQuitWindowIDs = dirty.map(\.windowID)
        promptNextDirtyWindowForQuit()
        return false
    }

    internal func promptNextDirtyWindowForQuit() {
        guard isTerminationInProgress else {
            return
        }
        if let activeID = activeQuitPromptWindowID {
            if isWindowEditingDirty(activeID) {
                return
            }
            activeQuitPromptWindowID = nil
            pendingQuitWindowIDs.removeAll { $0 == activeID }
        }

        while let nextID = pendingQuitWindowIDs.first {
            guard isWindowEditingDirty(nextID) else {
                pendingQuitWindowIDs.removeFirst()
                continue
            }
            activeQuitPromptWindowID = nextID
            _ = focusWindow(id: nextID)
            if shouldAllowWindowClose(windowID: nextID) {
                activeQuitPromptWindowID = nil
                pendingQuitWindowIDs.removeFirst()
                continue
            }
            return
        }

        isTerminationInProgress = false
        activeQuitPromptWindowID = nil
        replyToApplicationTermination(true)
    }

    internal func advanceQuitSequenceIfNeeded(afterResolvingWindowID windowID: UUID) {
        guard isTerminationInProgress else {
            return
        }
        pendingQuitWindowIDs.removeAll { $0 == windowID }
        if activeQuitPromptWindowID == windowID {
            activeQuitPromptWindowID = nil
        }
        promptNextDirtyWindowForQuit()
    }

    internal func cancelQuitSequenceIfNeeded(forWindowID windowID: UUID) {
        guard isTerminationInProgress, activeQuitPromptWindowID == windowID else {
            return
        }
        cancelQuitSequenceIfNeeded()
    }

    internal func cancelQuitSequenceIfNeeded() {
        guard isTerminationInProgress else {
            return
        }
        isTerminationInProgress = false
        activeQuitPromptWindowID = nil
        pendingQuitWindowIDs.removeAll()
        replyToApplicationTermination(false)
    }

    internal func pruneDeallocatedWindows() {
        let staleIDs = windows.compactMap { id, entry in
            entry.shellStore == nil ? id : nil
        }
        guard !staleIDs.isEmpty else {
            return
        }
        for staleID in staleIDs {
            releaseEditLocks(forWindowID: staleID)
            windows.removeValue(forKey: staleID)
        }
        if isTerminationInProgress {
            let staleSet = Set(staleIDs)
            pendingQuitWindowIDs.removeAll { staleSet.contains($0) }
            if let activeID = activeQuitPromptWindowID, staleSet.contains(activeID) {
                activeQuitPromptWindowID = nil
            }
            promptNextDirtyWindowForQuit()
        }
    }

    private func isWindowEditingDirty(_ windowID: UUID) -> Bool {
        windows[windowID]?.shellStore?.dashboardSession?.editSceneController.isEditingDirty == true
    }

    private func replyToApplicationTermination(_ shouldTerminate: Bool) {
        if let terminationReplyHandler {
            terminationReplyHandler(shouldTerminate)
            return
        }
        #if os(macOS)
            NSApp?.reply(toApplicationShouldTerminate: shouldTerminate)
        #endif
    }
}
