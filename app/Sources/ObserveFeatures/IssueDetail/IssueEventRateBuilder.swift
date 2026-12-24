// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// 24-hour hourly event-rate histogram rendered on the Issue detail screen through ``ObserveChart/histogram``.
public struct IssueEventRateSeries: Sendable, Equatable {
    public let buckets: [ObserveChartHistogramBucket]
    public let timeRange: ClosedRange<Date>
    public let totalEventsIn24Hours: Int
    public let peakHourlyCount: Int
    public let highlightedBucketIndices: Set<Int>

    /// `true` when one or more recent hourly buckets are elevated above the preceding baseline.
    public var hasRecentRise: Bool {
        !highlightedBucketIndices.isEmpty
    }

    public init(
        buckets: [ObserveChartHistogramBucket],
        timeRange: ClosedRange<Date>,
        totalEventsIn24Hours: Int,
        peakHourlyCount: Int,
        highlightedBucketIndices: Set<Int>
    ) {
        self.buckets = buckets
        self.timeRange = timeRange
        self.totalEventsIn24Hours = totalEventsIn24Hours
        self.peakHourlyCount = peakHourlyCount
        self.highlightedBucketIndices = highlightedBucketIndices
    }
}

/// Pure, deterministic builder aggregating an issue's events into 24 one-hour buckets and tagging
/// elevated recent buckets so a recent surge stands out visually in ``ObserveChart/histogram``.
public enum IssueEventRateBuilder: Sendable {
    /// Fixed number of hourly buckets covering the trailing 24-hour chart window.
    public static let bucketCount: Int = 24

    /// Trailing hours inspected when identifying a recent surge relative to earlier hours.
    public static let recentWindowHours: Int = 6

    /// Default event limit requested from `GET /v1/issues/{group_id}`, aligned with
    /// ``IssueSparklineBuilder/defaultEventLimit`` to share the service TTL cache.
    public static let defaultEventLimit: Int = IssueSparklineBuilder.defaultEventLimit

    private static let hourDuration: TimeInterval = 60 * 60
    private static let maxClockSkewAllowance: TimeInterval = 60
    private static let trailingComparisonHours: Int = 3

    /// Visual highlight tone applied to elevated recent buckets for `level`.
    public static func highlightTone(for level: EventLevel) -> ObserveChartBarTone {
        switch IssuePresentation.severity(for: level) {
        case .critical:
            return .severity(.critical)
        case .warning:
            return .severity(.warning)
        case .healthy:
            return .severity(.healthy)
        case .neutral:
            return .accent
        }
    }

    /// Aggregates `events` into 24 consecutive hourly buckets ending at `referenceDate`.
    ///
    /// Events strictly older than 24 hours before `referenceDate` are excluded; events up to 60
    /// seconds ahead of `referenceDate` (minor clock skew) are clamped into the final bucket.
    public static func build24HourSeries(
        from events: [EventRecord],
        level: EventLevel = .error,
        referenceDate: Date,
        calendar: Calendar = Calendar(identifier: .gregorian)
    ) -> IssueEventRateSeries {
        let boundaries = makeHourlyBoundaries(endingAt: referenceDate, calendar: calendar)
        let windowStart = boundaries[0]
        let windowEnd = boundaries[bucketCount]
        let totalSpan = windowEnd.timeIntervalSince(windowStart)

        var counts = Array(repeating: 0, count: bucketCount)
        var totalEvents = 0

        for event in events {
            let offset = event.timestamp.timeIntervalSince(windowStart)
            guard offset >= 0, offset <= totalSpan + maxClockSkewAllowance else {
                continue
            }
            let bucketIndex = resolvedBucketIndex(for: event.timestamp, boundaries: boundaries)
            counts[bucketIndex] += 1
            totalEvents += 1
        }

        let highlightedIndices = detectRecentRiseIndices(in: counts)
        let tone = highlightTone(for: level)

        let buckets: [ObserveChartHistogramBucket] = (0..<bucketCount).map { index in
            ObserveChartHistogramBucket(
                id: "hour-\(index)",
                start: boundaries[index],
                end: boundaries[index + 1],
                value: Double(counts[index]),
                tone: highlightedIndices.contains(index) ? tone : .neutral
            )
        }

        return IssueEventRateSeries(
            buckets: buckets,
            timeRange: windowStart...windowEnd,
            totalEventsIn24Hours: totalEvents,
            peakHourlyCount: counts.max() ?? 0,
            highlightedBucketIndices: highlightedIndices
        )
    }

    /// Identifies indices within the trailing ``recentWindowHours`` buckets that represent a recent
    /// rise above the earlier baseline hours.
    internal static func detectRecentRiseIndices(in counts: [Int]) -> Set<Int> {
        guard counts.count == bucketCount else {
            return []
        }

        let recentStartIndex = bucketCount - recentWindowHours
        let baselineSlice = counts[0..<recentStartIndex]
        let recentSlice = counts[recentStartIndex..<bucketCount]

        guard (recentSlice.max() ?? 0) > 0 else {
            return []
        }

        let baselineMean = Double(baselineSlice.reduce(0, +)) / Double(baselineSlice.count)
        let recentMean = Double(recentSlice.reduce(0, +)) / Double(recentSlice.count)
        let trailingSlice = counts[(bucketCount - trailingComparisonHours)..<bucketCount]
        let trailingMean = Double(trailingSlice.reduce(0, +)) / Double(trailingSlice.count)

        guard max(recentMean, trailingMean) > baselineMean else {
            return []
        }

        let elevationThreshold = baselineMean == 0 ? 1.0 : max(baselineMean * 1.5, baselineMean + 1.0)
        var highlighted: Set<Int> = []
        for index in recentStartIndex..<bucketCount where Double(counts[index]) >= elevationThreshold {
            highlighted.insert(index)
        }
        return highlighted
    }

    private static func makeHourlyBoundaries(endingAt referenceDate: Date, calendar: Calendar) -> [Date] {
        (0...bucketCount).map { step in
            let hoursFromEnd = step - bucketCount
            return calendar.date(byAdding: .hour, value: hoursFromEnd, to: referenceDate)
                ?? referenceDate.addingTimeInterval(Double(hoursFromEnd) * hourDuration)
        }
    }

    private static func resolvedBucketIndex(for timestamp: Date, boundaries: [Date]) -> Int {
        if timestamp >= boundaries[bucketCount] {
            return bucketCount - 1
        }
        var low = 0
        var high = bucketCount - 1
        while low <= high {
            let mid = low + (high - low) / 2
            if timestamp < boundaries[mid] {
                high = mid - 1
            } else if timestamp >= boundaries[mid + 1] {
                low = mid + 1
            } else {
                return mid
            }
        }
        return min(max(low, 0), bucketCount - 1)
    }
}
