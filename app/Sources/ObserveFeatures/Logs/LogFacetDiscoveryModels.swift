// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Lifecycle status for contextual facet discovery and wildcard pattern previews.
public enum LogFacetLoadStatus: Sendable, Equatable {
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

/// Observable state owned by ``LogTailStore`` for contextual field/value discovery (`GET /v1/logs/facets`).
///
/// Preserves ``lastResult`` across refreshes and failures while explicitly flagging ``isStale``
/// so views can display previous choices with a refreshing/stale warning and never present stale
/// counts as current evidence.
public struct LogFacetDiscoveryState: Sendable, Equatable {
    public var status: LogFacetLoadStatus
    public var lastResult: LogFacetsResult?
    public var isStale: Bool

    public init(
        status: LogFacetLoadStatus = .idle,
        lastResult: LogFacetsResult? = nil,
        isStale: Bool = false
    ) {
        self.status = status
        self.lastResult = lastResult
        self.isStale = isStale
    }

    /// `true` while performing the initial discovery with no prior successful snapshot.
    public var isInitialLoading: Bool {
        status == .loading && lastResult == nil
    }

    /// `true` while refreshing facets while retaining a prior snapshot visibly marked as stale.
    public var isRefreshing: Bool {
        status == .loading && lastResult != nil
    }

    /// `true` when displaying a previously fetched result that is currently being refreshed or
    /// whose refresh failed.
    public var isShowingStaleResults: Bool {
        lastResult != nil && isStale
    }

    /// Looks up reported facet metadata for `field` from the latest available result.
    public func facetField(for field: LogPredicateField) -> LogFacetField? {
        lastResult?.field(for: field)
    }
}

/// Observable state owned by ``LogTailStore`` for debounced server-backed wildcard previews in the
/// `matches` composer.
public struct LogWildcardPreviewState: Sendable, Equatable {
    public var field: LogPredicateField?
    public var pattern: String
    public var status: LogFacetLoadStatus
    public var matchedField: LogFacetField?
    public var totalMatchingLogs: Int64
    public var isStale: Bool
    public var validationError: LogPredicateValidationError?

    public init(
        field: LogPredicateField? = nil,
        pattern: String = "",
        status: LogFacetLoadStatus = .idle,
        matchedField: LogFacetField? = nil,
        totalMatchingLogs: Int64 = 0,
        isStale: Bool = false,
        validationError: LogPredicateValidationError? = nil
    ) {
        self.field = field
        self.pattern = pattern
        self.status = status
        self.matchedField = matchedField
        self.totalMatchingLogs = totalMatchingLogs
        self.isStale = isStale
        self.validationError = validationError
    }

    /// Concrete values matched by the wildcard pattern in the latest resolved preview.
    public var matchedValues: [LogFacetValue] {
        matchedField?.values ?? []
    }

    /// `true` when the server truncated concrete preview values for the active wildcard pattern.
    public var valuesTruncated: Bool {
        matchedField?.valuesTruncated ?? false
    }
}
