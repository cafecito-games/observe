// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Output shape for an evaluated batch formula (`series` or `scalar`).
public enum BatchMetricOutput: String, Sendable, Hashable, CaseIterable, Codable {
    case series
    case scalar
}

/// Named metric or bucketed log-count leaf operand submitted to `POST /v1/metrics/batch`.
public struct BatchMetricQuery: Sendable, Hashable {
    public let name: String
    public let source: DashboardQuerySource
    public let project: String?
    public let metric: String?
    public let search: String?
    public let levels: [LogLevel]
    public let whereFilters: [String: String]
    public let groupBy: [String]
    public let aggregation: MetricAggregation?

    public init(
        name: String,
        source: DashboardQuerySource = .metrics,
        project: String? = nil,
        metric: String? = nil,
        search: String? = nil,
        levels: [LogLevel] = [],
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        aggregation: MetricAggregation? = nil
    ) {
        self.name = name
        self.source = source
        self.project = project
        self.metric = metric
        self.search = search
        self.levels = levels
        self.whereFilters = whereFilters
        self.groupBy = groupBy
        self.aggregation = aggregation
    }
}

/// Named arithmetic formula evaluated over declared leaf queries and other formulas in `POST /v1/metrics/batch`.
public struct BatchMetricFormula: Sendable, Hashable {
    public let name: String
    public let expression: String
    public let output: BatchMetricOutput
    public let aggregation: MetricAggregation?
    public let aggregationOrder: DashboardAggregationOrder?
    public let top: Int?
    public let compare: DashboardCompareMode?

    public init(
        name: String,
        expression: String,
        output: BatchMetricOutput = .series,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        top: Int? = nil,
        compare: DashboardCompareMode? = nil
    ) {
        self.name = name
        self.expression = expression
        self.output = output
        self.aggregation = aggregation
        self.aggregationOrder = aggregationOrder
        self.top = top
        self.compare = compare
    }
}

/// Domain-level batch metric and formula request for `POST /v1/metrics/batch`.
public struct BatchMetricsRequest: Sendable, Hashable {
    /// Maximum number of leaf queries accepted by the server per batch request.
    public static let maxQueries = 64
    /// Maximum number of formulas accepted by the server per batch request.
    public static let maxFormulas = 64

    public let timeRange: TimeRange
    public let step: TimeInterval?
    public let queries: [BatchMetricQuery]
    public let formulas: [BatchMetricFormula]
    public let includeQueries: Bool

    public init(
        timeRange: TimeRange = .last1Hour,
        step: TimeInterval? = nil,
        queries: [BatchMetricQuery],
        formulas: [BatchMetricFormula] = [],
        includeQueries: Bool = false
    ) {
        self.timeRange = timeRange
        self.step = step
        self.queries = queries
        self.formulas = formulas
        self.includeQueries = includeQueries
    }
}

/// Single UTC-aligned bucket point returned inside a batch series.
///
/// A `nil` ``value`` denotes an explicit gap (missing operand, division by zero, or non-finite arithmetic).
public struct BatchMetricPoint: Sendable, Hashable {
    public let timestamp: Date
    public let value: Double?

    public init(timestamp: Date, value: Double?) {
        self.timestamp = timestamp
        self.value = value
    }
}

/// One grouped or ungrouped evaluated series returned by `POST /v1/metrics/batch`.
public struct BatchMetricSeries: Sendable, Hashable {
    public let labels: [String: String]
    public let points: [BatchMetricPoint]
    /// Scalar evaluated value when the parent result has `.scalar` output, or `nil` for an explicit gap.
    public let value: Double?
    /// Previous-window scalar value when `compare == .previousWindow`, or `nil` for an explicit gap.
    public let previousValue: Double?

    public init(
        labels: [String: String] = [:],
        points: [BatchMetricPoint] = [],
        value: Double? = nil,
        previousValue: Double? = nil
    ) {
        self.labels = labels
        self.points = points
        self.value = value
        self.previousValue = previousValue
    }
}

/// Evaluated result for one named formula returned by `POST /v1/metrics/batch`.
public struct BatchFormulaResult: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let output: BatchMetricOutput
    public let series: [BatchMetricSeries]
    /// Inclusive start timestamp of the previous comparison window when `compare == .previousWindow`.
    public let previousFrom: Date?
    /// Exclusive end timestamp of the previous comparison window when `compare == .previousWindow`.
    public let previousTo: Date?

    public init(
        name: String,
        output: BatchMetricOutput,
        series: [BatchMetricSeries],
        previousFrom: Date? = nil,
        previousTo: Date? = nil
    ) {
        self.name = name
        self.output = output
        self.series = series
        self.previousFrom = previousFrom
        self.previousTo = previousTo
    }
}

/// Normalized leaf query result returned by `POST /v1/metrics/batch` when `includeQueries` is `true`.
public struct BatchQueryResult: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let series: [BatchMetricSeries]

    public init(name: String, series: [BatchMetricSeries]) {
        self.name = name
        self.series = series
    }
}

/// Response returned by `POST /v1/metrics/batch`.
public struct BatchMetricsResult: Sendable, Hashable {
    public let from: Date
    public let to: Date
    /// Resolved bucket aggregation step in seconds.
    public let step: TimeInterval
    public let formulas: [BatchFormulaResult]
    /// Normalized leaf query results, present only when `includeQueries` was `true`.
    public let queries: [BatchQueryResult]?

    public init(
        from: Date,
        to: Date,
        step: TimeInterval,
        formulas: [BatchFormulaResult],
        queries: [BatchQueryResult]? = nil
    ) {
        self.from = from
        self.to = to
        self.step = step
        self.formulas = formulas
        self.queries = queries
    }

    /// Looks up an evaluated formula result by its declared name.
    public func formula(named name: String) -> BatchFormulaResult? {
        formulas.first { $0.name == name }
    }

    /// Looks up a normalized leaf query result by its declared name.
    public func query(named name: String) -> BatchQueryResult? {
        queries?.first { $0.name == name }
    }
}
