// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal enum UnaryWorkItem: Sendable {
        case planRequest(DashboardRequestKey)
        case issueSparkline(groupID: String)
    }

    internal enum UnaryOutcome: Sendable {
        case planRequest(DashboardRequestKey, Result<DashboardRequestPayload, ObserveError>)
        case issueSparkline(groupID: String, Result<IssueDetail, ObserveError>)
    }

    internal struct UnaryExecutionSummary {
        var succeededCount: Int = 0
        var firstFailure: ObserveError?
    }

    internal struct UnaryBatchContext {
        let plan: DashboardQueryPlan
        let compileNow: Date
        let generation: UInt64
        var queue: [UnaryWorkItem]
        var scheduledSparklines: Set<String> = []
        var summary: UnaryExecutionSummary = UnaryExecutionSummary()
    }

    // MARK: - Refresh Generation & Bounded Unary Execution

    internal func executeRefreshGeneration(
        generation: UInt64,
        invalidateCaches: Bool,
        reconnectStreamsIfInactive: Bool
    ) async {
        defer {
            if generation == refreshGeneration {
                isRefreshing = false
            }
        }

        guard let document = activeDocument, isGenerationActive(generation) else {
            return
        }

        let effectiveState = effectiveViewerState(for: document)
        if invalidateCaches {
            await invalidateRelevantCaches(for: document, viewerState: effectiveState)
            guard isGenerationActive(generation) else {
                return
            }
        }

        let discoveryOK = await refreshMetricDiscoveryIfNeeded(
            for: document,
            viewerState: effectiveState,
            generation: generation
        )
        guard discoveryOK, isGenerationActive(generation) else {
            return
        }

        let compileNow = clock()
        let compiledPlan = planCompiler(document, effectiveState, metricDiscovery, compileNow)
        prepareStateForPlan(compiledPlan)
        reconcileOrStopStreams(for: compiledPlan, reconnectFailedOrStopped: reconnectStreamsIfInactive)

        await executeUnaryPlanRequests(
            for: compiledPlan,
            compileNow: compileNow,
            generation: generation
        )
    }

    private func reconcileOrStopStreams(
        for compiledPlan: DashboardQueryPlan,
        reconnectFailedOrStopped: Bool
    ) {
        if isExecutionActive {
            reconcileStreams(for: compiledPlan, reconnectFailedOrStopped: reconnectFailedOrStopped)
        } else {
            stopAllStreams()
        }
    }

    private func executeUnaryPlanRequests(
        for compiledPlan: DashboardQueryPlan,
        compileNow: Date,
        generation: UInt64
    ) async {
        var unaryRequests = compiledPlan.unaryRequests
        if requiresAlertsEvidence {
            let alertsKey = DashboardRequestKey.alerts(CanonicalAlertRequest())
            if !unaryRequests.contains(alertsKey) {
                unaryRequests.append(alertsKey)
            }
        }
        if unaryRequests.isEmpty {
            if metricDiscoveryError == nil {
                refreshError = nil
                lastRefreshedAt = compileNow
            }
            pruneInactiveIssueSparklines()
            return
        }

        let summary = await executeUnaryQueue(
            initialItems: unaryRequests.map { .planRequest($0) },
            in: compiledPlan,
            compileNow: compileNow,
            generation: generation
        )
        guard isGenerationActive(generation) else {
            return
        }

        if summary.succeededCount > 0 {
            lastRefreshedAt = compileNow
        }
        refreshError = summary.firstFailure ?? metricDiscoveryError
        pruneInactiveIssueSparklines()
    }

    internal func executeUnaryQueue(
        initialItems: [UnaryWorkItem],
        in compiledPlan: DashboardQueryPlan,
        compileNow: Date,
        generation: UInt64
    ) async -> UnaryExecutionSummary {
        let services = self.services
        let limiter = self.unaryLimiter
        let alertHistoryLimit = self.alertHistoryLimit
        let sparklineEventLimit = self.sparklineEventLimit
        let maxConcurrency = DashboardStore.maxConcurrentUnaryRequests
        var context = UnaryBatchContext(
            plan: compiledPlan,
            compileNow: compileNow,
            generation: generation,
            queue: initialItems
        )
        var queueIndex = 0

        await withTaskGroup(of: UnaryOutcome.self) { group in
            var activeTasks = 0

            func enqueueAvailable() {
                while activeTasks < maxConcurrency && queueIndex < context.queue.count {
                    let item = context.queue[queueIndex]
                    queueIndex += 1
                    activeTasks += 1
                    group.addTask {
                        await Self.runUnaryWorkItem(
                            item,
                            services: services,
                            limiter: limiter,
                            alertHistoryLimit: alertHistoryLimit,
                            sparklineEventLimit: sparklineEventLimit
                        )
                    }
                }
            }

            enqueueAvailable()

            while let outcome = await group.next() {
                activeTasks -= 1
                guard isGenerationActive(generation) else {
                    group.cancelAll()
                    return
                }
                if handleUnaryOutcome(outcome, context: &context) {
                    group.cancelAll()
                    return
                }
                enqueueAvailable()
            }
        }

        return context.summary
    }

    private func handleUnaryOutcome(
        _ outcome: UnaryOutcome,
        context: inout UnaryBatchContext
    ) -> Bool {
        switch outcome {
        case .planRequest(let key, let result):
            return handlePlanRequestResult(result, for: key, context: &context)
        case .issueSparkline(let groupID, let result):
            return handleIssueSparklineResult(result, for: groupID, compileNow: context.compileNow)
        }
    }

    private func handlePlanRequestResult(
        _ result: Result<DashboardRequestPayload, ObserveError>,
        for key: DashboardRequestKey,
        context: inout UnaryBatchContext
    ) -> Bool {
        switch result {
        case .success(let payload):
            context.summary.succeededCount += 1
            requestStates[key] = DashboardRequestEntryState(
                loadState: .loaded(payload),
                isRefreshing: false,
                refreshError: nil,
                lastSucceededAt: context.compileNow
            )
            projectDependents(of: key, in: context.plan)
            if case .issues(let groups) = payload {
                enqueueIssueSparklines(for: key, groups: groups, context: &context)
            }
            return false

        case .failure(let error):
            guard error != .cancelled else {
                return false
            }
            applyRequestFailure(error, for: key, in: context.plan)
            if error.isUnsupportedEndpoint, key.serverSupportFeature != nil {
                return false
            }
            if error.requiresReenrollment {
                handleReenrollmentRequired(error)
                return true
            }
            if context.summary.firstFailure == nil {
                context.summary.firstFailure = error
            }
            return false
        }
    }

    private func handleIssueSparklineResult(
        _ result: Result<IssueDetail, ObserveError>,
        for groupID: String,
        compileNow: Date
    ) -> Bool {
        switch result {
        case .success(let detail):
            let series = IssueSparklineBuilder.build24HourSeries(
                from: detail.events,
                referenceDate: compileNow
            )
            issueSparklines[groupID] = .loaded(series)
            return false

        case .failure(let error):
            guard error != .cancelled else {
                clearLoadingSparklinePlaceholder(for: groupID)
                return false
            }
            if error.requiresReenrollment {
                clearLoadingSparklinePlaceholder(for: groupID)
                handleReenrollmentRequired(error)
                return true
            }
            if case .loaded = issueSparklines[groupID] {
                return false
            }
            issueSparklines[groupID] = .failed
            return false
        }
    }

    private func enqueueIssueSparklines(
        for key: DashboardRequestKey,
        groups: [IssueGroup],
        context: inout UnaryBatchContext
    ) {
        let sparklineIDs = collectSparklineGroupIDs(
            for: key,
            groups: groups,
            in: context.plan,
            alreadyScheduled: &context.scheduledSparklines
        )
        for groupID in sparklineIDs {
            if case .loaded = issueSparklines[groupID] {
                // Keep last-good sparkline visible while refreshing.
            } else {
                issueSparklines[groupID] = .loading
            }
            context.queue.append(.issueSparkline(groupID: groupID))
        }
    }

    private func applyRequestFailure(
        _ error: ObserveError,
        for key: DashboardRequestKey,
        in compiledPlan: DashboardQueryPlan
    ) {
        if error.isUnsupportedEndpoint, key.serverSupportFeature != nil {
            requestStates[key] = DashboardRequestEntryState(
                loadState: .failed(error),
                isRefreshing: false,
                refreshError: nil,
                lastSucceededAt: nil
            )
            projectDependents(of: key, in: compiledPlan)
            return
        }
        if let existing = requestStates[key], existing.loadState.isLoaded {
            requestStates[key] = DashboardRequestEntryState(
                loadState: existing.loadState,
                isRefreshing: false,
                refreshError: error,
                lastSucceededAt: existing.lastSucceededAt
            )
        } else {
            requestStates[key] = DashboardRequestEntryState(
                loadState: .failed(error),
                isRefreshing: false,
                refreshError: nil,
                lastSucceededAt: requestStates[key]?.lastSucceededAt
            )
        }
        projectDependents(of: key, in: compiledPlan)
    }

    private func collectSparklineGroupIDs(
        for key: DashboardRequestKey,
        groups: [IssueGroup],
        in compiledPlan: DashboardQueryPlan,
        alreadyScheduled: inout Set<String>
    ) -> [String] {
        guard let dependents = compiledPlan.dependentsByRequest[key] else {
            return []
        }
        let widgetLookup = compiledPlan.widgetsByPosition
        var orderedIDs: [String] = []

        for position in dependents {
            guard let widgetPlan = widgetLookup[position],
                case .executable(let execution) = widgetPlan.state
            else {
                continue
            }
            let projection = execution.issueProjection ?? DashboardIssueProjection()
            let bounded = projection.project(groups).prefix(maxIssueSparklineRows)
            for issue in bounded {
                if let visibleIssueGroupFilter, !visibleIssueGroupFilter.contains(issue.groupID) {
                    continue
                }
                if alreadyScheduled.insert(issue.groupID).inserted {
                    orderedIDs.append(issue.groupID)
                }
            }
        }
        return orderedIDs
    }

    private func clearLoadingSparklinePlaceholder(for groupID: String) {
        if issueSparklines[groupID] == .loading {
            issueSparklines.removeValue(forKey: groupID)
        }
    }

    internal func handleReenrollmentRequired(_ error: ObserveError) {
        guard !isReenrollmentBlocked else {
            return
        }
        isReenrollmentBlocked = true
        refreshError = error
        suspendAllActiveWork()
        onReenrollmentObserver?(error)
        onReenrollmentRequired?(error)
    }

    internal func isGenerationActive(_ generation: UInt64) -> Bool {
        !Task.isCancelled && refreshGeneration == generation && !isReenrollmentBlocked
    }
}
