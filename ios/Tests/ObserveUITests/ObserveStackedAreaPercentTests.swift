// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import SwiftUI
import Testing

@Suite("ObserveUI 100% Normalized Stacked Area")
struct ObserveStackedAreaPercentTests {
    private static let utc = TimeZone(secondsFromGMT: 0)!
    private static let posix = Locale(identifier: "en_US_POSIX")
    private static let baseDate = Date(timeIntervalSince1970: 1_765_191_600)

    @Test("3:1 and 30:10 normalize identically to 75%/25% while preserving raw values and fixed 0...100 domain")
    @MainActor
    func percentNormalizationInvarianceAndYDomain() throws {
        let t0 = Self.baseDate
        let t1 = Self.baseDate.addingTimeInterval(60)
        let inputs = Self.makeProportionalInputs(t0: t0, t1: t1)
        let normalized = try ObserveStackedAreaGeometry.stackNormalized(
            inputs: inputs, allKnownTimestamps: [t0, t1], bucketStep: 60
        ).get()

        #expect(normalized.hasPlottablePoints && !normalized.coverage.hasIncompleteCoverage)
        #expect(normalized.coverage.notice == nil && normalized.series.count == 2)

        let points2xx = normalized.series[0].allPoints
        let points5xx = normalized.series[1].allPoints
        #expect(points2xx.map(\.sharePercent) == [75, 75] && points5xx.map(\.sharePercent) == [25, 25])
        #expect(points2xx.map(\.yStart) == [0, 0] && points2xx.map(\.yEnd) == [75, 75])
        #expect(points5xx.map(\.yStart) == [75, 75] && points5xx.map(\.yEnd) == [100, 100])
        #expect(points2xx.map(\.rawValue) == [3, 30] && points5xx.map(\.rawValue) == [1, 10])
        #expect(points2xx.map(\.bucketTotal) == [4, 40] && points5xx.map(\.bucketTotal) == [4, 40])

        let percentChart = ObserveStackedAreaChart(
            series: normalized.series, unit: .perSecond, mode: .percent, coverage: normalized.coverage, bucketStep: 60
        )
        #expect(percentChart.resolvedYDomain == 0...100)

        let absoluteStacked = ObserveStackedAreaGeometry.stack(
            inputs: inputs, allKnownTimestamps: [t0, t1], bucketStep: 60
        )
        let absoluteChart = ObserveStackedAreaChart(series: absoluteStacked, unit: .perSecond, mode: .absolute)
        #expect(absoluteChart.resolvedYDomain != 0...100 && absoluteChart.resolvedYDomain.upperBound >= 40)
    }

    @Test("Negative values fail closed with negativeContribution while -0.0 normalizes cleanly")
    func negativeValuesFailClosedAndNegativeZeroNormalizes() throws {
        let t0 = Self.baseDate
        let negativeInputs = [
            ObserveStackedAreaInputSeries(id: "alpha", name: "alpha", valuesByTimestamp: [t0: 10]),
            ObserveStackedAreaInputSeries(id: "beta", name: "beta", valuesByTimestamp: [t0: -2]),
        ]
        let negativeResult = ObserveStackedAreaGeometry.stackNormalized(inputs: negativeInputs, bucketStep: 60)
        guard
            case .failure(.negativeContribution(let seriesID, let seriesName, let timestamp, let value)) =
                negativeResult
        else {
            Issue.record("Expected negativeContribution failure, got \(negativeResult)")
            return
        }
        #expect(seriesID == "beta" && seriesName == "beta" && timestamp == t0 && value == -2)

        let negativeZeroInputs = [
            ObserveStackedAreaInputSeries(id: "alpha", name: "alpha", valuesByTimestamp: [t0: 10]),
            ObserveStackedAreaInputSeries(id: "beta", name: "beta", valuesByTimestamp: [t0: -0.0]),
        ]
        let normalized = try ObserveStackedAreaGeometry.stackNormalized(inputs: negativeZeroInputs, bucketStep: 60)
            .get()
        #expect(normalized.series[1].allPoints.first?.rawValue == 0.0)
        #expect(normalized.series[1].allPoints.first?.sharePercent == 0.0)
    }

    @Test("Gaps, zero-total buckets, partial series, and topSeriesLimit populate coverage and inspection")
    func gapsZeroTotalsCoverageAndInspection() throws {
        let timestamps = Self.coverageTimestamps()
        let normalized = try ObserveStackedAreaGeometry.stackNormalized(
            inputs: Self.makeCoverageInputs(timestamps),
            allKnownTimestamps: timestamps,
            bucketStep: 60,
            topSeriesLimit: 5
        ).get()

        #expect(normalized.coverage.zeroTotalBucketCount == 2 && normalized.coverage.partialSeriesBucketCount == 1)
        #expect(normalized.coverage.topSeriesLimit == 5 && normalized.coverage.hasIncompleteCoverage)
        #expect(
            normalized.coverage.notice
                == "Incomplete coverage: 2 zero-total buckets omitted; 1 bucket missing series data; top 5 series only"
        )
        #expect(normalized.series[0].segments.count == 3 && normalized.series[1].segments.count == 2)

