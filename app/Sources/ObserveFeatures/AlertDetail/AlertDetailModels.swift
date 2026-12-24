// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Explicit definition and computed value for the Alert Detail baseline statistic.
///
/// The baseline represents the statistical median of **quiet (non-breaching)** samples over a
/// stated lookback window (by default, the trailing 24 hours). When all samples in the lookback
/// breached the threshold or no threshold condition is defined, the median of all samples in the
/// stated lookback is used and reflected in ``label``.
public struct AlertDetailBaseline: Sendable, Hashable {
    /// Default lookback duration used to establish a quiet-period baseline (24 hours).
    public static let defaultLookbackDuration: TimeInterval = 24 * 60 * 60

    /// Underlying method used to filter samples before taking the median.
    public enum Method: String, Sendable, Hashable {
        /// Median of samples in the lookback that did not breach the rule's threshold.
        case quietPeriodMedian
        /// Median of all samples in the lookback (used when no quiet samples or no threshold exist).
        case allSamplesMedian
    }

    public let value: Double
    public let method: Method
    public let lookbackLabel: String
    public let sampleCount: Int

    public init(
        value: Double,
        method: Method,
        lookbackLabel: String,
        sampleCount: Int
    ) {
        self.value = value
        self.method = method
        self.lookbackLabel = lookbackLabel
        self.sampleCount = sampleCount
    }

    /// Explicit human-readable label explaining what the baseline number means on screen.
    public var label: String {
        switch method {
        case .quietPeriodMedian:
            return "\(lookbackLabel) quiet median"
        case .allSamplesMedian:
            return "\(lookbackLabel) median"
        }
    }
}

/// Resolved rule snapshot, parsed condition metadata, and rule-scoped state transition history.
public struct AlertRuleDetailSnapshot: Sendable, Hashable {
    public let ruleID: String
    public let state: AlertState?
    public let metadata: AlertRuleParsedMetadata
    public let transitions: [AlertTransition]
    public let status: AlertStatus
    public let severity: AlertSeverity
    public let since: Date?
    public let lastEvaluatedAt: Date?
    public let lastValue: Double?
    public let groupKey: String?

    public init(
        ruleID: String,
        state: AlertState?,
        metadata: AlertRuleParsedMetadata,
        transitions: [AlertTransition],
        status: AlertStatus,
        severity: AlertSeverity,
        since: Date?,
        lastEvaluatedAt: Date?,
        lastValue: Double?,
        groupKey: String?
    ) {
        self.ruleID = ruleID
        self.state = state
        self.metadata = metadata
        self.transitions = transitions
        self.status = status
        self.severity = severity
        self.since = since
        self.lastEvaluatedAt = lastEvaluatedAt
        self.lastValue = lastValue
        self.groupKey = groupKey
    }

    /// Primary headline title displayed on the Alert Detail screen.
    public var displayTitle: String {
        if let metricName = metadata.metricName, !metricName.isEmpty {
            return metricName
        }
        return ruleID
    }

    /// Service extracted from group filters when present.
    public var service: String? {
        nonEmptyValue(metadata.groupFilters["service"])
    }

    /// Environment extracted from group filters (`env` or `environment`) when present.
    public var environment: String? {
        nonEmptyValue(metadata.groupFilters["env"] ?? metadata.groupFilters["environment"])
    }

    /// Server identifier extracted from group filters (`server_id`) when present.
    public var serverID: String? {
        nonEmptyValue(metadata.groupFilters["server_id"])
    }

    /// Remaining group filter key-value pairs not mapped to top-level service/environment/server fields.
    public var extraFilterAttributes: [String: String] {
        let reservedKeys: Set<String> = ["service", "env", "environment", "server_id"]
        return metadata.groupFilters.filter { !reservedKeys.contains($0.key) }
    }

