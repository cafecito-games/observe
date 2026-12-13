// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("TraceWaterfallBuilder Issue Resolution")
struct TraceWaterfallIssueResolutionTests {
    @Test("indexEvents pre-sorts buckets and precomputes per-service preferred picks with exact tie-breaking")
    func indexEventsPreSortsAndPreservesTieBreaking() {
        let traceID = "trace-index-tiebreak"
        let index = TraceWaterfallBuilder.indexEvents(makeTieBreakingEvents(traceID: traceID))

        #expect(
            index.traceLevelEvents.sortedEvents.map(\.eventID) == [
                "evt-nil-service-fatal",
                "evt-fatal-other",
                "evt-error-newer",
                "evt-error-a",
                "evt-error-b",
                "evt-debug-api",
            ]
        )
        #expect(
            index.bySpanID["span-direct"]?.sortedEvents.map(\.eventID) == [
                "evt-span-fatal-other",
                "evt-span-a",
                "evt-span-b",
            ]
        )
        #expect(
            index.allIssueEvents.sortedEvents.map(\.eventID) == [
                "evt-span-fatal-other",
                "evt-nil-service-fatal",
                "evt-fatal-other",
                "evt-error-newer",
                "evt-error-a",
                "evt-error-b",
                "evt-span-a",
                "evt-span-b",
                "evt-debug-api",
            ]
        )

        #expect(index.traceLevelEvents.preferredEvent(matchingService: "api")?.eventID == "evt-debug-api")
        #expect(index.traceLevelEvents.preferredEvent(matchingService: "postgres")?.eventID == "evt-error-newer")
        #expect(index.traceLevelEvents.preferredEvent(matchingService: "unmatched")?.eventID == "evt-nil-service-fatal")
        #expect(index.traceLevelEvents.preferredEvent(matchingService: nil)?.eventID == "evt-nil-service-fatal")

        #expect(index.bySpanID["span-direct"]?.preferredEvent(matchingService: "cache")?.eventID == "evt-span-a")
        #expect(
            index.bySpanID["span-direct"]?.preferredEvent(matchingService: "unmatched")?.eventID
                == "evt-span-fatal-other"
        )
        #expect(index.bySpanID["span-direct"]?.preferredEvent(matchingService: nil)?.eventID == "evt-span-fatal-other")
    }

    @Test("indexEvents preserves input order stability when events tie on every comparison key")
    func indexEventsPreservesStableOrderOnFullTies() {
        let traceID = "trace-full-tie"
        let first = makeEvent(
            EventSpec(
                eventID: "evt-same",
                groupID: "grp-first",
                offsetSeconds: 5,
                level: .error,
                service: "api",
                title: "First occurrence",
                traceID: traceID
            )
        )
        let second = makeEvent(
            EventSpec(
                eventID: "evt-same",
                groupID: "grp-second",
                offsetSeconds: 5,
                level: .error,
                service: "api",
                title: "Second occurrence",
                traceID: traceID
            )
        )

        let index = TraceWaterfallBuilder.indexEvents([first, second])
        #expect(index.traceLevelEvents.preferredEvent(matchingService: "api")?.groupID == "grp-first")
        #expect(index.traceLevelEvents.preferredEvent(matchingService: nil)?.groupID == "grp-first")
    }

    @Test("resolveRelatedIssue enforces direct, trace-level, and error/root fallback precedence")
    func resolveRelatedIssuePrecedenceRules() {
        let traceID = "trace-precedence"
        let rootTransaction = makePrecedenceTransaction(traceID: traceID)
        let spanOnlyEvents = makePrecedenceSpanOnlyEvents(traceID: traceID)

        let waterfallWithoutTraceEvents = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [rootTransaction], logs: [], events: spanOnlyEvents)
        )

        #expect(waterfallWithoutTraceEvents.row(for: "span-direct")?.relatedIssue?.groupID == "grp-direct-other")
        #expect(waterfallWithoutTraceEvents.row(for: "span-direct")?.relatedIssue?.isDirectSpanMatch == true)
        #expect(waterfallWithoutTraceEvents.row(for: "span-healthy")?.relatedIssue == nil)
        #expect(waterfallWithoutTraceEvents.row(for: "span-error")?.relatedIssue?.groupID == "grp-billing")
        #expect(waterfallWithoutTraceEvents.row(for: "span-error")?.relatedIssue?.isDirectSpanMatch == false)
        #expect(waterfallWithoutTraceEvents.row(for: "span-root")?.relatedIssue?.groupID == "grp-fatal")
        #expect(waterfallWithoutTraceEvents.row(for: "span-root")?.relatedIssue?.isDirectSpanMatch == false)

        let traceLevelEvents = [
            makeEvent(
                EventSpec(
                    eventID: "evt-trace-redis",
                    groupID: "grp-trace-redis",
                    offsetSeconds: 4,
                    level: .debug,
                    service: "redis",
                    traceID: traceID
                )
            ),
            makeEvent(
                EventSpec(
                    eventID: "evt-trace-postgres",
                    groupID: "grp-trace-postgres",
                    offsetSeconds: 5,
                    level: .fatal,
                    service: "postgres",
                    traceID: traceID
                )
            ),
        ]

        let waterfallWithTraceEvents = TraceWaterfallBuilder.build(
            from: TraceBundle(
                traceID: traceID,
                transactions: [rootTransaction],
                logs: [],
                events: spanOnlyEvents + traceLevelEvents
            )
        )

        #expect(waterfallWithTraceEvents.row(for: "span-direct")?.relatedIssue?.groupID == "grp-direct-other")
        #expect(waterfallWithTraceEvents.row(for: "span-direct")?.relatedIssue?.isDirectSpanMatch == true)
        #expect(waterfallWithTraceEvents.row(for: "span-healthy")?.relatedIssue?.groupID == "grp-trace-redis")
        #expect(waterfallWithTraceEvents.row(for: "span-healthy")?.relatedIssue?.isDirectSpanMatch == false)
        #expect(waterfallWithTraceEvents.row(for: "span-root")?.relatedIssue?.groupID == "grp-trace-postgres")
        #expect(waterfallWithTraceEvents.row(for: "span-root")?.relatedIssue?.isDirectSpanMatch == false)
    }

    @Test("Builds large trace with many spans and many events accurately with O(1) per-span issue resolution")
    func buildsLargeTraceWithManySpansAndEvents() {
        let traceID = "trace-large-events"
        let services = ["api", "postgres", "redis", "billing", "worker"]
        let root = makeLargeSpanTransaction(traceID: traceID, services: services)
        let events = makeLargeTraceEvents(traceID: traceID, services: services)

        let waterfall = TraceWaterfallBuilder.build(
            from: TraceBundle(traceID: traceID, transactions: [root], logs: [], events: events)
        )

        #expect(waterfall.rows.count == 501)
        #expect(waterfall.row(for: "span-1")?.relatedIssue?.eventID == "evt-direct-090")
        #expect(waterfall.row(for: "span-1")?.relatedIssue?.isDirectSpanMatch == true)
        #expect(waterfall.row(for: "span-500")?.relatedIssue?.eventID == "evt-trace-195")
        #expect(waterfall.row(for: "span-500")?.relatedIssue?.isDirectSpanMatch == false)
        #expect(waterfall.row(for: "span-499")?.relatedIssue?.eventID == "evt-trace-199")
        #expect(waterfall.row(for: "span-499")?.relatedIssue?.isDirectSpanMatch == false)
    }
}