        let populated = try #require(
            ObserveStackedAreaGeometry.inspectBucket(
                at: timestamps[0], in: normalized.series, mode: .percent, unit: .perSecond,
                zeroTotalTimestamps: normalized.zeroTotalTimestamps, bucketStep: 60, locale: Self.posix
            )
        )
        #expect(populated.entries.map(\.formattedSharePercent) == ["75%", "25%"])
        #expect(populated.entries.map(\.formattedRawValue) == ["6/s", "2/s"])
        #expect(populated.formattedBucketTotal == "8/s" && !populated.isPartialCoverage)

        let zeroBucket = try #require(
            ObserveStackedAreaGeometry.inspectBucket(
                at: timestamps[1], in: normalized.series, mode: .percent, unit: .perSecond,
                zeroTotalTimestamps: normalized.zeroTotalTimestamps, bucketStep: 60, locale: Self.posix
            )
        )
        #expect(zeroBucket.isZeroTotal && zeroBucket.entries.isEmpty)

        let gapBucket = try #require(
            ObserveStackedAreaGeometry.inspectBucket(
                at: Self.baseDate.addingTimeInterval(300), in: normalized.series, mode: .percent, unit: .perSecond,
                zeroTotalTimestamps: normalized.zeroTotalTimestamps, bucketStep: 60, locale: Self.posix
            )
        )
        #expect(gapBucket.isGap)
    }

    @Test("Accessibility model exposes Share (%) Y-axis, share + raw point labels, and coverage summary")
    func accessibilityModelExposesPercentAxisRawValuesAndCoverage() throws {
        let timestamps = Self.coverageTimestamps()
        let normalized = try ObserveStackedAreaGeometry.stackNormalized(
            inputs: Self.makeCoverageInputs(timestamps),
            allKnownTimestamps: timestamps,
            bucketStep: 60,
            topSeriesLimit: 5
        ).get()
        let axModel = ObserveStackedAreaAccessibilityModel(
            title: "HTTP status mix",
            series: normalized.series,
            unit: .perSecond,
            mode: .percent,
            coverage: normalized.coverage,
            xDomain: timestamps[0]...timestamps[4],
            yDomain: 0...100,
            threshold: ObserveChartThresholdRule(op: .greaterThanOrEqual, value: 95),
            timeZone: Self.utc,
            locale: Self.posix
        )
        let summary = axModel.makeSummary()
        #expect(summary.contains("100% normalized") && summary.contains("95%"))
        #expect(summary.contains("Incomplete coverage: 2 zero-total buckets omitted"))

        let descriptor = axModel.makeChartDescriptor()
        #expect(descriptor.yAxis?.title == "Share (%)")
        let firstPointLabel = try #require(descriptor.series.first?.dataPoints.first?.label)
        #expect(firstPointLabel.contains("75%") && firstPointLabel.contains("6/s"))
    }

    @Test("Expected series count flags incomplete coverage and partial inspection when all-gap series are omitted")
    func expectedSeriesCountFlagsAllGapSeriesAsPartialCoverage() throws {
        let t0 = Self.baseDate
        let t1 = Self.baseDate.addingTimeInterval(60)
        let populatedOnly = [
            ObserveStackedAreaInputSeries(id: "a", name: "A", valuesByTimestamp: [t0: 3, t1: 30])
        ]
        let normalized = try ObserveStackedAreaGeometry.stackNormalized(
            inputs: populatedOnly,
            allKnownTimestamps: [t0, t1],
            bucketStep: 60,
            expectedSeriesCount: 2
        ).get()

        #expect(normalized.coverage.partialSeriesBucketCount == 2)
        #expect(normalized.coverage.hasIncompleteCoverage)
        #expect(normalized.coverage.notice == "Incomplete coverage: 2 buckets missing series data")

        let inspected = try #require(
            ObserveStackedAreaGeometry.inspectBucket(
                at: t0,
                in: normalized.series,
                mode: .percent,
                unit: .count,
                bucketStep: 60,
                expectedSeriesCount: 2,
                locale: Self.posix
            )
        )
        #expect(inspected.isPartialCoverage)
    }
}

extension ObserveStackedAreaPercentTests {
    private static func makeProportionalInputs(t0: Date, t1: Date) -> [ObserveStackedAreaInputSeries] {
        [
            ObserveStackedAreaInputSeries(
                id: "status-2xx", name: "2xx", valuesByTimestamp: [t0: 3, t1: 30],
                summaryValue: 33, formattedSummaryValue: "33/s", summarySharePercent: 75, formattedSummaryShare: "75%"
            ),
            ObserveStackedAreaInputSeries(
                id: "status-5xx", name: "5xx", valuesByTimestamp: [t0: 1, t1: 10],
                summaryValue: 11, formattedSummaryValue: "11/s", summarySharePercent: 25, formattedSummaryShare: "25%"
            ),
        ]
    }

    private static func coverageTimestamps() -> [Date] {
        [0, 60, 120, 180, 420].map { baseDate.addingTimeInterval($0) }
    }

    private static func makeCoverageInputs(_ timestamps: [Date]) -> [ObserveStackedAreaInputSeries] {
        [
            ObserveStackedAreaInputSeries(
                id: "2xx", name: "2xx",
                valuesByTimestamp: [
                    timestamps[0]: 6, timestamps[1]: 0, timestamps[2]: 8, timestamps[3]: 0, timestamps[4]: 3,
                ],
                summaryValue: 17, formattedSummaryValue: "17/s", summarySharePercent: 85, formattedSummaryShare: "85%"
            ),
            ObserveStackedAreaInputSeries(
                id: "5xx", name: "5xx",
                valuesByTimestamp: [timestamps[0]: 2, timestamps[1]: 0, timestamps[3]: 0, timestamps[4]: 1],
                summaryValue: 3, formattedSummaryValue: "3/s", summarySharePercent: 15, formattedSummaryShare: "15%"
            ),
        ]
    }
}
