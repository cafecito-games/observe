// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Selects whether an ``ObserveStackedAreaChart`` stacks raw additive values or 100% normalized shares.
public enum ObserveStackedAreaMode: String, Sendable, Hashable, CaseIterable {
    case absolute
    case percent
}

/// Records incomplete-coverage conditions encountered while normalizing a stacked-area chart.
public struct ObserveStackedAreaCoverage: Sendable, Hashable {
    public static let complete = ObserveStackedAreaCoverage()

    public let zeroTotalBucketCount: Int
    public let partialSeriesBucketCount: Int
    public let topSeriesLimit: Int?

    public var hasIncompleteCoverage: Bool {
        zeroTotalBucketCount > 0 || partialSeriesBucketCount > 0 || topSeriesLimit != nil
    }

    public var notice: String? {
        var clauses: [String] = []
        if zeroTotalBucketCount > 0 {
            let noun = zeroTotalBucketCount == 1 ? "bucket" : "buckets"
            clauses.append("\(zeroTotalBucketCount) zero-total \(noun) omitted")
        }
        if partialSeriesBucketCount > 0 {
            let noun = partialSeriesBucketCount == 1 ? "bucket" : "buckets"
            clauses.append("\(partialSeriesBucketCount) \(noun) missing series data")
        }
        if let topSeriesLimit {
            clauses.append("top \(topSeriesLimit) series only")
        }
        guard !clauses.isEmpty else {
            return nil
        }
        return "Incomplete coverage: \(clauses.joined(separator: "; "))"
    }

    public init(
        zeroTotalBucketCount: Int = 0,
        partialSeriesBucketCount: Int = 0,
        topSeriesLimit: Int? = nil
    ) {
        self.zeroTotalBucketCount = max(0, zeroTotalBucketCount)
        self.partialSeriesBucketCount = max(0, partialSeriesBucketCount)
        if let topSeriesLimit, topSeriesLimit > 0 {
            self.topSeriesLimit = topSeriesLimit
        } else {
            self.topSeriesLimit = nil
        }
    }
}

/// Fail-closed errors returned when 100% stacked-area normalization encounters invalid contributions.
public enum ObserveStackedAreaNormalizationError: Error, Sendable, Hashable {
    case negativeContribution(seriesID: String, seriesName: String, timestamp: Date, value: Double)
}

/// Result of 100% stacked-area normalization containing stacked series, coverage metadata, and zero-total buckets.
public struct ObserveStackedAreaNormalizationResult: Sendable, Hashable {
    public let series: [ObserveStackedAreaSeries]
    public let coverage: ObserveStackedAreaCoverage
    public let zeroTotalTimestamps: Set<Date>

    public var hasPlottablePoints: Bool {
        series.contains { !$0.allPoints.isEmpty }
    }

    public init(
        series: [ObserveStackedAreaSeries],
        coverage: ObserveStackedAreaCoverage,
        zeroTotalTimestamps: Set<Date> = []
    ) {
        self.series = series
        self.coverage = coverage
        self.zeroTotalTimestamps = zeroTotalTimestamps
    }
}

/// One stacked sample recording the individual series contribution, optional normalized share,
/// bucket total, and cumulative band bounds.
public struct ObserveStackedAreaPoint: Sendable, Hashable {
    public let timestamp: Date
    public let rawValue: Double
    public let sharePercent: Double?
    public let bucketTotal: Double?
    public let yStart: Double
    public let yEnd: Double

    public init(
        timestamp: Date,
        rawValue: Double,
        sharePercent: Double? = nil,
        bucketTotal: Double? = nil,
        yStart: Double,
        yEnd: Double
    ) {
        self.timestamp = timestamp
        self.rawValue = rawValue
        self.sharePercent = sharePercent
        self.bucketTotal = bucketTotal
        self.yStart = yStart
        self.yEnd = yEnd
    }
}

/// One contiguous gap-free segment of stacked points belonging to a stacked-area series.
public struct ObserveStackedAreaSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let points: [ObserveStackedAreaPoint]

    public init(id: String, points: [ObserveStackedAreaPoint]) {
        self.id = id
        self.points = points
    }
}

/// One series in an ``ObserveStackedAreaChart`` with precomputed cumulative bounds and stroke pattern.
public struct ObserveStackedAreaSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let segments: [ObserveStackedAreaSegment]
    public let color: Color?
    public let strokePattern: ObserveChartStrokePattern?
    public let summaryValue: Double?
    public let formattedSummaryValue: String?
    public let summarySharePercent: Double?
    public let formattedSummaryShare: String?

    public var allPoints: [ObserveStackedAreaPoint] {
        segments.flatMap(\.points).sorted { $0.timestamp < $1.timestamp }
    }

    public init(
        id: String,
        name: String,
        segments: [ObserveStackedAreaSegment],
        color: Color? = nil,
        strokePattern: ObserveChartStrokePattern? = nil,
        summaryValue: Double? = nil,
        formattedSummaryValue: String? = nil,
        summarySharePercent: Double? = nil,
        formattedSummaryShare: String? = nil
    ) {
        self.id = id
        self.name = name
        self.segments = segments.filter { !$0.points.isEmpty }
        self.color = color
        self.strokePattern = strokePattern
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
        self.summarySharePercent = summarySharePercent
        self.formattedSummaryShare = formattedSummaryShare
    }
}

