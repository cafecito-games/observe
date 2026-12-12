// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Project filters")
struct ProjectFilterTests {
    @Test("Log drill-through, history, tail, facets and saved filters share a removable scope")
    func logs() throws {
        let scope = LogScope(timeRange: .last1Hour, project: "payments", service: "checkout")
        var filter = LogFilterState(scope: scope)
        #expect(scope.toLogQuery().project == "payments")
        #expect(filter.toLogQuery(cursor: "page").project == "payments")
        #expect(filter.toFacetQuery(excludingField: .promoted(.service)).logQuery.project == "payments")
        let data = try filter.toSavedSnapshot().encodeCanonicalJSON()
        let snapshot = try JSONDecoder().decode(SavedLogFilterSnapshot.self, from: data)
        #expect(LogFilterState(savedSnapshot: snapshot) == filter)
        filter.project = nil
        #expect(filter.normalized().toLogQuery().project == nil)
        #expect(filter.toFacetQuery().logQuery.project == nil)
        #expect(filter.service == "checkout")
    }

    @Test("Trace project changes reload both summaries and facets, including clear")
    @MainActor
    func traces() async throws {
        let service = try FakeTraceService.empty()
        let store = TracesListStore(traceService: service, project: "payments")
        await store.loadIfNeeded()
        #expect(store.filter.activeNonSearchFilterCount == 1)
        await store.selectProject("api")
        await store.clearFilters()
        #expect(!store.filter.hasActiveFilters)
        #expect(service.recordedTraceQueries.map(\.filter.project) == ["payments", "api", nil])
        #expect(service.recordedTraceFacetQueries.map(\.filter.project) == ["payments", "api", nil])
    }
}
