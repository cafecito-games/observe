// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("TracesListStore Filtering & Validation")
@MainActor
struct TracesListStoreFilteringTests {
    @Test("Debounced search cancels stale edits and executes one canonical query for final text")
    func debouncedSearchCoalescesEdits() async throws {
        let fakeService = try FakeTraceService.populated()
        let gate = FakeSuspensionGate()
        let store = TracesListStore(
            traceService: fakeService,
            timeRange: .last1Hour,
            searchDebounceDuration: .milliseconds(250),
            sleep: { _ in
                try await gate.wait()
            }
        )
        await store.load()
        fakeService.resetRecordedCalls()

        store.updateSearchText("ch")
        store.updateSearchText("check")
        store.updateSearchText("  POST /checkout  ")

        await gate.waitUntilArrivals(atLeast: 1)
        gate.open()
        await store.waitForPendingSearch()

        #expect(fakeService.fetchTracesCallCount == 1)
        #expect(fakeService.fetchTraceFacetsCallCount == 1)
        #expect(fakeService.recordedTraceQueries.last?.queryText == "POST /checkout")
        #expect(store.filter.queryText == "POST /checkout")

        await store.submitSearchNow()
        #expect(fakeService.fetchTracesCallCount == 1)

        await store.clearSearch()
        #expect(fakeService.fetchTracesCallCount == 2)
        #expect(fakeService.recordedTraceQueries.last?.queryText == nil)
        #expect(store.searchText.isEmpty)
    }

    @Test("Invalid draft duration ranges and conflicting tags fail closed without calling server")
    func invalidDraftsRejectedWithoutNetworkCalls() async throws {
        let fakeService = try FakeTraceService.populated()
        let store = TracesListStore(
            traceService: fakeService,
            timeRange: .last15Minutes,
            searchDebounceDuration: .zero
        )
        await store.load()
        fakeService.resetRecordedCalls()

        let invalidDurationDraft = TraceFilterState(
            timeRange: .last15Minutes,
            minimumDurationMilliseconds: 1_000,
            maximumDurationMilliseconds: 200
        )
        let durationResult = await store.applyDraft(invalidDurationDraft)
        #expect(!durationResult.isValid)
        #expect(durationResult.durationRangeError != nil)
        #expect(fakeService.fetchTracesCallCount == 0)
        #expect(store.filter.minimumDurationMilliseconds == nil)

        let conflictingTagDraft = TraceFilterState(
            timeRange: .last15Minutes,
            tags: [
                TraceTagPredicate(key: "region", value: "eu"),
                TraceTagPredicate(key: "region", value: "us"),
            ]
        )
        let tagResult = await store.applyDraft(conflictingTagDraft)
        #expect(!tagResult.isValid)
        #expect(tagResult.tagError != nil)
        #expect(fakeService.fetchTracesCallCount == 0)
        #expect(fakeService.fetchTraceFacetsCallCount == 0)
    }

    @Test("Atomic Apply, idempotent reapply, chip removal, and Clear preserve global time range")
    func atomicApplyRemovalAndClear() async throws {
        let fakeService = try FakeTraceService.populated()
        let store = TracesListStore(
            traceService: fakeService,
            timeRange: .last15Minutes,
            searchDebounceDuration: .zero
        )
        await store.load()
        fakeService.resetRecordedCalls()

        let validDraft = TraceFilterState(
            timeRange: .last24Hours,
            queryText: "checkout",
            errorsOnly: true,
            minimumDurationMilliseconds: 500,
            services: ["stripe", "checkout-api"],
            environment: "production",
            release: "2026.12.10",
            operations: ["http.server"],
            serverID: "node-1",
            tags: [TraceTagPredicate(key: "region", value: "eu")]
        )
        let applied = await store.applyDraft(validDraft)
        #expect(applied.isValid)
        #expect(fakeService.fetchTracesCallCount == 1)
        #expect(fakeService.fetchTraceFacetsCallCount == 1)
        #expect(store.filter.timeRange == .last15Minutes)
        #expect(fakeService.recordedTraceQueries.last?.services == ["checkout-api", "stripe"])
        #expect(fakeService.recordedTraceQueries.last?.errorsOnly == true)
        #expect(fakeService.recordedTraceQueries.last?.minimumDurationMilliseconds == 500)
        #expect(fakeService.recordedTraceQueries.last?.tags == [TraceTagPredicate(key: "region", value: "eu")])

        let reapplied = await store.applyDraft(store.filter)
        #expect(reapplied.isValid)
        #expect(fakeService.fetchTracesCallCount == 1)

        await store.removeServiceFilter("stripe")
        #expect(fakeService.fetchTracesCallCount == 2)
        #expect(store.filter.services == ["checkout-api"])

        await store.clearFilters()
        #expect(fakeService.fetchTracesCallCount == 3)
        #expect(fakeService.fetchTraceFacetsCallCount == 3)
        #expect(!store.filter.hasActiveFilters)
        #expect(store.filter.timeRange == .last15Minutes)
        #expect(store.searchText.isEmpty)
    }

    @Test("Time-range change and refresh reconcile pending debounced search text into the server query")
    func pendingSearchReconciledOnTimeRangeAndRefresh() async throws {
        let fakeService = try FakeTraceService.populated()
        let gate = FakeSuspensionGate()
        let store = TracesListStore(
            traceService: fakeService,
            timeRange: .last1Hour,
            searchDebounceDuration: .milliseconds(300),
            sleep: { _ in try await gate.wait() }
        )
        await store.load()
        fakeService.resetRecordedCalls()

        // Type search text and switch time range before debounce fires
        store.updateSearchText("  checkout  ")
        await store.updateTimeRange(.last6Hours)
        #expect(store.filter.queryText == "checkout")
        #expect(store.searchText == "checkout")
        #expect(fakeService.recordedTraceQueries.last?.queryText == "checkout")
        #expect(fakeService.fetchTracesCallCount == 1)

        // Type updated search text and refresh before debounce fires
        store.updateSearchText("payment")
        await store.refresh()
        #expect(store.filter.queryText == "payment")
        #expect(fakeService.recordedTraceQueries.last?.queryText == "payment")
    }

    @Test("Duration text parser accepts ms/s units and fails closed on negative or malformed strings")
    func durationTextParsing() throws {
        #expect(try TraceFilterState.parseDurationMilliseconds("").get() == nil)
        #expect(try TraceFilterState.parseDurationMilliseconds("   ").get() == nil)
        #expect(try TraceFilterState.parseDurationMilliseconds("500").get() == 500)
        #expect(try TraceFilterState.parseDurationMilliseconds("500 ms").get() == 500)
        #expect(try TraceFilterState.parseDurationMilliseconds("1.5s").get() == 1_500)
        #expect(try TraceFilterState.parseDurationMilliseconds("0").get() == 0)

        if case .failure(.negativeValue) = TraceFilterState.parseDurationMilliseconds("-10") {
            // Expected
        } else {
            Issue.record("Expected negativeValue failure")
        }

        if case .failure(.invalidFormat) = TraceFilterState.parseDurationMilliseconds("abc") {
            // Expected
        } else {
            Issue.record("Expected invalidFormat failure")
        }
    }
}
