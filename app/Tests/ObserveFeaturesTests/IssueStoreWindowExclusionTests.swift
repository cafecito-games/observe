// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueStore Window Exclusion State & Freshness")
struct IssueStoreWindowExclusionTests {
    @Test("Window-excluded fetch reports count with zero extra requests and widening reveals issues")
    @MainActor
    func windowExcludedFetchAndWidenRevealsIssues() async {
        let olderIssues = (1...6).map { index in
            IssueTestFixtures.makeIssue(
                groupID: "grp-morning-\(index)",
                lastSeenOffset: TimeInterval(-index * 3_600 - 1_800)
            )
        }
        let fakeService = FakeIssueService(issuesResponse: .success(olderIssues))
        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(project: "game-client", status: .unresolved, timeRange: .last1Hour)
        )

        await store.loadIssues()

        #expect(store.issues.isEmpty)
        #expect(store.excludedByTimeRangeCount == 6)
        #expect(!store.hasMoreExcludedByTimeRange)
        #expect(fakeService.fetchIssuesCallCount == 1)
        #expect(store.emptyStatePresentation.title == "No issues in the last 1 hour")
        #expect(store.emptyStatePresentation.subtitle == "6 issues fall outside this window.")
        #expect(store.emptyStatePresentation.action == .widenTimeRange(.last24Hours))

