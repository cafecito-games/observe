// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueDetailStore Trace Correlation Concurrency & Lifecycle")
struct IssueDetailTraceConcurrencyTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)
    private static let firstTraceID = "e2a853e5eeae4c9abee5e9b4cfd59301"
    private static let secondTraceID = "7b176d0b112233445566778899aabbcc"

    @Test("In-flight trace lookup does not block Issue Detail and avoids flashing dead links before resolution")
    @MainActor
    func inFlightTraceDoesNotBlockIssueOrFlashLinks() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let populatedTrace = try ObserveContractFixtures.populatedTrace()
        let traceGate = FakeSuspensionGate()
        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last6Hours,
            serverID: "srv-prod",
            issueService: try FakeIssueService.populated(),
            traceService: FakeTraceService(traceResponse: .success(populatedTrace), delay: .gate(traceGate))
        )

        let loadTask = Task { await store.load() }
        await traceGate.waitUntilArrivals(atLeast: 1)

        #expect(store.state.isLoaded)
        #expect(store.issue?.groupID == fixture.issue.groupID)
        #expect(store.traceCorrelation == .loading(traceID: populatedTrace.traceID))
        #expect(!store.hasTraceLinks)

        traceGate.open()
        await loadTask.value

        let destination = try #require(store.traceLinkDestination)
        #expect(destination.openTraceRow?.subtitle == "4b249cf4…2cf106 · 2 spans · 1 event")
        #expect(destination.traceLogsRow?.subtitle == "2 logs · last 6h")
    }

    @Test("Out-of-order refresh ignores stale trace responses and invalidates trace cache")
    @MainActor
    func outOfOrderRefreshIgnoresStaleTraceResponse() async throws {
        let firstDetail = Self.makeIssueDetail(traceID: Self.firstTraceID)
        let secondDetail = Self.makeIssueDetail(traceID: Self.secondTraceID)
        let issueService = FakeIssueService(detailResponse: .success(firstDetail))
        let firstTraceStarted = IssueTestSignal()
        let releaseFirstTrace = IssueTestSignal()
        let traceService = Self.makeRacingTraceService(
            groupID: secondDetail.issue.groupID,
            firstTraceStarted: firstTraceStarted,
            releaseFirstTrace: releaseFirstTrace
        )
        let store = IssueDetailStore(
            groupID: firstDetail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: issueService,
            traceService: traceService
        )

        let firstLoad = Task { await store.load() }
        await firstTraceStarted.wait()

        issueService.setDetailResponse(.success(secondDetail))
        await store.refresh()

        releaseFirstTrace.signal()
        await firstLoad.value

        #expect(traceService.invalidateCacheCallCount == 1)
        let destination = try #require(store.traceLinkDestination)
        #expect(destination.traceID == Self.secondTraceID)
        #expect(destination.hasOpenTraceLink)
        #expect(!destination.hasTraceLogsLink)
        #expect(destination.openTraceRow?.subtitle == "7b176d0b…aabbcc · 1 correlated event, no spans")
    }

    @Test("cancelPendingWork cancels in-flight trace lookup and loadIfNeeded recovers on reappear")
    @MainActor
    func cancelPendingWorkAndRecoverOnReappear() async throws {
        let detail = Self.makeIssueDetail(traceID: Self.firstTraceID)
        let firstGate = FakeSuspensionGate()
        let traceService = FakeTraceService(
            traceResponse: .success(
                TraceBundle(traceID: Self.firstTraceID, transactions: [], logs: [], events: [detail.events[0]])
            ),
            delay: .gate(firstGate)
        )
        let store = IssueDetailStore(
            groupID: detail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: FakeIssueService(detailResponse: .success(detail)),
            traceService: traceService
        )

        let initialLoad = Task { await store.loadIfNeeded() }
        await firstGate.waitUntilArrivals(atLeast: 1)

        store.cancelPendingWork()
        await initialLoad.value

        #expect(store.state.isLoaded)
        #expect(!store.hasTraceLinks)

        traceService.setDelay(.none)
        await store.loadIfNeeded()

        #expect(traceService.fetchTraceCallCount == 2)
        let destination = try #require(store.traceLinkDestination)
        #expect(destination.openTraceRow?.subtitle == "e2a853e5…d59301 · 1 correlated event, no spans")
    }

    @Test("Status mutation during an in-flight trace lookup does not leave trace correlation stuck loading")
    @MainActor
    func statusMutationWhileTraceInFlightPreservesTraceResolution() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let populatedTrace = try ObserveContractFixtures.populatedTrace()
        let traceGate = FakeSuspensionGate()
        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last6Hours,
            serverID: "srv-prod",
            issueService: try FakeIssueService.populated(),
            traceService: FakeTraceService(traceResponse: .success(populatedTrace), delay: .gate(traceGate))
        )

        let loadTask = Task { await store.load() }
        await traceGate.waitUntilArrivals(atLeast: 1)

        _ = await store.resolve()
        #expect(store.issue?.status == .resolved)

        traceGate.open()
        await loadTask.value

        #expect(store.issue?.status == .resolved)
        let destination = try #require(store.traceLinkDestination)
        #expect(destination.hasOpenTraceLink)
        #expect(destination.hasTraceLogsLink)
    }

    @Test("Same-trace refresh keeps resolved links visible while reloading and clears when trace empties")
    @MainActor
    func sameTraceRefreshPreservesLinksWithoutFlickerUntilResolved() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let populatedTrace = try ObserveContractFixtures.populatedTrace()
        let traceService = FakeTraceService(traceResponse: .success(populatedTrace))
        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last6Hours,
            serverID: "srv-prod",
            issueService: try FakeIssueService.populated(),
            traceService: traceService
        )

        await store.load()
        #expect(store.traceLinkDestination?.openTraceRow?.subtitle == "4b249cf4…2cf106 · 2 spans · 1 event")

        let refreshGate = FakeSuspensionGate()
        traceService.setDelay(.gate(refreshGate))
        traceService.setTraceResponse(.failure(.notFound(message: "expired")))

        let refreshTask = Task { await store.refresh() }
        await refreshGate.waitUntilArrivals(atLeast: 1)

        #expect(store.hasTraceLinks)
        #expect(store.traceLinkDestination?.traceID == populatedTrace.traceID)

        refreshGate.open()
        await refreshTask.value

        #expect(store.traceCorrelation == .empty(traceID: populatedTrace.traceID))
        #expect(!store.hasTraceLinks)
    }

    @Test("Mutation invalidating an overlapping refresh does not orphan an in-flight initial trace lookup")
    @MainActor
    func mutationInvalidatingRefreshPreservesInitialTraceLookup() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let populatedTrace = try ObserveContractFixtures.populatedTrace()
        let issueService = try FakeIssueService.populated()
        let traceGate = FakeSuspensionGate()
        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last6Hours,
            serverID: "srv-prod",
            issueService: issueService,
            traceService: FakeTraceService(traceResponse: .success(populatedTrace), delay: .gate(traceGate))
        )

        let loadTask = Task { await store.load() }
        await traceGate.waitUntilArrivals(atLeast: 1)

        let refreshEntered = IssueTestSignal()
        let releaseRefresh = IssueTestSignal()
        issueService.setDetailHandler { _ in
            refreshEntered.signal()
            await releaseRefresh.wait()
            return fixture
        }

        let refreshTask = Task { await store.refresh() }
        await refreshEntered.wait()

        _ = await store.resolve()
        releaseRefresh.signal()
        traceGate.open()
        await refreshTask.value
        await loadTask.value

        #expect(store.issue?.status == .resolved)
        #expect(store.hasTraceLinks)
        #expect(store.traceLinkDestination?.traceID == populatedTrace.traceID)
    }

    @Test("GitHub 409 conflict refresh triggers trace resolution when the latest event trace ID changes")
    @MainActor
    func conflictRefreshWithNewTraceIDResolvesNewTrace() async throws {
        let firstDetail = Self.makeIssueDetail(traceID: Self.firstTraceID)
        let secondDetail = Self.makeIssueDetail(traceID: Self.secondTraceID)
        let traceService = FakeTraceService(
            traceResponse: .success(
                TraceBundle(traceID: Self.secondTraceID, transactions: [], logs: [], events: secondDetail.events)
            )
        )
        let store = IssueDetailStore(
            groupID: firstDetail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: FakeIssueService(detailResponse: .success(firstDetail)),
            traceService: traceService
        )

        await store.load()
        store.applyRefreshedDetailFromConflict(secondDetail)
        for _ in 0..<100 where store.traceCorrelation.isLoading {
            try await Task.sleep(for: .milliseconds(10))
        }

        let destination = try #require(store.traceLinkDestination)
        #expect(destination.traceID == Self.secondTraceID)
        #expect(destination.openTraceRow?.subtitle == "7b176d0b…aabbcc · 1 correlated event, no spans")
    }
}

