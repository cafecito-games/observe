// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

#if DEBUG
    private enum LogFilterPreviewFixtures {
        static let previewURL = URL(string: "https://observe.example.com")!
        static let now = Date(timeIntervalSince1970: 1_765_207_514)

        static let populatedFacets = LogFacetsResult(
            from: now.addingTimeInterval(-900),
            to: now,
            matchingLogs: 124,
            fields: [
                LogFacetField(
                    field: .promoted(.service),
                    matchingLogs: 124,
                    values: [
                        LogFacetValue(value: "uzir-api", count: 64),
                        LogFacetValue(value: "uzir-world", count: 42),
                        LogFacetValue(value: "billing-api", count: 18),
                    ],
                    valuesTruncated: false
                ),
                LogFacetField(
                    field: .promoted(.environment),
                    matchingLogs: 124,
                    values: [
                        LogFacetValue(value: "production", count: 112),
                        LogFacetValue(value: "staging", count: 12),
                    ],
                    valuesTruncated: false
                ),
                LogFacetField(
                    field: .attribute("region"),
                    matchingLogs: 98,
                    values: [
                        LogFacetValue(value: "eu-west", count: 58),
                        LogFacetValue(value: "us-east", count: 40),
                    ],
                    valuesTruncated: true
                ),
            ],
            fieldsTruncated: true
        )

        @MainActor
        static func makePreviewStore(
            filter: LogFilterState = LogFilterState(),
            facetDiscovery: LogFacetDiscoveryState = LogFacetDiscoveryState(),
            wildcardPreview: LogWildcardPreviewState = LogWildcardPreviewState(),
            savedRecords: [SavedLogFilterRecord] = [],
            persistenceError: String? = nil
        ) -> LogTailStore {
            let service = PreviewLogService(facets: populatedFacets)
            let savedStore: any SavedLogFilterStoring =
                if let persistenceError {
                    FailingSavedLogFilterStore(message: persistenceError)
                } else {
                    InMemorySavedLogFilterStore(initialRecords: savedRecords)
                }
            let store = LogTailStore(
                logService: service,
                initialFilter: filter,
                isScoped: false,
                serverID: "preview-server",
                savedFilterStore: savedStore,
                now: { now }
            )
            store.facetDiscovery = facetDiscovery
            store.wildcardPreview = wildcardPreview
            return store
        }
    }

    private final class PreviewLogService: LogService, Sendable {
        let facets: LogFacetsResult

        init(facets: LogFacetsResult) {
            self.facets = facets
        }

        func fetchLogs(_ query: LogQuery) async throws -> LogPage {
            LogPage(logs: [], nextCursor: nil, hasMore: false)
        }

        func fetchLogFacets(_ query: LogFacetQuery) async throws -> LogFacetsResult {
            facets
        }

        func tailLogs(_ query: LogQuery) -> AsyncThrowingStream<LogRecord, any Error> {
            AsyncThrowingStream { continuation in
                continuation.finish()
            }
        }

        func invalidateCache() async {}
    }

    #Preview("Discover — Populated & Truncated (Dark)") {
        let store = LogFilterPreviewFixtures.makePreviewStore(
            facetDiscovery: LogFacetDiscoveryState(
                status: .loaded,
                lastResult: LogFilterPreviewFixtures.populatedFacets,
                isStale: false
            )
        )
        LogFilterBuilderSheet(
            store: store,
            entryMode: .discover,
            serverURL: LogFilterPreviewFixtures.previewURL,
            onReenroll: { _ in }
        )
        .preferredColorScheme(.dark)
    }

    #Preview("Discover — Loading & Failure (Light)") {
        let store = LogFilterPreviewFixtures.makePreviewStore(
            facetDiscovery: LogFacetDiscoveryState(
                status: .failed(.unreachable(message: "Connection timed out")),
                lastResult: LogFilterPreviewFixtures.populatedFacets,
                isStale: true
            )
        )
        LogFilterBuilderSheet(
            store: store,
            entryMode: .discover,
            serverURL: LogFilterPreviewFixtures.previewURL,
            onReenroll: { _ in }
        )
        .preferredColorScheme(.light)
    }

    #Preview("Discover — Unsupported Server") {
        let store = LogFilterPreviewFixtures.makePreviewStore(
            facetDiscovery: LogFacetDiscoveryState(
                status: .unsupportedServer(message: LogTailStore.unsupportedFacetsMessage),
                lastResult: nil,
                isStale: false
            )
        )
        LogFilterBuilderSheet(
            store: store,
            entryMode: .discover,
            serverURL: LogFilterPreviewFixtures.previewURL,
            onReenroll: { _ in }
        )
    }

    #Preview("Compose — Wildcard Matches Preview") {
        let store = LogFilterPreviewFixtures.makePreviewStore(
            facetDiscovery: LogFacetDiscoveryState(
                status: .loaded,
                lastResult: LogFilterPreviewFixtures.populatedFacets,
                isStale: false
            ),
            wildcardPreview: LogWildcardPreviewState(
                field: .promoted(.service),
                pattern: "uzir-*",
                status: .loaded,
                matchedField: LogFacetField(
                    field: .promoted(.service),
                    matchingLogs: 106,
                    values: [
                        LogFacetValue(value: "uzir-api", count: 64),
                        LogFacetValue(value: "uzir-world", count: 42),
                    ],
                    valuesTruncated: false
                ),
                totalMatchingLogs: 106,
                isStale: false
            )
        )
        NavigationStack {
            LogFilterComposeView(
                store: store,
                field: .promoted(.service),
                initialPredicate: .matches(.promoted(.service), "uzir-*"),
                onApply: { _ in },
                onRemove: {},
                onReenroll: { _ in }
            )
        }
        .preferredColorScheme(.dark)
    }

    #Preview("Compose — No Wildcard Matches (Accessibility XL)") {
        let store = LogFilterPreviewFixtures.makePreviewStore(
            wildcardPreview: LogWildcardPreviewState(
                field: .promoted(.service),
                pattern: "missing-*",
                status: .loaded,
                matchedField: LogFacetField(
                    field: .promoted(.service),
                    matchingLogs: 0,
                    values: [],
                    valuesTruncated: false
                ),
                totalMatchingLogs: 0,
                isStale: false
            )
        )
        NavigationStack {
            LogFilterComposeView(
                store: store,
                field: .promoted(.service),
                initialPredicate: .matches(.promoted(.service), "missing-*"),
                onApply: { _ in },
                onRemove: nil,
                onReenroll: { _ in }
            )
        }
        .environment(\.dynamicTypeSize, .accessibility2)
    }

    #Preview("Saved Filters — Populated & Corrupt Entry") {
        let validSnapshot = SavedLogFilterSnapshot(
            queryText: "timeout",
            levels: [.error, .warn],
            timeRange: .last1Hour,
            predicates: [
                .matches(.promoted(.service), "uzir-*"),
                .isNot(.attribute("region"), "us-east"),
            ]
        )
        let records = [
            SavedLogFilterRecord(
                id: "saved-1",
                serverID: "preview-server",
                title: "Production Uzir Timeouts",
                snapshot: validSnapshot,
                createdAt: LogFilterPreviewFixtures.now,
                updatedAt: LogFilterPreviewFixtures.now
            ),
            SavedLogFilterRecord(
                id: "saved-corrupt",
                serverID: "preview-server",
                title: "Future Format Filter",
                schemaVersion: 99,
                payloadState: .unsupportedVersion(99),
                createdAt: LogFilterPreviewFixtures.now,
                updatedAt: LogFilterPreviewFixtures.now
            ),
        ]
        let store = LogFilterPreviewFixtures.makePreviewStore(savedRecords: records)
        LogSavedFiltersSheet(store: store)
            .preferredColorScheme(.dark)
    }
#endif
