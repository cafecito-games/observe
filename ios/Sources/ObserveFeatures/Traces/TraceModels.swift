// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Non-color visual cues paired with semantic severity tokens so error spans remain clearly
/// distinguishable when rendered in grayscale or viewed with color-vision deficiencies.
public struct TraceSpanVisualTreatment: Sendable, Hashable {
    public let isError: Bool
    public let iconSystemName: String?
    public let statusBadgeLabel: String
    public let usesPatternedBar: Bool
    public let usesLeadingAccentRail: Bool

    public init(
        isError: Bool,
        iconSystemName: String?,
        statusBadgeLabel: String,
        usesPatternedBar: Bool,
        usesLeadingAccentRail: Bool
    ) {
        self.isError = isError
        self.iconSystemName = iconSystemName
        self.statusBadgeLabel = statusBadgeLabel
        self.usesPatternedBar = usesPatternedBar
        self.usesLeadingAccentRail = usesLeadingAccentRail
    }

    /// Standard treatment for non-error spans using deterministic service palette colors.
    public static func normal(statusLabel: String) -> TraceSpanVisualTreatment {
        TraceSpanVisualTreatment(
            isError: false,
            iconSystemName: nil,
            statusBadgeLabel: statusLabel,
            usesPatternedBar: false,
            usesLeadingAccentRail: false
        )
    }

    /// High-contrast error treatment pairing `ObserveSeverity.critical` lightness separation with
    /// an exclamation icon badge, a 2 pt leading rail, and a diagonal-striped bar overlay.
    public static func error(statusLabel: String) -> TraceSpanVisualTreatment {
        TraceSpanVisualTreatment(
            isError: true,
            iconSystemName: "exclamationmark.triangle.fill",
            statusBadgeLabel: statusLabel,
            usesPatternedBar: true,
            usesLeadingAccentRail: true
        )
    }
}

/// Deterministic key-value attribute pair displayed inside the selected span detail panel.
public struct TraceSpanAttribute: Sendable, Hashable, Identifiable {
    public var id: String {
        key
    }

    public let key: String
    public let value: String

    public init(key: String, value: String) {
        self.key = key
        self.value = value
    }

    /// Compact `key=value` chip string matching the Observe trace detail design.
    public var chipText: String {
        "\(key)=\(value)"
    }
}

/// High-level presentation mode for the Trace detail screen based on what telemetry arrived in the bundle.
public enum TraceDetailDisplayMode: Sendable, Hashable {
    /// At least one span or transaction row exists; render the waterfall with ruler, zoom bar, and legend.
    case waterfall
    /// No spans exist, but correlated events exist; render the events list without waterfall chrome.
    case correlatedEventsOnly
    /// No spans or correlated events exist, but correlated logs exist; offer direct drill-down to trace logs.
    case logsOnlyEmptySpans
    /// No spans, events, or logs exist for this trace in the queried window.
    case empty
}

/// Single correlated error or message event belonging to a trace bundle, preserved even when
/// the trace contains no spans or transactions so events-only traces remain inspectable.
public struct TraceCorrelatedEvent: Sendable, Hashable, Identifiable {
    public var id: String {
        eventID
    }

    public let eventID: String
    public let groupID: String
    public let timestamp: Date
    public let level: EventLevel
    public let title: String
    public let service: String?
    public let culprit: String?
    public let environment: String?
    public let release: String?
    public let spanID: String?

    /// Whether this event references an issue group that can be opened in Issue detail.
    public var canOpenIssue: Bool {
        !groupID.isEmpty
    }

    public init(
        eventID: String,
        groupID: String,
        timestamp: Date,
        level: EventLevel,
        title: String,
        service: String? = nil,
        culprit: String? = nil,
        environment: String? = nil,
        release: String? = nil,
        spanID: String? = nil
    ) {
        self.eventID = eventID
        self.groupID = groupID
        self.timestamp = timestamp
        self.level = level
        self.title = title
        self.service = service
        self.culprit = culprit
        self.environment = environment
        self.release = release
        self.spanID = spanID
    }
}

