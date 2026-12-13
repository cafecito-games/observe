// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension DashboardStore {
    private struct DiagramWidgetScanSummary {
        var isRefreshingAny = false
        var latestSucceededAt: Date?
        var authFailure: ObserveError?
        var allLoading = true
        var allAuthFailed = true

        mutating func record(_ reading: DashboardDiagramBindingReading, isRefreshing: Bool) {
            if isRefreshing { isRefreshingAny = true }
            switch reading.status {
            case .loading:
                allAuthFailed = false
            case .value(_, _, _, _, let succeededAt):
                allLoading = false
                allAuthFailed = false
                if let succeededAt {
                    latestSucceededAt = max(latestSucceededAt ?? succeededAt, succeededAt)
                }
            case .missing, .ambiguous:
                allLoading = false
                allAuthFailed = false
            case .failed(let error):
                allLoading = false
                if error.requiresReenrollment {
                    authFailure = authFailure ?? error
                } else {
                    allAuthFailed = false
                }
            }
        }
    }

    internal func pruneMismatchedDiagramBindingCaches(for newPlan: DashboardQueryPlan) {
        var validSignatures: [DiagramBindingCacheKey: DiagramBindingSemanticSignature] = [:]
        for widgetPlan in newPlan.allWidgets {
            guard case .executable(let execution) = widgetPlan.state, !execution.diagramBindings.isEmpty else {
                continue
            }
            for binding in execution.diagramBindings {
                let key = DiagramBindingCacheKey(position: widgetPlan.position, bindingIndex: binding.bindingIndex)
                validSignatures[key] = makeDiagramBindingSignature(binding, in: newPlan)
            }
        }
        lastGoodDiagramBindings = lastGoodDiagramBindings.filter { validSignatures[$0.key] == $0.value.signature }
    }

    internal func computeDiagramWidgetState(
        widgetPlan: DashboardWidgetPlan,
        execution: DashboardWidgetExecution,
        in currentPlan: DashboardQueryPlan
    ) -> DashboardWidgetExecutionState {
        var readings: [DashboardDiagramBindingReading] = []
        readings.reserveCapacity(execution.diagramBindings.count)
        var summary = DiagramWidgetScanSummary()

        for binding in execution.diagramBindings {
            let entry = requestStates[binding.primaryRequest]
            let reading = projectDiagramBinding(
                binding,
                position: widgetPlan.position,
                entry: entry,
                in: currentPlan
            )
            readings.append(reading)
            summary.record(reading, isRefreshing: entry?.isRefreshing == true)
        }

        if summary.allAuthFailed, let authFailure = summary.authFailure {
            return DashboardWidgetExecutionState(
                loadState: .failed(authFailure),
                isRefreshing: summary.isRefreshingAny,
                primaryRequest: execution.primaryRequest
            )
        }
        if summary.allLoading {
            return DashboardWidgetExecutionState(
                loadState: .loading,
                isRefreshing: summary.isRefreshingAny,
                primaryRequest: execution.primaryRequest,
                lastSucceededAt: summary.latestSucceededAt
            )
        }
        return DashboardWidgetExecutionState(
            loadState: .loaded(.diagram(DashboardDiagramData(readings: readings))),
            isRefreshing: summary.isRefreshingAny,
            primaryRequest: execution.primaryRequest,
            lastSucceededAt: summary.latestSucceededAt
        )
    }

    private struct DiagramBindingCacheContext {
        let cacheKey: DiagramBindingCacheKey
        let signature: DiagramBindingSemanticSignature
        let lastGood: LastGoodDiagramBindingRecord?
    }

    private func projectDiagramBinding(
        _ binding: DashboardDiagramBindingExecution,
        position: DashboardWidgetPosition,
        entry: DashboardRequestEntryState?,
        in currentPlan: DashboardQueryPlan
    ) -> DashboardDiagramBindingReading {
        let cacheKey = DiagramBindingCacheKey(position: position, bindingIndex: binding.bindingIndex)
        let signature = makeDiagramBindingSignature(binding, in: currentPlan)
        let cacheContext = DiagramBindingCacheContext(
            cacheKey: cacheKey,
            signature: signature,
            lastGood: matchingDiagramLastGood(for: cacheKey, signature: signature)
        )

        guard let entry else {
            return makeBindingReading(binding, status: .loading)
        }
        if let error = entry.effectiveError {
            return projectFailedDiagramBinding(
                binding,
                error: error,
                isRefreshing: entry.isRefreshing,
                cache: cacheContext
            )
        }
        if let payload = entry.payload {
            return projectLoadedDiagramBinding(
                binding,
                payload: payload,
                entry: entry,
                cache: cacheContext
            )
        }
        return cacheContext.lastGood?.reading ?? makeBindingReading(binding, status: .loading)
    }

    private func matchingDiagramLastGood(
        for cacheKey: DiagramBindingCacheKey,
        signature: DiagramBindingSemanticSignature
    ) -> LastGoodDiagramBindingRecord? {
        if let cached = lastGoodDiagramBindings[cacheKey], cached.signature == signature {
            return cached
        }
        lastGoodDiagramBindings.removeValue(forKey: cacheKey)
        return nil
    }

    private func projectFailedDiagramBinding(
        _ binding: DashboardDiagramBindingExecution,
        error: ObserveError,
        isRefreshing: Bool,
        cache: DiagramBindingCacheContext
    ) -> DashboardDiagramBindingReading {
        if error.requiresReenrollment {
            lastGoodDiagramBindings.removeValue(forKey: cache.cacheKey)
            return makeBindingReading(binding, status: .failed(error), refreshError: error)
        }
        if let lastGood = cache.lastGood {
            return markReadingStale(lastGood.reading, error: error)
        }
        if isRefreshing {
            return makeBindingReading(binding, status: .loading)
        }
        return makeBindingReading(binding, status: .failed(error), refreshError: error)
    }

    private func projectLoadedDiagramBinding(
        _ binding: DashboardDiagramBindingExecution,
        payload: DashboardRequestPayload,
        entry: DashboardRequestEntryState,
        cache: DiagramBindingCacheContext
    ) -> DashboardDiagramBindingReading {
        let succeededAt = entry.lastSucceededAt ?? cache.lastGood?.lastSucceededAt ?? clock()
        let freshStatus = projectDiagramBindingPayload(payload, binding: binding, succeededAt: succeededAt)
        let reading = makeBindingReading(binding, status: freshStatus)
        if !entry.isRefreshing, shouldCacheDiagramStatus(freshStatus) {
            lastGoodDiagramBindings[cache.cacheKey] = LastGoodDiagramBindingRecord(
                signature: cache.signature,
                reading: reading,
                lastSucceededAt: succeededAt
            )
        }
        return reading
    }

    private func shouldCacheDiagramStatus(_ status: DashboardDiagramBindingStatus) -> Bool {
        switch status {
        case .value, .missing:
            return true
        case .loading, .ambiguous, .failed:
            return false
        }
    }
}
