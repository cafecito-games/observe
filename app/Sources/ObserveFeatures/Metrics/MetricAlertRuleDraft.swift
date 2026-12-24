// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Comparison operators supported by metric threshold alerts.
public enum MetricAlertDraftOperator: String, Sendable, CaseIterable, Hashable, Codable {
    case greaterThan = ">"
    case greaterThanOrEqual = ">="
    case lessThan = "<"
    case lessThanOrEqual = "<="
    case equal = "=="

    public var displayName: String {
        switch self {
        case .greaterThan:
            return "Above"
        case .greaterThanOrEqual:
            return "At least"
        case .lessThan:
            return "Below"
        case .lessThanOrEqual:
            return "At most"
        case .equal:
            return "Equal to"
        }
    }
}

/// Severity levels supported by Observe alert rules.
public enum MetricAlertDraftSeverity: String, Sendable, CaseIterable, Hashable, Codable {
    case critical
    case warning
    case info

    public var displayName: String { rawValue.capitalized }

    public var alertSeverity: AlertSeverity {
        switch self {
        case .critical:
            return .critical
        case .warning:
            return .warning
        case .info:
            return .info
        }
    }
}

/// Editable alert rule composed directly from the store's canonical ``MetricExplorerQuery``.
public struct MetricAlertRuleDraft: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(rulesetName)/\(ruleID)/\(aggregation.rawValue)/\(windowDuration)"
    }

    public var ruleID: String
    public var rulesetName: String
    public var project: String
    public var severity: MetricAlertDraftSeverity
    public let query: MetricExplorerQuery
    public var aggregation: MetricAggregation
    public var windowDuration: String
    public var comparisonOperator: MetricAlertDraftOperator
    public var threshold: Double
    public var forDuration: String
    public var repeatInterval: String
    public var notifyResolved: Bool

    public init(
        ruleID: String,
        rulesetName: String,
        project: String,
        severity: MetricAlertDraftSeverity = .warning,
        query: MetricExplorerQuery,
        aggregation: MetricAggregation,
        windowDuration: String,
        comparisonOperator: MetricAlertDraftOperator = .greaterThan,
        threshold: Double,
        forDuration: String = "2m",
        repeatInterval: String = "30m",
        notifyResolved: Bool = true
    ) {
        self.ruleID = Self.sanitizeIdentifier(ruleID, fallback: "metric-alert")
        self.rulesetName = Self.sanitizeIdentifier(rulesetName, fallback: "default")
        self.project = project.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "default" : project
        self.severity = severity
        self.query = query
        self.aggregation = aggregation
        self.windowDuration = windowDuration
        self.comparisonOperator = comparisonOperator
        self.threshold = threshold
        self.forDuration = forDuration
        self.repeatInterval = repeatInterval
        self.notifyResolved = notifyResolved
    }

    /// Composes a prefilled ``MetricAlertRuleDraft`` directly from `query`, optional discovery
    /// metadata, and optional loaded results for threshold suggestion.
    public static func compose(
        from query: MetricExplorerQuery,
        metricInfo: MetricNameInfo? = nil,
        result: MetricQueryResult? = nil,
        referenceDate: Date = Date()
    ) -> MetricAlertRuleDraft? {
        guard query.hasMetricName else {
            return nil
        }

        let primaryAggregation = query.primaryAggregation
        let resolvedProject =
            query.project
            ?? metricInfo?.projectID
            ?? "default"
        let rawRuleID = "\(query.metricName)-\(primaryAggregation.rawValue)"
        let windowString = "5m"
        let suggestedThreshold = suggestThreshold(
            result: result,
            aggregation: primaryAggregation
        )

        return MetricAlertRuleDraft(
            ruleID: sanitizeIdentifier(rawRuleID, fallback: "metric-alert"),
            rulesetName: sanitizeIdentifier(resolvedProject, fallback: "default"),
            project: resolvedProject,
            severity: .warning,
            query: query,
            aggregation: primaryAggregation,
            windowDuration: windowString,
            comparisonOperator: .greaterThan,
            threshold: suggestedThreshold,
            forDuration: "2m",
            repeatInterval: "30m",
            notifyResolved: true
        )
    }

    /// Formats a ``TimeRange`` duration into the compact representation used by the alert editor.
    public static func goWindowDuration(
        for timeRange: TimeRange,
        referenceDate: Date = Date()
    ) -> String {
        let duration = timeRange.queryParameters(now: referenceDate).duration
        guard duration.isFinite, duration > 0 else {
            return "1m"
        }
        let wholeSeconds = Int(duration.rounded())
        if wholeSeconds >= 3_600 && wholeSeconds % 3_600 == 0 {
            return "\(wholeSeconds / 3_600)h"
        }
        if wholeSeconds >= 60 && wholeSeconds % 60 == 0 {
            return "\(wholeSeconds / 60)m"
        }
        return TimeRange.formatGoDuration(duration)
    }

    /// Sanitizes a raw identifier into Observe's `^[a-z0-9][a-z0-9_-]{0,63}$` rule/ruleset format.
    public static func sanitizeIdentifier(_ raw: String, fallback: String) -> String {
        MetricAlertIdentifier.sanitize(raw, fallback: fallback)
    }

    /// Produces the typed API request represented by the current editor values.
    public func makeRequest(notificationDestination: String) -> MetricAlertRuleRequest? {
        guard
            threshold.isFinite,
            let windowSeconds = Self.durationSeconds(windowDuration),
            let forSeconds = Self.durationSeconds(forDuration),
            let repeatIntervalSeconds = Self.durationSeconds(repeatInterval)
        else {
            return nil
        }

        return MetricAlertRuleRequest(
            ruleSetName: Self.sanitizeIdentifier(rulesetName, fallback: "default"),
            ruleID: Self.sanitizeIdentifier(ruleID, fallback: "metric-alert"),
            project: project,
            metric: query.metricName,
            aggregation: aggregation.rawValue,
            windowSeconds: windowSeconds,
            filters: query.whereFilters,
            groupBy: query.groupBy,
            comparisonOperator: comparisonOperator.rawValue,
            threshold: threshold,
            forSeconds: forSeconds,
            repeatIntervalSeconds: repeatIntervalSeconds,
            notificationDestination: notificationDestination,
            notifyResolved: notifyResolved,
            severity: severity.alertSeverity
        )
    }

    public static func durationSeconds(_ rawValue: String) -> Int64? {
        let value = rawValue.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard let suffix = value.last else {
            return nil
        }
        let numberPart = value.dropLast()
        guard let amount = Int64(numberPart), amount >= 0 else {
            return nil
        }
        switch suffix {
        case "s":
            return amount
        case "m":
            return amount * 60
        case "h":
            return amount * 3_600
        case "d":
            return amount * 86_400
        default:
            return nil
        }
    }

    private static func suggestThreshold(
        result: MetricQueryResult?,
        aggregation: MetricAggregation
    ) -> Double {
        guard let result else {
            return 1
        }
        let peak = result.series
            .flatMap { series in
                let summaryValue = series.summary[aggregation.rawValue].map { [$0] } ?? []
                let pointValues = series.points.compactMap { $0.value(for: aggregation) }
                return summaryValue + pointValues
            }
            .filter(\.isFinite)
            .max()

        guard let peak, peak > 0 else {
            return 1
        }

        let target = peak * 1.25
        if target >= 100 {
            return (target / 10).rounded() * 10
        }
        if target >= 10 {
            return target.rounded()
        }
        return (target * 100).rounded() / 100
    }
}

