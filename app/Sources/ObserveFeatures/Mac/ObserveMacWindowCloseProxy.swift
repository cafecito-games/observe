// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

#if os(macOS)
    import AppKit

    /// Forwarding `NSWindowDelegate` proxy that intercepts `windowShouldClose` for dirty-draft
    /// sheets and tracks key-window recency without breaking SwiftUI's own internal window delegate.
    @MainActor
    internal final class ObserveMacWindowCloseProxy: NSObject, NSWindowDelegate {
        let windowID: UUID
        nonisolated(unsafe) weak var previousDelegate: (any NSWindowDelegate)?
        weak var coordinator: ObserveMacAppCoordinator?
        var allowNextClose: Bool = false

        init(
            windowID: UUID,
            previousDelegate: (any NSWindowDelegate)?,
            coordinator: ObserveMacAppCoordinator
        ) {
            self.windowID = windowID
            self.previousDelegate = previousDelegate
            self.coordinator = coordinator
            super.init()
        }

        func windowShouldClose(_ sender: NSWindow) -> Bool {
            if allowNextClose {
                allowNextClose = false
                return previousDelegate?.windowShouldClose?(sender) ?? true
            }
            if let coordinator, !coordinator.shouldAllowWindowClose(windowID: windowID) {
                return false
            }
            return previousDelegate?.windowShouldClose?(sender) ?? true
        }

        func windowDidBecomeKey(_ notification: Notification) {
            coordinator?.noteWindowBecameKey(id: windowID)
            previousDelegate?.windowDidBecomeKey?(notification)
        }

        func windowWillClose(_ notification: Notification) {
            previousDelegate?.windowWillClose?(notification)
            coordinator?.unregisterWindow(id: windowID)
        }

        override func responds(to aSelector: Selector!) -> Bool {
            if super.responds(to: aSelector) {
                return true
            }
            return previousDelegate?.responds(to: aSelector) ?? false
        }

        override func forwardingTarget(for aSelector: Selector!) -> Any? {
            if let previousDelegate, previousDelegate.responds(to: aSelector) {
                return previousDelegate
            }
            return super.forwardingTarget(for: aSelector)
        }
    }
#endif
