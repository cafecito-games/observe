// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@Suite("Trace Correlated Events Builder & Presentation")
@MainActor
struct TraceCorrelatedEventsTests {
    @Test("Preserves correlated events when a trace has zero transactions or spans")
    func preservesCorrelatedEventsWithoutSpans() throws {
        let traceID = "e2a853e5eeae4c9abee5e9b4cfd59301"
        let eventTime = Date(timeIntervalSince1970: 1_796_986_190)
        let event = EventRecord(
            eventID: "7528f8890682417bbe70846b66225632",
            groupID: "dc2d4a5ed4ae4fcf",
            timestamp: eventTime,
            projectID: "game-client",
            level: .error,
            service: "game-client",
            environment: "testflight",
            release: "uzir-client@0.1.0+584.9a1657e4d",
            title: "ERROR: Parent node is busy setting up children, `add_child()` failed.",
            culprit: "scene_tree.gd:add_child",
            traceID: traceID
        )
        let bundle = TraceBundle(traceID: traceID, transactions: [], logs: [], events: [event])

        let waterfall = TraceWaterfallBuilder.build(from: bundle)

        #expect(waterfall.hasSpans == false)
        #expect(waterfall.hasCorrelatedEvents == true)
        #expect(waterfall.displayMode == .correlatedEventsOnly)
        #expect(waterfall.totalEventCount == 1)
        #expect(waterfall.totalLogCount == 0)
        #expect(waterfall.totalDurationMilliseconds == 0)
        #expect(waterfall.startTimestamp == eventTime)
        #expect(waterfall.endTimestamp == eventTime)
        #expect(waterfall.serviceLegend.isEmpty)
        #expect(waterfall.defaultSelectedSpanID == nil)

        let preserved = try #require(waterfall.correlatedEvents.first)
        #expect(preserved.id == event.eventID)
        #expect(preserved.groupID == event.groupID)
        #expect(preserved.timestamp == eventTime)
        #expect(preserved.level == .error)
        #expect(preserved.title == event.title)
        #expect(preserved.service == "game-client")
        #expect(preserved.culprit == "scene_tree.gd:add_child")
        #expect(preserved.environment == "testflight")
        #expect(preserved.release == "uzir-client@0.1.0+584.9a1657e4d")
        #expect(preserved.canOpenIssue == true)
    }