extension TraceWaterfallIssueResolutionTests {
    private struct EventSpec {
        let eventID: String
        let groupID: String
        let offsetSeconds: TimeInterval
        let level: EventLevel
        let service: String?
        let title: String
        let traceID: String
        let spanID: String?

        init(
            eventID: String,
            groupID: String,
            offsetSeconds: TimeInterval,
            level: EventLevel,
            service: String?,
            title: String = "Error event",
            traceID: String,
            spanID: String? = nil
        ) {
            self.eventID = eventID
            self.groupID = groupID
            self.offsetSeconds = offsetSeconds
            self.level = level
            self.service = service
            self.title = title
            self.traceID = traceID
            self.spanID = spanID
        }
    }

    private func makeTieBreakingEvents(traceID: String) -> [EventRecord] {
        [
            EventSpec(
                eventID: "evt-ignored-blank", groupID: "   ", offsetSeconds: 100, level: .fatal, service: "api",
                traceID: traceID),
            EventSpec(
                eventID: "evt-debug-api", groupID: "grp-debug-api", offsetSeconds: 1, level: .debug, service: "api",
                traceID: traceID),
            EventSpec(
                eventID: "evt-fatal-other", groupID: "grp-fatal-other", offsetSeconds: 20, level: .fatal,
                service: "worker", traceID: traceID),
            EventSpec(
                eventID: "evt-error-b", groupID: "grp-error-b", offsetSeconds: 10, level: .error, service: "postgres",
                traceID: traceID),
            EventSpec(
                eventID: "evt-error-a", groupID: "grp-error-a", offsetSeconds: 10, level: .error, service: "postgres",
                traceID: traceID),
            EventSpec(
                eventID: "evt-error-newer", groupID: "grp-error-newer", offsetSeconds: 15, level: .error,
                service: "postgres", traceID: traceID),
            EventSpec(
                eventID: "evt-nil-service-fatal", groupID: "grp-nil-service", offsetSeconds: 25, level: .fatal,
                service: nil, traceID: traceID),
            EventSpec(
                eventID: "evt-span-b", groupID: "grp-span-b", offsetSeconds: 5, level: .warning, service: "cache",
                traceID: traceID, spanID: "span-direct"),
            EventSpec(
                eventID: "evt-span-a", groupID: "grp-span-a", offsetSeconds: 5, level: .warning, service: "cache",
                traceID: traceID, spanID: "span-direct"),
            EventSpec(
                eventID: "evt-span-fatal-other", groupID: "grp-span-fatal-other", offsetSeconds: 30, level: .fatal,
                service: "worker", traceID: traceID, spanID: "span-direct"),
        ].map(makeEvent)
    }