        await store.selectTimeRange(.last24Hours)
        #expect(store.issues.count == 6)
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(!store.hasMoreExcludedByTimeRange)
    }

    @Test("Window exclusion exceeding page size reports capped count with plus indicator")
    @MainActor
    func windowExclusionExceedingPageSizeReportsPlusCount() async {
        let olderIssues = (1...5).map { index in
            IssueTestFixtures.makeIssue(
                groupID: "grp-old-\(index)",
                lastSeenOffset: TimeInterval(-3 * 3_600 - index * 60)
            )
        }
        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            Array(olderIssues.prefix(query.limit ?? olderIssues.count))
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(timeRange: .last1Hour, limit: 3)
        )

        await store.loadIssues()

        #expect(store.issues.isEmpty)
        #expect(!store.query.hasMore)
        #expect(store.excludedByTimeRangeCount == 3)
        #expect(store.hasMoreExcludedByTimeRange)
        #expect(store.emptyStatePresentation.subtitle == "3+ issues fall outside this window.")
    }

    @Test("Active non-window filters combined with window exclusion report both honestly")
    @MainActor
    func activeFiltersCombinedWithWindowExclusion() async {
        let olderWarning = IssueTestFixtures.makeIssue(
            groupID: "grp-warn-old",
            level: .warning,
            service: "worker",
            lastSeenOffset: -5 * 3_600
        )
        let fakeService = FakeIssueService(issuesResponse: .success([olderWarning]))
        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(
                status: .unresolved,
                level: .warning,
                service: "worker",
                timeRange: .last1Hour
            )
        )

        await store.loadIssues()

        let emptyState = store.emptyStatePresentation
        #expect(
            emptyState.kind
                == .excludedByTimeRange(count: 1, hasMoreOutsideWindow: false, hasActiveFilters: true)
        )
        #expect(emptyState.title == "No matching issues in the last 1 hour")
        #expect(
            emptyState.subtitle
                == "1 matching issue falls outside this window. Widen the window or clear active filters."
        )
        #expect(emptyState.actionTitle == "Widen to 24 hours")
        #expect(emptyState.action == .widenTimeRange(.last24Hours))
    }

    @Test("Pagination updates excluded count accurately without double-counting across pages")
    @MainActor
    func paginationUpdatesExcludedCountWithoutDoubleCounting() async {
        let allIssues = [
            IssueTestFixtures.makeIssue(groupID: "grp-in-1", lastSeenOffset: -600),
            IssueTestFixtures.makeIssue(groupID: "grp-in-2", lastSeenOffset: -1_200),
            IssueTestFixtures.makeIssue(groupID: "grp-in-3", lastSeenOffset: -1_800),
            IssueTestFixtures.makeIssue(groupID: "grp-out-1", lastSeenOffset: -3 * 3_600),
            IssueTestFixtures.makeIssue(groupID: "grp-out-2", lastSeenOffset: -4 * 3_600),
        ]
        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            Array(allIssues.prefix(query.limit ?? allIssues.count))
        }

        // Page 2 with limit 2 requests 5 rows and receives all 5, so additional older rows may exist.
        let boundaryStore = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(timeRange: .last1Hour, limit: 2)
        )
        await boundaryStore.loadIssues()
        #expect(boundaryStore.issues.map(\.groupID) == ["grp-in-1", "grp-in-2"])
        #expect(boundaryStore.query.hasMore)
        #expect(boundaryStore.excludedByTimeRangeCount == 0)

        await boundaryStore.loadNextPage()
        #expect(boundaryStore.issues.map(\.groupID) == ["grp-in-1", "grp-in-2", "grp-in-3"])
        #expect(!boundaryStore.query.hasMore)
        #expect(boundaryStore.excludedByTimeRangeCount == 2)
        #expect(boundaryStore.hasMoreExcludedByTimeRange)

        // Page 1 with limit 2 and 4 total rows requests 5 on page 2 and receives 4, so the count is exact.
        let exactIssues = Array(allIssues.prefix(4))
        fakeService.setIssuesHandler { query in
            Array(exactIssues.prefix(query.limit ?? exactIssues.count))
        }
        let exactStore = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(timeRange: .last1Hour, limit: 2)
        )
        await exactStore.loadIssues()
        await exactStore.loadNextPage()
        #expect(exactStore.issues.map(\.groupID) == ["grp-in-1", "grp-in-2", "grp-in-3"])
        #expect(!exactStore.query.hasMore)
        #expect(exactStore.excludedByTimeRangeCount == 1)
        #expect(!exactStore.hasMoreExcludedByTimeRange)
    }

    @Test("Resolving the only in-window issue reveals the window-excluded empty state when older issues exist")
    @MainActor
    func resolvingLastVisibleIssueShowsExcludedOlderIssues() async {
        let inWindowIssue = IssueTestFixtures.makeIssue(groupID: "grp-now", lastSeenOffset: -300)
        let olderIssue = IssueTestFixtures.makeIssue(groupID: "grp-old", lastSeenOffset: -3 * 3_600)

        let fakeService = FakeIssueService(issuesResponse: .success([inWindowIssue, olderIssue]))
        fakeService.setUpdateStatusHandler { request in
            IssueTestFixtures.makeIssue(groupID: request.groupID, status: request.status)
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(timeRange: .last1Hour)
        )

        await store.loadIssues()
        #expect(store.issues.map(\.groupID) == ["grp-now"])
        #expect(store.excludedByTimeRangeCount == 1)

        _ = await store.resolve(inWindowIssue)
        #expect(store.issues.isEmpty)
        #expect(store.excludedByTimeRangeCount == 1)
        #expect(store.emptyStatePresentation.title == "No issues in the last 1 hour")
        #expect(store.emptyStatePresentation.subtitle == "1 issue falls outside this window.")
    }

    @Test("Absolute window with exhausted skip-ahead retains older-pages-may-match empty state")
    @MainActor
    func absoluteWindowWithMorePagesRetainsLoadOlderAction() async {
        let now = IssueTestFixtures.referenceDate
        let windowFrom = now.addingTimeInterval(-10 * 3_600)
        let windowTo = now.addingTimeInterval(-9 * 3_600)

        let newerIssues = (1...80).map { index in
            IssueTestFixtures.makeIssue(
                groupID: "grp-newer-\(index)",
                lastSeenOffset: TimeInterval(-index * 60)
            )
        }
        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            Array(newerIssues.prefix(query.limit ?? newerIssues.count))
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(
                timeRange: .absolute(from: windowFrom, to: windowTo),
                limit: 2
            )
        )

        await store.loadIssues()

        #expect(store.issues.isEmpty)
        #expect(store.query.hasMore)
        let emptyState = store.emptyStatePresentation
        #expect(emptyState.kind == .olderPagesMayMatch)
        #expect(emptyState.title == "No unresolved issues in recent pages")
        #expect(emptyState.actionTitle == "Load older issues")
        #expect(emptyState.action == .loadOlderIssues)
    }
}

