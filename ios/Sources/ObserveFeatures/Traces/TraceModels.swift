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
    public let defaultSelectedSpanID: String?

    /// Whether this trace contains at least one span row to display.
    public var hasSpans: Bool {
        !rows.isEmpty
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
        self.defaultSelectedSpanID = defaultSelectedSpanID
    }

    /// Looks up a row by its `spanID`.
    public func row(for spanID: String) -> TraceWaterfallRow? {
        rows.first(where: { $0.spanID == spanID })
    }
}
