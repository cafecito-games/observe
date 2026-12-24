// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension AlertDetailStore {
    internal func resumeIncompleteSections() async {
        guard let detail = ruleState.value else {
            await performFullLoad(invalidateCache: false)
            return
        }
        let targetRange = activeTimeRange
        let anchorDate = referenceDate
        let pendingSeries = series.isIdle || series.isLoading
        let pendingLogs = correlatedLogs.isIdle || correlatedLogs.isLoading
        let pendingIssue = correlatedIssue.isIdle || correlatedIssue.isLoading
        let pendingTrace = slowestTrace.isIdle || slowestTrace.isLoading

        if pendingSeries { seriesGeneration += 1 }
        if pendingLogs { logsGeneration += 1 }
        if pendingIssue { issueGeneration += 1 }
        if pendingTrace { traceGeneration += 1 }
        let generations = (seriesGeneration, logsGeneration, issueGeneration, traceGeneration)

        await withTaskGroup(of: Void.self) { group in
            if pendingSeries {
                group.addTask {
                    await self.runSeriesLoad(
                        detail: detail, timeRange: targetRange, anchorDate: anchorDate,
                        generation: generations.0, invalidateBaselineCache: false
                    )
                }
            }
            if pendingLogs {
                group.addTask {
                    await self.runLogsLoad(detail: detail, timeRange: targetRange, generation: generations.1)
                }
            }
            if pendingIssue {
                group.addTask {
                    await self.runIssueLoad(
                        detail: detail, timeRange: targetRange, anchorDate: anchorDate, generation: generations.2
                    )
                }
            }
            if pendingTrace {
                group.addTask {
                    await self.runTraceLoad(detail: detail, timeRange: targetRange, generation: generations.3)
                }
            }
        }
    }

    internal func runLogsLoad(
        detail: AlertRuleDetailSnapshot,
        timeRange: TimeRange,
        generation: Int
    ) async {
        guard !Task.isCancelled, generation == logsGeneration else {
            return
        }
        correlatedLogs = .loading

        let filterToErrors = detail.metadata.kind != .logRate
        let levels: [LogLevel] = filterToErrors ? [.error, .fatal] : []
        let scope = makeLogScope(for: detail, timeRange: timeRange)
        let query = LogQuery(
            timeRange: timeRange,
            levels: levels,
            service: detail.service,
            serverID: detail.serverID,
            environment: detail.environment,
            attributes: detail.extraFilterAttributes,
            limit: Self.defaultCorrelatedLogsLimit
        )

        do {
            let page = try await logService.fetchLogs(query)
            guard !Task.isCancelled, generation == logsGeneration else {
                return
            }
            correlatedLogs = .loaded(
                AlertCorrelatedLogs(
                    matchedCount: page.logs.count,
                    hasMore: page.hasMore,
                    scope: scope,
                    levelsFilteredToErrors: filterToErrors
                )
            )
        } catch {
            handleLogsFailure(error, generation: generation)
        }
    }

    internal func runIssueLoad(
        detail: AlertRuleDetailSnapshot,
        timeRange: TimeRange,
        anchorDate: Date,
        generation: Int
    ) async {
        correlatedIssue = .loading

        let params = timeRange.queryParameters(now: anchorDate)
        let windowBounds = params.from...params.to

        do {
            let issues = try await fetchIssuesCoveringWindow(
                serviceName: detail.service,
                windowStart: windowBounds.lowerBound
            )
            guard !Task.isCancelled, generation == issueGeneration else {
                return
            }
            let matchedIssue = AlertDetailCalculator.selectIssueFirstSeen(
                from: issues,
                in: windowBounds
            )
            correlatedIssue = .loaded(matchedIssue)
        } catch {
            handleIssueFailure(error, generation: generation)
        }
    }

    internal func runTraceLoad(
        detail: AlertRuleDetailSnapshot,
        timeRange: TimeRange,
        generation: Int
    ) async {
        slowestTrace = .loading

        do {
            let slowest = try await fetchSlowestTraceAcrossWindow(
                detail: detail,
                timeRange: timeRange
            )
            guard !Task.isCancelled, generation == traceGeneration else {
                return
            }
            slowestTrace = .loaded(slowest)
        } catch {
            handleTraceFailure(error, generation: generation)
        }
    }

    private func fetchIssuesCoveringWindow(
        serviceName: String?,
        windowStart: Date
    ) async throws -> [IssueGroup] {
        var collected: [IssueGroup] = []
        for limit in Self.correlatedIssuesLimitLadder {
            try Task.checkCancellation()
            let query = IssueQuery(service: serviceName, limit: limit)
            collected = try await issueService.fetchIssues(query)
            if collected.count < limit {
                break
            }
            // Because `firstSeen <= lastSeen` and results are ordered by `last_seen DESC`,
            // once the oldest fetched `lastSeen` falls before `windowStart`, no unread group
            // can have `firstSeen >= windowStart`.
            if let oldestLastSeen = collected.map(\.lastSeen).min(), oldestLastSeen < windowStart {
                break
            }
        }
        return collected
    }

    private func fetchSlowestTraceAcrossWindow(
        detail: AlertRuleDetailSnapshot,
        timeRange: TimeRange
    ) async throws -> AlertCorrelatedTrace? {
        let pageLimit = Self.defaultCorrelatedTransactionsLimit
        var minimumDurationMilliseconds: Double?
        var slowestOverall: AlertCorrelatedTrace?

        for _ in 0..<Self.maxTraceEscalationRounds {
            try Task.checkCancellation()
            let query = TransactionQuery(
                timeRange: timeRange,
                service: detail.service,
                serverID: detail.serverID,
                minimumDurationMilliseconds: minimumDurationMilliseconds,
                limit: pageLimit
            )
            let batch = try await traceService.fetchTransactions(query)
            if let batchSlowest = AlertDetailCalculator.selectSlowestTrace(from: batch) {
                let isSlower =
                    slowestOverall.map {
                        batchSlowest.durationMilliseconds > $0.durationMilliseconds
                    } ?? true
                if isSlower {
                    slowestOverall = batchSlowest
                }
            }
            guard batch.count >= pageLimit, let currentBest = slowestOverall else {
                break
            }
            let nextThreshold = currentBest.durationMilliseconds.nextUp
            guard nextThreshold.isFinite else {
                break
            }
            if let previousThreshold = minimumDurationMilliseconds, nextThreshold <= previousThreshold {
                break
            }
            minimumDurationMilliseconds = nextThreshold
        }
        return slowestOverall
    }

    internal func makeLogScope(for detail: AlertRuleDetailSnapshot, timeRange: TimeRange) -> LogScope {
        let filterToErrors = detail.metadata.kind != .logRate
        let levels: [LogLevel] = filterToErrors ? [.error, .fatal] : []
        var attributes = detail.extraFilterAttributes
        if let serverID = detail.serverID, attributes["server_id"] == nil {
            attributes["server_id"] = serverID
        }
        return LogScope(
            timeRange: timeRange,
            levels: levels,
            service: detail.service,
            environment: detail.environment,
            attributes: attributes
        )
    }

    internal func handleRuleFailure(_ rawError: any Error, generation: Int) {
        guard let observeError = classifyNonCancelledError(rawError), generation == ruleGeneration else {
            return
        }
        ruleState = .failed(observeError)
        if observeError.requiresReenrollment {
            triggerReenrollment(for: observeError)
        }
    }

    internal func handleSeriesFailure(_ rawError: any Error, generation: Int) {
        guard let observeError = classifyNonCancelledError(rawError), generation == seriesGeneration else {
            return
        }
        series = .failed(observeError)
        if observeError.requiresReenrollment {
            triggerReenrollment(for: observeError)
        }
    }

    internal func handleLogsFailure(_ rawError: any Error, generation: Int) {
        guard let observeError = classifyNonCancelledError(rawError), generation == logsGeneration else {
            return
        }
        correlatedLogs = .failed(observeError)
        if observeError.requiresReenrollment {
            triggerReenrollment(for: observeError)
        }
    }

    internal func handleIssueFailure(_ rawError: any Error, generation: Int) {
        guard let observeError = classifyNonCancelledError(rawError), generation == issueGeneration else {
            return
        }
        correlatedIssue = .failed(observeError)
        if observeError.requiresReenrollment {
            triggerReenrollment(for: observeError)
        }
    }

    internal func handleTraceFailure(_ rawError: any Error, generation: Int) {
        guard let observeError = classifyNonCancelledError(rawError), generation == traceGeneration else {
            return
        }
        slowestTrace = .failed(observeError)
        if observeError.requiresReenrollment {
            triggerReenrollment(for: observeError)
        }
    }

    private func classifyNonCancelledError(_ rawError: any Error) -> ObserveError? {
        if Task.isCancelled || rawError is CancellationError {
            return nil
        }
        let observeError: ObserveError
        if let typed = rawError as? ObserveError {
            observeError = typed
        } else {
            observeError = .transport(message: rawError.localizedDescription)
        }
        if observeError == .cancelled {
            return nil
        }
        return observeError
    }
}
