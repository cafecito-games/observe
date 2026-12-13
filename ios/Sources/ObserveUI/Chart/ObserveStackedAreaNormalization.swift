// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

extension ObserveStackedAreaGeometry {
    private struct NormalizedAccumulator {
        var active: [[ObserveStackedAreaPoint]]
        var finished: [[ObserveStackedAreaSegment]]
        var zeroTotalBucketCount = 0
        var partialSeriesBucketCount = 0
        var zeroTotalTimestamps: Set<Date> = []
        let inputs: [ObserveStackedAreaInputSeries]
        let expectedSeriesCount: Int
        let maxGap: TimeInterval?

        init(inputs: [ObserveStackedAreaInputSeries], expectedSeriesCount: Int, maxGap: TimeInterval?) {
            self.active = Array(repeating: [], count: inputs.count)
            self.finished = Array(repeating: [], count: inputs.count)
            self.inputs = inputs
            self.expectedSeriesCount = max(inputs.count, expectedSeriesCount)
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

        mutating func flushAll() {
            for index in inputs.indices {
                flush(seriesIndex: index)
            }
        }

        mutating func appendTimestamp(_ timestamp: Date) {
            var presentIndices: [Int] = []
            var bucketTotal = 0.0
            for index in inputs.indices {
                if let rawValue = inputs[index].valuesByTimestamp[timestamp], rawValue.isFinite {
                    presentIndices.append(index)
                    bucketTotal += normalizeZero(rawValue)
                }
            }

            guard !presentIndices.isEmpty, bucketTotal > 0.0 else {
                flushAll()
                if !presentIndices.isEmpty, bucketTotal == 0.0 {
                    zeroTotalBucketCount += 1
                    zeroTotalTimestamps.insert(timestamp)
                }
                return
            }

            if expectedSeriesCount > 1, presentIndices.count < expectedSeriesCount {
                partialSeriesBucketCount += 1
            }
            appendPositiveBucket(
                timestamp: timestamp,
                presentIndices: presentIndices,
                bucketTotal: bucketTotal
            )
        }

        private mutating func appendPositiveBucket(
            timestamp: Date,
            presentIndices: [Int],
            bucketTotal: Double
        ) {
            let lastPresentIndex = presentIndices.last
            var cumulativePercent = 0.0

            for index in inputs.indices {
                guard let raw = inputs[index].valuesByTimestamp[timestamp], raw.isFinite else {
                    flush(seriesIndex: index)
                    continue
                }
                if exceedsGap(seriesIndex: index, timestamp: timestamp) {
                    flush(seriesIndex: index)
                }
                let rawValue = normalizeZero(raw)
                let sharePercent = (rawValue / bucketTotal) * 100.0
                let yStart = cumulativePercent
                let yEnd = index == lastPresentIndex ? 100.0 : min(100.0, yStart + sharePercent)
                cumulativePercent = yEnd

                active[index].append(
                    ObserveStackedAreaPoint(
                        timestamp: timestamp,
                        rawValue: rawValue,
                        sharePercent: sharePercent,
                        bucketTotal: bucketTotal,
                        yStart: yStart,
                        yEnd: yEnd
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

        private func normalizeZero(_ value: Double) -> Double {
            value == 0.0 ? 0.0 : value
        }
    }

    /// Normalizes ordered `inputs` bottom-to-top so every positive-total bucket sums to `100%`.
    ///
    /// Fails closed on any finite negative contribution without clamping, flushes all series across
    /// empty or zero-total buckets, and reports incomplete-coverage conditions in ``ObserveStackedAreaCoverage``.
    public static func stackNormalized(
        inputs: [ObserveStackedAreaInputSeries],
        allKnownTimestamps: [Date] = [],
        bucketStep: TimeInterval? = nil,
        topSeriesLimit: Int? = nil,
        expectedSeriesCount: Int? = nil
    ) -> Result<ObserveStackedAreaNormalizationResult, ObserveStackedAreaNormalizationError> {
        let normalizedTopLimit = topSeriesLimit.flatMap { $0 > 0 ? $0 : nil }
        guard !inputs.isEmpty else {
            return .success(
                ObserveStackedAreaNormalizationResult(
                    series: [],
                    coverage: ObserveStackedAreaCoverage(topSeriesLimit: normalizedTopLimit)
                )
            )
        }

        if let negativeError = findFirstNegativeContribution(in: inputs) {
            return .failure(negativeError)
        }

        let sortedTimestamps = collectSortedTimestamps(inputs: inputs, known: allKnownTimestamps)
        let maxGap = resolvedMaxGap(bucketStep: bucketStep)

        var accumulator = NormalizedAccumulator(
            inputs: inputs,
            expectedSeriesCount: expectedSeriesCount ?? inputs.count,
            maxGap: maxGap
        )
        for timestamp in sortedTimestamps {
            accumulator.appendTimestamp(timestamp)
        }
        accumulator.flushAll()

        let series = inputs.enumerated().map { index, input in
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

        let coverage = ObserveStackedAreaCoverage(
            zeroTotalBucketCount: accumulator.zeroTotalBucketCount,
            partialSeriesBucketCount: accumulator.partialSeriesBucketCount,
            topSeriesLimit: normalizedTopLimit
        )
        return .success(
            ObserveStackedAreaNormalizationResult(
                series: series,
                coverage: coverage,
                zeroTotalTimestamps: accumulator.zeroTotalTimestamps
            )
        )
    }

    private static func findFirstNegativeContribution(
        in inputs: [ObserveStackedAreaInputSeries]
    ) -> ObserveStackedAreaNormalizationError? {
        for input in inputs {
            for timestamp in input.valuesByTimestamp.keys.sorted() {
                if let rawValue = input.valuesByTimestamp[timestamp], rawValue.isFinite, rawValue < 0.0 {
                    return .negativeContribution(
                        seriesID: input.id,
                        seriesName: input.name,
                        timestamp: timestamp,
                        value: rawValue
                    )
                }
            }
        }
        return nil
    }
}
