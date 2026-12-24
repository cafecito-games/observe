// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension IssueDetailStore {
    internal func cancelTraceCorrelationTask(resetState: Bool) {
        traceLoadGeneration &+= 1
        activeTraceTask?.cancel()
        activeTraceTask = nil
        if resetState {
            traceCorrelation = .none
        }
    }

    internal func startTraceCorrelationIfNeeded(
        traceID: String?,
        preserveExistingForSameTrace: Bool
    ) -> Task<Void, Never>? {
        activeTraceTask?.cancel()
        activeTraceTask = nil
        traceLoadGeneration &+= 1
        let traceGeneration = traceLoadGeneration

        guard let traceID, let traceService else {
            traceCorrelation = .none
            return nil
        }

        let shouldPreserveExisting =
            preserveExistingForSameTrace
            && traceCorrelation.resolvedTraceID == traceID
        if !shouldPreserveExisting {
            traceCorrelation = .loading(traceID: traceID)
        }

        let task = Task { [weak self] in
            do {
                let bundle = try await traceService.fetchTrace(traceID: traceID)
                guard !Task.isCancelled else {
                    return
                }
                self?.applyResolvedTraceBundle(
                    bundle,
                    requestedTraceID: traceID,
                    traceGeneration: traceGeneration
                )
            } catch {
                self?.handleTraceLookupFailure(
                    error,
                    requestedTraceID: traceID,
                    traceGeneration: traceGeneration
                )
            }
        }

        activeTraceTask = task
        return task
    }

    private func applyResolvedTraceBundle(
        _ bundle: TraceBundle,
        requestedTraceID: String,
        traceGeneration: UInt64
    ) {
        guard traceGeneration == traceLoadGeneration, latestEventTraceID == requestedTraceID else {
            return
        }
        activeTraceTask = nil
        let summary = IssueDetailTraceSummary(traceID: requestedTraceID, bundle: bundle)
        if summary.isEmpty {
            traceCorrelation = .empty(traceID: requestedTraceID)
        } else {
            traceCorrelation = .resolved(summary)
        }
    }

    private func handleTraceLookupFailure(
        _ error: any Error,
        requestedTraceID: String,
        traceGeneration: UInt64
    ) {
        guard !Task.isCancelled, traceGeneration == traceLoadGeneration, latestEventTraceID == requestedTraceID else {
            return
        }
        activeTraceTask = nil
        let observeError = ServiceIssueStatusMutator.classifyError(error)
        switch observeError {
        case .cancelled:
            return
        case .notFound:
            traceCorrelation = .empty(traceID: requestedTraceID)
        default:
            traceCorrelation = .unavailable(traceID: requestedTraceID)
        }
    }
}