    /// Human-readable rule kind label shown in the subtitle.
    public var ruleKindLabel: String {
        switch metadata.kind {
        case .metricThreshold:
            return "threshold alert"
        case .absence:
            return "absence alert"
        case .logRate:
            return "log rate alert"
        case .newIssue:
            return "new issue alert"
        case .unknown:
            return "alert rule"
        }
    }

    /// Semantic UI severity matching the rule's current evaluation state.
    public var statusSeverity: ObserveSeverity {
        switch status {
        case .ok:
            return .healthy
        case .pending:
            return .warning
        case .firing:
            switch severity {
            case .critical:
                return .critical
            case .warning:
                return .warning
            case .info:
                return .neutral
            }
        }
    }

    /// Subtitle summarizing service, environment, server, and alert category.
    public var contextSubtitle: String {
        var parts: [String] = []
        if let service {
            parts.append(service)
        }
        if let environment {
            parts.append(environment)
        }
        if let serverID, service == nil {
            parts.append("server \(serverID)")
        }
        if metadata.metricName != nil && metadata.metricName != ruleID {
            parts.append(ruleID)
        }
        parts.append(ruleKindLabel)
        return parts.joined(separator: " · ")
    }

    /// Human-readable threshold or evaluation condition summary.
    public func conditionSummary(unit: String?, locale: Locale = Locale(identifier: "en_US_POSIX")) -> String? {
        if let threshold = metadata.threshold {
            let formatted = ObserveMetricValueFormatter.format(threshold.value, unit: unit, locale: locale)
            let aggregationPrefix = metadata.aggregation.map { "\($0.rawValue) " } ?? ""
            return "\(aggregationPrefix)\(threshold.comparison.proseLabel) \(formatted)"
        }
        if let message = nonEmptyValue(state?.lastMessage) {
            return message
        }
        return nonEmptyValue(transitions.last?.summary)
    }

    private func nonEmptyValue(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}

/// Anchored query window passed when deriving Alert Detail series state.
public struct AlertSeriesWindow: Sendable, Hashable {
    public let timeRange: TimeRange
    public let bounds: ClosedRange<Date>
    public let step: TimeInterval

    public init(timeRange: TimeRange, bounds: ClosedRange<Date>, step: TimeInterval) {
        self.timeRange = timeRange
        self.bounds = bounds
        self.step = step
    }
}

/// Optional lookback sample set paired with its human-readable lookback window label.
public struct AlertBaselineInput: Sendable, Hashable {
    public let samples: [Double]
    public let lookbackLabel: String

    public init(samples: [Double], lookbackLabel: String) {
        self.samples = samples
        self.lookbackLabel = lookbackLabel
    }
}

/// Loaded metric series and derived KPI statistics for the Alert Detail chart and stat strip.
public struct AlertDetailSeriesState: Sendable, Hashable {
    public let isMetricBacked: Bool
    public let seriesName: String
    public let timeRange: TimeRange
    public let windowBounds: ClosedRange<Date>
    public let step: TimeInterval
    public let points: [ObserveChartPoint]
    public let threshold: ObserveChartThreshold?
    public let rawUnit: String?
    public let chartUnit: ObserveChartUnit
    public let currentValue: Double?
    public let peakValue: Double?
    public let baseline: AlertDetailBaseline?

    public init(
        isMetricBacked: Bool,
        seriesName: String,
        timeRange: TimeRange,
        windowBounds: ClosedRange<Date>,
        step: TimeInterval,
        points: [ObserveChartPoint],
        threshold: ObserveChartThreshold?,
        rawUnit: String?,
        chartUnit: ObserveChartUnit,
        currentValue: Double?,
        peakValue: Double?,
        baseline: AlertDetailBaseline?
    ) {
        self.isMetricBacked = isMetricBacked
        self.seriesName = seriesName
        self.timeRange = timeRange
        self.windowBounds = windowBounds
        self.step = step
        self.points = points
        self.threshold = threshold
        self.rawUnit = rawUnit
        self.chartUnit = chartUnit
        self.currentValue = currentValue
        self.peakValue = peakValue
        self.baseline = baseline
    }
}
