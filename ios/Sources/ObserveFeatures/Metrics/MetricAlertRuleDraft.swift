// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Comparison operators supported by Observe `metric_threshold` alert rules in `alerts.yaml`.
public enum MetricAlertDraftOperator: String, Sendable, CaseIterable, Hashable, Codable {
    case greaterThan = ">"
    case greaterThanOrEqual = ">="
    case lessThan = "<"
    case lessThanOrEqual = "<="
    case equal = "=="
}

/// Severity levels supported by Observe `alerts.yaml` rules.
public enum MetricAlertDraftSeverity: String, Sendable, CaseIterable, Hashable, Codable {
    case critical
    case warning
    case info
}

/// Non-submitting alert rule draft composed directly from the store's canonical
/// ``MetricExplorerQuery``.
///
/// Device tokens are scoped read-only for alert rules by design; this draft generates a copyable
/// `alerts.yaml` snippet to validate and submit via the CLI (`observe alerts submit`).
public struct MetricAlertRuleDraft: Sendable, Hashable, Identifiable {
    /// Explicit CLI command for validating a local `alerts.yaml` file.
    public static let validateCommand = "observe alerts validate --file alerts.yaml"

    /// Explicit CLI command for submitting alert rules with an admin token.
    public static let submitCommand = "observe alerts submit --file alerts.yaml"

    /// Explanation displayed in the UI clarifying why rules cannot be submitted from iOS.
    public static let readOnlyExplanation =
        "Device tokens are read-only for alert rules by design. Copy or share this draft into your "
        + "repository's alerts.yaml and apply it with an admin token using 'observe alerts submit'."

    public var id: String {
        "\(rulesetName)/\(ruleID)/\(aggregation.rawValue)/\(windowDuration)"
    }

    public var ruleID: String
    public var rulesetName: String
    public var project: String
    public var notifyDestination: String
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
        notifyDestination: String = "alerts",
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
        self.notifyDestination = Self.sanitizeIdentifier(notifyDestination, fallback: "alerts")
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
        let windowString = goWindowDuration(for: query.timeRange, referenceDate: referenceDate)
        let suggestedThreshold = suggestThreshold(
            result: result,
            aggregation: primaryAggregation
        )

        return MetricAlertRuleDraft(
            ruleID: sanitizeIdentifier(rawRuleID, fallback: "metric-alert"),
            rulesetName: sanitizeIdentifier(resolvedProject, fallback: "default"),
            project: resolvedProject,
            notifyDestination: "alerts",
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

    /// Renders a valid Observe `alerts.yaml` snippet ready to copy or share.
    public var yamlSnippet: String {
        MetricAlertYAMLFormatter.render(self)
    }

    /// Formats a ``TimeRange`` duration into a Go `time.ParseDuration` string suitable for
    /// `alerts.yaml` (`window:`).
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
        MetricAlertYAMLFormatter.sanitizeIdentifier(raw, fallback: fallback)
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

private enum MetricAlertYAMLFormatter {
    static func render(_ draft: MetricAlertRuleDraft) -> String {
        let sanitizedRuleID = sanitizeIdentifier(draft.ruleID, fallback: "metric-alert")
        let sanitizedRuleset = sanitizeIdentifier(draft.rulesetName, fallback: "default")
        let sanitizedNotify = sanitizeIdentifier(draft.notifyDestination, fallback: "alerts")

        var lines: [String] = [
            "# Apply with an admin token:",
            "#   \(MetricAlertRuleDraft.validateCommand)",
            "#   \(MetricAlertRuleDraft.submitCommand)",
            "ruleset: \(sanitizedRuleset)",
            "project: \(yamlScalar(draft.project))",
            "notify: \(sanitizedNotify)",
            "",
            "rules:",
            "  - id: \(sanitizedRuleID)",
            "    type: metric_threshold",
            "    severity: \(draft.severity.rawValue)",
            "    metric: \(yamlScalar(draft.query.metricName))",
            "    agg: \(draft.aggregation.rawValue)",
            "    window: \(draft.windowDuration)",
        ]

        if !draft.query.whereFilters.isEmpty {
            lines.append("    where:")
            for key in draft.query.whereFilters.keys.sorted() {
                if let value = draft.query.whereFilters[key] {
                    lines.append("      \(yamlScalar(key)): \(yamlScalar(value))")
                }
            }
        }

        if !draft.query.groupBy.isEmpty {
            lines.append("    group_by:")
            for key in draft.query.groupBy {
                lines.append("      - \(yamlScalar(key))")
            }
        }

        lines.append("    op: \"\(draft.comparisonOperator.rawValue)\"")
        lines.append("    threshold: \(formatThreshold(draft.threshold))")
        lines.append("    for: \(draft.forDuration)")
        lines.append("    repeat_interval: \(draft.repeatInterval)")
        lines.append("    notify_resolved: \(draft.notifyResolved ? "true" : "false")")

        return lines.joined(separator: "\n")
    }

    static func sanitizeIdentifier(_ raw: String, fallback: String) -> String {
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

    private static func formatThreshold(_ value: Double) -> String {
        guard value.isFinite else {
            return "1"
        }
        if abs(value.rounded() - value) < 1e-9 {
            return String(format: "%.0f", value)
        }
        var trimmed = String(format: "%.4f", value)
        while trimmed.hasSuffix("0") {
            trimmed.removeLast()
        }
        if trimmed.hasSuffix(".") {
            trimmed.removeLast()
        }
        return trimmed
    }

    private static func yamlScalar(_ raw: String) -> String {
        let reserved: Set<String> = [
            "true", "false", "null", "yes", "no", "on", "off", "~",
        ]
        let specialCharacters = ":#{}[]&*!|>'\"%@`?\n\r\t,"
        let needsQuoting =
            raw.isEmpty
            || reserved.contains(raw.lowercased())
            || Double(raw) != nil
            || raw.hasPrefix(" ")
            || raw.hasSuffix(" ")
            || raw.hasPrefix("-")
            || raw.contains { specialCharacters.contains($0) }

        guard needsQuoting else {
            return raw
        }

        let escaped =
            raw
            .replacingOccurrences(of: "\\", with: "\\\\")
            .replacingOccurrences(of: "\"", with: "\\\"")
            .replacingOccurrences(of: "\n", with: "\\n")
            .replacingOccurrences(of: "\r", with: "\\r")
            .replacingOccurrences(of: "\t", with: "\\t")
        return "\"\(escaped)\""
    }
}
