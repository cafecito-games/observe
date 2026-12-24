// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Metric-type aggregation policy governing which server aggregations are meaningful for each
/// ``MetricType`` instrument kind.
public enum MetricAggregationPolicy: Sendable {
    /// All server-supported aggregations in canonical display order.
    public static let allSupportedOrder: [MetricAggregation] = [
        .p99,
        .p95,
        .p90,
        .p50,
        .avg,
        .rate,
        .sum,
        .min,
        .max,
        .last,
        .count,
    ]

    /// Returns the ordered aggregations meaningful for `metricType`.
    ///
    /// When `metricType` is `nil` (for example, before discovery completes), all server
    /// aggregations remain available so deep-linked queries are preserved until reconciliation.
    public static func supportedAggregations(for metricType: MetricType?) -> [MetricAggregation] {
        guard let metricType else {
            return allSupportedOrder
        }
        switch metricType {
        case .distribution:
            return [.p99, .p95, .p90, .p50, .avg, .min, .max, .count]
        case .counter:
            return [.rate, .sum, .count]
        case .gauge:
            return [.avg, .last, .min, .max, .count]
        }
    }

    /// Primary default aggregation selected when switching to a metric of `metricType`.
    public static func defaultAggregation(for metricType: MetricType?) -> MetricAggregation {
        guard let metricType else {
            return .avg
        }
        switch metricType {
        case .distribution:
            return .p99
        case .counter:
            return .rate
        case .gauge:
            return .avg
        }
    }

    /// Returns `true` if `aggregation` is supported for `metricType`.
    public static func isSupported(
        _ aggregation: MetricAggregation,
        for metricType: MetricType?
    ) -> Bool {
        supportedAggregations(for: metricType).contains(aggregation)
    }

    /// Filters and deduplicates `aggregations` to those valid for `metricType`, falling back to
    /// ``defaultAggregation(for:)`` if none remain.
    public static func reconciledAggregations(
        _ aggregations: [MetricAggregation],
        for metricType: MetricType?
    ) -> [MetricAggregation] {
        let allowed = Set(supportedAggregations(for: metricType))
        var seen: Set<MetricAggregation> = []
        var filtered: [MetricAggregation] = []
        for aggregation in aggregations where allowed.contains(aggregation) {
            if seen.insert(aggregation).inserted {
                filtered.append(aggregation)
            }
        }
        if filtered.isEmpty {
            return [defaultAggregation(for: metricType)]
        }
        return filtered
    }
}

/// Single canonical value object representing a metric explorer query under construction.
///
/// Query execution, SwiftData saved-query persistence/recall, and "Alert on this" rule draft
/// composition all operate directly on this value type so they never drift.
public struct MetricExplorerQuery: Sendable, Hashable, Codable {
    /// Standard top-k presets offered by the query builder controls.
    public static let standardTopKOptions: [Int] = [3, 5, 10, 20]

    /// Standard explicit step overrides (in seconds) offered alongside the window-based default.
    public static let standardStepOptions: [TimeInterval] = [
        10,
        30,
        60,
        5 * 60,
        15 * 60,
        60 * 60,
    ]

    public var project: String?
    public var metricName: String
    public var aggregations: [MetricAggregation]
    public var groupBy: [String]
    public var whereFilters: [String: String]
    public var topK: Int?
    public var timeRange: TimeRange
    public var stepOverride: TimeInterval?

    public init(
        project: String? = nil,
        metricName: String = "",
        aggregations: [MetricAggregation] = [.avg],
        groupBy: [String] = [],
        whereFilters: [String: String] = [:],
        topK: Int? = nil,
        timeRange: TimeRange = .last1Hour,
        stepOverride: TimeInterval? = nil
    ) {
        self.project = Self.normalizedOptionalString(project)
        self.metricName = metricName.trimmingCharacters(in: .whitespacesAndNewlines)
        self.aggregations = Self.deduplicated(aggregations)
        self.groupBy = Self.deduplicatedStrings(groupBy)
        self.whereFilters = Self.normalizedWhereFilters(whereFilters)
        if let topK, topK > 0 {
            self.topK = topK
        } else {
            self.topK = nil
        }
        self.timeRange = timeRange
        if let stepOverride, stepOverride.isFinite, stepOverride > 0 {
            self.stepOverride = max(stepOverride, TimeRange.minimumStep)
        } else {
            self.stepOverride = nil
        }
    }

