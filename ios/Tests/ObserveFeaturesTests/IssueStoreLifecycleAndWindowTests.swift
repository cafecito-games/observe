// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueStore Tab Lifecycle & Absolute Window Pagination")
struct IssueStoreLifecycleAndWindowTests {
    @Test("Returning to tab resumes an initial load interrupted by cancelPendingWork")
    @MainActor
    func resumesInterruptedInitialLoadOnReappear() async {
        let issue = IssueTestFixtures.makeIssue(groupID: "grp-resumed", title: "Resumed issue")
        let firstLoadStarted = IssueTestSignal()
        let firstLoadGate = IssueTestSignal()
        let firstAttempt = IssueTestFlag()

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { _ in
            if !firstAttempt.value {
                firstAttempt.setTrue()
                firstLoadStarted.signal()
                try await withTaskCancellationHandler {
                    await firstLoadGate.wait()
                    return [issue]
                } onCancel: {
                    firstLoadGate.signal()
                }
            }
            return [issue]
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)
        let initialTask = Task { await store.loadIfNeeded() }
        await firstLoadStarted.wait()

        // Simulate tab disappearance cancelling the in-flight initial load.
        store.cancelPendingWork()
        await initialTask.value
        #expect(store.state.isLoading)

        // Returning to the tab re-runs loadIfNeeded and recovers instead of staying stuck loading.
        await store.loadIfNeeded()
        #expect(store.state == .loaded([issue]))
        #expect(fakeService.fetchIssuesCallCount == 2)
    }

    @Test("Returning to tab commits an interrupted debounced search instead of leaving stale results")
    @MainActor
    func resumesInterruptedDebouncedSearchOnReappear() async {
        let allIssue = IssueTestFixtures.makeIssue(groupID: "grp-all", title: "General issue")
        let timeoutIssue = IssueTestFixtures.makeIssue(groupID: "grp-timeout", title: "TimeoutError")
        let gate = IssueDebounceGate()

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            query.search == "timeout" ? [timeoutIssue] : [allIssue]
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            debounceDuration: .milliseconds(300),
            debounceSleeper: { _ in
                try await gate.wait()
            }
        )

        await store.loadIfNeeded()
        #expect(store.issues == [allIssue])

        store.updateSearch("timeout")
        await gate.waitUntilWaiterRegistered()

        // Simulate tab disappearance cancelling the pending search debounce.
        store.cancelPendingWork()
        #expect(store.searchText == "timeout")
        #expect(store.issues == [allIssue])

        // Returning to the tab detects the uncommitted search term and reloads with it.
        await store.loadIfNeeded()
        #expect(store.query.search == "timeout")
        #expect(store.issues == [timeoutIssue])
        #expect(fakeService.recordedIssueQueries.last?.search == "timeout")
    }

    @Test("Absolute time window automatically advances past empty newer prefix to reach matching issues")
    @MainActor
    func absoluteWindowAdvancesPastEmptyNewerPrefix() async {
        let windowFrom = IssueTestFixtures.referenceDate.addingTimeInterval(-6 * 3_600)
        let windowTo = IssueTestFixtures.referenceDate.addingTimeInterval(-3 * 3_600)

        // 4 newer issues sort ahead of the absolute window; 2 matching issues follow them.
        let newerIssues = (1...4).map { index in
            IssueTestFixtures.makeIssue(
                groupID: "grp-newer-\(index)",
                lastSeenOffset: TimeInterval(-index * 600)
            )
        }
        let matchingIssues = [
            IssueTestFixtures.makeIssue(groupID: "grp-match-1", lastSeenOffset: -4 * 3_600),
            IssueTestFixtures.makeIssue(groupID: "grp-match-2", lastSeenOffset: -5 * 3_600),
        ]
        let allIssues = newerIssues + matchingIssues

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            Array(allIssues.prefix(query.limit ?? allIssues.count))
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(
                timeRange: .absolute(from: windowFrom, to: windowTo),
                limit: 3
            )
        )

        await store.loadIssues()

        #expect(store.issues.map(\.groupID) == ["grp-match-1", "grp-match-2"])
        #expect(!store.query.hasMore)
        #expect(fakeService.fetchIssuesCallCount == 2)
    }

    @Test("Absolute time window keeps hasMore true when matching issues span across page boundaries")
    @MainActor
    func absoluteWindowPaginatesMatchesAcrossPageBoundary() async {
        let windowFrom = IssueTestFixtures.referenceDate.addingTimeInterval(-8 * 3_600)
        let windowTo = IssueTestFixtures.referenceDate.addingTimeInterval(-3 * 3_600)

        // 2 newer issues + 3 matching issues across a page size of 3.
        let allIssues = [
            IssueTestFixtures.makeIssue(groupID: "grp-new-1", lastSeenOffset: -600),
            IssueTestFixtures.makeIssue(groupID: "grp-new-2", lastSeenOffset: -1_200),
            IssueTestFixtures.makeIssue(groupID: "grp-match-1", lastSeenOffset: -4 * 3_600),
            IssueTestFixtures.makeIssue(groupID: "grp-match-2", lastSeenOffset: -5 * 3_600),
            IssueTestFixtures.makeIssue(groupID: "grp-match-3", lastSeenOffset: -6 * 3_600),
        ]

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            Array(allIssues.prefix(query.limit ?? allIssues.count))
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(
                timeRange: .absolute(from: windowFrom, to: windowTo),
                limit: 3
            )
        )

        await store.loadIssues()
        #expect(store.issues.map(\.groupID) == ["grp-match-1", "grp-match-2"])
        #expect(store.query.hasMore)

        await store.loadNextPage()
        #expect(store.issues.map(\.groupID) == ["grp-match-1", "grp-match-2", "grp-match-3"])
        #expect(!store.query.hasMore)
    }
}