/// Unstacked input series consumed by ``ObserveStackedAreaGeometry``.
public struct ObserveStackedAreaInputSeries: Sendable, Hashable {
    public let id: String
    public let name: String
    public let valuesByTimestamp: [Date: Double]
    public let color: Color?
    public let strokePattern: ObserveChartStrokePattern?
    public let summaryValue: Double?
    public let formattedSummaryValue: String?
    public let summarySharePercent: Double?
    public let formattedSummaryShare: String?

    public init(
        id: String,
        name: String,
        valuesByTimestamp: [Date: Double],
        color: Color? = nil,
        strokePattern: ObserveChartStrokePattern? = nil,
        summaryValue: Double? = nil,
        formattedSummaryValue: String? = nil,
        summarySharePercent: Double? = nil,
        formattedSummaryShare: String? = nil
    ) {
        self.id = id
        self.name = name
        self.valuesByTimestamp = valuesByTimestamp
        self.color = color
        self.strokePattern = strokePattern
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
        self.summarySharePercent = summarySharePercent
        self.formattedSummaryShare = formattedSummaryShare
    }
}

/// Pure additive stacking geometry that preserves bucket gaps without fabricating zeroes.
public enum ObserveStackedAreaGeometry: Sendable {
    private struct StackAccumulator {
        var active: [[ObserveStackedAreaPoint]]
        var finished: [[ObserveStackedAreaSegment]]
        let inputs: [ObserveStackedAreaInputSeries]
        let maxGap: TimeInterval?

        init(inputs: [ObserveStackedAreaInputSeries], maxGap: TimeInterval?) {
            self.active = Array(repeating: [], count: inputs.count)
            self.finished = Array(repeating: [], count: inputs.count)
            self.inputs = inputs
            self.maxGap = maxGap
        }

        mutating func flush(seriesIndex: Int) {
            let current = active[seriesIndex]
            guard !current.isEmpty else {
                return
            }
            let segIndex = finished[seriesIndex].count
            finished[seriesIndex].append(
                ObserveStackedAreaSegment(id: "\(inputs[seriesIndex].id)-seg-\(segIndex)", points: current)
            )
            active[seriesIndex].removeAll(keepingCapacity: true)
        }

        mutating func appendTimestamp(_ timestamp: Date) {
            var positiveBaseline = 0.0
            var negativeBaseline = 0.0

            for index in inputs.indices {
                guard let rawValue = inputs[index].valuesByTimestamp[timestamp], rawValue.isFinite else {
                    flush(seriesIndex: index)
                    continue
                }
                if exceedsGap(seriesIndex: index, timestamp: timestamp) {
                    flush(seriesIndex: index)
                }
                let bounds = stackedBounds(
                    rawValue: rawValue,
                    positiveBaseline: &positiveBaseline,
                    negativeBaseline: &negativeBaseline
                )
                active[index].append(
                    ObserveStackedAreaPoint(
                        timestamp: timestamp,
                        rawValue: rawValue,
                        yStart: bounds.lower,
                        yEnd: bounds.upper
                    )
                )
            }
        }

        private func exceedsGap(seriesIndex: Int, timestamp: Date) -> Bool {
            guard let maxGap, let previous = active[seriesIndex].last?.timestamp else {
                return false
            }
            return timestamp.timeIntervalSince(previous) > maxGap
        }

        private func stackedBounds(
            rawValue: Double,
            positiveBaseline: inout Double,
            negativeBaseline: inout Double
        ) -> (lower: Double, upper: Double) {
            if rawValue >= 0 {
                let start = positiveBaseline
                let end = start + rawValue
                positiveBaseline = end
                return (start, end)
            }
            let end = negativeBaseline
            let start = end + rawValue
            negativeBaseline = start
            return (start, end)
        }
    }

    /// Stacks ordered `inputs` bottom-to-top by timestamp while breaking segments across missing buckets
    /// or non-finite values.
    public static func stack(
        inputs: [ObserveStackedAreaInputSeries],
        allKnownTimestamps: [Date] = [],
        bucketStep: TimeInterval? = nil
    ) -> [ObserveStackedAreaSeries] {
        guard !inputs.isEmpty else {
            return []
        }

        let sortedTimestamps = collectSortedTimestamps(inputs: inputs, known: allKnownTimestamps)
        let maxGap = resolvedMaxGap(bucketStep: bucketStep)

        var accumulator = StackAccumulator(inputs: inputs, maxGap: maxGap)
        for timestamp in sortedTimestamps {
            accumulator.appendTimestamp(timestamp)
        }
        for index in inputs.indices {
            accumulator.flush(seriesIndex: index)
        }

        return inputs.enumerated().map { index, input in
            ObserveStackedAreaSeries(
                id: input.id,
                name: input.name,
                segments: accumulator.finished[index],
                color: input.color ?? ObserveColors.chartSeries(at: index),
                strokePattern: input.strokePattern ?? ObserveChartStrokePattern.pattern(at: index),
                summaryValue: input.summaryValue,
                formattedSummaryValue: input.formattedSummaryValue,
                summarySharePercent: input.summarySharePercent,
                formattedSummaryShare: input.formattedSummaryShare
            )
        }
    }

    internal static func resolvedMaxGap(bucketStep: TimeInterval?) -> TimeInterval? {
        if let bucketStep, bucketStep.isFinite, bucketStep > 0 {
            return bucketStep * 1.5
        }
        return nil
    }

    internal static func collectSortedTimestamps(
        inputs: [ObserveStackedAreaInputSeries],
        known: [Date]
    ) -> [Date] {
        var timestampSet = Set(known)
        for input in inputs {
            for (timestamp, value) in input.valuesByTimestamp where value.isFinite {
                timestampSet.insert(timestamp)
            }
        }
        return timestampSet.sorted()
    }
}