    @Test("Orders correlated events chronologically and deduplicates by eventID")
    func ordersAndDeduplicatesCorrelatedEvents() {
        let traceID = "trace-events-ordering"
        let baseDate = TraceTestSupport.baseDate
        let events = [
            EventRecord(
                eventID: "evt-b",
                groupID: "grp-2",
                timestamp: baseDate.addingTimeInterval(2.5),
                projectID: "1",
                level: .warning,
                title: "Second event",
                traceID: traceID
            ),
            EventRecord(
                eventID: "evt-b",
                groupID: "grp-duplicate",
                timestamp: baseDate.addingTimeInterval(9.0),
                projectID: "1",
                level: .fatal,
                title: "Duplicate should be ignored",
                traceID: traceID
            ),
            EventRecord(
                eventID: "evt-c",
                groupID: "grp-3",
                timestamp: baseDate.addingTimeInterval(2.5),
                projectID: "1",
                level: .fatal,
                title: "Tie-break third event",
                traceID: traceID
            ),
            EventRecord(
                eventID: "evt-a",
                groupID: "grp-1",
                timestamp: baseDate.addingTimeInterval(1.0),
                projectID: "1",
                level: .info,
                title: "First event",
                traceID: traceID
            ),
        ]

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [], logs: [], events: events)
        )

        #expect(waterfall.correlatedEvents.map(\.eventID) == ["evt-a", "evt-b", "evt-c"])
        #expect(waterfall.totalEventCount == 3)
        #expect(waterfall.startTimestamp == baseDate.addingTimeInterval(1.0))
        #expect(waterfall.endTimestamp == baseDate.addingTimeInterval(2.5))
    }

    @Test("Normalizes fallback titles, blank group IDs, and embedded span IDs")
    func normalizesFallbackTitlesAndMetadata() throws {
        let traceID = "trace-events-fallbacks"
        let baseDate = TraceTestSupport.baseDate
        let events = [
            EventRecord(
                eventID: "evt-1",
                groupID: "   ",
                timestamp: baseDate,
                projectID: "1",
                level: .info,
                title: "",
                exceptionType: "AssetLoadNotice",
                traceID: traceID,
                payload: ["contexts": .object(["trace": .object(["span_id": .string("span-123")])])]
            ),
            EventRecord(
                eventID: "evt-2",
                groupID: " grp-2 ",
                timestamp: baseDate.addingTimeInterval(1),
                projectID: "1",
                level: .warning,
                service: "  worker  ",
                title: "   ",
                exceptionValue: "Queue backpressure exceeded",
                traceID: traceID
            ),
            EventRecord(
                eventID: "evt-3",
                groupID: "grp-3",
                timestamp: baseDate.addingTimeInterval(2),
                projectID: "1",
                level: .fatal,
                title: "",
                traceID: traceID
            ),
        ]

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [], logs: [], events: events)
        )

        let first = try #require(waterfall.correlatedEvents.first)
        #expect(first.title == "AssetLoadNotice")
        #expect(first.groupID.isEmpty)
        #expect(first.canOpenIssue == false)
        #expect(first.spanID == "span-123")

        #expect(waterfall.correlatedEvents[1].title == "Queue backpressure exceeded")
        #expect(waterfall.correlatedEvents[1].service == "worker")
        #expect(waterfall.correlatedEvents[1].groupID == "grp-2")
        #expect(waterfall.correlatedEvents[2].title == "Untitled event")
    }

    @Test("Preserves correlated events on traces that also contain spans")
    func preservesCorrelatedEventsAlongsideSpans() {
        let fixture = TraceTestSupport.makeCheckoutFixture()
        let waterfall = TraceWaterfallBuilder.build(from: fixture.bundle)

        #expect(waterfall.displayMode == .waterfall)
        #expect(waterfall.hasSpans == true)
        #expect(waterfall.hasCorrelatedEvents == true)
        #expect(waterfall.correlatedEvents.count == 1)
        #expect(waterfall.correlatedEvents.first?.eventID == "err-evt-1")
        #expect(waterfall.correlatedEvents.first?.groupID == "grp-pg-timeout")
        #expect(waterfall.correlatedEvents.first?.spanID == "span-pg-err")
    }

    @Test("Distinguishes logs-only no-spans traces from genuinely empty traces")
    func distinguishesLogsOnlyFromGenuinelyEmptyTraces() {
        let traceID = "a1b2c3d4e5f60708090a0b0c0d0e0f10"
        let singleLog = LogRecord(
            recordID: 1,
            timestamp: TraceTestSupport.baseDate,
            projectID: "1",
            level: .error,
            service: "game-client",
            traceID: traceID,
            body: "socket closed"
        )

        let logsOnlyWaterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [], logs: [singleLog], events: [])
        )
        #expect(logsOnlyWaterfall.displayMode == .logsOnlyEmptySpans)
        let logsOnlyCopy = TraceCorrelatedEventPresentation.emptyStateCopy(for: logsOnlyWaterfall)
        #expect(logsOnlyCopy.title == "No spans recorded")
        #expect(logsOnlyCopy.subtitle.contains("1 correlated log exists"))
        #expect(logsOnlyCopy.actionTitle == "View trace logs")

        let emptyWaterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [], logs: [], events: [])
        )
        #expect(emptyWaterfall.displayMode == .empty)
        let emptyCopy = TraceCorrelatedEventPresentation.emptyStateCopy(for: emptyWaterfall)
        #expect(emptyCopy.title == "No trace data found")
        #expect(emptyCopy.subtitle.contains("spans, events, or logs"))
        #expect(emptyCopy.subtitle.contains("queried window"))
        #expect(emptyCopy.actionTitle == "Refresh")
    }

    @Test("Formats event timestamps, level presentation, and header labels deterministically")
    func formatsEventTimestampsAndPresentationCopy() throws {
        let gmt = try #require(TimeZone(secondsFromGMT: 0))
        let eventDate = Date(timeIntervalSince1970: 1_765_200_590)  // 2025-12-08 13:29:50 UTC
        let recentFormatted = TraceWaterfallBuilder.formatEventTimestamp(
            eventDate,
            relativeTo: eventDate.addingTimeInterval(120),
            timeZone: gmt
        )
        #expect(recentFormatted == "13:29:50 · 2m ago")

        let oldFormatted = TraceWaterfallBuilder.formatEventTimestamp(
            eventDate,
            relativeTo: eventDate.addingTimeInterval(10 * 86_400),
            timeZone: gmt
        )
        #expect(oldFormatted == "Dec 8 · 13:29:50")

        #expect(TraceCorrelatedEventPresentation.eventCountLabel(1) == "1 correlated event")
        #expect(TraceCorrelatedEventPresentation.eventCountLabel(3) == "3 correlated events")
        #expect(TraceCorrelatedEventPresentation.viewTraceLogsTitle(logCount: 1) == "View trace logs (1)")
        #expect(TraceCorrelatedEventPresentation.viewTraceLogsTitle(logCount: 4) == "View trace logs (4)")
        #expect(TraceCorrelatedEventPresentation.severity(for: .fatal) == .critical)
        #expect(TraceCorrelatedEventPresentation.severity(for: .error) == .critical)
        #expect(TraceCorrelatedEventPresentation.severity(for: .warning) == .warning)
        #expect(TraceCorrelatedEventPresentation.severity(for: .info) == .neutral)
        #expect(TraceCorrelatedEventPresentation.severity(for: .debug) == .neutral)
        #expect(TraceCorrelatedEventPresentation.levelBadgeLabel(for: .error) == "ERROR")
    }
}

