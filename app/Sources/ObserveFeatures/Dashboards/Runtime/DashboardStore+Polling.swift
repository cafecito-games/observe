// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    // MARK: - Session & Polling Lifecycle

    internal func startActiveSession(
        triggerImmediateRefresh: Bool,
        invalidateCaches: Bool
    ) {
        guard isExecutionActive else {
            suspendAllActiveWork()
            return
        }

        hasActiveSession = true
        refreshGeneration &+= 1
        let generation = refreshGeneration

        let immediateTask = makeRefreshTaskIfNeeded(
            triggerImmediateRefresh: triggerImmediateRefresh,
            generation: generation,
            invalidateCaches: invalidateCaches,
            reconnectStreamsIfInactive: true
        )

        isPollingActive = effectiveRefreshInterval != nil || triggerImmediateRefresh
        let loopTask = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            if let immediateTask {
                await immediateTask.value
            }
            await self.runPeriodicPollingLoop()
        }

        taskBag.replacePollingAndRefresh(pollingTask: loopTask, refreshTask: immediateTask)
    }

    internal func replanAndExecuteImmediately() {
        guard let document = activeDocument else {
            return
        }
        guard isExecutionActive else {
            recompileWithoutExecuting()
            return
        }

        let preliminaryPlan = planCompiler(
            document,
            effectiveViewerState(for: document),
            metricDiscovery,
            clock()
        )
        cancelObsoleteStreamsImmediately(against: preliminaryPlan)
        prepareStateForPlan(preliminaryPlan)
        startActiveSession(triggerImmediateRefresh: true, invalidateCaches: false)
    }

    internal func recompileWithoutExecuting() {
        guard let document = activeDocument else {
            return
        }
        refreshGeneration &+= 1
        taskBag.cancelPollingAndRefresh()
        isRefreshing = false
        isPollingActive = false

        let compiled = planCompiler(
            document,
            effectiveViewerState(for: document),
            metricDiscovery,
            clock()
        )
        prepareStateForPlan(compiled)
        stopAllStreams()
    }

    internal func suspendAllActiveWork() {
        hasActiveSession = false
        refreshGeneration &+= 1
        isPollingActive = false
        isRefreshing = false
        taskBag.cancelPollingAndRefresh()
        stopAllStreams()
    }

    internal func reschedulePollingLoopForPolicyChange() {
        guard isExecutionActive, hasActiveSession else {
            if effectiveRefreshInterval == nil {
                isPollingActive = false
            }
            return
        }

        let currentRefresh = taskBag.activeRefreshTask
        guard effectiveRefreshInterval != nil else {
            taskBag.replacePollingOnly(nil)
            isPollingActive = false
            return
        }

        isPollingActive = true
        let loopTask = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            if let currentRefresh {
                await currentRefresh.value
            }
            await self.runPeriodicPollingLoop()
        }
        taskBag.replacePollingOnly(loopTask)
    }

    internal func runExplicitRefresh(
        invalidateCaches: Bool,
        resetReenrollment: Bool
    ) async {
        if resetReenrollment {
            isReenrollmentBlocked = false
        }
        syncFromCatalog(triggerExecutionIfChanged: false)
        guard activeDocument != nil, !isReenrollmentBlocked else {
            return
        }

        refreshGeneration &+= 1
        let generation = refreshGeneration
        let refreshTask = makeRefreshTaskIfNeeded(
            triggerImmediateRefresh: true,
            generation: generation,
            invalidateCaches: invalidateCaches,
            reconnectStreamsIfInactive: invalidateCaches
        )
        taskBag.replacePollingAndRefresh(pollingTask: nil, refreshTask: refreshTask)
        await refreshTask?.value

        guard generation == refreshGeneration else {
            return
        }
        if isExecutionActive {
            hasActiveSession = true
            reschedulePollingLoopForPolicyChange()
        } else {
            isPollingActive = false
        }
    }

    private func makeRefreshTaskIfNeeded(
        triggerImmediateRefresh: Bool,
        generation: UInt64,
        invalidateCaches: Bool,
        reconnectStreamsIfInactive: Bool
    ) -> Task<Void, Never>? {
        guard triggerImmediateRefresh else {
            return nil
        }
        isRefreshing = true
        return Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            await self.executeRefreshGeneration(
                generation: generation,
                invalidateCaches: invalidateCaches,
                reconnectStreamsIfInactive: reconnectStreamsIfInactive
            )
        }
    }

    private func runPeriodicPollingLoop() async {
        while !Task.isCancelled && isExecutionActive && hasActiveSession {
            guard let interval = effectiveRefreshInterval else {
                isPollingActive = false
                return
            }
            do {
                try await sleep(.seconds(interval))
            } catch {
                break
            }

            guard !Task.isCancelled, isExecutionActive, hasActiveSession else {
                break
            }

            refreshGeneration &+= 1
            let tickGeneration = refreshGeneration
            isRefreshing = true
            let tickTask = Task { @MainActor [weak self] in
                guard let self else {
                    return
                }
                await self.executeRefreshGeneration(
                    generation: tickGeneration,
                    invalidateCaches: false,
                    reconnectStreamsIfInactive: false
                )
            }
            taskBag.replaceRefreshTask(tickTask)
            await tickTask.value
            taskBag.clearRefreshTaskIfMatching(tickTask)
        }

        if !isExecutionActive || !hasActiveSession || effectiveRefreshInterval == nil {
            isPollingActive = false
        }
    }

    // MARK: - Single-Widget Retry

    internal func executeWidgetRetry(at position: DashboardWidgetPosition) async {
        guard let currentPlan = plan,
            let widgetPlan = currentPlan.widgetPlan(at: position),
            case .executable(let execution) = widgetPlan.state
        else {
            return
        }
        if case .placeholder = widgetStates[position] {
            return
        }

        if case .logStream(let streamRequest) = execution.primaryRequest {
            guard !excessStreamKeys.contains(streamRequest), isExecutionActive else {
                return
            }
            reconnectStream(for: streamRequest, in: currentPlan)
            return
        }

        let keys = execution.requestKeys.filter { !$0.isStream }
        guard !keys.isEmpty, !isReenrollmentBlocked else {
            return
        }

        let capturedGeneration = refreshGeneration
        let retryNow = clock()
        for key in keys {
            await invalidateCache(for: key)
            guard isGenerationActive(capturedGeneration) else {
                return
            }
            markKeyRefreshing(key, in: currentPlan)
        }

        let retryTask = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            _ = await self.executeUnaryQueue(
                initialItems: keys.map { .planRequest($0) },
                in: currentPlan,
                compileNow: retryNow,
                generation: capturedGeneration
            )
        }

        taskBag.setWidgetRetryTask(retryTask, for: execution.primaryRequest)
        await retryTask.value
        taskBag.clearWidgetRetryTaskIfMatching(retryTask, for: execution.primaryRequest)

        if isGenerationActive(capturedGeneration) {
            refreshError = remainingBoardRefreshError() ?? metricDiscoveryError
        }
    }

    private func remainingBoardRefreshError() -> ObserveError? {
        requestStates.first { key, entry in
            guard let error = entry.effectiveError else {
                return false
            }
            return !(error.isUnsupportedEndpoint && key.serverSupportFeature != nil)
        }?.value.effectiveError
    }

    private func markKeyRefreshing(
        _ key: DashboardRequestKey,
        in currentPlan: DashboardQueryPlan
    ) {
        if let existing = requestStates[key], existing.loadState.isLoaded {
            requestStates[key] = DashboardRequestEntryState(
                loadState: existing.loadState,
                isRefreshing: true,
                refreshError: existing.refreshError,
                lastSucceededAt: existing.lastSucceededAt
            )
        } else {
            requestStates[key] = DashboardRequestEntryState(loadState: .loading, isRefreshing: true)
        }
        projectDependents(of: key, in: currentPlan)
    }
}
