// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure, deterministic builder for the `log_volume` dashboard widget.
///
/// Reuses ``LogVolumeHistogramBuilder`` to establish canonical time buckets and rate metadata over
/// a loaded bounded ``LogPage``, stacks severity segments deterministically with `.error` and
/// `.fatal` on top, and labels bounded-sample truncation honestly whenever `hasMore`, `nextCursor`,
/// or a configured query `limit` may have truncated evidence.
public enum DashboardLogVolumeBuilder: Sendable {
    /// Maximum visual bucket count to preserve legibility inside dashboard cards.
    public static let maxBucketCount = 60

    /// Canonical bottom-to-top stacking order placing `error` and `fatal` strictly on top.
    public static let stackOrder: [LogLevel] = [.trace, .debug, .info, .warn, .error, .fatal]

    /// Descending severity order used for summary chips and spoken descriptions.
    public static let summaryOrder: [LogLevel] = [.fatal, .error, .warn, .info, .debug, .trace]

    private struct AccumulationResult {
        let bucketCounts: [[LogLevel: Int]]
        let overallLevelCounts: [LogLevel: Int]
        let inWindowCount: Int
        let bucketDuration: TimeInterval
    }

    private struct StackedBucketsResult {
        let buckets: [DashboardLogVolumeBucket]
        let segments: [DashboardLogVolumeSegment]
        let peakBucketCount: Int
    }

    /// Builds a deterministic stacked log-volume presentation over `page`.
    public static func build(
        page: LogPage,
        timeRange: TimeRange,
        displayTimeRange: TimeRange? = nil,
        bucketStep: TimeInterval? = nil,
        requestedLimit: Int? = nil,
        now: Date = Date()
    ) -> DashboardLogVolumePresentation {
        let queryParams = timeRange.queryParameters(now: now)
        let windowEnd = max(queryParams.to, queryParams.from.addingTimeInterval(1))
        let bucketCount = resolvedBucketCount(
            totalSpan: windowEnd.timeIntervalSince(queryParams.from),
            bucketStep: bucketStep
        )
        let histogramSummary = LogVolumeHistogramBuilder.build(
            records: page.logs,
            timeRange: timeRange,
            now: now,
            bucketCount: bucketCount
        )

        let accumulated = accumulateCounts(records: page.logs, summary: histogramSummary)
        let stacked = buildStackedBuckets(summary: histogramSummary, accumulated: accumulated)
        let levelSummaries = makeLevelSummaries(overallCounts: accumulated.overallLevelCounts)

        let validLimit = requestedLimit.flatMap { $0 > 0 ? $0 : nil }
        let isTruncated = page.hasMore || page.nextCursor != nil || (validLimit.map { page.logs.count >= $0 } ?? false)
        let input = FinalizeInput(
            page: page,
            histogramSummary: histogramSummary,
            accumulated: accumulated,
            stacked: stacked,
            levelSummaries: levelSummaries,
            labelTimeRange: displayTimeRange ?? timeRange,
            requestedLimit: validLimit,
            isTruncated: isTruncated
        )
        return makePresentation(input)
    }

    private struct FinalizeInput {
        let page: LogPage
        let histogramSummary: LogVolumeSummary
        let accumulated: AccumulationResult
        let stacked: StackedBucketsResult
        let levelSummaries: [DashboardLogVolumeLevelSummary]
        let labelTimeRange: TimeRange
        let requestedLimit: Int?
        let isTruncated: Bool
    }

    private static func makePresentation(_ input: FinalizeInput) -> DashboardLogVolumePresentation {
        DashboardLogVolumePresentation(
            histogramSummary: input.histogramSummary,
            buckets: input.stacked.buckets,
            segments: input.stacked.segments,
            levelSummaries: input.levelSummaries,
            windowStart: input.histogramSummary.windowStart,
            windowEnd: input.histogramSummary.windowEnd,
            returnedRecordCount: input.page.logs.count,
            inWindowRecordCount: input.accumulated.inWindowCount,
            peakBucketCount: input.stacked.peakBucketCount,
            requestedLimit: input.requestedLimit,
            isTruncated: input.isTruncated,
            subtitle: makeSubtitle(
                returnedCount: input.page.logs.count,
                levelSummaries: input.levelSummaries,
                isTruncated: input.isTruncated,
                timeRange: input.labelTimeRange,
                histogramSummary: input.histogramSummary
            ),
            sampleCaption: makeSampleCaption(
                returnedCount: input.page.logs.count,
                inWindowCount: input.accumulated.inWindowCount,
                requestedLimit: input.requestedLimit,
                isTruncated: input.isTruncated
            ),
            accessibilitySummary: makeAccessibilitySummary(for: input)
        )
    }

