// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Domain-level query specification for `GET /v1/metrics/distribution`.
public struct MetricDistributionQuery: Sendable, Hashable {
    public let project: String?
    public let name: String
    public let timeRange: TimeRange
    public let step: TimeInterval?
    public let whereFilters: [String: String]
    public let groupBy: [String]
    public let top: Int?

    public init(
        project: String? = nil,
        name: String,
        timeRange: TimeRange = .last1Hour,
        step: TimeInterval? = nil,
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil
    ) {
        self.project = project
        self.name = name
        self.timeRange = timeRange
        self.step = step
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

/// One Unix-aligned time slice projected onto shared distribution value boundaries.
public struct MetricDistributionSlice: Sendable, Hashable {
    public let start: Date
    public let count: Int64
    public let counts: [Int64]?

    /// Indicates a gap slice with zero observed samples and omitted per-bin counts.
    public var isMissing: Bool {
        count == Int64.zero && counts == nil
    }

    public init(start: Date, count: Int64, counts: [Int64]? = nil) {
        self.start = start
        self.count = count
        self.counts = counts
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
    public let p25: Double?
    public let p50: Double?
    public let p75: Double?
    public let slices: [MetricDistributionSlice]?

    public init(
        type: MetricType,
        unit: String? = nil,
        labels: [String: String] = [:],
        count: Int64,
        min: Double,
        max: Double,
        relativeAccuracy: Double,
        buckets: [MetricDistributionBucket],
        p25: Double? = nil,
        p50: Double? = nil,
        p75: Double? = nil,
        slices: [MetricDistributionSlice]? = nil
    ) {
        self.type = type
        self.unit = unit
        self.labels = labels
        self.count = count
        self.min = min
        self.max = max
        self.relativeAccuracy = relativeAccuracy
        self.buckets = buckets
        self.p25 = p25
        self.p50 = p50
        self.p75 = p75
        self.slices = slices
    }

    /// Returns `true` when at least one server-computed quartile (`p25`, `p50`, or `p75`) is present.
    public var hasAnyQuartile: Bool {
        p25 != nil || p50 != nil || p75 != nil
    }

    /// Returns `true` iff `min`, `max`, and all three quartiles are finite and satisfy
    /// `min <= p25 <= p50 <= p75 <= max`.
    public var hasValidMonotoneQuartiles: Bool {
        guard min.isFinite, max.isFinite, min <= max,
            let p25, let p50, let p75,
            p25.isFinite, p50.isFinite, p75.isFinite
        else {
            return false
        }
        return min <= p25 && p25 <= p50 && p50 <= p75 && p75 <= max
    }
}

/// Adaptive distribution response returned by `GET /v1/metrics/distribution`.
public struct MetricDistributionResult: Sendable, Hashable {
    public let name: String
    public let from: Date
    public let to: Date
    public let stepSeconds: Int64?
    public let boundaries: [Double]?
    public let series: [MetricDistributionSeries]

    /// Indicates whether the server returned a time-sliced distribution response.
    public var isTimeSliced: Bool {
        stepSeconds != nil
    }

    public init(
        name: String,
        from: Date,
        to: Date,
        stepSeconds: Int64? = nil,
        boundaries: [Double]? = nil,
        series: [MetricDistributionSeries]
    ) {
        self.name = name
        self.from = from
        self.to = to
        self.stepSeconds = stepSeconds
        self.boundaries = boundaries
        self.series = series
    }
}
