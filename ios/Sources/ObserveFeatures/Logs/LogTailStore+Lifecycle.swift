// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

extension LogTailStore {
    /// Starts initial paginated log loading followed by live SSE tailing (idempotent if already active).
    public func start() {
        guard !isStarted else {
            return
        }
        isStarted = true
        reload()
    }

    /// Cancels active load and SSE tail tasks without clearing already loaded records.
    public func stop() {
        isStarted = false
        sessionGeneration &+= 1
        loadTask?.cancel()
        loadTask = nil
        loadMoreTask?.cancel()
        loadMoreTask = nil
        tailTask?.cancel()
        tailTask = nil
        cancelFacetDiscovery()
        isTailSuspendedForLifecycle = false
        isLoadingMoreHistory = false
        streamState = .stopped
    }

    /// Marks the Logs screen visible and starts or resumes its live session when the app is active.
    /// Repeated appearances while already visible are idempotent.
    public func onAppear() {
        let wasVisible = isVisible
        isLifecycleManaged = true
        isVisible = true

        guard isAppActive else {
            return
        }
        if !isStarted {
            start()
        } else if !wasVisible || isTailSuspendedForLifecycle {
            resumeTailAfterLifecycleSuspension()
        }
    }

    /// Marks the Logs screen hidden and suspends its tail without clearing last-good UI state.
    public func onDisappear() {
        isLifecycleManaged = true
        isVisible = false
        suspendTailForLifecycle()
    }

    /// Updates app foreground/background activity from SwiftUI's `scenePhase`.
    public func handleScenePhaseChange(_ phase: ScenePhase) {
        setAppActive(phase == .active)
    }

    /// Suspends the tail while inactive and resumes it exactly once when a visible screen becomes active.
    public func setAppActive(_ active: Bool) {
        let wasActive = isAppActive
        isLifecycleManaged = true
        isAppActive = active

        if !active {
            suspendTailForLifecycle()
            return
        }

        guard isVisible, !wasActive || isTailSuspendedForLifecycle else {
            return
        }
        if !isStarted {
            start()
        } else {
            resumeTailAfterLifecycleSuspension()
        }
    }

    internal var permitsLiveTailExecution: Bool {
        !isLifecycleManaged || (isVisible && isAppActive)
    }

    private func suspendTailForLifecycle() {
        switch streamState {
        case .connecting,
            .connected,
            .reconnecting:
            isTailSuspendedForLifecycle = filter.supportsLiveTail(now: now())
            streamState = .stopped
        case .idle,
            .stopped,
            .failed:
            break
        }

        tailTask?.cancel()
        tailTask = nil
    }

    private func resumeTailAfterLifecycleSuspension() {
        guard permitsLiveTailExecution else {
            return
        }
        guard filter.supportsLiveTail(now: now()) else {
            isTailSuspendedForLifecycle = false
            streamState = .stopped
            return
        }
        guard isTailSuspendedForLifecycle else {
            return
        }

        isTailSuspendedForLifecycle = false
        guard loadState.isLoaded else {
            return
        }
        reconnectNow()
    }
}
