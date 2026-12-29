// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("LogTailStore Guided Filters, Facets, and Atomic Apply")
@MainActor
struct LogTailStoreGuidedFiltersTests {
    nonisolated private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    fileprivate static func makeFacets(
        matchingLogs: Int64,
        serviceValues: [LogFacetValue],
        fieldsTruncated: Bool = false,
        valuesTruncated: Bool = false
    ) -> LogFacetsResult {
        LogFacetsResult(
            from: fixedNow.addingTimeInterval(-900),
            to: fixedNow,
            matchingLogs: matchingLogs,
            fields: [
                LogFacetField(
                    field: .promoted(.service),
                    matchingLogs: matchingLogs,
                    values: serviceValues,
                    valuesTruncated: valuesTruncated
                ),
                LogFacetField(
                    field: .attribute("region"),
                    matchingLogs: matchingLogs,
                    values: [LogFacetValue(value: "eu-west", count: matchingLogs)],
                    valuesTruncated: false
                ),
            ],
            fieldsTruncated: fieldsTruncated
        )
    }

    @Test(
        "Atomic applyFilterDraft changing multiple predicates executes exactly one history reload and one tail restart")
    func atomicApplyDraftExecutesSingleReloadAndTailRestart() async {
        let fakeLogs = FakeLogService(
            response: .success(LogPage(logs: [], nextCursor: nil, hasMore: false))
        )
        let firstTail = fakeLogs.enqueueTailChannel()
        let secondTail = fakeLogs.enqueueTailChannel()

        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(timeRange: .last15Minutes),
            now: { Self.fixedNow }
        )
        defer { store.stop() }

        store.start()
        await firstTail.waitUntilConnected()
        #expect(fakeLogs.fetchLogsCallCount == 1)
        #expect(fakeLogs.tailLogsCallCount == 1)

        var draft = store.filter
        draft.queryText = "timeout"
        draft.selectedLevels = [.error, .warn]
        draft.upsertPredicate(.matches(.promoted(.service), "uzir-*"))
        draft.upsertPredicate(.isNot(.promoted(.environment), "staging"))
        draft.upsertPredicate(.exists(.attribute("region")))
        draft.timeRange = .last1Hour

        store.applyFilterDraft(draft)
        await secondTail.waitUntilConnected()

        #expect(firstTail.isTerminated)
        #expect(fakeLogs.fetchLogsCallCount == 2)
        #expect(fakeLogs.tailLogsCallCount == 2)

