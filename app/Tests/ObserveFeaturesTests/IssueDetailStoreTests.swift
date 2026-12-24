// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueDetailStore Loading, Links & Recovery")
struct IssueDetailStoreTests {
    private static let serverURL = URL(string: "https://observe.example.com:8081")!
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)

    private static var utcCalendar: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        return calendar
    }

    @Test("Loads issue group, counts, event rate chart, latest event, and trace links from contract fixture")
    @MainActor
    func loadsContractFixtureDetail() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()
        let fakeTraceService = try FakeTraceService.populated()
        let now = fixture.issue.lastSeen.addingTimeInterval(15)

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last6Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            traceService: fakeTraceService,
            serverURL: Self.serverURL,
            now: { now },
            calendar: Self.utcCalendar,
            timeZone: .gmt
        )

        #expect(store.state.isIdle)
        await store.loadIfNeeded()

        #expect(fakeService.fetchIssueDetailCallCount == 1)
        #expect(fakeService.recordedDetailRequests.first?.groupID == fixture.issue.groupID)
        #expect(store.issue?.groupID == fixture.issue.groupID)
        #expect(store.counts?.totalEventsText == "1")
        #expect(store.counts?.firstSeenText == "15s ago")
        #expect(store.counts?.lastSeenText == "15s ago")
        #expect(store.eventRateSeries?.buckets.count == 24)
        #expect(store.eventRateSeries?.totalEventsIn24Hours == 1)
        #expect(store.latestEvent?.eventID == fixture.events.first?.eventID)
        #expect(store.latestEventExceptions.first?.frames.count == 5)
        #expect(!store.latestEventTags.isEmpty)
        #expect(store.hasTraceLinks)
        #expect(store.latestEventTraceID == "4b249cf4dce705a954ec4af56d2cf106")
    }

    @Test("Trace and trace-logs links carry active TimeRange when traceID is present")
    @MainActor
    func traceLinksCarryActiveWindow() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = try FakeIssueService.populated()
        let fakeTraceService = try FakeTraceService.populated()
        let router = AppRouter(selectedTab: .issues)

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last6Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            traceService: fakeTraceService
        )
        await store.load()

        #expect(store.hasTraceLinks)
        let destination = try #require(store.traceLinkDestination)
        #expect(destination.traceID == "4b249cf4dce705a954ec4af56d2cf106")
        #expect(destination.timeRange == .last6Hours)
        #expect(destination.logScope.traceID == "4b249cf4dce705a954ec4af56d2cf106")
        #expect(destination.logScope.timeRange == .last6Hours)
        #expect(destination.logScope.issueGroupID == fixture.issue.groupID)
        #expect(destination.openTraceRow?.subtitle == "4b249cf4…2cf106 · 2 spans · 1 event")
        #expect(destination.traceLogsRow?.subtitle == "2 logs · last 6h")

        store.openTrace(using: router)
        #expect(router.selectedTab == .traces)
        #expect(
            router.tracesPath == [
                .traceDetail(traceID: "4b249cf4dce705a954ec4af56d2cf106", timeRange: .last6Hours)
            ]
        )

        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .logs)
        #expect(
            router.logsPath == [
                .scoped(
                    LogScope(
                        timeRange: .last6Hours,
                        traceID: "4b249cf4dce705a954ec4af56d2cf106",
                        issueGroupID: fixture.issue.groupID
                    )
                )
            ]
        )
    }

    @Test("Missing or blank trace ID hides both links and makes trace navigation a no-op")
    @MainActor
    func missingTraceIDHidesLinks() async {
        let eventWithoutTrace = EventRecord(
            eventID: "evt-no-trace",
            groupID: "grp-no-trace",
            timestamp: Self.referenceDate,
            projectID: "1",
            level: .error,
            title: "Panic without trace",
            traceID: nil
        )
        let issueWithoutTrace = IssueGroup(
            groupID: "grp-no-trace",
            projectID: "1",
            status: .unresolved,
            level: .error,
            title: "Panic without trace",
            firstSeen: Self.referenceDate,
            lastSeen: Self.referenceDate,
            eventCount: 3,
            lastEventID: eventWithoutTrace.eventID
        )
        let service = FakeIssueService(
            detailResponse: .success(IssueDetail(issue: issueWithoutTrace, events: [eventWithoutTrace]))
        )
        let router = AppRouter(selectedTab: .issues)
        let store = IssueDetailStore(
            groupID: issueWithoutTrace.groupID,
            timeRange: .last1Hour,
            serverID: "srv-prod",
            issueService: service
        )

        await store.load()

        #expect(!store.hasTraceLinks)
        #expect(store.traceLinkDestination == nil)
        store.openTrace(using: router)
        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.tracesPath.isEmpty)
        #expect(router.logsPath.isEmpty)
    }

    @Test("Load failure recovers on retry, refresh invalidates cache, and unauthorized notifies re-enrolment")
    @MainActor
    func errorRetryRefreshAndReenrollment() async throws {
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let fakeService = FakeIssueService(
            detailResponse: .failure(.unreachable(message: "offline"))
        )
        let reenrollmentCaptured = IssueTestFlag()

        let store = IssueDetailStore(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: fakeService,
            serverURL: Self.serverURL,
            onReenrollmentRequired: { _ in
                reenrollmentCaptured.setTrue()
            }
        )

        await store.load()
        #expect(store.state == .failed(.unreachable(message: "offline")))
        #expect(!reenrollmentCaptured.value)

        fakeService.setDetailResponse(.success(fixture))
        await store.retry()
        #expect(store.issue?.groupID == fixture.issue.groupID)

        await store.refresh()
        #expect(fakeService.invalidateCacheCallCount == 1)
        #expect(store.issue?.groupID == fixture.issue.groupID)
        #expect(!store.isRefreshing)

        fakeService.setDetailResponse(.failure(.unauthorized(message: "token revoked")))
        await store.load()
        #expect(store.state == .failed(.unauthorized(message: "token revoked")))
        #expect(reenrollmentCaptured.value)
    }

    @Test("IssueDetailView and IssueDetailPlaceholderView instantiate cleanly from shell context")
    @MainActor
    func viewsInstantiateCleanlyFromShellContext() throws {
        let harness = try ShellTestHarness()
        defer { harness.cleanup() }

        _ = try harness.enrollServer(
            displayName: "Prod",
            url: ShellTestHarness.prodURL,
            token: "obs_tok_prod",
            fingerprintHex: String(repeating: "b", count: 64)
        )
        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())
        let fixture = try ObserveContractFixtures.populatedIssueDetail()
        let bookmarkContainer = try IssueBookmarkModelContainerFactory.makeContainer(inMemory: true)
        let bookmarkStore = SwiftDataIssueBookmarkStore(modelContainer: bookmarkContainer)

        let detailView = IssueDetailView(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            context: context,
            bookmarkStore: bookmarkStore
        )
        let placeholder = IssueDetailPlaceholderView(
            groupID: fixture.issue.groupID,
            timeRange: .last24Hours,
            context: context
        )
        _ = detailView.body
        _ = placeholder.body
    }
}
