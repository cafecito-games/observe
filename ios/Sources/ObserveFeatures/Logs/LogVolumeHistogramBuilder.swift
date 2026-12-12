// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Aggregated histogram buckets and match-rate summary derived from loaded and streamed logs.
public struct LogVolumeSummary: Sendable, Hashable {
    public let buckets: [ObserveChartHistogramBucket]
    public let windowStart: Date
    public let windowEnd: Date
    public let totalCount: Int
    public let recentRatePerSecond: Double?

    public init(
        buckets: [ObserveChartHistogramBucket],
        windowStart: Date,
        windowEnd: Date,
        totalCount: Int,
        recentRatePerSecond: Double?
    ) {
        self.buckets = buckets
        self.windowStart = windowStart
        self.windowEnd = windowEnd
        self.totalCount = totalCount
        self.recentRatePerSecond = recentRatePerSecond
    }

    /// Concise header subtitle matching the Logs design (for example, `"87 matches in the last 15m · 12/s"`).
    public func summaryLine(timeRange: TimeRange) -> String {
        let noun = totalCount == 1 ? "match" : "matches"
        let windowPhrase: String
        switch timeRange {
        case .relative:
            windowPhrase = "in the last \(timeRange.shortLabel)"
        case .absolute:
            windowPhrase = "in selected window"
        }

        let base = "\(totalCount) \(noun) \(windowPhrase)"
        guard let rate = recentRatePerSecond, rate >= 0.1 else {
            return base
        }
        let formattedRate: String
        if rate >= 10 || abs(rate.rounded() - rate) < 0.05 {
            formattedRate = "\(Int(rate.rounded()))/s"
        } else {
            formattedRate = String(format: "%.1f/s", rate)
        }
        return "\(base) · \(formattedRate)"
    }
}

/// Pure, deterministic time-bucketing builder turning ``LogRecord`` lists into severity-colored
/// ``ObserveChartHistogramBucket`` bars for ``ObserveChart``.
public enum LogVolumeHistogramBuilder: Sendable {
    /// Default number of time buckets displayed across the volume histogram.
    public static let defaultBucketCount = 30

    private struct BucketAccumulator {
        var count: Int = 0
        var highestLevel: LogLevel?

        mutating func add(_ level: LogLevel) {
            count += 1
            if let current = highestLevel {
                if level > current {
                    highestLevel = level
                }
            } else {
                highestLevel = level
            }
        }

        var tone: ObserveChartBarTone {
            guard let highestLevel else {
                return .neutral
            }
            switch highestLevel {
            case .fatal,
                .error:
                return .severity(.critical)
            case .warn:
                return .severity(.warning)
            case .info,
                .debug,
                .trace:
                return .neutral
            }
        }
    }

    private struct HistogramWindow {
        let timeRange: TimeRange
        let now: Date
        let bucketCount: Int
    }

    public static func build(
        records: [LogRecord],
        timeRange: TimeRange,
        now: Date = Date(),
        bucketCount: Int = defaultBucketCount
    ) -> LogVolumeSummary {
        build(
            items: records,
            timestamp: \.timestamp,
            level: \.level,
            window: HistogramWindow(timeRange: timeRange, now: now, bucketCount: bucketCount)
        )
    }

    internal static func build(
        entries: [LogEntry],
        timeRange: TimeRange,
        now: Date = Date(),
        bucketCount: Int = defaultBucketCount
    ) -> LogVolumeSummary {
        build(
            items: entries,
            timestamp: \.record.timestamp,
            level: \.record.level,
            window: HistogramWindow(timeRange: timeRange, now: now, bucketCount: bucketCount)
        )
    }

    private static func build<Items: Collection>(
        items: Items,
        timestamp: (Items.Element) -> Date,
        level: (Items.Element) -> LogLevel,
        window: HistogramWindow
    ) -> LogVolumeSummary {
        let resolvedBucketCount = max(1, window.bucketCount)
        let queryParams = window.timeRange.queryParameters(now: window.now)
        let windowStart = queryParams.from
        let windowEnd = max(queryParams.to, windowStart.addingTimeInterval(1))
        let totalSpan = windowEnd.timeIntervalSince(windowStart)
        let bucketDuration = totalSpan / Double(resolvedBucketCount)

        var accumulators = Array(repeating: BucketAccumulator(), count: resolvedBucketCount)
        var inWindowCount = 0

        for item in items {
            let offset = timestamp(item).timeIntervalSince(windowStart)
            guard offset >= 0, offset <= totalSpan else {
                continue
            }
            inWindowCount += 1
            let rawIndex = Int(floor(offset / bucketDuration))
            let bucketIndex = min(max(0, rawIndex), resolvedBucketCount - 1)
            accumulators[bucketIndex].add(level(item))
        }

        let buckets: [ObserveChartHistogramBucket] = (0..<resolvedBucketCount).map { index in
            let bucketStart = windowStart.addingTimeInterval(Double(index) * bucketDuration)
            let bucketEnd = windowStart.addingTimeInterval(Double(index + 1) * bucketDuration)
            let accumulator = accumulators[index]
            return ObserveChartHistogramBucket(
                id: "log-bucket-\(index)",
                start: bucketStart,
                end: bucketEnd,
                value: Double(accumulator.count),
                tone: accumulator.tone
            )
        }

        let recentRate = computeRecentRate(items: items, timestamp: timestamp, now: windowEnd)
        return LogVolumeSummary(
            buckets: buckets,
            windowStart: windowStart,
            windowEnd: windowEnd,
            totalCount: items.isEmpty ? 0 : max(inWindowCount, items.count),
            recentRatePerSecond: recentRate
        )
    }

    private static func computeRecentRate<Items: Collection>(
        items: Items,
        timestamp: (Items.Element) -> Date,
        now: Date
    ) -> Double? {
        guard !items.isEmpty else {
            return nil
        }
        let recentWindowSeconds: TimeInterval = 10
        let cutoff = now.addingTimeInterval(-recentWindowSeconds)
        let recentCount = items.count { item in
            let itemTimestamp = timestamp(item)
            return itemTimestamp >= cutoff && itemTimestamp <= now
        }
        guard recentCount > 0 else {
            return nil
        }
        return Double(recentCount) / recentWindowSeconds
    }
}
