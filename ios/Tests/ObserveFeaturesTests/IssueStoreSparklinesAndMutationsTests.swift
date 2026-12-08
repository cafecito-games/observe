// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueStore Sparklines & Optimistic Status Mutations")
struct IssueStoreSparklinesAndMutationsTests {
    @Test("Sparklines are fetched for visible rows only and cached without duplicate fetches")
    @MainActor
    func sparklinesFetchedForVisibleRowsOnly() async {
        let issues = (1...5).map { index in
            IssueTestFixtures.makeIssue(groupID: "grp-\(index)", lastSeenOffset: TimeInterval(-index * 60))
        }
        let fakeService = FakeIssueService(issuesResponse: .success(issues))
        fakeService.setDetailHandler { request in
            let issue = issues.first(where: { $0.groupID == request.groupID }) ?? issues[0]
            let events = [
                IssueTestFixtures.makeEvent(id: "e1-\(request.groupID)", groupID: request.groupID, offset: -600),
                IssueTestFixtures.makeEvent(id: "e2-\(request.groupID)", groupID: request.groupID, offset: -7_200),
            ]
            return IssueDetail(issue: issue, events: events)
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)
        await store.loadIssues()
        #expect(fakeService.fetchIssueDetailCallCount == 0)

        store.rowDidAppear(groupID: "grp-1")
        store.rowDidAppear(groupID: "grp-2")
        await store.waitForSparklineLoad(for: "grp-1")
        await store.waitForSparklineLoad(for: "grp-2")

        #expect(fakeService.recordedDetailRequests.map(\.groupID).sorted() == ["grp-1", "grp-2"])
        #expect(store.sparklines["grp-3"] == nil)
        #expect(store.sparklines["grp-4"] == nil)
        #expect(store.sparklines["grp-5"] == nil)

        if case .loaded(let series) = store.sparklines["grp-1"] {
            #expect(series.totalEventsIn24Hours == 2)
            #expect(series.points.count == IssueSparklineBuilder.defaultBucketCount)
        } else {
            Issue.record("Expected loaded sparkline for grp-1")
        }

        // Re-appearing a cached row does not trigger a duplicate fetch.
        store.rowDidAppear(groupID: "grp-1")
        await store.waitForSparklineLoad(for: "grp-1")
        #expect(fakeService.fetchIssueDetailCallCount == 2)

        // Pull-to-refresh invalidates cache and refreshes sparklines for currently visible rows only.
        store.rowDidDisappear(groupID: "grp-2")
        fakeService.resetRecordedCalls()
        await store.refresh()
        await store.waitForSparklineLoad(for: "grp-1")

        #expect(fakeService.invalidateCacheCallCount == 1)
        #expect(fakeService.recordedDetailRequests.map(\.groupID) == ["grp-1"])
        #expect(store.sparklines["grp-2"] == nil)
    }

    @Test("Sparkline failure marks only that row failed without disturbing loaded issues")
    @MainActor
    func sparklineFailureIsIsolatedToRow() async {
        let issue = IssueTestFixtures.makeIssue(groupID: "grp-fail")
        let fakeService = FakeIssueService(
            issuesResponse: .success([issue]),
            detailResponse: .failure(.serverError(statusCode: 500, message: "boom"))
        )
        let store = IssueTestFixtures.makeStore(service: fakeService)

        await store.loadIssues()
        store.rowDidAppear(groupID: "grp-fail")
        await store.waitForSparklineLoad(for: "grp-fail")

        #expect(store.state == .loaded([issue]))
        #expect(store.sparklines["grp-fail"] == .failed)
    }