/// Correlated issue destination derived from an error event attached to a span or its trace.
public struct TraceRelatedIssue: Sendable, Hashable {
    public let groupID: String
    public let eventID: String
    public let title: String
    public let isDirectSpanMatch: Bool

    public init(
        groupID: String,
        eventID: String,
        title: String,
        isDirectSpanMatch: Bool
    ) {
        self.groupID = groupID
        self.eventID = eventID
        self.title = title
        self.isDirectSpanMatch = isDirectSpanMatch
    }
}

/// Single legend entry mapping a participating service to a deterministic non-critical palette slot.
public struct TraceServiceLegendItem: Sendable, Hashable, Identifiable {
    public var id: String {
        serviceName
    }

    public let serviceName: String
    public let paletteIndex: Int
    public let spanCount: Int

    public init(serviceName: String, paletteIndex: Int, spanCount: Int) {
        self.serviceName = serviceName
        self.paletteIndex = paletteIndex
        self.spanCount = spanCount
    }
}

/// Single parentage-reconstructed row in a trace waterfall ready for virtualised rendering.
public struct TraceWaterfallRow: Sendable, Hashable, Identifiable {
    public var id: String {
        spanID
    }

    public let spanID: String
    public let parentSpanID: String?
    public let traceID: String
    public let span: TraceSpan
    public let depth: Int
    public let isTransactionRoot: Bool
    public let isOrphan: Bool
    public let hasBrokenCycleParent: Bool
    public let displayName: String
    public let subtitle: String?
    public let serviceName: String
    public let hasExplicitService: Bool
    public let servicePaletteIndex: Int
    public let offsetMilliseconds: Double
    public let durationMilliseconds: Double
    public let selfDurationMilliseconds: Double
    public let isError: Bool
    public let visualTreatment: TraceSpanVisualTreatment
    public let attributes: [TraceSpanAttribute]
    public let correlatedLogs: [LogRecord]
    public let relatedIssue: TraceRelatedIssue?

    /// Number of logs in the loaded trace bundle explicitly referencing this span.
    public var correlatedLogCount: Int {
        correlatedLogs.count
    }

    public init(
        spanID: String,
        parentSpanID: String?,
        traceID: String,
        span: TraceSpan,
        depth: Int,
        isTransactionRoot: Bool,
        isOrphan: Bool,
        hasBrokenCycleParent: Bool,
        displayName: String,
        subtitle: String?,
        serviceName: String,
        hasExplicitService: Bool,
        servicePaletteIndex: Int,
        offsetMilliseconds: Double,
        durationMilliseconds: Double,
        selfDurationMilliseconds: Double,
        isError: Bool,
        visualTreatment: TraceSpanVisualTreatment,
        attributes: [TraceSpanAttribute],
        correlatedLogs: [LogRecord],
        relatedIssue: TraceRelatedIssue?
    ) {
        self.spanID = spanID
        self.parentSpanID = parentSpanID
        self.traceID = traceID
        self.span = span
        self.depth = depth
        self.isTransactionRoot = isTransactionRoot
        self.isOrphan = isOrphan
        self.hasBrokenCycleParent = hasBrokenCycleParent
        self.displayName = displayName
        self.subtitle = subtitle
        self.serviceName = serviceName
        self.hasExplicitService = hasExplicitService
        self.servicePaletteIndex = servicePaletteIndex
        self.offsetMilliseconds = offsetMilliseconds
        self.durationMilliseconds = durationMilliseconds
        self.selfDurationMilliseconds = selfDurationMilliseconds
        self.isError = isError
        self.visualTreatment = visualTreatment
        self.attributes = attributes
        self.correlatedLogs = correlatedLogs
        self.relatedIssue = relatedIssue
    }
}

/// Complete parentage-reconstructed waterfall model derived from a ``TraceBundle``.
public struct TraceWaterfall: Sendable, Hashable {
    public let traceID: String
    public let title: String
    public let startTimestamp: Date?
    public let endTimestamp: Date?
    public let totalDurationMilliseconds: Double
    public let rows: [TraceWaterfallRow]
    public let serviceLegend: [TraceServiceLegendItem]
    public let errorSpanCount: Int
    public let totalLogCount: Int
    public let totalEventCount: Int
    public let correlatedEvents: [TraceCorrelatedEvent]
    public let defaultSelectedSpanID: String?
    private let rowIndexBySpanID: [String: Int]