extension IssueDetailTraceConcurrencyTests {
    private static func makeRacingTraceService(
        groupID: String,
        firstTraceStarted: IssueTestSignal,
        releaseFirstTrace: IssueTestSignal
    ) -> FakeTraceService {
        let traceService = FakeTraceService()
        traceService.setTraceHandler { traceID in
            if traceID == firstTraceID {
                firstTraceStarted.signal()
                await releaseFirstTrace.wait()
                return TraceBundle(
                    traceID: firstTraceID,
                    transactions: [],
                    logs: [
                        LogRecord(
                            recordID: 99,
                            timestamp: referenceDate,
                            projectID: "1",
                            level: .error,
                            service: "api",
                            traceID: firstTraceID,
                            body: "stale"
                        )
                    ],
                    events: []
                )
            }
            return TraceBundle(
                traceID: secondTraceID,
                transactions: [],
                logs: [],
                events: [
                    EventRecord(
                        eventID: "evt-fresh",
                        groupID: groupID,
                        timestamp: referenceDate,
                        projectID: "1",
                        level: .warning,
                        title: "Fresh correlated event",
                        traceID: secondTraceID
                    )
                ]
            )
        }
        return traceService
    }

    private static func makeIssueDetail(traceID: String?) -> IssueDetail {
        let event = EventRecord(
            eventID: "evt-1",
            groupID: "grp-lighting-budget",
            timestamp: referenceDate,
            projectID: "1",
            level: .warning,
            title: "[LightingBudget] shadow budget of 48 reached",
            traceID: traceID
        )
        let issue = IssueGroup(
            groupID: "grp-lighting-budget",
            projectID: "1",
            status: .unresolved,
            level: .warning,
            title: "[LightingBudget] shadow budget of 48 reached",
            firstSeen: referenceDate.addingTimeInterval(-600),
            lastSeen: referenceDate,
            eventCount: 8,
            lastEventID: event.eventID
        )
        return IssueDetail(issue: issue, events: [event])
    }
}
