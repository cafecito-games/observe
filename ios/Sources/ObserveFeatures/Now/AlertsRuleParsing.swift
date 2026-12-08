// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Comparison operator used in Observe alert threshold conditions.
public enum AlertThresholdOperator: String, Sendable, Hashable, CaseIterable {
    case greaterThan = ">"
    case greaterThanOrEqual = ">="
    case lessThan = "<"
    case lessThanOrEqual = "<="
    case equal = "=="

    /// Direction mapped to ``ObserveChartThresholdDirection`` for sparkline rendering.
    public var chartDirection: ObserveChartThresholdDirection {
        switch self {
        case .greaterThan, .greaterThanOrEqual, .equal:
            return .above
        case .lessThan, .lessThanOrEqual:
            return .below
        }
    }

    /// Human-readable preposition matching the Now screen mockup ("above", "below", "at least", etc.).
    public var proseLabel: String {
        switch self {
        case .greaterThan:
            return "above"
        case .greaterThanOrEqual:
            return "at least"
        case .lessThan:
            return "below"
        case .lessThanOrEqual:
            return "at most"
        case .equal:
            return "equal to"
        }
    }
}

/// Parsed threshold condition extracted from an Observe alert evaluation message.
public struct AlertThresholdCondition: Sendable, Hashable {
    public let comparison: AlertThresholdOperator
    public let value: Double

    public init(comparison: AlertThresholdOperator, value: Double) {
        self.comparison = comparison
        self.value = value
    }

    /// Formats a threshold multiple caption when `currentValue` and `value` produce a meaningful ratio.
    public func formattedMultiple(
        for currentValue: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String? {
        guard currentValue.isFinite, value.isFinite, value > 0, currentValue >= 0 else {
            return nil
        }
        let ratio = currentValue / value
        guard ratio.isFinite, ratio > 0 else {
            return nil
        }
        let fractionDigits: Int
        switch comparison {
        case .lessThan, .lessThanOrEqual:
            fractionDigits = (ratio >= 0.95 && ratio < 1.0) ? 2 : 1
        case .greaterThan, .greaterThanOrEqual, .equal:
            fractionDigits = (ratio > 1.0 && ratio < 1.05) ? 2 : 1
        }
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.minimumFractionDigits = fractionDigits
        formatter.maximumFractionDigits = fractionDigits
        let formattedRatio = formatter.string(from: NSNumber(value: ratio)) ?? String(format: "%.1f", ratio)
        return "\(formattedRatio)× threshold"
    }
}

/// High-level alert rule category inferred from the Observe server evaluation message.
public enum AlertRuleKind: String, Sendable, Hashable {
    case metricThreshold
    case absence
    case logRate
    case newIssue
    case unknown
}

/// Structured metadata derived from an ``AlertState`` or ``AlertTransition`` message without
/// requiring a separate server rule-definition endpoint.
public struct AlertRuleParsedMetadata: Sendable, Hashable {
    public let kind: AlertRuleKind
    public let metricName: String?
    public let aggregation: MetricAggregation?
    public let threshold: AlertThresholdCondition?
    public let groupFilters: [String: String]
    public let windowDuration: TimeInterval?
    public let inferredUnit: String?

    public init(
        kind: AlertRuleKind,
        metricName: String? = nil,
        aggregation: MetricAggregation? = nil,
        threshold: AlertThresholdCondition? = nil,
        groupFilters: [String: String] = [:],
        windowDuration: TimeInterval? = nil,
        inferredUnit: String? = nil
    ) {
        self.kind = kind
        self.metricName = metricName
        self.aggregation = aggregation
        self.threshold = threshold
        self.groupFilters = groupFilters
        self.windowDuration = windowDuration
        self.inferredUnit = inferredUnit
    }

    /// Builds a ``MetricQuery`` for fetching a rule's sparkline series, or `nil` for non-metric rules.
    public func makeSparklineQuery(timeRange: TimeRange) -> MetricQuery? {
        guard let metricName, !metricName.isEmpty else {
            return nil
        }
        let resolvedAggregation = aggregation ?? (kind == .absence ? .count : .avg)
        return MetricQuery(
            name: metricName,
            timeRange: timeRange,
            aggregations: [resolvedAggregation],
            whereFilters: groupFilters
        )
    }
}

/// Pure parser turning Observe server alert evaluation messages (`last_message` / `summary`) and
/// `group_key` values into structured metadata for cards, threshold multiples, and sparkline queries.
public enum AlertRuleSummaryParser: Sendable {
    public static func parse(state: AlertState) -> AlertRuleParsedMetadata {
        parse(groupKey: state.groupKey, message: state.lastMessage)
    }

