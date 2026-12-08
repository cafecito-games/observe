// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Metric instrument kind ingested by Observe.
public enum MetricType: String, Sendable, Hashable, CaseIterable, Codable {
    case counter
    case gauge
    case distribution
}

/// Aggregation functions supported by `GET /v1/metrics/query`.
public enum MetricAggregation: String, Sendable, Hashable, CaseIterable, Codable {
    case avg
    case sum
    case min
    case max
    case last
    case count
    case rate
    case p50
    case p90
    case p95
    case p99
}

/// Discovery metadata for an ingested metric returned by `GET /v1/metrics/names`.
public struct MetricNameInfo: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(projectID):\(name):\(type.rawValue)"
    }

    public let projectID: String
    public let name: String
    public let type: MetricType
    public let unit: String?
    public let seriesCount: Int
    public let attributes: [String: [String]]

    public init(
        projectID: String,
        name: String,
        type: MetricType,
        unit: String? = nil,
        seriesCount: Int,
        attributes: [String: [String]] = [:]
    ) {
        self.projectID = projectID
        self.name = name
        self.type = type
        self.unit = unit
        self.seriesCount = seriesCount
        self.attributes = attributes
    }
}

/// A single time bucket in a queried metric series.
public struct MetricPoint: Sendable, Hashable {
    public let timestamp: Date
    public let values: [String: Double]
    public let count: Int64

    public init(
        timestamp: Date,
        values: [String: Double],
        count: Int64
    ) {
        self.timestamp = timestamp
        self.values = values
        self.count = count
    }

    /// Returns the aggregated value for a typed aggregation function if present in this bucket.
    public func value(for aggregation: MetricAggregation) -> Double? {
        values[aggregation.rawValue]
    }
}

/// One grouped time series returned by `GET /v1/metrics/query`.
public struct MetricSeries: Sendable, Hashable, Identifiable {
    public var id: String {
        if labels.isEmpty {
            return name
        }
        let encodedLabels = labels.keys.sorted().map { key in
            "\(key)=\(labels[key] ?? "")"
        }.joined(separator: ",")
        return "\(name){\(encodedLabels)}"
    }

    public let name: String
    public let type: MetricType
    public let unit: String?
    public let labels: [String: String]
    public let points: [MetricPoint]
    public let summary: [String: Double]

    public init(
        name: String,
        type: MetricType,
        unit: String? = nil,
        labels: [String: String] = [:],
        points: [MetricPoint],
        summary: [String: Double] = [:]
    ) {
        self.name = name
        self.type = type
        self.unit = unit
        self.labels = labels
        self.points = points
        self.summary = summary
    }
}

/// Time-series query response returned by `GET /v1/metrics/query`.
public struct MetricQueryResult: Sendable, Hashable {
    public let name: String
    public let from: Date
    public let to: Date
    /// Effective bucket aggregation step in seconds.
    public let step: TimeInterval
    public let series: [MetricSeries]

    public init(
        name: String,
        from: Date,
        to: Date,
        step: TimeInterval,
        series: [MetricSeries]
    ) {
        self.name = name
        self.from = from
        self.to = to
        self.step = step
        self.series = series
    }
}

/// Domain-level query specification for `GET /v1/metrics/query`.
public struct MetricQuery: Sendable, Hashable {
    public let project: String?
    public let name: String
    public let timeRange: TimeRange
    public let step: TimeInterval?
    public let aggregations: [MetricAggregation]
    public let whereFilters: [String: String]
    public let groupBy: [String]
    public let top: Int?

    public init(
        project: String? = nil,
        name: String,
        timeRange: TimeRange = .last1Hour,
        step: TimeInterval? = nil,
        aggregations: [MetricAggregation] = [.avg],
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil
    ) {
        self.project = project
        self.name = name
        self.timeRange = timeRange
        self.step = step
        self.aggregations = aggregations
        self.whereFilters = whereFilters
        self.groupBy = groupBy
        self.top = top
    }
}
