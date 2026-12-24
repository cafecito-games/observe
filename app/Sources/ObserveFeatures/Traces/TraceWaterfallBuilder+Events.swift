// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TraceWaterfallBuilder {
    internal struct PreferredEventBucket: Sendable {
        let sortedEvents: [EventRecord]
        let fallback: EventRecord?
        let preferredByService: [String: EventRecord]

        init(sortedEvents: [EventRecord] = []) {
            self.sortedEvents = sortedEvents
            self.fallback = sortedEvents.first
            var preferredByService: [String: EventRecord] = [:]
            for event in sortedEvents {
                if let service = event.service, preferredByService[service] == nil {
                    preferredByService[service] = event
                }
            }
            self.preferredByService = preferredByService
        }

        func preferredEvent(matchingService service: String?) -> EventRecord? {
            if let service, let matched = preferredByService[service] {
                return matched
            }
            return fallback
        }
    }

    internal struct EventIndex: Sendable {
        let bySpanID: [String: PreferredEventBucket]
        let traceLevelEvents: PreferredEventBucket
        let allIssueEvents: PreferredEventBucket
    }

    internal static func indexEvents(_ events: [EventRecord]) -> EventIndex {
        let sortedIssueEvents =
            events
            .filter { trimmedNonEmpty($0.groupID) != nil }
            .sorted(by: isHigherPriority(_:than:))

        var eventsBySpanID: [String: [EventRecord]] = [:]
        var traceLevelEvents: [EventRecord] = []

        for event in sortedIssueEvents {
            if let spanID = extractEventSpanID(from: event) {
                eventsBySpanID[spanID, default: []].append(event)
            } else {
                traceLevelEvents.append(event)
            }
        }

        let bySpanID = eventsBySpanID.mapValues { PreferredEventBucket(sortedEvents: $0) }
        return EventIndex(
            bySpanID: bySpanID,
            traceLevelEvents: PreferredEventBucket(sortedEvents: traceLevelEvents),
            allIssueEvents: PreferredEventBucket(sortedEvents: sortedIssueEvents)
        )
    }

    internal static func resolveRelatedIssue(
        for node: RawSpanNode,
        eventsIndex: EventIndex
    ) -> TraceRelatedIssue? {
        if let preferred = eventsIndex.bySpanID[node.spanID]?.preferredEvent(matchingService: node.span.service) {
            return TraceRelatedIssue(
                groupID: preferred.groupID,
                eventID: preferred.eventID,
                title: preferred.title,
                isDirectSpanMatch: true
            )
        }

        if let traceEvent = eventsIndex.traceLevelEvents.preferredEvent(matchingService: node.span.service) {
            return TraceRelatedIssue(
                groupID: traceEvent.groupID,
                eventID: traceEvent.eventID,
                title: traceEvent.title,
                isDirectSpanMatch: false
            )
        }

        if node.span.isError || node.isTransactionRoot {
            if let fallback = eventsIndex.allIssueEvents.preferredEvent(matchingService: node.span.service) {
                return TraceRelatedIssue(
                    groupID: fallback.groupID,
                    eventID: fallback.eventID,
                    title: fallback.title,
                    isDirectSpanMatch: false
                )
            }
        }

        return nil
    }

    private static func isHigherPriority(_ lhs: EventRecord, than rhs: EventRecord) -> Bool {
        let lhsSeverity = eventSeverityRank(lhs.level)
        let rhsSeverity = eventSeverityRank(rhs.level)
        if lhsSeverity != rhsSeverity {
            return lhsSeverity > rhsSeverity
        }
        if lhs.timestamp != rhs.timestamp {
            return lhs.timestamp > rhs.timestamp
        }
        return lhs.eventID < rhs.eventID
    }

    private static func eventSeverityRank(_ level: EventLevel) -> Int {
        switch level {
        case .fatal:
            return 5
        case .error:
            return 4
        case .warning:
            return 3
        case .info:
            return 2
        case .debug:
            return 1
        }
    }
}