private enum MetricAlertIdentifier {
    static func sanitize(_ raw: String, fallback: String) -> String {
        var result = ""
        var previousWasSeparator = false

        for scalar in raw.lowercased().unicodeScalars {
            if isASCIIAlphanumeric(scalar) {
                result.append(Character(scalar))
                previousWasSeparator = false
            } else if !result.isEmpty && !previousWasSeparator {
                let separator: Character = scalar == "_" ? "_" : "-"
                result.append(separator)
                previousWasSeparator = true
            }
        }

        result = trimTrailingSeparators(result)
        guard !result.isEmpty else {
            return fallback
        }

        if let first = result.unicodeScalars.first, !isASCIIAlphanumeric(first) {
            result = "rule-\(result)"
        }

        let bounded = trimTrailingSeparators(String(result.prefix(64)))
        return bounded.isEmpty ? fallback : bounded
    }

    private static func isASCIIAlphanumeric(_ scalar: UnicodeScalar) -> Bool {
        (scalar.value >= 97 && scalar.value <= 122) || (scalar.value >= 48 && scalar.value <= 57)
    }

    private static func trimTrailingSeparators(_ input: String) -> String {
        var output = input
        while output.last == "-" || output.last == "_" {
            output.removeLast()
        }
        return output
    }
}
