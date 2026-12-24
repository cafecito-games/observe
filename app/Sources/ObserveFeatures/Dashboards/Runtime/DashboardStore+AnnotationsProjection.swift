// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Independent load state for one event annotation source attached to a `timeseries` widget.
public enum DashboardAnnotationSourceState: Sendable, Equatable {
    case loading
    case loaded(LogPage)
    case failed(ObserveError)
}

/// Projected runtime state for one event annotation source on a `timeseries` widget.
public struct DashboardAnnotationRuntimeResult: Sendable, Equatable {
    public let execution: DashboardAnnotationExecution
    public let state: DashboardAnnotationSourceState
    public let isRefreshing: Bool
    public let lastSucceededAt: Date?

    public init(
        execution: DashboardAnnotationExecution,
        state: DashboardAnnotationSourceState,
        isRefreshing: Bool = false,
        lastSucceededAt: Date? = nil
    ) {
        self.execution = execution
        self.state = state
        self.isRefreshing = isRefreshing
        self.lastSucceededAt = lastSucceededAt
    }
}

extension DashboardStore {
    internal func projectAnnotationResults(
        for execution: DashboardWidgetExecution
    ) -> [DashboardAnnotationRuntimeResult] {
        guard !execution.annotations.isEmpty else {
            return []
        }
        return execution.annotations.map { annotation in
            let entry = requestStates[.log(annotation.request)]
            let state: DashboardAnnotationSourceState
            if let error = entry?.effectiveError {
                state = .failed(error)
            } else if let page = entry?.payload?.logPage {
                state = .loaded(page)
            } else if entry?.payload != nil {
                state = .failed(
                    .mappingFailed(
                        type: "LogPage",
                        field: "annotations",
                        reason: "Unexpected payload type for annotation log query."
                    )
                )
            } else {
                state = .loading
            }
            return DashboardAnnotationRuntimeResult(
                execution: annotation,
                state: state,
                isRefreshing: entry?.isRefreshing ?? false,
                lastSucceededAt: entry?.lastSucceededAt
            )
        }
    }
}