        let historyQuery = fakeLogs.recordedLogQueries.last
        let tailQuery = fakeLogs.recordedTailQueries.last
        #expect(historyQuery?.search == "timeout")
        #expect(tailQuery?.search == "timeout")
        #expect(historyQuery?.levels == [.warn, .error])
        #expect(tailQuery?.levels == [.warn, .error])
        #expect(historyQuery?.predicates == tailQuery?.predicates)
        #expect(historyQuery?.predicates.count == 3)
        #expect(
            historyQuery?.timeRange?.queryParameters().duration == TimeRange.last1Hour.queryParameters().duration
        )
        #expect(tailQuery?.timeRange == .last1Hour)
    }

    @Test("Stale facet discovery responses from an older generation are discarded even when they succeed")
    func staleFacetResponsesNeverOverwriteNewerEvidence() async {
        let firstGate = FakeSuspensionGate()
        let secondGate = FakeSuspensionGate()
        let staleFacets = Self.makeFacets(
            matchingLogs: 99,
            serviceValues: [LogFacetValue(value: "stale-service", count: 99)]
        )
        let freshFacets = Self.makeFacets(
            matchingLogs: 3,
            serviceValues: [LogFacetValue(value: "fresh-service", count: 3)]
        )

        let fakeLogs = FakeLogService()
        fakeLogs.setFacetsHandler { query in
            if query.logQuery.search == "stale" {
                try await firstGate.wait()
                return staleFacets
            }
            try await secondGate.wait()
            return freshFacets
        }

        let store = LogTailStore(logService: fakeLogs, now: { Self.fixedNow })
        defer { store.stop() }

        store.loadFacets(for: LogFilterState(queryText: "stale"))
        await firstGate.waitUntilArrivals(atLeast: 1)

        store.loadFacets(for: LogFilterState(queryText: "fresh"))
        await secondGate.waitUntilArrivals(atLeast: 1)

        secondGate.releaseNext()
        await LogTailTestSupport.waitUntil {
            store.facetDiscovery.status == .loaded
                && store.facetDiscovery.lastResult?.matchingLogs == 3
        }

        firstGate.releaseNext()
        try? await Task.sleep(for: .milliseconds(30))

        #expect(store.facetDiscovery.status == .loaded)
        #expect(store.facetDiscovery.isStale == false)
        #expect(store.facetDiscovery.lastResult == freshFacets)
    }

    @Test("Facet failure keeps last-good counts visibly stale and triggers re-enrol callback on 401")
    func facetRefreshFailureMarksLastGoodStaleAndPropagatesAuth() async {
        let initialFacets = Self.makeFacets(
            matchingLogs: 12,
            serviceValues: [LogFacetValue(value: "uzir-api", count: 12)],
            fieldsTruncated: true,
            valuesTruncated: true
        )
        let fakeLogs = FakeLogService()
        fakeLogs.enqueueFacetsResponse(.success(initialFacets))
        fakeLogs.enqueueFacetsResponse(.failure(.unauthorized(statusCode: 401, message: "revoked")))

        var reenrollmentErrors: [ObserveError] = []
        let store = LogTailStore(
            logService: fakeLogs,
            now: { Self.fixedNow },
            onReenrollmentRequired: { error in
                reenrollmentErrors.append(error)
            }
        )
        defer { store.stop() }

        store.loadFacets()
        await LogTailTestSupport.waitUntil { store.facetDiscovery.status == .loaded }
        #expect(store.facetDiscovery.lastResult?.fieldsTruncated == true)
        #expect(store.facetDiscovery.lastResult?.promotedFields.first?.valuesTruncated == true)
        #expect(store.facetDiscovery.isShowingStaleResults == false)

        store.loadFacets()
        await LogTailTestSupport.waitUntil {
            if case .failed = store.facetDiscovery.status { return true }
            return false
        }

        #expect(store.facetDiscovery.lastResult == initialFacets)
        #expect(store.facetDiscovery.isShowingStaleResults == true)
        #expect(reenrollmentErrors == [.unauthorized(statusCode: 401, message: "revoked")])
    }

    @Test("HTTP 404, 405, or 501 from /v1/logs/facets surfaces explicit unsupported-server discovery state")
    func unsupportedFacetsEndpointSurfacesExplicitState() async {
        for error in [
            ObserveError.notFound(message: "not found"),
            ObserveError.badRequest(statusCode: 405, message: "method not allowed"),
            ObserveError.serverError(statusCode: 501, message: "not implemented"),
        ] {
            let fakeLogs = FakeLogService(facetsResponse: .failure(error))
            let store = LogTailStore(logService: fakeLogs, now: { Self.fixedNow })
            defer { store.stop() }

            store.loadFacets()
            await LogTailTestSupport.waitUntil { store.facetDiscovery.status.isUnsupportedServer }
            #expect(store.facetDiscovery.lastResult == nil)
            #expect(store.facetDiscovery.status.unsupportedMessage != nil)
        }
    }

    @Test("Editing an active predicate from Discover reloads facets excluding that field and restores on return")
    func editingActiveFieldFromDiscoverReloadsUnconstrainedFacets() async {
        let constrainedFacets = Self.makeFacets(
            matchingLogs: 1,
            serviceValues: [LogFacetValue(value: "api", count: 1)]
        )
        let unconstrainedFacets = Self.makeFacets(
            matchingLogs: 3,
            serviceValues: [
                LogFacetValue(value: "api", count: 1),
                LogFacetValue(value: "worker", count: 2),
            ]
        )

        let fakeLogs = FakeLogService()
        fakeLogs.setFacetsHandler { query in
            query.logQuery.service == "api" ? constrainedFacets : unconstrainedFacets
        }

        let store = LogTailStore(
            logService: fakeLogs,
            initialFilter: LogFilterState(
                timeRange: .last15Minutes,
                predicates: [
                    .equals(.promoted(.service), "api"),
                    .equals(.promoted(.environment), "production"),
                ]
            ),
            now: { Self.fixedNow }
        )
        defer { store.stop() }

        // Discover loads with full active filter.
        store.loadFacetsIfNeeded(for: store.filter, excludingField: nil)
        await LogTailTestSupport.waitUntil { store.facetDiscovery.status == .loaded }
        #expect(fakeLogs.fetchLogFacetsCallCount == 1)
        #expect(store.facetDiscovery.facetField(for: .promoted(.service))?.values.map(\.value) == ["api"])

        // Re-requesting same Discover query is a no-op.
        store.loadFacetsIfNeeded(for: store.filter, excludingField: nil)
        #expect(fakeLogs.fetchLogFacetsCallCount == 1)

        // Opening Compose for active 'service' excludes 'service' so alternatives appear while keeping 'environment'.
        store.loadFacetsIfNeeded(for: store.filter, excludingField: .promoted(.service))
        await LogTailTestSupport.waitUntil {
            store.facetDiscovery.status == .loaded
                && store.facetDiscovery.facetField(for: .promoted(.service))?.values.count == 2
        }
        #expect(fakeLogs.fetchLogFacetsCallCount == 2)
        #expect(fakeLogs.recordedFacetQueries.last?.logQuery.service == nil)
        #expect(fakeLogs.recordedFacetQueries.last?.logQuery.environment == "production")

        // Navigating back to Discover reloads with the full active filter again.
        store.loadFacetsIfNeeded(for: store.filter, excludingField: nil)
        await LogTailTestSupport.waitUntil {
            store.facetDiscovery.status == .loaded
                && store.facetDiscovery.facetField(for: .promoted(.service))?.values.count == 1
        }
        #expect(fakeLogs.fetchLogFacetsCallCount == 3)
    }
}

