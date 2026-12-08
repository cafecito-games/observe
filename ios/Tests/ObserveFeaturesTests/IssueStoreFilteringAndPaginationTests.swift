// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueStore Filtering, Debounced Search & Pagination")
struct IssueStoreFilteringAndPaginationTests {
    @Test("Initial load decodes contract fixtures and does not eagerly fetch sparklines")
    @MainActor
    func initialLoadFromFixturesDoesNotEagerlyFetchSparklines() async throws {
        let fixtures = try ObserveContractFixtures.populatedIssues()
        let fixtureAnchor = try #require(fixtures.first?.lastSeen).addingTimeInterval(600)
        let fakeService = try FakeIssueService.populated()
        let store = IssueTestFixtures.makeStore(service: fakeService, now: fixtureAnchor)

        #expect(store.state.isIdle)
        await store.loadIfNeeded()

        #expect(store.state == .loaded(fixtures))
        #expect(store.knownServices == ["gameserver"])
        #expect(fakeService.fetchIssuesCallCount == 1)
        #expect(fakeService.fetchIssueDetailCallCount == 0)
        #expect(store.sparklines.isEmpty)

        await store.loadIfNeeded()
        #expect(fakeService.fetchIssuesCallCount == 1)
    }

    @Test("Empty response transitions cleanly to loaded empty array")
    @MainActor
    func emptyResponseLoadsEmptyArray() async throws {
        let fakeService = try FakeIssueService.empty()
        let store = IssueTestFixtures.makeStore(service: fakeService)

        await store.loadIssues()

        #expect(store.state == .loaded([]))
        #expect(!store.query.hasMore)
        #expect(fakeService.fetchIssueDetailCallCount == 0)
    }

    @Test("Failure transitions to failed state and retry recovers cleanly")
    @MainActor
    func failureAndRetryRecovery() async {
        let issue = IssueTestFixtures.makeIssue(groupID: "grp-1", title: "TimeoutError")
        let fakeService = FakeIssueService(
            issuesResponse: .failure(.unreachable(message: "offline"))
        )
        let store = IssueTestFixtures.makeStore(service: fakeService)

        await store.loadIssues()
        #expect(store.state == .failed(.unreachable(message: "offline")))

        fakeService.setIssuesResponse(.success([issue]))
        await store.retry()

        #expect(store.state == .loaded([issue]))
        #expect(fakeService.fetchIssuesCallCount == 2)
    }

    @Test("Re-enrollment error during load invokes re-enrollment callback")
    @MainActor
    func reenrollmentErrorTriggersCallback() async {
        var reenrollmentErrors: [ObserveError] = []
        let fakeService = FakeIssueService.failing(with: .unauthorized(statusCode: 401, message: "revoked"))
        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            onReenrollmentRequired: { error in
                reenrollmentErrors.append(error)
            }
        )

        await store.loadIssues()