@Suite("Trace Correlated Events Store & Failure Guidance")
@MainActor
struct TraceCorrelatedEventsStoreTests {
    private static func makeEventsAndLogBundle(traceID: String) -> TraceBundle {
        TraceBundle(
            traceID: traceID,
            transactions: [],
            logs: [
                LogRecord(
                    recordID: 9,
                    timestamp: TraceTestSupport.baseDate,
                    projectID: "1",
                    level: .warn,
                    traceID: traceID,
                    body: "retry scheduled"
                )
            ],
            events: [
                EventRecord(
                    eventID: "evt-1",
                    groupID: "dc2d4a5ed4ae4fcf",
                    timestamp: TraceTestSupport.baseDate,
                    projectID: "1",
                    level: .error,
                    service: "game-client",
                    title: "Parent node is busy",
                    traceID: traceID
                ),
                EventRecord(
                    eventID: "evt-ungrouped",
                    groupID: "",
                    timestamp: TraceTestSupport.baseDate.addingTimeInterval(1),
                    projectID: "1",
                    level: .info,
                    title: "Diagnostic breadcrumb",
                    traceID: traceID
                ),
            ]
        )
    }

    @Test("Navigates from correlated events to issue detail and opens scoped trace logs")
    func storeNavigatesCorrelatedEventsAndLogs() async throws {
        let traceID = "e2a853e5eeae4c9abee5e9b4cfd59301"
        let bundle = Self.makeEventsAndLogBundle(traceID: traceID)
        let store = TraceStore(
            traceID: traceID,
            timeRange: .last6Hours,
            traceService: FakeTraceService(traceResponse: .success(bundle))
        )

        await store.load()
        let waterfall = try #require(store.waterfall)
        #expect(waterfall.displayMode == .correlatedEventsOnly)
        #expect(waterfall.totalLogCount == 1)

        let router = AppRouter(selectedTab: .traces)
        store.openCorrelatedEvent(waterfall.correlatedEvents[0], using: router)
        #expect(router.selectedTab == .issues)
        #expect(router.issuesPath.last == .issueDetail(groupID: "dc2d4a5ed4ae4fcf", timeRange: .last6Hours))

        let secondaryRouter = AppRouter(selectedTab: .traces)
        store.openCorrelatedEvent(waterfall.correlatedEvents[1], using: secondaryRouter)
        #expect(secondaryRouter.selectedTab == .traces)
        #expect(secondaryRouter.issuesPath.isEmpty)

        store.openTraceLogs(using: secondaryRouter)
        #expect(secondaryRouter.selectedTab == .logs)
        #expect(secondaryRouter.logsPath.last == .scoped(LogScope(timeRange: .last6Hours, traceID: traceID)))
    }

    @Test("Pull-to-refresh invalidates cache and reloads newly arrived correlated events")
    func storeRefreshReloadsCorrelatedEvents() async throws {
        let traceID = "e2a853e5eeae4c9abee5e9b4cfd59301"
        let firstEvent = EventRecord(
            eventID: "evt-1",
            groupID: "dc2d4a5ed4ae4fcf",
            timestamp: TraceTestSupport.baseDate,
            projectID: "1",
            level: .error,
            title: "Parent node is busy",
            traceID: traceID
        )
        let fakeService = FakeTraceService(
            traceResponse: .success(TraceBundle(traceID: traceID, transactions: [], logs: [], events: [firstEvent]))
        )
        let store = TraceStore(traceID: traceID, timeRange: .last1Hour, traceService: fakeService)

        await store.load()
        #expect(store.waterfall?.totalEventCount == 1)

        let secondEvent = EventRecord(
            eventID: "evt-2",
            groupID: "grp-new",
            timestamp: TraceTestSupport.baseDate.addingTimeInterval(5),
            projectID: "1",
            level: .fatal,
            title: "Crash after retry",
            traceID: traceID
        )
        fakeService.setTraceResponse(
            .success(TraceBundle(traceID: traceID, transactions: [], logs: [], events: [firstEvent, secondEvent]))
        )

        await store.refresh()
        #expect(fakeService.invalidateCacheCallCount == 1)
        #expect(store.waterfall?.totalEventCount == 2)
        #expect(store.waterfall?.correlatedEvents.last?.eventID == "evt-2")
    }

    @Test("TraceStore.failureGuidance gives clear trace-not-found guidance for 404 lookups")
    func failureGuidanceHandles404TraceNotFoundClearly() {
        let traceID = "deadbeef00000000deadbeef00000000"
        let store = TraceStore(
            traceID: traceID,
            timeRange: .last24Hours,
            traceService: FakeTraceService.failing(with: .notFound(message: nil))
        )

        for genericMessage in [nil, "", "   ", "Not Found", "trace not found", "404 Not Found"] {
            let guidance = store.failureGuidance(for: .notFound(message: genericMessage))
            #expect(guidance.title == "Trace not found")
            #expect(guidance.title != "Endpoint not found")
            #expect(guidance.message.contains("deadbeef…000"))
            #expect(guidance.message.contains("retained window"))
            #expect(guidance.detail == "Trace ID: \(traceID)")
            #expect(guidance.isRetryable == true)
            #expect(guidance.requiresReenrollment == false)
        }

        let customGuidance = store.failureGuidance(
            for: .notFound(message: "Trace partition was pruned from cold storage.")
        )
        #expect(customGuidance.title == "Trace not found")
        #expect(customGuidance.message == "Trace partition was pruned from cold storage.")
    }
}
