// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// One series entry inside an interactive ``ObserveStackedAreaBucketInspection``.
public struct ObserveStackedAreaBucketEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let seriesName: String
    public let color: Color
    public let strokePattern: ObserveChartStrokePattern
    public let rawValue: Double
    public let sharePercent: Double?
    public let formattedRawValue: String
    public let formattedSharePercent: String?

    public init(
        id: String,
        seriesName: String,
        color: Color,
        strokePattern: ObserveChartStrokePattern,
        rawValue: Double,
        sharePercent: Double? = nil,
        formattedRawValue: String,
        formattedSharePercent: String? = nil
    ) {
        self.id = id
        self.seriesName = seriesName
        self.color = color
        self.strokePattern = strokePattern
        self.rawValue = rawValue
        self.sharePercent = sharePercent
        self.formattedRawValue = formattedRawValue
        self.formattedSharePercent = formattedSharePercent
    }
}

/// Interactive bucket inspection readout produced when scrubbing an ``ObserveStackedAreaChart``.
public struct ObserveStackedAreaBucketInspection: Sendable, Hashable {
    public enum State: Sendable, Hashable {
        case populated(
            entries: [ObserveStackedAreaBucketEntry],
            bucketTotal: Double,
            formattedBucketTotal: String,
            isPartialCoverage: Bool
        )
        case zeroTotal
        case gap
    }

    public let timestamp: Date
    public let state: State

    public var entries: [ObserveStackedAreaBucketEntry] {
        if case .populated(let entries, _, _, _) = state {
            return entries
        }
        return []
    }

    public var bucketTotal: Double? {
        if case .populated(_, let bucketTotal, _, _) = state {
            return bucketTotal
        }
        return nil
    }

    public var formattedBucketTotal: String? {
        if case .populated(_, _, let formattedBucketTotal, _) = state {
            return formattedBucketTotal
        }
        return nil
    }

    public var isPartialCoverage: Bool {
        if case .populated(_, _, _, let isPartialCoverage) = state {
            return isPartialCoverage
        }
        return false
    }

    public var isZeroTotal: Bool {
        if case .zeroTotal = state {
            return true
        }
        return false
    }

    public var isGap: Bool {
        if case .gap = state {
            return true
        }
        return false
    }

    public init(timestamp: Date, state: State) {
        self.timestamp = timestamp
        self.state = state
    }
}

extension ObserveStackedAreaGeometry {
    /// Resolves the bucket nearest `targetDate` for interactive scrub callouts, returning share `%`,
    /// raw values, and bucket total for positive buckets or an explicit zero-total/gap state.
    public static func inspectBucket(
        at targetDate: Date,
        in series: [ObserveStackedAreaSeries],
        mode: ObserveStackedAreaMode,
        unit: ObserveChartUnit,
        zeroTotalTimestamps: Set<Date> = [],
        bucketStep: TimeInterval? = nil,
        expectedSeriesCount: Int? = nil,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveStackedAreaBucketInspection? {
        let candidateTimestamps = collectInspectionTimestamps(
            series: series,
            zeroTotalTimestamps: zeroTotalTimestamps
        )
        guard let nearest = nearestTimestamp(to: targetDate, in: candidateTimestamps) else {
            return nil
        }
        if let bucketStep, bucketStep.isFinite, bucketStep > 0, nearest.distance > bucketStep * 0.75 {
            return ObserveStackedAreaBucketInspection(timestamp: targetDate, state: .gap)
        }

        let entries = makeBucketEntries(
            at: nearest.timestamp,
            in: series,
            mode: mode,
            unit: unit,
            locale: locale
        )
        if entries.isEmpty {
            let state: ObserveStackedAreaBucketInspection.State =
                zeroTotalTimestamps.contains(nearest.timestamp) ? .zeroTotal : .gap
            return ObserveStackedAreaBucketInspection(timestamp: nearest.timestamp, state: state)
        }

        let bucketTotal = resolvedBucketTotal(at: nearest.timestamp, in: series, entries: entries)
        let formattedTotal = ObserveChartValueFormatter.formatValue(bucketTotal, unit: unit, locale: locale)
        let totalExpectedSeries = max(series.count, expectedSeriesCount ?? series.count)
        let isPartial = totalExpectedSeries > 1 && entries.count < totalExpectedSeries
        return ObserveStackedAreaBucketInspection(
            timestamp: nearest.timestamp,
            state: .populated(
                entries: entries,
                bucketTotal: bucketTotal,
                formattedBucketTotal: formattedTotal,
                isPartialCoverage: isPartial
            )
        )
    }

    private static func collectInspectionTimestamps(
        series: [ObserveStackedAreaSeries],
        zeroTotalTimestamps: Set<Date>
    ) -> [Date] {
        var timestampSet = zeroTotalTimestamps
        for item in series {
            for point in item.allPoints {
                timestampSet.insert(point.timestamp)
            }
        }
        return timestampSet.sorted()
    }

    private static func nearestTimestamp(
        to targetDate: Date,
        in sortedTimestamps: [Date]
    ) -> (timestamp: Date, distance: TimeInterval)? {
        guard var bestTimestamp = sortedTimestamps.first else {
            return nil
        }
        var bestDistance = abs(bestTimestamp.timeIntervalSince(targetDate))
        for candidate in sortedTimestamps.dropFirst() {
            let distance = abs(candidate.timeIntervalSince(targetDate))
            if distance < bestDistance {
                bestDistance = distance
                bestTimestamp = candidate
            }
        }
        return (bestTimestamp, bestDistance)
    }

    private static func makeBucketEntries(
        at timestamp: Date,
        in series: [ObserveStackedAreaSeries],
        mode: ObserveStackedAreaMode,
        unit: ObserveChartUnit,
        locale: Locale
    ) -> [ObserveStackedAreaBucketEntry] {
        var entries: [ObserveStackedAreaBucketEntry] = []
        for (index, item) in series.enumerated() {
            guard let point = item.allPoints.first(where: { $0.timestamp == timestamp }) else {
                continue
            }
            let rawText = ObserveChartValueFormatter.formatValue(point.rawValue, unit: unit, locale: locale)
            let resolvedShare: Double? =
                if mode == .percent {
                    point.sharePercent ?? (point.yEnd - point.yStart)
                } else {
                    point.sharePercent
                }
            let shareText = resolvedShare.map {
                ObserveChartValueFormatter.formatValue($0, unit: .percent, locale: locale)
            }
            entries.append(
                ObserveStackedAreaBucketEntry(
                    id: item.id,
                    seriesName: item.name,
                    color: item.color ?? ObserveColors.chartSeries(at: index),
                    strokePattern: item.strokePattern ?? ObserveChartStrokePattern.pattern(at: index),
                    rawValue: point.rawValue,
                    sharePercent: resolvedShare,
                    formattedRawValue: rawText,
                    formattedSharePercent: shareText
                )
            )
        }
        return entries
    }

    private static func resolvedBucketTotal(
        at timestamp: Date,
        in series: [ObserveStackedAreaSeries],
        entries: [ObserveStackedAreaBucketEntry]
    ) -> Double {
        for item in series {
            if let point = item.allPoints.first(where: { $0.timestamp == timestamp }) {
                if let bucketTotal = point.bucketTotal {
                    return bucketTotal
                }
            }
        }
        return entries.reduce(0.0) { $0 + $1.rawValue }
    }
}