    private func makePrecedenceTransaction(traceID: String) -> TransactionRecord {
        let directSpan = TraceTestSupport.span(
            .init(
                id: "span-direct", parent: "span-root", traceID: traceID, operation: "db.query", offsetMs: 10,
                durationMs: 20, service: "postgres")
        )
        let healthyChild = TraceTestSupport.span(
            .init(
                id: "span-healthy", parent: "span-root", traceID: traceID, operation: "cache.get", offsetMs: 40,
                durationMs: 10, service: "redis")
        )
        let errorChild = TraceTestSupport.span(
            .init(
                id: "span-error", parent: "span-root", traceID: traceID, operation: "payment.charge",
                status: .internalError, offsetMs: 60, durationMs: 30, service: "billing")
        )
        return TraceTestSupport.transaction(
            .init(
                id: "span-root", traceID: traceID, name: "POST /order", operation: "http.server", durationMs: 100,
                service: "api", spans: [directSpan, healthyChild, errorChild])
        )
    }

    private func makePrecedenceSpanOnlyEvents(traceID: String) -> [EventRecord] {
        [
            EventSpec(
                eventID: "evt-direct-other-service", groupID: "grp-direct-other", offsetSeconds: 1, level: .warning,
                service: "worker", traceID: traceID, spanID: "span-direct"),
            EventSpec(
                eventID: "evt-billing-on-other-span", groupID: "grp-billing", offsetSeconds: 2, level: .info,
                service: "billing", traceID: traceID, spanID: "span-unrelated"),
            EventSpec(
                eventID: "evt-fatal-on-other-span", groupID: "grp-fatal", offsetSeconds: 3, level: .fatal,
                service: "worker", traceID: traceID, spanID: "span-unrelated"),
        ].map(makeEvent)
    }

    private func makeLargeSpanTransaction(traceID: String, services: [String]) -> TransactionRecord {
        let spans = (1...500).map { index in
            TraceTestSupport.span(
                .init(
                    id: "span-\(index)",
                    parent: "span-0",
                    traceID: traceID,
                    operation: "work.\(index)",
                    status: index.isMultiple(of: 25) ? .internalError : .ok,
                    offsetMs: Double(index),
                    durationMs: 4,
                    service: services[index % services.count]
                )
            )
        }
        return TraceTestSupport.transaction(
            .init(
                id: "span-0", traceID: traceID, name: "batch.sync", operation: "root", durationMs: 600,
                service: "api", spans: spans)
        )
    }

    private func makeLargeTraceEvents(traceID: String, services: [String]) -> [EventRecord] {
        var events: [EventRecord] = []
        events.reserveCapacity(300)
        for index in 0..<200 {
            let service = services[index % services.count]
            events.append(
                makeEvent(
                    EventSpec(
                        eventID: String(format: "evt-trace-%03d", index),
                        groupID: "grp-trace-\(service)-\(index)",
                        offsetSeconds: Double(index),
                        level: index >= 195 ? .error : .warning,
                        service: service,
                        traceID: traceID
                    )
                )
            )
        }
        for index in 0..<100 {
            let targetSpanID = "span-\((index % 10) + 1)"
            events.append(
                makeEvent(
                    EventSpec(
                        eventID: String(format: "evt-direct-%03d", index),
                        groupID: "grp-direct-\(index)",
                        offsetSeconds: Double(index),
                        level: index == 90 ? .fatal : .error,
                        service: services[index % services.count],
                        traceID: traceID,
                        spanID: targetSpanID
                    )
                )
            )
        }
        return events
    }

    private func makeEvent(_ spec: EventSpec) -> EventRecord {
        let payload: [String: JSONValue]
        if let spanID = spec.spanID {
            payload = [
                "contexts": .object([
                    "trace": .object([
                        "span_id": .string(spanID),
                        "trace_id": .string(spec.traceID),
                    ])
                ])
            ]
        } else {
            payload = [:]
        }
        return EventRecord(
            eventID: spec.eventID,
            groupID: spec.groupID,
            timestamp: TraceTestSupport.baseDate.addingTimeInterval(spec.offsetSeconds),
            projectID: "1",
            level: spec.level,
            service: spec.service,
            title: spec.title,
            traceID: spec.traceID,
            payload: payload
        )
    }
}
