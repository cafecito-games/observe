// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension TraceWaterfallBuilder {
    internal static func assignServices(
        orderedEntries: [OrderedSpanEntry],
        nodesByID: [String: RawSpanNode]
    ) -> ServiceAssignment {
        var serviceOrder: [String] = []
        var countsByService: [String: Int] = [:]

        for entry in orderedEntries {
            guard let service = nodesByID[entry.spanID]?.span.service else {
                continue
            }
            if countsByService[service] == nil {
                serviceOrder.append(service)
            }
            countsByService[service, default: 0] += 1
        }

        var paletteByService: [String: Int] = [:]
        var legend: [TraceServiceLegendItem] = []
        legend.reserveCapacity(serviceOrder.count)

        for (index, serviceName) in serviceOrder.enumerated() {
            let paletteIndex = servicePaletteIndices[index % servicePaletteIndices.count]
            paletteByService[serviceName] = paletteIndex
            legend.append(
                TraceServiceLegendItem(
                    serviceName: serviceName,
                    paletteIndex: paletteIndex,
                    spanCount: countsByService[serviceName] ?? 0
                )
            )
        }

        return ServiceAssignment(legend: legend, paletteByService: paletteByService)
    }

    internal static func buildRows(
        orderedEntries: [OrderedSpanEntry],
        context: RowBuildContext
    ) -> [TraceWaterfallRow] {
        var rows: [TraceWaterfallRow] = []
        rows.reserveCapacity(orderedEntries.count)

        for entry in orderedEntries {
            guard let node = context.nodesByID[entry.spanID] else {
                continue
            }
            let directChildren = (context.childrenByParentID[node.spanID] ?? []).compactMap { childID in
                entry.visitedChildIDs.contains(childID) ? context.nodesByID[childID]?.span : nil
            }
            rows.append(
                makeRow(
                    node: node,
                    entry: entry,
                    directChildren: directChildren,
                    context: context
                )
            )
        }
        return rows
    }

    internal static func groupLogsBySpanID(_ logs: [LogRecord]) -> [String: [LogRecord]] {
        var grouped: [String: [LogRecord]] = [:]
        for log in logs {
            guard let spanID = trimmedNonEmpty(log.spanID) else {
                continue
            }
            grouped[spanID, default: []].append(log)
        }
        for spanID in grouped.keys {
            grouped[spanID]?.sort { lhs, rhs in
                if lhs.timestamp != rhs.timestamp {
                    return lhs.timestamp < rhs.timestamp
                }
                return lhs.id < rhs.id
            }
        }
        return grouped
    }

    internal static func emptyWaterfall(
        for bundle: TraceBundle,
        title: String,
        correlatedEvents: [TraceCorrelatedEvent]
    ) -> TraceWaterfall {
        TraceWaterfall(
            traceID: bundle.traceID,
            title: title,
            startTimestamp: correlatedEvents.first?.timestamp,
            endTimestamp: correlatedEvents.last?.timestamp,
            totalDurationMilliseconds: 0,
            rows: [],
            serviceLegend: [],
            errorSpanCount: 0,
            totalLogCount: bundle.logs.count,
            totalEventCount: correlatedEvents.count,
            correlatedEvents: correlatedEvents,
            defaultSelectedSpanID: nil
        )
    }

    internal static func buildCorrelatedEvents(from events: [EventRecord]) -> [TraceCorrelatedEvent] {
        var seenEventIDs: Set<String> = []
        var result: [TraceCorrelatedEvent] = []
        result.reserveCapacity(events.count)

        for (index, event) in events.enumerated() {
            let resolvedEventID = trimmedNonEmpty(event.eventID) ?? "event-\(index)"
            guard seenEventIDs.insert(resolvedEventID).inserted else {
                continue
            }

            let resolvedTitle =
                trimmedNonEmpty(event.title)
                ?? trimmedNonEmpty(event.exceptionValue)
                ?? trimmedNonEmpty(event.exceptionType)
                ?? "Untitled event"

            result.append(
                TraceCorrelatedEvent(
                    eventID: resolvedEventID,
                    groupID: trimmedNonEmpty(event.groupID) ?? "",
                    timestamp: event.timestamp,
                    level: event.level,
                    title: resolvedTitle,
                    service: trimmedNonEmpty(event.service),
                    culprit: trimmedNonEmpty(event.culprit),
                    environment: trimmedNonEmpty(event.environment),
                    release: trimmedNonEmpty(event.release),
                    spanID: extractEventSpanID(from: event)
                )
            )
        }

        result.sort { lhs, rhs in
            if lhs.timestamp != rhs.timestamp {
                return lhs.timestamp < rhs.timestamp
            }
            return lhs.eventID < rhs.eventID
        }

        return result
    }

    internal static func indexEvents(_ events: [EventRecord]) -> EventIndex {
        let issueEvents = events.filter { trimmedNonEmpty($0.groupID) != nil }
        var bySpanID: [String: [EventRecord]] = [:]
        var traceLevelEvents: [EventRecord] = []

        for event in issueEvents {
            if let spanID = extractEventSpanID(from: event) {
                bySpanID[spanID, default: []].append(event)
            } else {
                traceLevelEvents.append(event)
            }
        }

        return EventIndex(
            bySpanID: bySpanID,
            traceLevelEvents: traceLevelEvents,
            allIssueEvents: issueEvents
        )
    }

    internal static func resolveTitle(for bundle: TraceBundle) -> String {
        let sortedTransactions = bundle.transactions.sorted { lhs, rhs in
            let lhsIsRoot = sanitizedParentID(lhs.parentSpanID, selfSpanID: lhs.spanID) == nil
            let rhsIsRoot = sanitizedParentID(rhs.parentSpanID, selfSpanID: rhs.spanID) == nil
            if lhsIsRoot != rhsIsRoot {
                return lhsIsRoot && !rhsIsRoot
            }
            if lhs.startTimestamp != rhs.startTimestamp {
                return lhs.startTimestamp < rhs.startTimestamp
            }
            if lhs.durationMilliseconds != rhs.durationMilliseconds {
                return lhs.durationMilliseconds > rhs.durationMilliseconds
            }
            return lhs.eventID < rhs.eventID
        }
        if let primary = sortedTransactions.first, let name = trimmedNonEmpty(primary.name) {
            return name
        }
        return abbreviatedTraceID(bundle.traceID)
    }

    // MARK: - Private Row Helpers

    private static func makeRow(
        node: RawSpanNode,
        entry: OrderedSpanEntry,
        directChildren: [TraceSpan],
        context: RowBuildContext
    ) -> TraceWaterfallRow {
        let span = node.span
        let offsetMilliseconds = max(span.startTimestamp.timeIntervalSince(context.traceStart) * 1_000, 0)
        let durationMilliseconds = max(span.endTimestamp.timeIntervalSince(span.startTimestamp) * 1_000, 0)
        let selfDurationMilliseconds = computeSelfDurationMilliseconds(
            parentSpan: span,
            directChildren: directChildren
        )

        let displayName = span.operation ?? span.description ?? node.transactionName ?? span.spanID
        let subtitle = (span.description != nil && span.description != displayName) ? span.description : nil
        let explicitService = span.service
        let servicePaletteIndex =
            explicitService.flatMap { context.servicePaletteByService[$0] }
            ?? servicePaletteIndices[0]
        let isError = span.isError
        let statusLabel = resolveStatusBadgeLabel(status: span.status, isError: isError)

        return TraceWaterfallRow(
            spanID: span.spanID,
            parentSpanID: node.parentSpanID,
            traceID: span.traceID,
            span: span,
            depth: entry.depth,
            isTransactionRoot: node.isTransactionRoot,
            isOrphan: entry.isOrphan,
            hasBrokenCycleParent: entry.hasBrokenCycleParent,
            displayName: displayName,
            subtitle: subtitle,
            serviceName: explicitService ?? "unknown",
            hasExplicitService: explicitService != nil,
            servicePaletteIndex: servicePaletteIndex,
            offsetMilliseconds: offsetMilliseconds,
            durationMilliseconds: durationMilliseconds,
            selfDurationMilliseconds: selfDurationMilliseconds,
            isError: isError,
            visualTreatment: isError ? .error(statusLabel: statusLabel) : .normal(statusLabel: statusLabel),
            attributes: buildAttributes(for: span),
            correlatedLogs: context.logsBySpanID[span.spanID] ?? [],
            relatedIssue: resolveRelatedIssue(for: node, eventsIndex: context.eventsIndex)
        )
    }

    /// Computes a span's self duration by subtracting the merged interval union of its direct
    /// children clamped to `[parentSpan.startTimestamp, parentSpan.endTimestamp]`, so overlapping
    /// parallel children are never double-subtracted.
    private static func computeSelfDurationMilliseconds(
        parentSpan: TraceSpan,
        directChildren: [TraceSpan]
    ) -> Double {
        let totalSeconds = max(parentSpan.endTimestamp.timeIntervalSince(parentSpan.startTimestamp), 0)
        guard totalSeconds > 0, !directChildren.isEmpty else {
            return totalSeconds * 1_000
        }

        let clampedIntervals: [(start: Date, end: Date)] = directChildren.compactMap { child in
            let start = max(child.startTimestamp, parentSpan.startTimestamp)
            let end = min(child.endTimestamp, parentSpan.endTimestamp)
            return end > start ? (start, end) : nil
        }
        .sorted { lhs, rhs in
            lhs.start != rhs.start ? lhs.start < rhs.start : lhs.end < rhs.end
        }

        guard var current = clampedIntervals.first else {
            return totalSeconds * 1_000
        }

        var coveredSeconds: TimeInterval = 0
        for interval in clampedIntervals.dropFirst() {
            if interval.start <= current.end {
                current.end = max(current.end, interval.end)
            } else {
                coveredSeconds += current.end.timeIntervalSince(current.start)
                current = interval
            }
        }
        coveredSeconds += current.end.timeIntervalSince(current.start)

        return max(totalSeconds - coveredSeconds, 0) * 1_000
    }

    private static func buildAttributes(for span: TraceSpan) -> [TraceSpanAttribute] {
        span.attributes.keys.sorted().compactMap { rawKey in
            let key = rawKey.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !key.isEmpty, let value = span.attributes[rawKey] else {
                return nil
            }
            return TraceSpanAttribute(key: key, value: value.displayString)
        }
    }

    private static func resolveRelatedIssue(
        for node: RawSpanNode,
        eventsIndex: EventIndex
    ) -> TraceRelatedIssue? {
        if let directEvents = eventsIndex.bySpanID[node.spanID] {
            if let preferred = preferredEvent(from: directEvents, matchingService: node.span.service) {
                return TraceRelatedIssue(
                    groupID: preferred.groupID,
                    eventID: preferred.eventID,
                    title: preferred.title,
                    isDirectSpanMatch: true
                )
            }
        }

        if let traceEvent = preferredEvent(from: eventsIndex.traceLevelEvents, matchingService: node.span.service) {
            return TraceRelatedIssue(
                groupID: traceEvent.groupID,
                eventID: traceEvent.eventID,
                title: traceEvent.title,
                isDirectSpanMatch: false
            )
        }

        if node.span.isError || node.isTransactionRoot {
            if let fallback = preferredEvent(from: eventsIndex.allIssueEvents, matchingService: node.span.service) {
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

    private static func preferredEvent(
        from events: [EventRecord],
        matchingService service: String?
    ) -> EventRecord? {
        guard !events.isEmpty else {
            return nil
        }
        let sorted = events.sorted { lhs, rhs in
            let lhsServiceMatch = service != nil && lhs.service == service
            let rhsServiceMatch = service != nil && rhs.service == service
            if lhsServiceMatch != rhsServiceMatch {
                return lhsServiceMatch && !rhsServiceMatch
            }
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
        return sorted.first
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

    private static func resolveStatusBadgeLabel(status: SpanStatus?, isError: Bool) -> String {
        guard let status else {
            return isError ? "ERROR" : "UNSET"
        }
        switch status {
        case .ok:
            return "OK"
        case .unknown:
            return "UNKNOWN"
        case .internalError,
            .unknownError:
            return "ERROR"
        default:
            return status.rawValue.replacingOccurrences(of: "_", with: " ").uppercased()
        }
    }
}