@Suite("LogTailStore Wildcard Preview and Builder Validation")
@MainActor
struct LogFilterWildcardAndValidationTests {
    nonisolated private static let fixedNow = Date(timeIntervalSince1970: 1_765_207_514)

    @Test("Wildcard preview debounces rapid edits, skips invalid patterns, and cancels cleanly")
    func wildcardPreviewDebounceValidationAndCancellation() async {
        let previewResult = LogTailStoreGuidedFiltersTests.makeFacets(
            matchingLogs: 7,
            serviceValues: [
                LogFacetValue(value: "uzir-api", count: 4),
                LogFacetValue(value: "uzir-world", count: 3),
            ]
        )
        let fakeLogs = FakeLogService(facetsResponse: .success(previewResult))

        let store = LogTailStore(
            logService: fakeLogs,
            facetPreviewDebounce: .milliseconds(40),
            now: { Self.fixedNow }
        )
        defer { store.stop() }

        store.scheduleWildcardPreview(for: .promoted(.service), pattern: #"uzir-\"#)
        #expect(store.wildcardPreview.validationError != nil)
        #expect(fakeLogs.fetchLogFacetsCallCount == 0)

        store.scheduleWildcardPreview(for: .promoted(.service), pattern: "u*")
        store.scheduleWildcardPreview(for: .promoted(.service), pattern: "uz*")
        store.scheduleWildcardPreview(for: .promoted(.service), pattern: "uzir-*")

        await LogTailTestSupport.waitUntil { store.wildcardPreview.status == .loaded }
        #expect(fakeLogs.fetchLogFacetsCallCount == 1)
        #expect(
            fakeLogs.recordedFacetQueries.last?.logQuery.predicates
                == [.matches(.promoted(.service), "uzir-*")]
        )
        #expect(store.wildcardPreview.matchedValues.map(\.value) == ["uzir-api", "uzir-world"])
        #expect(store.wildcardPreview.totalMatchingLogs == 7)

        store.cancelFacetDiscovery()
        #expect(store.wildcardPreview.status == .idle)
        #expect(store.wildcardPreview.matchedField == nil)
    }

    @Test("Builder validation enforces required values, glob escapes, and custom key rules")
    func builderValidationValuesAndKeys() {
        #expect(
            LogFilterBuilderValidation.validateDraft(
                field: .promoted(.service),
                operator: .equals,
                value: "",
                activePredicates: [],
                isEditingExistingField: false
            ) != nil
        )
        #expect(
            LogFilterBuilderValidation.validateDraft(
                field: .promoted(.service),
                operator: .exists,
                value: "",
                activePredicates: [],
                isEditingExistingField: false
            ) == nil
        )
        #expect(
            LogFilterBuilderValidation.validateDraft(
                field: .promoted(.service),
                operator: .matches,
                value: #"uzir-\"#,
                activePredicates: [],
                isEditingExistingField: false
            ) == .trailingEscape(field: "service")
        )
        #expect(
            LogFilterBuilderValidation.validateDraft(
                field: .promoted(.service),
                operator: .equals,
                value: #"uzir-\"#,
                activePredicates: [],
                isEditingExistingField: false
            ) == nil
        )
        #expect(LogFilterBuilderValidation.validateCustomAttributeKey("bad=key") == .attributeKeyContainsEquals)
        #expect(LogFilterBuilderValidation.validateCustomAttributeKey(" region ") == .attributeKeyWhitespace)
    }

    @Test("Builder validation caps new predicates at server maximum while allowing edits to existing fields")
    func builderValidationMaxPredicateCount() {
        let maxedPredicates = (0..<LogGlob.maxPredicateCount).map { index in
            LogPredicate.equals(.attribute("k\(index)"), "v")
        }
        #expect(
            LogFilterBuilderValidation.validateDraft(
                field: .attribute("overflow"),
                operator: .equals,
                value: "v",
                activePredicates: maxedPredicates,
                isEditingExistingField: false
            ) == .tooManyPredicates(maxCount: LogGlob.maxPredicateCount)
        )
        #expect(
            LogFilterBuilderValidation.validateDraft(
                field: .attribute("k0"),
                operator: .equals,
                value: "updated",
                activePredicates: maxedPredicates,
                isEditingExistingField: true
            ) == nil
        )
    }
}