    public static func parse(transition: AlertTransition) -> AlertRuleParsedMetadata {
        parse(groupKey: transition.groupKey, message: transition.summary)
    }

    public static func parse(groupKey: String?, message: String?) -> AlertRuleParsedMetadata {
        var groupFilters = parseGroupKey(groupKey)
        let trimmed = message?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !trimmed.isEmpty else {
            return AlertRuleParsedMetadata(kind: .unknown, groupFilters: groupFilters)
        }
        if trimmed.hasPrefix("Metric ") {
            return parseMetricMessage(trimmed, baseGroupFilters: groupFilters)
        }
        if trimmed.hasPrefix("Matched ") {
            return parseLogRateMessage(trimmed, groupFilters: groupFilters)
        }
        if trimmed.hasPrefix("Unresolved issue ") || trimmed.hasPrefix("Issue ") {
            return AlertRuleParsedMetadata(kind: .newIssue, groupFilters: groupFilters)
        }
        for (key, value) in extractBracketFilters(from: trimmed) where groupFilters[key] == nil {
            groupFilters[key] = value
        }
        return AlertRuleParsedMetadata(
            kind: .unknown,
            threshold: parseThresholdClause(in: trimmed),
            groupFilters: groupFilters
        )
    }

    public static func parseGroupKey(_ groupKey: String?) -> [String: String] {
        guard let trimmed = groupKey?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return [:]
        }
        var filters: [String: String] = [:]
        for pair in trimmed.split(separator: ",") {
            guard let equalsIndex = pair.firstIndex(of: "=") else {
                continue
            }
            let key = pair[..<equalsIndex].trimmingCharacters(in: .whitespacesAndNewlines)
            let value = pair[pair.index(after: equalsIndex)...].trimmingCharacters(in: .whitespacesAndNewlines)
            if !key.isEmpty && !value.isEmpty {
                filters[key] = value
            }
        }
        return filters
    }

    public static func parseGoDuration(_ raw: String) -> TimeInterval? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return nil
        }
        var index = trimmed.startIndex
        var totalSeconds: TimeInterval = 0
        var parsedAnyUnit = false
        while index < trimmed.endIndex {
            let numberStart = index
            while index < trimmed.endIndex, trimmed[index].isNumber || trimmed[index] == "." {
                index = trimmed.index(after: index)
            }
            guard index > numberStart, let amount = Double(trimmed[numberStart..<index]) else {
                return nil
            }
            let unitStart = index
            while index < trimmed.endIndex, trimmed[index].isLetter || trimmed[index] == "µ" {
                index = trimmed.index(after: index)
            }
            guard let multiplier = goDurationUnitMultiplier(String(trimmed[unitStart..<index])) else {
                return nil
            }
            totalSeconds += amount * multiplier
            parsedAnyUnit = true
        }
        return parsedAnyUnit ? totalSeconds : nil
    }

    /// Multiplier applied to raw metric/threshold values before handing them to ``ObserveChart``
    /// so scaled units (such as `ratio` rendered as `.percent`) match ``ObserveMetricValueFormatter``.
    public static func chartValueScale(for rawUnit: String?) -> Double {
        let normalized = rawUnit?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
        return normalized == "ratio" ? 100 : 1
    }

    public static func chartUnit(for rawUnit: String?) -> ObserveChartUnit {
        let normalized = rawUnit?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
        switch normalized {
        case "", "none", "1", "count": return .count
        case "ms", "millisecond", "milliseconds": return .milliseconds
        case "s", "second", "seconds": return .seconds
        case "%", "percent", "ratio": return .percent
        case "b", "byte", "bytes": return .bytes
        case "/s", "1/s", "req/s", "per_second": return .perSecond
        case "/min", "1/min", "per_minute": return .perMinute
        default: return .custom(rawUnit?.trimmingCharacters(in: .whitespacesAndNewlines) ?? "")
        }
    }
}

