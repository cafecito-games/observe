// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, deterministic bucketing builder turning an issue's recent events into a 24-hour
/// event-rate sparkline series suitable for ``ObserveChart/sparkline``.
public enum IssueSparklineBuilder: Sendable {
    /// Trailing 24-hour window duration in seconds.
    public static let windowDuration: TimeInterval = 24 * 60 * 60

    /// Default bucket count across 24 hours (12 two-hour buckets for compact 58 pt row sparklines).
    public static let defaultBucketCount: Int = 12

    /// Maximum recent events requested from `GET /v1/issues/{group_id}` when deriving a sparkline.
    public static let defaultEventLimit: Int = 200

    /// Builds a 24-hour event-rate sparkline series ending at `referenceDate`.
    ///
    /// Events strictly older than 24 hours before `referenceDate` are excluded; events slightly ahead
    /// of `referenceDate` within minor clock skew (up to 60 seconds) are clamped into the final bucket.
    public static func build24HourSeries(
        from events: [EventRecord],
        referenceDate: Date,
        bucketCount: Int = defaultBucketCount
    ) -> IssueSparklineSeries {
        let clampedBuckets = max(2, bucketCount)
        let windowStart = referenceDate.addingTimeInterval(-windowDuration)
        let windowEnd = referenceDate
        let bucketDuration = windowDuration / Double(clampedBuckets)
        let maxClockSkewAllowance: TimeInterval = 60

        var counts = Array(repeating: 0, count: clampedBuckets)
        var totalEvents = 0

        for event in events {
            let offset = event.timestamp.timeIntervalSince(windowStart)
            guard offset >= 0, offset <= windowDuration + maxClockSkewAllowance else {
                continue
            }
            let rawIndex = Int(offset / bucketDuration)
            let bucketIndex = min(max(rawIndex, 0), clampedBuckets - 1)
            counts[bucketIndex] += 1
            totalEvents += 1
        }

        let points: [ObserveChartPoint] = counts.enumerated().map { index, count in
            let midpoint = windowStart.addingTimeInterval((Double(index) + 0.5) * bucketDuration)
            return ObserveChartPoint(timestamp: midpoint, value: Double(count))
        }

        return IssueSparklineSeries(
            points: points,
            timeRange: windowStart...windowEnd,
            totalEventsIn24Hours: totalEvents
        )
    }
}