    /// Resolves a bounded bucket count from the window span and optional planner step.
    public static func resolvedBucketCount(
        totalSpan: TimeInterval,
        bucketStep: TimeInterval?
    ) -> Int {
        guard let bucketStep, bucketStep.isFinite, bucketStep > 0, totalSpan.isFinite, totalSpan > 0 else {
            return LogVolumeHistogramBuilder.defaultBucketCount
        }
        let rawCount = Int(ceil(totalSpan / bucketStep))
        return min(max(1, rawCount), maxBucketCount)
    }

    /// Semantic severity associated with a ``LogLevel``.
    public static func severity(for level: LogLevel) -> ObserveSeverity {
        switch level {
        case .fatal, .error:
            return .critical
        case .warn:
            return .warning
        case .info, .debug, .trace:
            return .neutral
        }
    }

    /// Non-color SF Symbol cue associated with a ``LogLevel``.
    public static func symbolName(for level: LogLevel) -> String {
        switch level {
        case .fatal:
            return "xmark.octagon.fill"
        case .error:
            return "exclamationmark.circle.fill"
        case .warn:
            return "exclamationmark.triangle.fill"
        case .info:
            return "info.circle.fill"
        case .debug:
            return "ladybug.fill"
        case .trace:
            return "magnifyingglass.circle"
        }
    }
}

extension DashboardLogVolumeBuilder {
    private static func accumulateCounts(
        records: [LogRecord],
        summary: LogVolumeSummary
    ) -> AccumulationResult {
        let bucketCount = max(1, summary.buckets.count)
        let spanSeconds = summary.windowEnd.timeIntervalSince(summary.windowStart)
        let bucketDuration = spanSeconds / Double(bucketCount)

        var bucketCounts: [[LogLevel: Int]] = Array(repeating: [:], count: summary.buckets.count)
        var overallCounts: [LogLevel: Int] = [:]
        var inWindowCount = 0

        for record in records {
            overallCounts[record.level, default: 0] += 1
            let offset = record.timestamp.timeIntervalSince(summary.windowStart)
            guard offset >= 0, offset <= spanSeconds else {
                continue
            }
            inWindowCount += 1
            let rawIndex = bucketDuration > 0 ? Int(floor(offset / bucketDuration)) : 0
            let bucketIndex = min(max(0, rawIndex), summary.buckets.count - 1)
            bucketCounts[bucketIndex][record.level, default: 0] += 1
        }

        return AccumulationResult(
            bucketCounts: bucketCounts,
            overallLevelCounts: overallCounts,
            inWindowCount: inWindowCount,
            bucketDuration: bucketDuration
        )
    }

    private static func buildStackedBuckets(
        summary: LogVolumeSummary,
        accumulated: AccumulationResult
    ) -> StackedBucketsResult {
        var buckets: [DashboardLogVolumeBucket] = []
        var allSegments: [DashboardLogVolumeSegment] = []
        var peakBucketCount = 0
        buckets.reserveCapacity(summary.buckets.count)

        for (index, baseBucket) in summary.buckets.enumerated() {
            let bucket = makeStackedBucket(
                index: index,
                baseBucket: baseBucket,
                counts: accumulated.bucketCounts[index],
                fallbackDuration: accumulated.bucketDuration
            )
            peakBucketCount = max(peakBucketCount, bucket.totalCount)
            allSegments.append(contentsOf: bucket.segments)
            buckets.append(bucket)
        }

        return StackedBucketsResult(
            buckets: buckets,
            segments: allSegments,
            peakBucketCount: peakBucketCount
        )
    }

    private static func makeStackedBucket(
        index: Int,
        baseBucket: ObserveChartHistogramBucket,
        counts: [LogLevel: Int],
        fallbackDuration: TimeInterval
    ) -> DashboardLogVolumeBucket {
        let bucketEnd = baseBucket.end ?? baseBucket.start.addingTimeInterval(max(fallbackDuration, 1))
        var runningTop = 0
        var segments: [DashboardLogVolumeSegment] = []
        var highestLevel: LogLevel?

        for level in stackOrder {
            let count = counts[level, default: 0]
            guard count > 0 else {
                continue
            }
            let nextTop = runningTop + count
            segments.append(
                DashboardLogVolumeSegment(
                    id: "bucket-\(index)-\(level.rawValue)",
                    bucketIndex: index,
                    start: baseBucket.start,
                    end: bucketEnd,
                    level: level,
                    count: count,
                    yStart: runningTop,
                    yEnd: nextTop
                )
            )
            runningTop = nextTop
            highestLevel = level
        }

        return DashboardLogVolumeBucket(
            id: baseBucket.id,
            index: index,
            start: baseBucket.start,
            end: bucketEnd,
            countsByLevel: counts,
            segments: segments,
            totalCount: runningTop,
            highestLevel: highestLevel
        )
    }

