// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import SwiftUI

extension LogTailStore {
    /// Re-queries paginated history and restarts the live SSE tail with the active filter state.
    public func reload() {
        isStarted = true
        sessionGeneration &+= 1
        let generation = sessionGeneration

        loadTask?.cancel()
        loadMoreTask?.cancel()
        tailTask?.cancel()
        loadTask = nil
        loadMoreTask = nil
        tailTask = nil
        discardPendingLiveBatch(restoreBuffers: false)
        cancelFacetDiscovery()

        isLoadingMoreHistory = false
        livePublishCount = 0
        nextCursor = nil
        activeHistoryTimeRange = nil
        hasMoreHistory = false
        entryBuffer.removeAll()
        pausedEntryBuffer.removeAll()
        entries.removeAll()
        pendingBufferedEntries.removeAll()
        expandedRecordIDs.removeAll()
        loadState = .loading

        let reloadNow = now()
        let resolvedHistoryRange: TimeRange
        switch filter.timeRange {
        case .relative:
            let bounds = filter.timeRange.queryParameters(now: reloadNow)
            resolvedHistoryRange = .absolute(from: bounds.from, to: bounds.to)
        case .absolute:
            resolvedHistoryRange = filter.timeRange
        }
        activeHistoryTimeRange = resolvedHistoryRange

        let shouldStartTail = filter.supportsLiveTail(now: reloadNow)
        let mayStartTail = shouldStartTail && permitsLiveTailExecution
        isTailSuspendedForLifecycle = shouldStartTail && !mayStartTail
        streamState = mayStartTail ? .connecting : .stopped

        let historyQuery = filter.toLogQuery(limit: pageSize, timeRangeOverride: resolvedHistoryRange)
        let tailQuery = filter.toLogQuery()

        loadTask = Task { [weak self] in
            guard let self else {
                return
            }
            await self.performInitialLoad(
                historyQuery: historyQuery,
                tailQuery: tailQuery,
                shouldStartTail: shouldStartTail,
                generation: generation
            )
        }
    }

    /// Loads the next page of older historical records using keyset pagination.
    public func loadOlderPage() {
        guard hasMoreHistory, !isLoadingMoreHistory, let cursor = nextCursor else {
            return
        }
        let generation = sessionGeneration
        isLoadingMoreHistory = true
        let pageQuery = filter.toLogQuery(
            limit: pageSize,
            cursor: cursor,
            timeRangeOverride: activeHistoryTimeRange
        )

        loadMoreTask?.cancel()
        loadMoreTask = Task { [weak self] in
            guard let self else {
                return
            }
            await self.performLoadMore(query: pageQuery, generation: generation)
        }
    }

    /// Immediately cancels any pending backoff wait and reconnects the SSE tail while preserving rows.
    public func reconnectNow() {
        guard filter.supportsLiveTail(now: now()) else {
            return
        }
        guard permitsLiveTailExecution else {
            isTailSuspendedForLifecycle = true
            streamState = .stopped
            return
        }
        let generation = sessionGeneration
        cancelLiveBatchFlushTask()
        flushPendingLiveBatch(generation: generation)
        tailTask?.cancel()
        tailTask = nil
        isTailSuspendedForLifecycle = false
        streamState = .connecting
        startTailLoop(query: filter.toLogQuery(), generation: generation)
    }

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
        discardPendingLiveBatch()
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

    /// Updates app foreground/background activity from `@Environment(\.observeEffectiveScenePhase)`
    /// (forwarding `scenePhase` on iOS and window visibility on macOS).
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

        cancelLiveBatchFlushTask()
        flushPendingLiveBatch(generation: sessionGeneration)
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
