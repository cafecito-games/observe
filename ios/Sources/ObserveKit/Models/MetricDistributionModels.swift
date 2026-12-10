// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Domain-level query specification for `GET /v1/metrics/distribution`.
public struct MetricDistributionQuery: Sendable, Hashable {
    public let project: String?
    public let name: String
    public let timeRange: TimeRange
    public let whereFilters: [String: String]
    public let groupBy: [String]
    public let top: Int?

    public init(
        project: String? = nil,
        name: String,
        timeRange: TimeRange = .last1Hour,
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil
    ) {
        self.project = project
        self.name = name
        self.timeRange = timeRange
        self.whereFilters = whereFilters
        self.groupBy = groupBy
        self.top = top
    }
}

/// One adaptive approximate histogram bin returned by `GET /v1/metrics/distribution`.
public struct MetricDistributionBucket: Sendable, Hashable {
    public let lower: Double
    public let upper: Double
    public let count: Int64

    public init(lower: Double, upper: Double, count: Int64) {
        self.lower = lower
        self.upper = upper
        self.count = count
    }
}

/// Merged DDSketch distribution summary and adaptive bins for one grouped (or ungrouped) series.
public struct MetricDistributionSeries: Sendable, Hashable, Identifiable {
    public var id: String {
        if labels.isEmpty {
            return "default"
        }
        return labels.keys.sorted().map { key in
            "\(key)=\(labels[key] ?? "")"
        }.joined(separator: ",")
    }

    public let type: MetricType
    public let unit: String?
    public let labels: [String: String]
    public let count: Int64
    public let min: Double
    public let max: Double
    public let relativeAccuracy: Double
    public let buckets: [MetricDistributionBucket]

    public init(
        type: MetricType,
        unit: String? = nil,
        labels: [String: String] = [:],
        count: Int64,
        min: Double,
        max: Double,
        relativeAccuracy: Double,
        buckets: [MetricDistributionBucket]
    ) {
        self.type = type
        self.unit = unit
        self.labels = labels
        self.count = count
        self.min = min
        self.max = max
        self.relativeAccuracy = relativeAccuracy
        self.buckets = buckets
    }
}

/// Adaptive distribution response returned by `GET /v1/metrics/distribution`.
public struct MetricDistributionResult: Sendable, Hashable {
    public let name: String
    public let from: Date
    public let to: Date
    public let series: [MetricDistributionSeries]

    public init(
        name: String,
        from: Date,
        to: Date,
        series: [MetricDistributionSeries]
    ) {
        self.name = name
        self.from = from
        self.to = to
        self.series = series
    }
}