    private static func makeLevelSummaries(
        overallCounts: [LogLevel: Int]
    ) -> [DashboardLogVolumeLevelSummary] {
        summaryOrder.compactMap { level in
            let count = overallCounts[level, default: 0]
            guard count > 0 else {
                return nil
            }
            return DashboardLogVolumeLevelSummary(
                level: level,
                code: LogRecordDisplayHelper.shortLevelCode(for: level),
                count: count,
                severity: severity(for: level),
                symbolName: symbolName(for: level)
            )
        }
    }

    private static func makeSubtitle(
        returnedCount: Int,
        levelSummaries: [DashboardLogVolumeLevelSummary],
        isTruncated: Bool,
        timeRange: TimeRange,
        histogramSummary: LogVolumeSummary
    ) -> String {
        if returnedCount == 0 {
            if isTruncated {
                return "Search incomplete (0 returned so far)"
            }
            switch timeRange {
            case .relative:
                return "0 logs in the last \(timeRange.shortLabel)"
            case .absolute:
                return "0 logs in selected window"
            }
        }
        let errorTotal =
            levelSummaries
            .filter { $0.level == .error || $0.level == .fatal }
            .reduce(0) { $0 + $1.count }
        let formattedErrors = DashboardTelemetryFormatting.formatCount(errorTotal)

        if isTruncated {
            let formatted = DashboardTelemetryFormatting.formatCount(returnedCount)
            if errorTotal > 0 {
                return "\(formatted) returned (bounded sample) · \(formattedErrors) error/fatal"
            }
            return "\(formatted) returned (bounded sample)"
        }

        let base = histogramSummary.summaryLine(timeRange: timeRange)
        if errorTotal > 0 {
            return "\(base) · \(formattedErrors) error/fatal"
        }
        return base
    }

    private static func makeSampleCaption(
        returnedCount: Int,
        inWindowCount: Int,
        requestedLimit: Int?,
        isTruncated: Bool
    ) -> String? {
        guard returnedCount > 0 else { return nil }
        let formattedReturned = DashboardTelemetryFormatting.formatCount(returnedCount)
        if isTruncated {
            if let requestedLimit, returnedCount >= requestedLimit {
                let limitText = DashboardTelemetryFormatting.formatCount(requestedLimit)
                return
                    "Counts describe the bounded sample of \(formattedReturned) returned logs "
                    + "(limit \(limitText) reached; older logs may remain)."
            }
            return
                "Counts describe an incomplete scan of \(formattedReturned) returned logs "
                + "(older logs remain unsearched)."
        }
        if inWindowCount < returnedCount {
            let inWindowText = DashboardTelemetryFormatting.formatCount(inWindowCount)
            let outsideText = DashboardTelemetryFormatting.formatCount(returnedCount - inWindowCount)
            return
                "\(inWindowText) of \(formattedReturned) returned logs fall inside the plotted range "
                + "(\(outsideText) outside)."
        }
        return nil
    }

    private static func makeAccessibilitySummary(for input: FinalizeInput) -> String {
        let returnedCount = input.page.logs.count
        let inWindowCount = input.accumulated.inWindowCount
        let peakBucketCount = input.stacked.peakBucketCount
        let levelSummaries = input.levelSummaries
        let requestedLimit = input.requestedLimit
        let isTruncated = input.isTruncated
        if returnedCount == 0 {
            return isTruncated
                ? "Search incomplete: no matching logs found so far; older logs remain unsearched."
                : "No matching logs in this time range."
        }
        var parts: [String] = []
        if isTruncated {
            let hitLimit = requestedLimit.map { returnedCount >= $0 } ?? false
            parts.append(
                hitLimit
                    ? "Bounded sample of \(returnedCount) returned logs (truncated by query limit)"
                    : "Bounded sample of \(returnedCount) returned logs (search incomplete; older logs unsearched)"
            )
        } else {
            parts.append("\(returnedCount) logs")
        }
        if inWindowCount != returnedCount {
            parts.append("\(inWindowCount) plotted in range")
        }
        if peakBucketCount > 0 {
            parts.append("peak \(peakBucketCount) per bucket")
        }
        let levelPhrase =
            levelSummaries
            .map { "\($0.count) \($0.level.rawValue)" }
            .joined(separator: ", ")
        if !levelPhrase.isEmpty {
            parts.append("levels: \(levelPhrase)")
        }
        return parts.joined(separator: ". ") + "."
    }
}
