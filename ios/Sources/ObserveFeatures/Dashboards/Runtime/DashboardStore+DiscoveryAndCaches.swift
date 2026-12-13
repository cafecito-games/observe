// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    private struct DiscoveryOutcome: Sendable {
        let project: String?
        let result: Result<[MetricNameInfo], ObserveError>
    }

    private struct CacheInvalidationScope {
        var metrics = false
        var logs = false
        var issues = false
        var alerts = false
        var traces = false
        var sessions = false
    }

    // MARK: - Metric Discovery Coalesced by Project

    internal func refreshMetricDiscoveryIfNeeded(
        for document: DashboardDocument,
        viewerState: DashboardViewerState,
        generation: UInt64
    ) async -> Bool {
        let requiredProjects = DashboardQueryPlanner.requiredMetricDiscoveryProjects(
            for: document,
            viewerState: viewerState
        )
        guard !requiredProjects.isEmpty else {
            metricDiscoveryError = nil
            return true
        }

        let outcomes = await fetchDiscoveryOutcomes(projects: requiredProjects, generation: generation)
        guard isGenerationActive(generation) else {
            return false
        }

        return applyDiscoveryOutcomes(outcomes)
    }

    private func fetchDiscoveryOutcomes(
        projects: [String?],
        generation: UInt64
    ) async -> [DiscoveryOutcome] {
        let services = self.services
        let limiter = self.unaryLimiter
        var collected: [DiscoveryOutcome] = []

        await withTaskGroup(of: DiscoveryOutcome.self) { group in
            var nextIndex = 0
            var activeTasks = 0

            func enqueueAvailable() {
                while activeTasks < DashboardStore.maxConcurrentUnaryRequests, nextIndex < projects.count {
                    let project = projects[nextIndex]
                    nextIndex += 1
                    activeTasks += 1
                    group.addTask {
                        await Self.fetchSingleDiscoveryProject(
                            project,
                            services: services,
                            limiter: limiter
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
                collected.append(outcome)
                if case .failure(let error) = outcome.result, error.requiresReenrollment {
                    group.cancelAll()
                    return
                }
                enqueueAvailable()
            }
        }
        return collected
    }

    private nonisolated static func fetchSingleDiscoveryProject(
        _ project: String?,
        services: ObserveServiceContainer,
        limiter: DashboardUnaryConcurrencyLimiter
    ) async -> DiscoveryOutcome {
        do {
            let names = try await limiter.withPermit {
                try await services.metrics.fetchMetricNames(project: project)
            }
            return DiscoveryOutcome(project: project, result: .success(names))
        } catch {
            return DiscoveryOutcome(project: project, result: .failure(classifyError(error)))
        }
    }

    private func applyDiscoveryOutcomes(_ outcomes: [DiscoveryOutcome]) -> Bool {
        var firstError: ObserveError?
        for outcome in outcomes {
            switch outcome.result {
            case .success(let names):
                if let project = outcome.project {
                    cachedDiscoveryByProject[project] = names
                } else {
                    cachedDiscoveryUnscoped = names
                }
            case .failure(let error):
                guard error != .cancelled else {
                    continue
                }
                if error.requiresReenrollment {
                    metricDiscoveryError = error
                    handleReenrollmentRequired(error)
                    return false
                }
                if firstError == nil {
                    firstError = error
                }
            }
        }

        metricDiscoveryError = firstError
        metricDiscovery = DashboardMetricDiscovery(
            metrics: cachedDiscoveryUnscoped ?? [],
            metricsByProject: cachedDiscoveryByProject
        )
        return true
    }

    // MARK: - Cache Invalidation

    internal func invalidateRelevantCaches(
        for document: DashboardDocument,
        viewerState: DashboardViewerState
    ) async {
        let scope = computeCacheInvalidationScope(for: document, viewerState: viewerState)
        if scope.metrics {
            await services.metrics.invalidateCache()
        }
        if scope.logs {
            await services.logs.invalidateCache()
        }
        if scope.issues {
            await services.issues.invalidateCache()
        }
        if scope.alerts {
            await services.alerts.invalidateCache()
        }
        if scope.traces {
            await services.traces.invalidateCache()
        }
        if scope.sessions {
            await services.sessions.invalidateCache()
        }
    }

    private func computeCacheInvalidationScope(
        for document: DashboardDocument,
        viewerState: DashboardViewerState
    ) -> CacheInvalidationScope {
        var scope = CacheInvalidationScope()
        let requiredDiscovery = DashboardQueryPlanner.requiredMetricDiscoveryProjects(
            for: document,
            viewerState: viewerState
        )
        scope.metrics = !requiredDiscovery.isEmpty
        if requiresAlertsEvidence {
            scope.alerts = true
        }

        if let currentPlan = plan {
            recordRequestKeys(currentPlan.requests, into: &scope)
            return scope
        }

        for section in document.sections where viewerState.isSectionExpanded(section) {
            for row in section.rows {
                for widget in row.widgets {
                    recordWidgetType(widget.kind.knownType, into: &scope)
                }
            }
        }
        return scope
    }

    private func recordRequestKeys(
        _ keys: [DashboardRequestKey],
        into scope: inout CacheInvalidationScope
    ) {
        for key in keys {
            switch key {
            case .metric, .metricDistribution, .metricBatch:
                scope.metrics = true
            case .log:
                scope.logs = true
            case .logStream:
                break
            case .issues:
                scope.issues = true
            case .alerts:
                scope.alerts = true
            case .transactions, .serviceGraph:
                scope.traces = true
            case .sessions:
                scope.sessions = true
            }
        }
    }

    private func recordWidgetType(
        _ widgetType: DashboardWidgetType?,
        into scope: inout CacheInvalidationScope
    ) {
        switch widgetType {
        case .stat, .meter, .timeseries, .quantileBand, .stackedArea, .bar, .pie, .heatmap, .calendarHeatmap,
            .statusGrid, .histogram, .boxPlot, .geoMap, .stateTimeline, .treemap, .scatter, .table:
            scope.metrics = true
        case .logVolume:
            scope.logs = true
        case .issueList:
            scope.issues = true
        case .alertStatus, .alertList:
            scope.alerts = true
        case .transactions, .serviceGraph:
            scope.traces = true
        case .sessionHealth:
            scope.sessions = true
        case .diagram, .funnel:
            scope.metrics = true
            scope.logs = true
        case .logStream, .note, .none:
            break
        }
    }

    internal func invalidateCache(for key: DashboardRequestKey) async {
        switch key {
        case .metric, .metricDistribution, .metricBatch:
            await services.metrics.invalidateCache()
        case .log:
            await services.logs.invalidateCache()
        case .logStream:
            break
        case .issues:
            await services.issues.invalidateCache()
        case .alerts:
            await services.alerts.invalidateCache()
        case .transactions, .serviceGraph:
            await services.traces.invalidateCache()
        case .sessions:
            await services.sessions.invalidateCache()
        }
    }

    // MARK: - Transport Dispatch & Error Classification

    internal nonisolated static func runUnaryWorkItem(
        _ item: UnaryWorkItem,
        services: ObserveServiceContainer,
        limiter: DashboardUnaryConcurrencyLimiter,
        alertHistoryLimit: Int?,
        sparklineEventLimit: Int
    ) async -> UnaryOutcome {
        switch item {
        case .planRequest(let key):
            do {
                let payload = try await limiter.withPermit {
                    try await fetchUnaryPayload(
                        for: key,
                        services: services,
                        alertHistoryLimit: alertHistoryLimit
                    )
                }
                return .planRequest(key, .success(payload))
            } catch {
                return .planRequest(key, .failure(classifyError(error)))
            }

        case .issueSparkline(let groupID):
            do {
                let detail = try await limiter.withPermit {
                    try await services.issues.fetchIssueDetail(
                        groupID: groupID,
                        eventLimit: sparklineEventLimit
                    )
                }
                return .issueSparkline(groupID: groupID, .success(detail))
            } catch {
                return .issueSparkline(groupID: groupID, .failure(classifyError(error)))
            }
        }
    }

    private nonisolated static func fetchUnaryPayload(
        for key: DashboardRequestKey,
        services: ObserveServiceContainer,
        alertHistoryLimit: Int?
    ) async throws -> DashboardRequestPayload {
        switch key {
        case .metric(let request):
            return .metric(try await services.metrics.fetchMetrics(request.metricQuery))
        case .metricDistribution(let request):
            return .metricDistribution(
                try await services.metrics.fetchMetricDistribution(request.distributionQuery)
            )
        case .metricBatch(let request):
            return .metricBatch(try await services.metrics.fetchBatchMetrics(request.batchMetricsRequest))
        case .log(let request):
            return .log(try await services.logs.fetchLogs(request.logQuery))
        case .logStream:
            throw ObserveError.transport(message: "Streaming request cannot be executed via unary dispatch.")
        case .issues(let request):
            return .issues(try await services.issues.fetchIssues(request.issueQuery))
        case .alerts:
            return .alerts(try await services.alerts.fetchAlerts(historyLimit: alertHistoryLimit))
        case .transactions(let request):
            return .transactions(try await services.traces.fetchTransactions(request.transactionQuery))
        case .serviceGraph(let request):
            return .serviceGraph(try await services.traces.fetchServiceGraph(request.serviceGraphQuery))
        case .sessions(let request):
            return .sessions(try await services.sessions.fetchSessions(request.sessionQuery))
        }
    }

    internal nonisolated static func classifyError(_ rawError: any Error) -> ObserveError {
        if let observeError = rawError as? ObserveError {
            return observeError
        }
        if rawError is CancellationError {
            return .cancelled
        }
        if let urlError = rawError as? URLError {
            if urlError.code == .cancelled {
                return .cancelled
            }
            return .unreachable(message: urlError.localizedDescription)
        }
        return .transport(message: rawError.localizedDescription)
    }

    internal func pruneInactiveIssueSparklines() {
        var activeGroupIDs: Set<String> = []
        for runtimeState in widgetStates.values {
            guard case .executable(let executionState) = runtimeState else {
                continue
            }
            if case .loaded(.issues(let issues, _)) = executionState.loadState {
                for issue in issues {
                    activeGroupIDs.insert(issue.groupID)
                }
            }
        }
        issueSparklines = issueSparklines.filter { activeGroupIDs.contains($0.key) }
    }

    internal func isUnsupportedSlicedDistribution(
        key: DashboardRequestKey,
        payload: DashboardRequestPayload?
    ) -> Bool {
        guard case .metricDistribution(let request) = key, request.step != nil else { return false }
        guard case .metricDistribution(let result) = payload else { return false }
        return result.stepSeconds == nil
    }
}