        #expect(store.state == .failed(.unauthorized(statusCode: 401, message: "revoked")))
        #expect(reenrollmentErrors == [.unauthorized(statusCode: 401, message: "revoked")])
    }

    @Test("Level, service, and time-range filter chips each update query and results")
    @MainActor
    func levelServiceAndTimeRangeFilters() async {
        let recentCheckoutError = IssueTestFixtures.makeIssue(
            groupID: "grp-recent-err",
            level: .error,
            service: "checkout-api",
            lastSeenOffset: -1_200
        )
        let olderWorkerWarning = IssueTestFixtures.makeIssue(
            groupID: "grp-older-warn",
            level: .warning,
            service: "worker",
            lastSeenOffset: -4 * 3_600
        )
        let fakeService = Self.filteringService(for: [recentCheckoutError, olderWorkerWarning])
        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(status: .unresolved, timeRange: .last24Hours)
        )

        await store.loadIssues()
        #expect(store.issues.map(\.groupID) == ["grp-recent-err", "grp-older-warn"])
        #expect(store.knownServices == ["checkout-api", "worker"])

        await store.selectLevel(.warning)
        #expect(store.query.level == .warning)
        #expect(fakeService.recordedIssueQueries.last?.level == .warning)
        #expect(store.issues.map(\.groupID) == ["grp-older-warn"])

        await store.selectLevel(nil)
        await store.selectService("checkout-api")
        #expect(store.query.service == "checkout-api")
        #expect(fakeService.recordedIssueQueries.last?.service == "checkout-api")
        #expect(store.issues.map(\.groupID) == ["grp-recent-err"])

        await store.clearFilters()
        #expect(store.issues.map(\.groupID) == ["grp-recent-err", "grp-older-warn"])

        await store.selectTimeRange(.last1Hour)
        #expect(store.query.timeRange == .last1Hour)
        #expect(store.issues.map(\.groupID) == ["grp-recent-err"])
    }

    @Test("Status segmented control updates IssueQuery.status across unresolved, resolved, and ignored")
    @MainActor
    func statusSegmentedControlUpdatesQueryAndResults() async {
        let unresolved = IssueTestFixtures.makeIssue(groupID: "grp-open", status: .unresolved)
        let resolved = IssueTestFixtures.makeIssue(groupID: "grp-done", status: .resolved)
        let ignored = IssueTestFixtures.makeIssue(groupID: "grp-muted", status: .ignored)
        let fakeService = Self.filteringService(for: [unresolved, resolved, ignored])
        let store = IssueTestFixtures.makeStore(service: fakeService)

        await store.loadIssues()
        #expect(store.issues.map(\.groupID) == ["grp-open"])

        await store.selectStatus(.resolved)
        #expect(store.query.status == .resolved)
        #expect(fakeService.recordedIssueQueries.last?.status == .resolved)
        #expect(store.issues.map(\.groupID) == ["grp-done"])

        await store.selectStatus(.ignored)
        #expect(store.query.status == .ignored)
        #expect(fakeService.recordedIssueQueries.last?.status == .ignored)
        #expect(store.issues.map(\.groupID) == ["grp-muted"])
    }

    @Test("Rapid typing debounces search and only fetches final term")
    @MainActor
    func rapidTypingDebouncesSearch() async {
        let timeoutIssue = IssueTestFixtures.makeIssue(groupID: "grp-timeout", title: "TimeoutError")
        let fakeService = FakeIssueService(issuesResponse: .success([timeoutIssue]))
        let gate = IssueDebounceGate()

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            debounceDuration: .milliseconds(300),
            debounceSleeper: { _ in
                try await gate.wait()
            }
        )
        await store.loadIssues()
        fakeService.resetRecordedCalls()

        store.updateSearch("t")
        store.updateSearch("ti")
        store.updateSearch("timeout")
        await gate.waitUntilWaiterRegistered()

        #expect(fakeService.fetchIssuesCallCount == 0)

        gate.releaseAll()
        await store.waitForPendingSearch()

        #expect(fakeService.fetchIssuesCallCount == 1)
        #expect(fakeService.recordedIssueQueries.first?.search == "timeout")
        #expect(store.query.search == "timeout")
        #expect(store.issues == [timeoutIssue])
    }

    @Test("Changing search term cancels in-flight search request and discards stale response")
    @MainActor
    func searchCancelsInFlightRequestAndIgnoresStaleResponse() async {
        let staleIssue = IssueTestFixtures.makeIssue(groupID: "grp-stale", title: "Stale result")
        let freshIssue = IssueTestFixtures.makeIssue(groupID: "grp-fresh", title: "Fresh result")

        let firstRequestStarted = IssueTestSignal()
        let firstRequestCancelled = IssueTestFlag()
        let firstRequestGate = IssueTestSignal()

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            if query.search == "stale" {
                firstRequestStarted.signal()
                try await withTaskCancellationHandler {
                    await firstRequestGate.wait()
                    return [staleIssue]
                } onCancel: {
                    firstRequestCancelled.setTrue()
                    firstRequestGate.signal()
                }
            }
            return [freshIssue]
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)

        store.updateSearch("stale")
        await firstRequestStarted.wait()

        store.updateSearch("fresh")
        await store.waitForPendingSearch()

        #expect(firstRequestCancelled.value)
        #expect(store.query.search == "fresh")
        #expect(store.issues == [freshIssue])
    }

    @Test("Pagination loads subsequent pages cleanly, avoids duplicates, and stops when exhausted")
    @MainActor
    func paginationLoadsPagesAndStopsWhenExhausted() async {
        let allIssues = (1...7).map { index in
            IssueTestFixtures.makeIssue(groupID: "grp-\(index)", lastSeenOffset: TimeInterval(-index * 60))
        }
        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            Array(allIssues.prefix(query.limit ?? allIssues.count))
        }

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(limit: 3)
        )

        await store.loadIssues()
        #expect(store.issues.map(\.groupID) == ["grp-1", "grp-2", "grp-3"])
        #expect(store.query.offset == 0)
        #expect(store.query.hasMore)
        #expect(fakeService.recordedIssueQueries.last?.limit == 4)

        await store.loadNextPage()
        #expect(store.issues.map(\.groupID) == ["grp-1", "grp-2", "grp-3", "grp-4", "grp-5", "grp-6"])
        #expect(store.query.offset == 3)
        #expect(store.query.hasMore)
        #expect(fakeService.recordedIssueQueries.last?.limit == 7)

        await store.loadNextPage()
        #expect(store.issues.map(\.groupID) == allIssues.map(\.groupID))
        #expect(store.query.offset == 6)
        #expect(!store.query.hasMore)

        let callsBeforeExtra = fakeService.fetchIssuesCallCount
        await store.loadNextPage()
        #expect(fakeService.fetchIssuesCallCount == callsBeforeExtra)
    }

    @Test("Pagination failure preserves existing rows and recovers on retry")
    @MainActor
    func paginationFailurePreservesExistingRows() async {
        let allIssues = (1...5).map { index in
            IssueTestFixtures.makeIssue(groupID: "grp-\(index)", lastSeenOffset: TimeInterval(-index * 60))
        }
        let fakeService = FakeIssueService()
        fakeService.enqueueIssuesResponse(.success(Array(allIssues.prefix(3))))
        fakeService.enqueueIssuesResponse(.failure(.serverError(statusCode: 503, message: "unavailable")))
        fakeService.enqueueIssuesResponse(.success(allIssues))

        let store = IssueTestFixtures.makeStore(
            service: fakeService,
            initialQuery: IssueListQuery(limit: 2)
        )

        await store.loadIssues()
        #expect(store.issues.map(\.groupID) == ["grp-1", "grp-2"])
        #expect(store.query.hasMore)

        await store.loadNextPage()
        #expect(store.issues.map(\.groupID) == ["grp-1", "grp-2"])
        #expect(store.paginationError == .serverError(statusCode: 503, message: "unavailable"))

        await store.loadNextPage()
        #expect(store.paginationError == nil)
        #expect(store.issues.map(\.groupID) == ["grp-1", "grp-2", "grp-3", "grp-4"])
        #expect(store.query.hasMore)
    }

    private static func filteringService(for allIssues: [IssueGroup]) -> FakeIssueService {
        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            allIssues.filter { issue in
                if let status = query.status, issue.status != status {
                    return false
                }
                if let level = query.level, issue.level != level {
                    return false
                }
                if let service = query.service, issue.service != service {
                    return false
                }
                return true
            }
        }
        return fakeService
    }
}