extension AlertRuleSummaryParser {
    private static func parseMetricMessage(
        _ message: String,
        baseGroupFilters: [String: String]
    ) -> AlertRuleParsedMetadata {
        let tokens = message.dropFirst("Metric ".count).split(
            separator: " ", maxSplits: 1, omittingEmptySubsequences: true)
        guard let metricToken = tokens.first else {
            return AlertRuleParsedMetadata(kind: .unknown, groupFilters: baseGroupFilters)
        }
        let metricName = String(metricToken)
        let tail = tokens.count > 1 ? String(tokens[1]) : ""
        var groupFilters = baseGroupFilters
        for (key, value) in extractBracketFilters(from: tail) where groupFilters[key] == nil {
            groupFilters[key] = value
        }
        if tail.contains("produced zero samples in the last ") || tail.contains("samples in the last ") {
            return AlertRuleParsedMetadata(
                kind: .absence,
                metricName: metricName,
                aggregation: .count,
                threshold: AlertThresholdCondition(comparison: .lessThan, value: 1),
                groupFilters: groupFilters,
                windowDuration: extractDuration(after: "in the last ", in: tail)
            )
        }
        return AlertRuleParsedMetadata(
            kind: .metricThreshold,
            metricName: metricName,
            aggregation: extractLeadingAggregation(from: tail),
            threshold: parseThresholdClause(in: tail),
            groupFilters: groupFilters,
            windowDuration: extractDuration(after: "no samples in ", in: tail),
            inferredUnit: inferUnit(fromMetricName: metricName)
        )
    }

    private static func parseLogRateMessage(
        _ message: String,
        groupFilters: [String: String]
    ) -> AlertRuleParsedMetadata {
        let windowDuration = extractDuration(after: "logs in ", in: message)
        let isPerMinute = windowDuration.map { abs($0 - 60) < 0.5 } ?? false
        return AlertRuleParsedMetadata(
            kind: .logRate,
            threshold: parseThresholdClause(in: message),
            groupFilters: groupFilters,
            windowDuration: windowDuration,
            inferredUnit: isPerMinute ? "/min" : nil
        )
    }

    private static func extractLeadingAggregation(from tail: String) -> MetricAggregation? {
        guard tail.hasPrefix("("), let closingIndex = tail.firstIndex(of: ")") else {
            return nil
        }
        let inner = String(tail[tail.index(after: tail.startIndex)..<closingIndex])
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        return MetricAggregation(rawValue: inner)
    }

    private static func extractBracketFilters(from text: String) -> [String: String] {
        guard let openIndex = text.firstIndex(of: "["),
            let closeIndex = text[openIndex...].firstIndex(of: "]"),
            closeIndex > openIndex
        else {
            return [:]
        }
        return parseGroupKey(String(text[text.index(after: openIndex)..<closeIndex]))
    }

    private static func parseThresholdClause(in text: String) -> AlertThresholdCondition? {
        guard let openParen = text.lastIndex(of: "("),
            let closeParen = text[openParen...].firstIndex(of: ")"),
            closeParen > openParen
        else {
            return nil
        }
        var clause = String(text[text.index(after: openParen)..<closeParen])
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if clause.hasPrefix("threshold ") {
            clause = String(clause.dropFirst("threshold ".count)).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let ordered: [AlertThresholdOperator] = [
            .greaterThanOrEqual, .lessThanOrEqual, .equal, .greaterThan, .lessThan,
        ]
        for comparison in ordered where clause.hasPrefix(comparison.rawValue) {
            let valueText = clause.dropFirst(comparison.rawValue.count).trimmingCharacters(in: .whitespacesAndNewlines)
            if let thresholdValue = Double(valueText), thresholdValue.isFinite {
                return AlertThresholdCondition(comparison: comparison, value: thresholdValue)
            }
        }
        return nil
    }

    private static func extractDuration(after marker: String, in text: String) -> TimeInterval? {
        guard let range = text.range(of: marker) else {
            return nil
        }
        let token =
            text[range.upperBound...].split(separator: " ", maxSplits: 1, omittingEmptySubsequences: true)
            .first.map(String.init) ?? ""
        return parseGoDuration(token.trimmingCharacters(in: CharacterSet(charactersIn: ".,;:()")))
    }

    private static func inferUnit(fromMetricName name: String) -> String? {
        let lower = name.lowercased()
        let isMs =
            lower.hasSuffix("_ms") || lower.hasSuffix(".ms")
            || lower.contains("duration_ms") || lower.contains("latency_ms")
        if isMs {
            return "ms"
        }
        if lower.hasSuffix("_seconds") || lower.hasSuffix("_sec") || lower.hasSuffix(".seconds") {
            return "s"
        }
        if lower.hasSuffix("_bytes") || lower.hasSuffix(".bytes") {
            return "bytes"
        }
        if lower.hasSuffix("_percent") || lower.hasSuffix("_pct") || lower.hasSuffix(".percent") {
            return "%"
        }
        return nil
    }

    private static func goDurationUnitMultiplier(_ unit: String) -> TimeInterval? {
        switch unit {
        case "ns": return 1e-9
        case "us", "µs": return 1e-6
        case "ms": return 1e-3
        case "s": return 1
        case "m": return 60
        case "h": return 3_600
        default: return nil
        }
    }
}
