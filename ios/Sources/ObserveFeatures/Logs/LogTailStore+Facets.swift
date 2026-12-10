// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension LogTailStore {
    /// Loads contextual promoted and attribute facets for `filterOverride` (defaulting to the
    /// store's active ``filter``).
    ///
    /// Keeps the last successful facet snapshot visible during refreshes while explicitly flagging
    /// ``LogFacetDiscoveryState/isStale``; stale or cancelled responses from older generations are
    /// discarded even if they succeed.
    public func loadFacets(
        for filterOverride: LogFilterState? = nil,
        excludingField: LogPredicateField? = nil,
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil
    ) {
        facetGeneration &+= 1
        let generation = facetGeneration
        facetDiscoveryTask?.cancel()
        facetDiscoveryTask = nil

        let targetFilter = (filterOverride ?? filter).normalized()
        let query = targetFilter.toFacetQuery(
            fieldLimit: fieldLimit,
            valueLimit: valueLimit,
            excludingField: excludingField
        )
        lastRequestedFacetQuery = query

        facetDiscovery = LogFacetDiscoveryState(
            status: .loading,
            lastResult: facetDiscovery.lastResult,
            isStale: facetDiscovery.lastResult != nil
        )

        facetDiscoveryTask = Task { [weak self] in
            guard let self else {
                return
            }
            await self.performFacetDiscovery(query: query, generation: generation)
        }
    }

    /// Loads contextual facets only when `filterOverride` + `excludingField` differs from the
    /// active/resolved facet request (for example, entering Compose from Discover's Active Filters
    /// list or returning from Compose back to Discover).
    public func loadFacetsIfNeeded(
        for filterOverride: LogFilterState? = nil,
        excludingField: LogPredicateField? = nil,
        fieldLimit: Int? = nil,
        valueLimit: Int? = nil
    ) {
        let targetFilter = (filterOverride ?? filter).normalized()
        let query = targetFilter.toFacetQuery(
            fieldLimit: fieldLimit,
            valueLimit: valueLimit,
            excludingField: excludingField
        )
        let isSatisfied =
            lastRequestedFacetQuery == query
            && (facetDiscovery.status == .loading || facetDiscovery.status == .loaded)
        guard !isSatisfied else {
            return
        }
        loadFacets(
            for: targetFilter,
            excludingField: excludingField,
            fieldLimit: fieldLimit,
            valueLimit: valueLimit
        )
    }

    /// Schedules a debounced server-backed wildcard preview (`GET /v1/logs/facets`) for `pattern`
    /// on `field` combined with `baseFilter` (defaulting to the store's active ``filter``).
    ///
    /// Invalid patterns fail closed locally without hitting the network. Newer pattern edits cancel
    /// older in-flight debounce/request tasks and invalidate their generation so stale counts never
    /// overwrite newer evidence.
    public func scheduleWildcardPreview(
        for field: LogPredicateField,
        pattern: String,
        baseFilter: LogFilterState? = nil,
        valueLimit: Int? = nil
    ) {
        wildcardPreviewGeneration &+= 1
        let generation = wildcardPreviewGeneration
        wildcardPreviewTask?.cancel()
        wildcardPreviewTask = nil

        guard !pattern.isEmpty else {
            wildcardPreview = LogWildcardPreviewState(field: field, pattern: "")
            return
        }
        if let validationError = LogGlob.validatePattern(pattern, fieldLabel: field.displayKey) {
            wildcardPreview = LogWildcardPreviewState(
                field: field,
                pattern: pattern,
                validationError: validationError
            )
            return
        }

        markWildcardPreviewLoading(for: field, pattern: pattern)
        let effectiveBase = (baseFilter ?? filter).normalized()
        let query =
            effectiveBase
            .upsertingPredicate(.matches(field, pattern))
            .toFacetQuery(valueLimit: valueLimit)

        wildcardPreviewTask = Task { [weak self] in
            guard let self else {
                return
            }
            await self.performWildcardPreview(
                field: field,
                pattern: pattern,
                query: query,
                generation: generation
            )
        }
    }

    private func markWildcardPreviewLoading(for field: LogPredicateField, pattern: String) {
        let previousFieldMatches = wildcardPreview.field == field ? wildcardPreview.matchedField : nil
        let previousTotal = wildcardPreview.field == field ? wildcardPreview.totalMatchingLogs : 0
        wildcardPreview = LogWildcardPreviewState(
            field: field,
            pattern: pattern,
            status: .loading,
            matchedField: previousFieldMatches,
            totalMatchingLogs: previousTotal,
            isStale: previousFieldMatches != nil
        )
    }

    /// Cancels in-flight facet discovery and wildcard preview work and invalidates their generations.
    public func cancelFacetDiscovery() {
        facetGeneration &+= 1
        wildcardPreviewGeneration &+= 1
        facetDiscoveryTask?.cancel()
        facetDiscoveryTask = nil
        wildcardPreviewTask?.cancel()
        wildcardPreviewTask = nil
        lastRequestedFacetQuery = nil

        if facetDiscovery.status == .loading {
            facetDiscovery = LogFacetDiscoveryState(
                status: .idle,
                lastResult: facetDiscovery.lastResult,
                isStale: facetDiscovery.lastResult != nil
            )
        }
        wildcardPreview = LogWildcardPreviewState()
    }

    /// Cancels only the active wildcard preview task and resets preview state.
    public func cancelWildcardPreview() {
        wildcardPreviewGeneration &+= 1
        wildcardPreviewTask?.cancel()
        wildcardPreviewTask = nil
        wildcardPreview = LogWildcardPreviewState()
    }

    private func performFacetDiscovery(query: LogFacetQuery, generation: UInt64) async {
        do {
            let result = try await logService.fetchLogFacets(query)
            guard generation == facetGeneration, !Task.isCancelled else {
                return
            }
            facetDiscovery = LogFacetDiscoveryState(
                status: .loaded,
                lastResult: result,
                isStale: false
            )
        } catch {
            guard generation == facetGeneration, !Task.isCancelled else {
                return
            }
            let observeError = Self.classifyError(error)
            if observeError == .cancelled {
                return
            }
            if Self.isUnsupportedFacetsEndpointError(observeError) {
                facetDiscovery = LogFacetDiscoveryState(
                    status: .unsupportedServer(
                        message: Self.unsupportedFacetsMessage
                    ),
                    lastResult: nil,
                    isStale: false
                )
                return
            }
            facetDiscovery = LogFacetDiscoveryState(
                status: .failed(observeError),
                lastResult: facetDiscovery.lastResult,
                isStale: facetDiscovery.lastResult != nil
            )
            if observeError.requiresReenrollment {
                onReenrollmentRequired?(observeError)
            }
        }
    }

    private func performWildcardPreview(
        field: LogPredicateField,
        pattern: String,
        query: LogFacetQuery,
        generation: UInt64
    ) async {
        if facetPreviewDebounce > .zero {
            do {
                try await sleep(facetPreviewDebounce)
            } catch {
                return
            }
        }
        guard generation == wildcardPreviewGeneration, !Task.isCancelled else {
            return
        }

        do {
            let result = try await logService.fetchLogFacets(query)
            guard generation == wildcardPreviewGeneration, !Task.isCancelled else {
                return
            }
            applyWildcardPreviewResult(result, for: field, pattern: pattern)
        } catch {
            guard generation == wildcardPreviewGeneration, !Task.isCancelled else {
                return
            }
            handleWildcardPreviewError(error, for: field, pattern: pattern)
        }
    }

    private func applyWildcardPreviewResult(
        _ result: LogFacetsResult,
        for field: LogPredicateField,
        pattern: String
    ) {
        let matchedField =
            result.field(for: field)
            ?? LogFacetField(field: field, matchingLogs: 0, values: [], valuesTruncated: false)
        wildcardPreview = LogWildcardPreviewState(
            field: field,
            pattern: pattern,
            status: .loaded,
            matchedField: matchedField,
            totalMatchingLogs: result.matchingLogs,
            isStale: false
        )
    }

    private func handleWildcardPreviewError(
        _ error: any Error,
        for field: LogPredicateField,
        pattern: String
    ) {
        let observeError = Self.classifyError(error)
        if observeError == .cancelled {
            return
        }
        if Self.isUnsupportedFacetsEndpointError(observeError) {
            wildcardPreview = LogWildcardPreviewState(
                field: field,
                pattern: pattern,
                status: .unsupportedServer(message: Self.unsupportedFacetsMessage)
            )
            return
        }
        wildcardPreview = LogWildcardPreviewState(
            field: field,
            pattern: pattern,
            status: .failed(observeError),
            matchedField: wildcardPreview.matchedField,
            totalMatchingLogs: wildcardPreview.totalMatchingLogs,
            isStale: wildcardPreview.matchedField != nil
        )
        if observeError.requiresReenrollment {
            onReenrollmentRequired?(observeError)
        }
    }

    internal static let unsupportedFacetsMessage =
        "This Observe server does not support guided facet discovery (/v1/logs/facets). "
        + "You can still enter field values and wildcard patterns manually."

    internal static func isUnsupportedFacetsEndpointError(_ error: ObserveError) -> Bool {
        switch error {
        case .notFound:
            return true
        case .badRequest(let statusCode, _):
            return statusCode == 405
        case .serverError(let statusCode, _):
            return statusCode == 501
        default:
            return false
        }
    }
}
