// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftData
import Testing

@Suite("SavedMetricQuery SwiftData Persistence & Recall")
struct SavedMetricQueryPersistenceTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_765_200_000)

    private static let latencyMetric = MetricNameInfo(
        projectID: "proj-1",
        name: "api.latency",
        type: .distribution,
        unit: "millisecond",
        seriesCount: 18,
        attributes: [
            "env": ["prod", "staging"],
            "service": ["checkout-api", "search-api"],
        ]
    )

    private static let requestsMetric = MetricNameInfo(
        projectID: "proj-1",
        name: "http.requests",
        type: .counter,
        unit: nil,
        seriesCount: 6,
        attributes: [
            "env": ["prod"]
        ]
    )

    private static func makeFakeService(step: TimeInterval = 60) -> FakeMetricService {
        FakeMetricService(
            metricNamesResponse: .success([latencyMetric, requestsMetric]),
            metricQueryResponse: .success(
                MetricQueryResult(
                    name: "api.latency",
                    from: referenceDate.addingTimeInterval(-3_600),
                    to: referenceDate,
                    step: step,
                    series: []
                )
            )
        )
    }

    @Test("Saves, scopes per server, recalls into active query, and deletes across SwiftData store reload")
    @MainActor
    func saveRecallDeleteAcrossStoreReloadInMemory() async throws {
        let container = try SavedMetricQueryContainerFactory.makeContainer(inMemory: true)
        let savedStore = SwiftDataSavedMetricQueryStore(modelContainer: container)
        let store = MetricQueryStore(
            metricService: Self.makeFakeService(),
            savedQueryStore: savedStore,
            serverID: "server-prod",
            now: { Self.referenceDate }
        )

        await store.loadIfNeeded()
        await store.toggleAggregation(.p50)
        await store.addGroupBy("service")
        await store.setWhereFilter(key: "env", value: "prod")
        await store.setTopK(5)
        await store.setStepOverride(300)
        await store.setTimeRange(.last6Hours)

        let expectedSavedQuery = store.query
        #expect(store.saveCurrentQuery(title: "Checkout latency p99/p50") != nil)
        try savedStore.saveQuery(
            title: "Other server query",
            query: MetricExplorerQuery(metricName: "other.metric"),
            serverID: "server-staging",
            now: Self.referenceDate
        )

        // Reload a fresh store pair against the same SwiftData container.
        let reloadedService = Self.makeFakeService(step: 300)
        let reloadedStore = MetricQueryStore(
            metricService: reloadedService,
            savedQueryStore: SwiftDataSavedMetricQueryStore(modelContainer: container),
            serverID: "server-prod",
            now: { Self.referenceDate }
        )

        await reloadedStore.loadIfNeeded()
        let restored = try #require(reloadedStore.savedQueries.first)
        #expect(reloadedStore.savedQueries.count == 1)
        #expect(restored.title == "Checkout latency p99/p50")
        #expect(restored.query == expectedSavedQuery)

        // Switch away, then recall and verify exact query re-execution.
        await reloadedStore.selectMetric(Self.requestsMetric)
        await reloadedStore.recallSavedQuery(restored)
        #expect(reloadedStore.query == expectedSavedQuery)

        let lastRequest = try #require(reloadedService.recordedMetricQueries.last)
        #expect(lastRequest.name == "api.latency")
        #expect(lastRequest.aggregations == [.p99, .p50])
        #expect(lastRequest.groupBy == ["service"])
        #expect(lastRequest.whereFilters == ["env": "prod"])
        #expect(lastRequest.top == 5)
        #expect(lastRequest.step == 300)
        #expect(lastRequest.timeRange == .last6Hours)

        // Delete and verify persistence across another store instance.
        reloadedStore.deleteSavedQuery(id: restored.id)
        let afterDeleteStore = SwiftDataSavedMetricQueryStore(modelContainer: container)
        #expect(try afterDeleteStore.fetchQueries(forServerID: "server-prod").isEmpty)
        #expect(try afterDeleteStore.fetchQueries(forServerID: "server-staging").count == 1)
    }

    @Test("Persists saved queries on disk across ModelContainer relaunch")
    @MainActor
    func persistsAcrossDiskContainerRelaunch() throws {
        let tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("observe-saved-metric-query-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
        defer {
            try? FileManager.default.removeItem(at: tempDir)
        }

        let storeURL = tempDir.appendingPathComponent("saved-queries.store")
        let canonicalQuery = MetricExplorerQuery(
            project: "proj-1",
            metricName: "api.latency",
            aggregations: [.p99, .avg],
            groupBy: ["service", "env"],
            whereFilters: ["env": "prod"],
            topK: 10,
            timeRange: .absolute(
                from: Self.referenceDate.addingTimeInterval(-7_200),
                to: Self.referenceDate.addingTimeInterval(-3_600)
            ),
            stepOverride: 60
        )

        do {
            let firstContainer = try SavedMetricQueryContainerFactory.makeContainer(url: storeURL)
            let firstStore = SwiftDataSavedMetricQueryStore(modelContainer: firstContainer)
            try firstStore.saveQuery(
                title: "Incident window latency",
                query: canonicalQuery,
                serverID: "server-1",
                id: "saved-1",
                now: Self.referenceDate
            )
        }

        let reopenedContainer = try SavedMetricQueryContainerFactory.makeContainer(url: storeURL)
        let reopenedStore = SwiftDataSavedMetricQueryStore(modelContainer: reopenedContainer)
        let fetched = try reopenedStore.fetchQueries(forServerID: "server-1")

        #expect(fetched.count == 1)
        let record = try #require(fetched.first)
        #expect(record.id == "saved-1")
        #expect(record.title == "Incident window latency")
        #expect(record.query == canonicalQuery)
    }
}
