// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Injectable async sleep closure used by ``AlertsStore`` for deterministic polling tests.
public typealias NowPollingSleep = @Sendable (Duration) async throws -> Void

/// Truthful refresh and polling activity indicator displayed in the Now screen header.
public enum NowLiveIndicatorState: Sendable, Hashable {
    case idle
    case refreshing
    case live
    case paused
    case error

    public var label: String {
        switch self {
        case .idle:
            return "IDLE"
        case .refreshing:
            return "SYNCING"
        case .live:
            return "LIVE"
        case .paused:
            return "PAUSED"
        case .error:
            return "OFFLINE"
        }
    }

    public var accessibilityLabel: String {
        switch self {
        case .idle:
            return "Alert feed idle"
        case .refreshing:
            return "Refreshing alerts"
        case .live:
            return "Live polling active"
        case .paused:
            return "Live polling paused"
        case .error:
            return "Alert refresh failed"
        }
    }
}

/// Summary counters displayed across the three top-level tiles on the Now screen.
public struct NowSummaryCounts: Sendable, Hashable {
    public let firing: Int
    public let pending: Int
    public let healthy: Int

    public var total: Int {
        firing + pending + healthy
    }

    public init(firing: Int, pending: Int, healthy: Int) {
        self.firing = firing
        self.pending = pending
        self.healthy = healthy
    }
}

/// Sparkline chart data ready to hand directly to ``ObserveChart/sparkline``.
public struct NowSparklineData: Sendable, Hashable {
    public let points: [ObserveChartPoint]
    public let unit: ObserveChartUnit
    public let timeRange: ClosedRange<Date>?

    public init(
        points: [ObserveChartPoint],
        unit: ObserveChartUnit,
        timeRange: ClosedRange<Date>? = nil
    ) {
        self.points = points
        self.unit = unit
        self.timeRange = timeRange
    }
}

/// Presentation model for a firing or pending alert rule card on the Now screen.
public struct NowAlertRuleItem: Sendable, Hashable, Identifiable {
    public let id: String
    public let ruleID: String
    public let groupKey: String?
    public let status: AlertStatus
    public let severity: AlertSeverity
    public let since: Date
    public let lastEvaluatedAt: Date
    public let currentValue: Double?
    public let unit: String?
    public let conditionSummary: String
    public let formattedValue: String?
    public let thresholdMultipleLabel: String?
    public let durationLabel: String
    public let alertWindow: TimeRange
    public let chartThreshold: ObserveChartThreshold?
    public let chartUnit: ObserveChartUnit
    public let sparklineQuery: MetricQuery?
    public let sparklineState: Loadable<NowSparklineData>?

    /// Semantic UI severity paired with this alert rule's state and severity.
    public var observeSeverity: ObserveSeverity {
        if status == .pending {
            return .warning
        }
        switch severity {
        case .critical:
            return .critical
        case .warning:
            return .warning
        case .info:
            return .neutral
        }
    }

    /// Title displayed at the top of the card.
    public var displayTitle: String {
        ruleID
    }
}

/// Presentation model for a rule that transitioned from `.firing` to `.ok` today.
public struct NowResolvedItem: Sendable, Hashable, Identifiable {
    public let id: Int64
    public let ruleID: String
    public let groupKey: String?
    public let severity: AlertSeverity
    public let transitionedAt: Date
    public let summaryTitle: String
    public let relativeTimeLabel: String
    public let alertWindow: TimeRange
}

/// Complete, pure presentation model derived from an ``AlertsSnapshot`` and its loaded sparklines.
public struct NowSnapshotPresentation: Sendable, Hashable {
    public let counts: NowSummaryCounts
    public let firing: [NowAlertRuleItem]
    public let pending: [NowAlertRuleItem]
    public let resolvedToday: [NowResolvedItem]

    /// `true` when no alerts are currently firing and the deliberate healthy empty state should appear.
    public var showsHealthyEmptyState: Bool {
        firing.isEmpty
    }
}
