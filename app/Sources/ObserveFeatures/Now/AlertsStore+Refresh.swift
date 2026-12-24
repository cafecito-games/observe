// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension AlertsStore {
    internal func performRefresh(
        invalidateCache: Bool,
        showFullScreenLoadingIfNotLoaded: Bool
    ) async {
        refreshGeneration += 1
        let generation = refreshGeneration

        isRefreshing = true
        if showFullScreenLoadingIfNotLoaded && !state.isLoaded {
            state = .loading
        }

        defer {
            if generation == refreshGeneration {
                isRefreshing = false
            }
        }

        if invalidateCache {
            await alertService.invalidateCache()
            await metricService.invalidateCache()
        }

        guard !Task.isCancelled, generation == refreshGeneration else {
            return
        }

        let snapshot: AlertsSnapshot
        do {
            snapshot = try await alertService.fetchAlerts(historyLimit: historyLimit)
        } catch {
            handleAlertFetchFailure(error, generation: generation)
            return
        }

        guard !Task.isCancelled, generation == refreshGeneration else {
            return
        }

        let refreshedAt = clock()
        state = .loaded(snapshot)
        refreshError = nil
        lastRefreshedAt = refreshedAt

        await loadSparklines(for: snapshot, now: refreshedAt, generation: generation)
    }

    private func handleAlertFetchFailure(_ rawError: any Error, generation: Int) {
        if Task.isCancelled || rawError is CancellationError {
            return
        }
        guard generation == refreshGeneration else {
            return
        }

        let observeError = classifyError(rawError)
        if observeError == .cancelled {
            return
        }

        if observeError.requiresReenrollment {
            applyReenrollmentFailure(observeError)
            return
        }

        if state.isLoaded {
            refreshError = observeError
        } else {
            state = .failed(observeError)
        }
    }

    private func loadSparklines(
        for snapshot: AlertsSnapshot,
        now: Date,
        generation: Int
    ) async {
        let targets = sparklineTargets(for: snapshot, now: now)
        let activeRuleIDs = Set(targets.map(\.stateID))
        sparklines = sparklines.filter { activeRuleIDs.contains($0.key) }

        guard !targets.isEmpty else {
            return
        }

        for target in targets where sparklines[target.stateID]?.isLoaded != true {
            sparklines[target.stateID] = .loading
        }

        let outcomes = await fetchSparklineOutcomes(targets: targets)
        guard !Task.isCancelled, generation == refreshGeneration else {
            return
        }

        applySparklineOutcomes(outcomes)
    }

    private func fetchSparklineOutcomes(targets: [SparklineTarget]) async -> [SparklineFetchOutcome] {
        let service = metricService
        return await withTaskGroup(of: SparklineFetchOutcome.self) { group in
            for target in targets {
                group.addTask {
                    do {
                        let queryResult = try await service.fetchMetrics(target.query)
                        return SparklineFetchOutcome(stateID: target.stateID, result: .success(queryResult.series))
                    } catch {
                        return SparklineFetchOutcome(stateID: target.stateID, result: .failure(error))
                    }
                }
            }

            var collected: [SparklineFetchOutcome] = []
            for await outcome in group {
                collected.append(outcome)
            }
            return collected
        }
    }

    private func applySparklineOutcomes(_ outcomes: [SparklineFetchOutcome]) {
        for outcome in outcomes {
            switch outcome.result {
            case .success(let series):
                sparklines[outcome.stateID] = .loaded(series)
            case .failure(let rawError):
                let shouldAbort = handleSparklineFailure(rawError, stateID: outcome.stateID)
                if shouldAbort {
                    return
                }
            }
        }
    }

    private func handleSparklineFailure(_ rawError: any Error, stateID: String) -> Bool {
        if rawError is CancellationError {
            return false
        }
        let observeError = classifyError(rawError)
        if observeError == .cancelled {
            return false
        }
        if observeError.requiresReenrollment {
            applyReenrollmentFailure(observeError)
            return true
        }
        if sparklines[stateID]?.isLoaded != true {
            sparklines[stateID] = .failed(observeError)
        }
        return false
    }

    private func applyReenrollmentFailure(_ error: ObserveError) {
        isReenrollmentBlocked = true
        stopPolling()
        state = .failed(error)
        refreshError = error
        onReenrollmentRequired?(error)
    }

    private func sparklineTargets(
        for snapshot: AlertsSnapshot,
        now: Date
    ) -> [SparklineTarget] {
        var targets: [SparklineTarget] = []
        for alertState in snapshot.states {
            // Strictly fetch metric sparklines ONLY for firing and pending rules, never healthy rules.
            guard alertState.status == .firing || alertState.status == .pending else {
                continue
            }
            let metadata = AlertRuleSummaryParser.parse(state: alertState)
            let window = NowSnapshotPresentation.alertWindow(
                for: alertState,
                metadata: metadata,
                now: now
            )
            guard let query = metadata.makeSparklineQuery(timeRange: window) else {
                continue
            }
            targets.append(SparklineTarget(stateID: alertState.id, query: query))
        }
        return targets
    }

    private func classifyError(_ error: any Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        if error is CancellationError {
            return .cancelled
        }
        return .transport(message: error.localizedDescription)
    }
}

private struct SparklineTarget: Sendable {
    let stateID: String
    let query: MetricQuery
}

private struct SparklineFetchOutcome: Sendable {
    let stateID: String
    let result: Result<[MetricSeries], any Error>
}