    /// Whether this trace contains at least one span row to display.
    public var hasSpans: Bool {
        !rows.isEmpty
    }

    /// Whether this trace contains at least one correlated event to display.
    public var hasCorrelatedEvents: Bool {
        !correlatedEvents.isEmpty
    }

    /// Primary layout mode driven by the telemetry present in this trace bundle.
    public var displayMode: TraceDetailDisplayMode {
        if hasSpans {
            return .waterfall
        }
        if !correlatedEvents.isEmpty {
            return .correlatedEventsOnly
        }
        if totalLogCount > 0 {
            return .logsOnlyEmptySpans
        }
        return .empty
    }

    /// Number of unique services participating in the span waterfall.
    public var serviceCount: Int {
        serviceLegend.count
    }

    public init(
        traceID: String,
        title: String,
        startTimestamp: Date?,
        endTimestamp: Date?,
        totalDurationMilliseconds: Double,
        rows: [TraceWaterfallRow],
        serviceLegend: [TraceServiceLegendItem],
        errorSpanCount: Int,
        totalLogCount: Int,
        totalEventCount: Int,
        correlatedEvents: [TraceCorrelatedEvent] = [],
        defaultSelectedSpanID: String?
    ) {
        self.traceID = traceID
        self.title = title
        self.startTimestamp = startTimestamp
        self.endTimestamp = endTimestamp
        self.totalDurationMilliseconds = totalDurationMilliseconds
        self.rows = rows
        self.serviceLegend = serviceLegend
        self.errorSpanCount = errorSpanCount
        self.totalLogCount = totalLogCount
        self.totalEventCount = totalEventCount
        self.correlatedEvents = correlatedEvents
        self.defaultSelectedSpanID = defaultSelectedSpanID

        var indexBySpanID: [String: Int] = [:]
        indexBySpanID.reserveCapacity(rows.count)
        for (index, row) in rows.enumerated() where indexBySpanID[row.spanID] == nil {
            indexBySpanID[row.spanID] = index
        }
        self.rowIndexBySpanID = indexBySpanID
    }

    /// Looks up a row by its `spanID` in O(1) time, preserving first-match semantics.
    public func row(for spanID: String) -> TraceWaterfallRow? {
        guard let index = rowIndexBySpanID[spanID], rows.indices.contains(index) else {
            return nil
        }
        return rows[index]
    }

    public static func == (lhs: TraceWaterfall, rhs: TraceWaterfall) -> Bool {
        lhs.traceID == rhs.traceID
            && lhs.title == rhs.title
            && lhs.startTimestamp == rhs.startTimestamp
            && lhs.endTimestamp == rhs.endTimestamp
            && lhs.totalDurationMilliseconds == rhs.totalDurationMilliseconds
            && lhs.rows == rhs.rows
            && lhs.serviceLegend == rhs.serviceLegend
            && lhs.errorSpanCount == rhs.errorSpanCount
            && lhs.totalLogCount == rhs.totalLogCount
            && lhs.totalEventCount == rhs.totalEventCount
            && lhs.correlatedEvents == rhs.correlatedEvents
            && lhs.defaultSelectedSpanID == rhs.defaultSelectedSpanID
    }

    public func hash(into hasher: inout Hasher) {
        hasher.combine(traceID)
        hasher.combine(title)
        hasher.combine(startTimestamp)
        hasher.combine(endTimestamp)
        hasher.combine(totalDurationMilliseconds)
        hasher.combine(rows)
        hasher.combine(serviceLegend)
        hasher.combine(errorSpanCount)
        hasher.combine(totalLogCount)
        hasher.combine(totalEventCount)
        hasher.combine(correlatedEvents)
        hasher.combine(defaultSelectedSpanID)
    }
}