    @Test("Optimistic resolve removes row immediately, exposes undo banner, and undo restores exact position")
    @MainActor
    func optimisticResolveSuccessAndUndo() async {
        let issueA = IssueTestFixtures.makeIssue(groupID: "grp-a", title: "Issue A", lastSeenOffset: -60)
        let issueB = IssueTestFixtures.makeIssue(groupID: "grp-b", title: "Issue B", lastSeenOffset: -120)
        let issueC = IssueTestFixtures.makeIssue(groupID: "grp-c", title: "Issue C", lastSeenOffset: -180)

        let patchStarted = IssueTestSignal()
        let patchRelease = IssueTestSignal()
        let fakeService = FakeIssueService(issuesResponse: .success([issueA, issueB, issueC]))
        fakeService.setUpdateStatusHandler { request in
            if request.status == .resolved {
                patchStarted.signal()
                await patchRelease.wait()
            }
            return IssueTestFixtures.makeIssue(groupID: request.groupID, status: request.status, title: "Issue B")
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)
        await store.loadIssues()

        let resolveTask = Task { await store.resolve(issueB) }
        await patchStarted.wait()

        #expect(store.issues.map(\.groupID) == ["grp-a", "grp-c"])
        #expect(store.undoBanner?.issue.groupID == "grp-b")
        #expect(store.undoBanner?.appliedStatus == .resolved)
        #expect(store.inFlightMutationGroupIDs.contains("grp-b"))

        patchRelease.signal()
        let result = await resolveTask.value
        if case .failure(let error) = result {
            Issue.record("Unexpected resolve failure: \(error)")
        }

        #expect(store.issues.map(\.groupID) == ["grp-a", "grp-c"])
        #expect(store.mutationErrorBanner == nil)
        #expect(!store.inFlightMutationGroupIDs.contains("grp-b"))

        let undoResult = await store.undoLastStatusChange()
        #expect(undoResult != nil)
        #expect(store.issues.map(\.groupID) == ["grp-a", "grp-b", "grp-c"])
        #expect(store.undoBanner == nil)
        #expect(
            fakeService.recordedStatusUpdates == [
                .init(groupID: "grp-b", status: .resolved),
                .init(groupID: "grp-b", status: .unresolved),
            ]
        )
    }

    @Test("Optimistic ignore and reopen send matching status updates")
    @MainActor
    func optimisticIgnoreAndReopen() async {
        let unresolved = IssueTestFixtures.makeIssue(groupID: "grp-1", status: .unresolved)
        let resolved = IssueTestFixtures.makeIssue(groupID: "grp-2", status: .resolved)

        let fakeService = FakeIssueService()
        fakeService.setIssuesHandler { query in
            query.status == .resolved ? [resolved] : [unresolved]
        }
        fakeService.setUpdateStatusHandler { request in
            IssueTestFixtures.makeIssue(groupID: request.groupID, status: request.status)
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)
        await store.loadIssues()

        _ = await store.ignore(unresolved)
        #expect(store.issues.isEmpty)
        #expect(store.undoBanner?.appliedStatus == .ignored)
        #expect(fakeService.recordedStatusUpdates.last == .init(groupID: "grp-1", status: .ignored))

        await store.selectStatus(.resolved)
        #expect(store.issues.map(\.groupID) == ["grp-2"])

        _ = await store.reopen(resolved)
        #expect(store.issues.isEmpty)
        #expect(store.undoBanner?.appliedStatus == .unresolved)
        #expect(fakeService.recordedStatusUpdates.last == .init(groupID: "grp-2", status: .unresolved))
    }

    @Test("Failed optimistic resolve rolls back row to exact prior position and surfaces error message")
    @MainActor
    func optimisticResolveFailureRollsBackToExactPositionWithErrorMessage() async {
        let issueA = IssueTestFixtures.makeIssue(groupID: "grp-a", title: "TimeoutError", lastSeenOffset: -60)
        let issueB = IssueTestFixtures.makeIssue(groupID: "grp-b", title: "NullPointer in cart", lastSeenOffset: -120)
        let issueC = IssueTestFixtures.makeIssue(groupID: "grp-c", title: "Rate limited", lastSeenOffset: -180)

        let patchStarted = IssueTestSignal()
        let patchRelease = IssueTestSignal()
        let fakeService = FakeIssueService(issuesResponse: .success([issueA, issueB, issueC]))
        fakeService.setUpdateStatusHandler { _ in
            patchStarted.signal()
            await patchRelease.wait()
            throw ObserveError.serverError(statusCode: 500, message: "database locked")
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)
        await store.loadIssues()

        let resolveTask = Task { await store.resolve(issueB) }
        await patchStarted.wait()

        #expect(store.issues.map(\.groupID) == ["grp-a", "grp-c"])

        patchRelease.signal()
        let result = await resolveTask.value
        if case .success = result {
            Issue.record("Expected resolve to fail")
        }

        #expect(store.issues.map(\.groupID) == ["grp-a", "grp-b", "grp-c"])
        #expect(store.issues[1] == issueB)
        #expect(store.undoBanner == nil)

        let errorBanner = try? #require(store.mutationErrorBanner)
        #expect(errorBanner?.groupID == "grp-b")
        #expect(errorBanner?.title == "Could not resolve issue")
        #expect(errorBanner?.message.contains("NullPointer in cart") == true)
        #expect(errorBanner?.error == .serverError(statusCode: 500, message: "database locked"))
    }

    @Test("Concurrent optimistic failures restore all rows in their exact original order")
    @MainActor
    func concurrentOptimisticFailuresRestoreExactOrder() async {
        let issueA = IssueTestFixtures.makeIssue(groupID: "grp-a", title: "A", lastSeenOffset: -60)
        let issueB = IssueTestFixtures.makeIssue(groupID: "grp-b", title: "B", lastSeenOffset: -120)
        let issueC = IssueTestFixtures.makeIssue(groupID: "grp-c", title: "C", lastSeenOffset: -180)

        let gateA = IssueTestSignal()
        let gateB = IssueTestSignal()
        let startedA = IssueTestSignal()
        let startedB = IssueTestSignal()

        let fakeService = FakeIssueService(issuesResponse: .success([issueA, issueB, issueC]))
        fakeService.setUpdateStatusHandler { request in
            if request.groupID == "grp-a" {
                startedA.signal()
                await gateA.wait()
            } else if request.groupID == "grp-b" {
                startedB.signal()
                await gateB.wait()
            }
            throw ObserveError.unreachable(message: "network dropped")
        }

        let store = IssueTestFixtures.makeStore(service: fakeService)
        await store.loadIssues()

        let taskB = Task { await store.resolve(issueB) }
        await startedB.wait()
        let taskA = Task { await store.ignore(issueA) }
        await startedA.wait()

        #expect(store.issues.map(\.groupID) == ["grp-c"])

        gateB.signal()
        _ = await taskB.value
        #expect(store.issues.map(\.groupID) == ["grp-b", "grp-c"])

        gateA.signal()
        _ = await taskA.value
        #expect(store.issues.map(\.groupID) == ["grp-a", "grp-b", "grp-c"])
    }

    @Test("Failed undo rolls back the optimistic restoration and surfaces undo error banner")
    @MainActor
    func failedUndoRollsBackAndShowsErrorBanner() async {
        let issue = IssueTestFixtures.makeIssue(groupID: "grp-undo", title: "Crash in renderer")
        let fakeService = FakeIssueService(issuesResponse: .success([issue]))
        fakeService.enqueueUpdateStatusResponse(
            .success(IssueTestFixtures.makeIssue(groupID: "grp-undo", status: .resolved, title: "Crash in renderer"))
        )
        fakeService.enqueueUpdateStatusResponse(.failure(.serverError(statusCode: 502, message: "bad gateway")))

        let store = IssueTestFixtures.makeStore(service: fakeService)
        await store.loadIssues()

        _ = await store.resolve(issue)
        #expect(store.issues.isEmpty)
        #expect(store.undoBanner != nil)

        _ = await store.undoLastStatusChange()
        #expect(store.issues.isEmpty)
        #expect(store.mutationErrorBanner?.title == "Could not undo status change")
        #expect(store.mutationErrorBanner?.message.contains("Crash in renderer") == true)
    }
}
