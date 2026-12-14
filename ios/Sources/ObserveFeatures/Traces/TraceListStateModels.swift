// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lifecycle status for contextual trace facet discovery (`GET /v1/traces/facets`).
public enum TraceFacetLoadStatus: Sendable, Equatable {
    case idle
    case loading
    case loaded
    case unsupportedServer(message: String)
    case failed(ObserveError)

    public var isLoading: Bool {
        self == .loading
    }

    public var isUnsupportedServer: Bool {
        if case .unsupportedServer = self {
            return true
        }
        return false
    }

    public var error: ObserveError? {
        if case .failed(let error) = self {
            return error
        }
        return nil
    }

    public var unsupportedMessage: String? {
        if case .unsupportedServer(let message) = self {
            return message
        }
        return nil
    }
}

/// Observable state owned by ``TracesListStore`` for contextual trace facets (`GET /v1/traces/facets`).
///
/// Preserves ``lastResult`` across refreshes and failures while explicitly flagging ``isStale``
/// so the filter editor never silently mistakes a failed/loading state for an empty list.
public struct TraceFacetDiscoveryState: Sendable, Equatable {
    public var status: TraceFacetLoadStatus
    public var lastResult: TraceFacetsResult?
    public var isStale: Bool

    public init(
        status: TraceFacetLoadStatus = .idle,
        lastResult: TraceFacetsResult? = nil,
        isStale: Bool = false
    ) {
        self.status = status
        self.lastResult = lastResult
        self.isStale = isStale
    }

    /// `true` while performing the initial facet fetch with no prior snapshot.
    public var isInitialLoading: Bool {
        status == .loading && lastResult == nil
    }

    /// `true` while refreshing facets while retaining a prior snapshot marked stale.
    public var isRefreshing: Bool {
        status == .loading && lastResult != nil
    }

    /// `true` when displaying a previously fetched result that is currently being refreshed or
    /// whose refresh failed.
    public var isShowingStaleResults: Bool {
        lastResult != nil && isStale
    }

    /// Whether the server truncated discovered facet fields.
    public var isFieldsTruncated: Bool {
        lastResult?.fieldsTruncated ?? false
    }

    /// Search coverage metadata attached to ``lastResult``, if reported by the server.
    public var coverage: TraceQueryCoverage? {
        lastResult?.coverage
    }

    /// Search coverage metadata for the latest non-stale facet snapshot, if available.
    public var freshCoverage: TraceQueryCoverage? {
        isStale ? nil : lastResult?.coverage
    }

    /// `true` when ``lastResult`` represents partial recent-window coverage.
    public var isPartialCoverage: Bool {
        lastResult?.coverage?.isPartial == true
    }

    /// Total matching traces reported by the latest non-stale facet snapshot, if available.
    public var matchingTracesCount: Int64? {
        guard !isStale else {
            return nil
        }
        return lastResult?.matchingTraces
    }

    /// Count of matching traces with errors reported by the contextual `outcome` facet, if present.
    public var errorOutcomeCount: Int64? {
        guard let outcomeField = promotedField(.outcome) else {
            return nil
        }
        return outcomeField.values.first(where: { $0.value.lowercased() == "error" })?.count ?? 0
    }

    /// Looks up reported facet metadata for a promoted field from the latest available snapshot.
    public func promotedField(_ field: TracePromotedFacetField) -> TraceFacetField? {
        lastResult?.promotedField(field)
    }

    /// Discovered transaction tag facets from the latest available snapshot.
    public var tagFields: [TraceFacetField] {
        lastResult?.tagFields ?? []
    }
}

/// Pagination lifecycle state for appending subsequent pages of ``TraceSummary`` rows.
public enum TracePaginationState: Sendable, Equatable {
    case idle
    case loadingMore
    case failed(ObserveError)

    public var isLoadingMore: Bool {
        self == .loadingMore
    }

    public var error: ObserveError? {
        if case .failed(let error) = self {
            return error
        }
        return nil
    }
}

/// Validation state for the separate direct trace-ID lookup action.
public enum TraceDirectLookupValidation: Sendable, Equatable {
    case valid
    case invalid(message: String)

    public var errorMessage: String? {
        if case .invalid(let message) = self {
            return message
        }
        return nil
    }

    public var isInvalid: Bool {
        if case .invalid = self {
            return true
        }
        return false
    }
}
