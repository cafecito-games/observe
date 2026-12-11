// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import Testing

@Suite("IssueDetailStore Trace Correlation Resolution")
struct IssueDetailTraceCorrelationTests {
    private static let referenceDate = Date(timeIntervalSince1970: 1_796_744_000)
    private static let longTraceID = "e2a853e5eeae4c9abee5e9b4cfd59301"

    @Test("Empty 200 trace bundle hides both drill-down rows and makes trace navigation a no-op")
    @MainActor
    func emptyTraceBundleHidesBothRows() async {
        let detail = Self.makeIssueDetail(traceID: Self.longTraceID)
        let traceService = FakeTraceService(
            traceResponse: .success(
                TraceBundle(traceID: Self.longTraceID, transactions: [], logs: [], events: [])
            )
        )
        let router = AppRouter(selectedTab: .issues)
        let store = Self.makeStore(detail: detail, traceService: traceService)

        await store.load()

        #expect(store.state.isLoaded)
        #expect(traceService.recordedTraceIDs == [Self.longTraceID])
        #expect(store.traceCorrelation == .empty(traceID: Self.longTraceID))
        #expect(!store.hasTraceLinks)
        #expect(store.traceLinkDestination == nil)

        store.openTrace(using: router)
        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.tracesPath.isEmpty)
        #expect(router.logsPath.isEmpty)
    }

    @Test("HTTP 404 notFound trace response is treated as empty without failing the Issue Detail screen")
    @MainActor
    func notFoundTraceTreatedAsEmptyWithoutFailingScreen() async {
        let detail = Self.makeIssueDetail(traceID: Self.longTraceID)
        let traceService = FakeTraceService.failing(with: .notFound(message: "trace not found"))
        let router = AppRouter(selectedTab: .issues)
        let store = Self.makeStore(detail: detail, traceService: traceService)

        await store.load()

        #expect(store.state.isLoaded)
        #expect(store.issue?.groupID == detail.issue.groupID)
        #expect(store.traceCorrelation == .empty(traceID: Self.longTraceID))
        #expect(!store.hasTraceLinks)
        #expect(store.traceLinkDestination == nil)

        store.openTrace(using: router)
        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.tracesPath.isEmpty)
        #expect(router.logsPath.isEmpty)
    }

    @Test("Events-only trace shows honest Open trace row and omits Logs for this trace")
    @MainActor
    func eventsOnlyTraceShowsOpenTraceAndOmitsLogs() async throws {
        let detail = Self.makeIssueDetail(traceID: Self.longTraceID)
        let correlatedEvent = Self.makeEvent(
            id: "evt-other-group",
            groupID: "dc2d4a5ed4ae4fcf",
            title: "add_child() failed",
            traceID: Self.longTraceID
        )
        let traceService = FakeTraceService(
            traceResponse: .success(
                TraceBundle(traceID: Self.longTraceID, transactions: [], logs: [], events: [correlatedEvent])
            )
        )
        let router = AppRouter(selectedTab: .issues)
        let store = Self.makeStore(detail: detail, traceService: traceService)

        await store.load()

        #expect(store.hasTraceLinks)
        let destination = try #require(store.traceLinkDestination)
        #expect(destination.hasOpenTraceLink)
        #expect(!destination.hasTraceLogsLink)
        #expect(destination.openTraceRow?.subtitle == "e2a853e5…d59301 · 1 correlated event, no spans")
        #expect(destination.traceLogsRow == nil)

        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.logsPath.isEmpty)

        store.openTrace(using: router)
        #expect(router.selectedTab == .traces)
        #expect(router.tracesPath == [.traceDetail(traceID: Self.longTraceID, timeRange: .last24Hours)])
    }

    @Test("Logs-only trace shows Logs for this trace with count and omits Open trace")
    @MainActor
    func logsOnlyTraceShowsLogsRowAndOmitsOpenTrace() async throws {
        let detail = Self.makeIssueDetail(traceID: Self.longTraceID)
        let traceService = FakeTraceService(
            traceResponse: .success(
                TraceBundle(
                    traceID: Self.longTraceID,
                    transactions: [],
                    logs: [
                        Self.makeLogRecord(id: 1, traceID: Self.longTraceID, body: "started request"),
                        Self.makeLogRecord(id: 2, traceID: Self.longTraceID, body: "failed query"),
                    ],
                    events: []
                )
            )
        )
        let router = AppRouter(selectedTab: .issues)
        let store = Self.makeStore(detail: detail, timeRange: .last1Hour, traceService: traceService)

        await store.load()

        #expect(store.hasTraceLinks)
        let destination = try #require(store.traceLinkDestination)
        #expect(!destination.hasOpenTraceLink)
        #expect(destination.hasTraceLogsLink)
        #expect(destination.traceLogsRow?.subtitle == "2 logs · last 1h")

        store.openTrace(using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.tracesPath.isEmpty)

        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .logs)
        #expect(
            router.logsPath == [
                .scoped(
                    LogScope(
                        timeRange: .last1Hour,
                        traceID: Self.longTraceID,
                        issueGroupID: detail.issue.groupID
                    )
                )
            ]
        )
    }

    @Test("Non-404 trace lookup failure and missing traceService fail closed without failing Issue Detail")
    @MainActor
    func traceFailureAndMissingServiceFailClosed() async {
        let detail = Self.makeIssueDetail(traceID: Self.longTraceID)
        let issueService = FakeIssueService(detailResponse: .success(detail))
        let reenrollmentTriggered = IssueTestFlag()

        let failingStore = IssueDetailStore(
            groupID: detail.issue.groupID,
            timeRange: .last24Hours,
            serverID: "srv-prod",
            issueService: issueService,
            traceService: FakeTraceService.failing(
                with: .serverError(statusCode: 503, message: "trace backend unavailable")
            ),
            onReenrollmentRequired: { _ in reenrollmentTriggered.setTrue() }
        )

        await failingStore.load()
        #expect(failingStore.state.isLoaded)
        #expect(failingStore.traceCorrelation == .unavailable(traceID: Self.longTraceID))
        #expect(!failingStore.hasTraceLinks)
        #expect(!reenrollmentTriggered.value)

        let noServiceStore = Self.makeStore(detail: detail, traceService: nil)
        await noServiceStore.load()
        #expect(noServiceStore.state.isLoaded)
        #expect(noServiceStore.latestEventTraceID == Self.longTraceID)
        #expect(noServiceStore.traceCorrelation == .none)
        #expect(!noServiceStore.hasTraceLinks)
    }

    @MainActor
    private static func makeStore(
        detail: IssueDetail,
        timeRange: TimeRange = .last24Hours,
        traceService: (any TraceService)?
    ) -> IssueDetailStore {
        IssueDetailStore(
            groupID: detail.issue.groupID,
            timeRange: timeRange,
            serverID: "srv-prod",
            issueService: FakeIssueService(detailResponse: .success(detail)),
            traceService: traceService
        )
    }

    private static func makeEvent(id: String, groupID: String, title: String, traceID: String?) -> EventRecord {
        EventRecord(
            eventID: id,
            groupID: groupID,
            timestamp: referenceDate,
            projectID: "1",
            level: .warning,
            title: title,
            traceID: traceID
        )
    }

    private static func makeIssueDetail(traceID: String?) -> IssueDetail {
        let event = makeEvent(
            id: "evt-1",
            groupID: "grp-lighting-budget",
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

    private static func makeLogRecord(id: Int64, traceID: String, body: String) -> LogRecord {
        LogRecord(
            recordID: id,
            timestamp: referenceDate,
            projectID: "1",
            level: .error,
            service: "api",
            traceID: traceID,
            body: body
        )
    }
}