@Suite("IssueStore Window Exclusion Freshness Across Transitions")
struct IssueStoreWindowExclusionFreshnessTests {
    @Test("Status switching, project switching, and refresh never leave stale excluded counts")
    @MainActor
    func statusProjectSwitchingAndRefreshResetExcludedCounts() async {
        let olderIssue = IssueTestFixtures.makeIssue(
            groupID: "grp-client-old",
            status: .unresolved,
            lastSeenOffset: -4 * 3_600
        )
        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            (query.project == "game-client" && query.status == .unresolved) ? [olderIssue] : []
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(project: "game-client", status: .unresolved, timeRange: .last1Hour)
        )

        await store.loadIssues()
        #expect(store.excludedByTimeRangeCount == 1)

        await store.selectStatus(.resolved)
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(store.emptyStatePresentation.kind == .genuinelyEmpty)
        #expect(store.emptyStatePresentation.title == "No resolved issues in game-client")

        await store.selectStatus(.unresolved)
        #expect(store.excludedByTimeRangeCount == 1)

        await store.selectProject("empty-service")
        #expect(store.query.project == "empty-service")
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(store.emptyStatePresentation.title == "No unresolved issues in empty-service")

        await store.selectProject("game-client")
        #expect(store.excludedByTimeRangeCount == 1)

        fakeService.setIssuesHandler { _ in [] }
        await store.refresh()
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(store.emptyStatePresentation.kind == .genuinelyEmpty)
    }

    @Test("Refresh failure resets stale excluded count")
    @MainActor
    func refreshFailureResetsExcludedCount() async {
        let olderIssue = IssueTestFixtures.makeIssue(groupID: "grp-old", lastSeenOffset: -4 * 3_600)
        let fakeService = FakeIssueService()
        fakeService.enqueueIssuesResponse(.success([olderIssue]))
        fakeService.enqueueIssuesResponse(.failure(.unreachable(message: "offline")))

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(timeRange: .last1Hour)
        )

        await store.loadIssues()
        #expect(store.excludedByTimeRangeCount == 1)

        await store.refresh()
        #expect(store.state == .failed(.unreachable(message: "offline")))
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(!store.hasMoreExcludedByTimeRange)
    }

    @Test("Level, service, and clearFilters transitions recompute excluded counts without staleness")
    @MainActor
    func levelServiceAndClearFiltersRecomputeExcludedCounts() async {
        let olderError = IssueTestFixtures.makeIssue(
            groupID: "grp-err-old",
            level: .error,
            service: "checkout-api",
            lastSeenOffset: -3 * 3_600
        )
        let olderWarning = IssueTestFixtures.makeIssue(
            groupID: "grp-warn-old",
            level: .warning,
            service: "worker",
            lastSeenOffset: -4 * 3_600
        )
        let allIssues = [olderError, olderWarning]

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            allIssues.filter { issue in
                if let level = query.level, issue.level != level {
                    return false
                }
                if let service = query.service, issue.service != service {
                    return false
                }
                return true
            }
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(timeRange: .last1Hour)
        )

        await store.loadIssues()
        #expect(store.excludedByTimeRangeCount == 2)

        await store.selectLevel(.fatal)
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(store.emptyStatePresentation.kind == .excludedByActiveFilters)

        await store.selectLevel(.warning)
        #expect(store.excludedByTimeRangeCount == 1)

        await store.selectService("checkout-api")
        #expect(store.excludedByTimeRangeCount == 0)
        #expect(store.emptyStatePresentation.kind == .excludedByActiveFilters)

        await store.clearFilters()
        #expect(store.excludedByTimeRangeCount == 2)
        #expect(
            store.emptyStatePresentation.kind
                == .excludedByTimeRange(count: 2, hasMoreOutsideWindow: false, hasActiveFilters: false)
        )
    }
}