    /// `true` when ``metricName`` is non-empty and ready to query.
    public var hasMetricName: Bool {
        !metricName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// `true` when using the window's automatic default step instead of a manual override.
    public var isUsingDefaultStep: Bool {
        stepOverride == nil
    }

    /// Effective aggregation bucket step in seconds (respecting ``stepOverride`` or defaulting
    /// from ``timeRange``).
    public var effectiveStep: TimeInterval {
        timeRange.queryParameters(
            now: Date(timeIntervalSince1970: 0),
            step: stepOverride
        ).step
    }

    /// Human-readable short label for the effective step (for example, `"10s"`, `"1m"`, `"5m"`, `"1h"`).
    public var effectiveStepLabel: String {
        Self.shortStepLabel(for: effectiveStep)
    }

    /// Primary aggregation used for single-aggregation contexts such as alert threshold drafts.
    public var primaryAggregation: MetricAggregation {
        aggregations.first ?? .avg
    }

    /// Returns a copy of this query with aggregations reconciled for `metricType`.
    public func reconciled(for metricType: MetricType?) -> MetricExplorerQuery {
        var copy = self
        copy.aggregations = MetricAggregationPolicy.reconciledAggregations(
            aggregations,
            for: metricType
        )
        return copy
    }

    /// Converts this canonical query into an `ObserveKit` ``MetricQuery`` for `MetricService`.
    public func toMetricQuery(for metricType: MetricType? = nil) -> MetricQuery {
        let resolvedAggregations = MetricAggregationPolicy.reconciledAggregations(
            aggregations,
            for: metricType
        )
        let resolvedStep: TimeInterval?
        if let stepOverride, stepOverride.isFinite, stepOverride > 0 {
            resolvedStep = max(stepOverride, TimeRange.minimumStep)
        } else {
            resolvedStep = nil
        }

        return MetricQuery(
            project: Self.normalizedOptionalString(project),
            name: metricName.trimmingCharacters(in: .whitespacesAndNewlines),
            timeRange: timeRange,
            step: resolvedStep,
            aggregations: resolvedAggregations,
            whereFilters: Self.normalizedWhereFilters(whereFilters),
            groupBy: Self.deduplicatedStrings(groupBy),
            top: topK.flatMap { $0 > 0 ? $0 : nil }
        )
    }

    /// Formats a step duration in seconds into a compact human label (for example `"10s"`, `"1m"`, `"1h"`).
    public static func shortStepLabel(for seconds: TimeInterval) -> String {
        guard seconds.isFinite, seconds > 0 else {
            return "10s"
        }
        let wholeSeconds = Int(seconds.rounded())
        if wholeSeconds >= 3_600 && wholeSeconds % 3_600 == 0 {
            return "\(wholeSeconds / 3_600)h"
        }
        if wholeSeconds >= 60 && wholeSeconds % 60 == 0 {
            return "\(wholeSeconds / 60)m"
        }
        return "\(wholeSeconds)s"
    }

    private static func normalizedOptionalString(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines),
            !trimmed.isEmpty
        else {
            return nil
        }
        return trimmed
    }

    private static func deduplicated(_ items: [MetricAggregation]) -> [MetricAggregation] {
        var seen: Set<MetricAggregation> = []
        var result: [MetricAggregation] = []
        for item in items where seen.insert(item).inserted {
            result.append(item)
        }
        return result.isEmpty ? [.avg] : result
    }

    private static func deduplicatedStrings(_ items: [String]) -> [String] {
        var seen: Set<String> = []
        var result: [String] = []
        for rawItem in items {
            let trimmed = rawItem.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                continue
            }
            if seen.insert(trimmed).inserted {
                result.append(trimmed)
            }
        }
        return result
    }

    private static func normalizedWhereFilters(_ filters: [String: String]) -> [String: String] {
        var normalized: [String: String] = [:]
        for (rawKey, rawValue) in filters {
            let key = rawKey.trimmingCharacters(in: .whitespacesAndNewlines)
            let value = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !key.isEmpty, !value.isEmpty else {
                continue
            }
            normalized[key] = value
        }
        return normalized
    }
}
