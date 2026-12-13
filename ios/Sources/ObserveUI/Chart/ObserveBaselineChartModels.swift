// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Historical baseline overlay paired with a current ``ObserveSegmentedChartSeries``.
public struct ObserveBaselineChartSeries: Sendable, Hashable, Identifiable {
    public let id: String
    public let pairedSeriesID: String
    public let name: String
    public let comparisonLabel: String
    public let segments: [ObserveChartLineSegment]
    public let color: Color?
    public let summaryValue: Double?
    public let formattedSummaryValue: String?
    public let windowRange: ClosedRange<Date>?

    /// All finite points across every baseline segment in ascending aligned timestamp order.
    public var allPoints: [ObserveChartPoint] {
        segments.flatMap(\.points).sorted { $0.timestamp < $1.timestamp }
    }

    public init(
        id: String,
        pairedSeriesID: String,
        name: String,
        comparisonLabel: String,
        segments: [ObserveChartLineSegment],
        color: Color? = nil,
        summaryValue: Double? = nil,
        formattedSummaryValue: String? = nil,
        windowRange: ClosedRange<Date>? = nil
    ) {
        self.id = id
        self.pairedSeriesID = pairedSeriesID
        self.name = name
        self.comparisonLabel = comparisonLabel
        self.segments = segments.filter { !$0.points.isEmpty }
        self.color = color
        self.summaryValue = summaryValue
        self.formattedSummaryValue = formattedSummaryValue
        self.windowRange = windowRange
    }
}

/// Per-series current and paired historical readout inside an ``ObserveTimeSeriesTooltipSnapshot``.
public struct ObserveTimeSeriesTooltipSeriesEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let seriesName: String
    public let color: Color
    public let currentTimestamp: Date?
    public let formattedCurrentTimestamp: String?
    public let currentValue: Double?
    public let formattedCurrentValue: String?
    public let hasBaselineSeries: Bool
    public let comparisonLabel: String?
    public let baselineOriginalTimestamp: Date?
    public let formattedBaselineOriginalTimestamp: String?
    public let baselineValue: Double?
    public let formattedBaselineValue: String?
    public let isBaselineGap: Bool

    public init(
        id: String,
        seriesName: String,
        color: Color,
        currentTimestamp: Date?,
        formattedCurrentTimestamp: String?,
        currentValue: Double?,
        formattedCurrentValue: String?,
        hasBaselineSeries: Bool,
        comparisonLabel: String?,
        baselineOriginalTimestamp: Date?,
        formattedBaselineOriginalTimestamp: String?,
        baselineValue: Double?,
        formattedBaselineValue: String?,
        isBaselineGap: Bool
    ) {
        self.id = id
        self.seriesName = seriesName
        self.color = color
        self.currentTimestamp = currentTimestamp
        self.formattedCurrentTimestamp = formattedCurrentTimestamp
        self.currentValue = currentValue
        self.formattedCurrentValue = formattedCurrentValue
        self.hasBaselineSeries = hasBaselineSeries
        self.comparisonLabel = comparisonLabel
        self.baselineOriginalTimestamp = baselineOriginalTimestamp
        self.formattedBaselineOriginalTimestamp = formattedBaselineOriginalTimestamp
        self.baselineValue = baselineValue
        self.formattedBaselineValue = formattedBaselineValue
        self.isBaselineGap = isBaselineGap
    }
}

/// Deterministic interactive scrub readout pairing current samples with original historical baseline timestamps.
public struct ObserveTimeSeriesTooltipSnapshot: Sendable, Hashable {
    public let selectedTimestamp: Date
    public let formattedSelectedTimestamp: String
    public let comparisonLabel: String?
    public let entries: [ObserveTimeSeriesTooltipSeriesEntry]

    public init(
        selectedTimestamp: Date,
        formattedSelectedTimestamp: String,
        comparisonLabel: String?,
        entries: [ObserveTimeSeriesTooltipSeriesEntry]
    ) {
        self.selectedTimestamp = selectedTimestamp
        self.formattedSelectedTimestamp = formattedSelectedTimestamp
        self.comparisonLabel = comparisonLabel
        self.entries = entries
    }
}

/// Pure bucket-snapping inspection helpers for ``ObserveSegmentedTimeSeriesChart``.
public enum ObserveSegmentedTimeSeriesInspection: Sendable {
    public struct Query: Sendable {
        public let selectedDate: Date
        public let series: [ObserveSegmentedChartSeries]
        public let baselineSeries: [ObserveBaselineChartSeries]
        public let comparisonLabel: String?
        public let unit: ObserveChartUnit
        public let xDomain: ClosedRange<Date>
        public let step: TimeInterval?
        public let timeZone: TimeZone
        public let locale: Locale

        public init(
            selectedDate: Date,
            series: [ObserveSegmentedChartSeries],
            baselineSeries: [ObserveBaselineChartSeries],
            comparisonLabel: String?,
            unit: ObserveChartUnit,
            xDomain: ClosedRange<Date>,
            step: TimeInterval? = nil,
            timeZone: TimeZone = .current,
            locale: Locale = Locale(identifier: "en_US_POSIX")
        ) {
            self.selectedDate = selectedDate
            self.series = series
            self.baselineSeries = baselineSeries
            self.comparisonLabel = comparisonLabel
            self.unit = unit
            self.xDomain = xDomain
            self.step = step
            self.timeZone = timeZone
            self.locale = locale
        }
    }

    public static func tooltipSnapshot(for query: Query) -> ObserveTimeSeriesTooltipSnapshot? {
        guard !query.series.isEmpty else {
            return nil
        }

        let effectiveStep = resolveEffectiveStep(
            explicitStep: query.step,
            series: query.series,
            baselineSeries: query.baselineSeries
        )
        let tolerance = effectiveStep * 0.5 + 1e-6
        let baselinesBySeriesID = Dictionary(
            query.baselineSeries.map { ($0.pairedSeriesID, $0) },
            uniquingKeysWith: { first, _ in first }
        )

        let entries = query.series.enumerated().map { index, item in
            makeTooltipEntry(
                index: index,
                item: item,
                baseline: baselinesBySeriesID[item.id],
                tolerance: tolerance,
                query: query
            )
        }

        let snappedTimestamp =
            entries.compactMap(\.currentTimestamp).min {
                abs($0.timeIntervalSince(query.selectedDate)) < abs($1.timeIntervalSince(query.selectedDate))
            }
            ?? query.selectedDate

        return ObserveTimeSeriesTooltipSnapshot(
            selectedTimestamp: snappedTimestamp,
            formattedSelectedTimestamp: ObserveChartTimeAxis.formatTick(
                snappedTimestamp,
                in: query.xDomain,
                timeZone: query.timeZone,
                locale: query.locale
            ),
            comparisonLabel: query.comparisonLabel ?? query.baselineSeries.first?.comparisonLabel,
            entries: entries
        )
    }

    private static func makeTooltipEntry(
        index: Int,
        item: ObserveSegmentedChartSeries,
        baseline: ObserveBaselineChartSeries?,
        tolerance: TimeInterval,
        query: Query
    ) -> ObserveTimeSeriesTooltipSeriesEntry {
        let color = item.color ?? ObserveColors.chartSeries(at: index)
        let currentPoint = nearestPoint(to: query.selectedDate, in: item.allPoints, tolerance: tolerance)
        let baselinePoint = baseline.flatMap {
            nearestPoint(to: query.selectedDate, in: $0.allPoints, tolerance: tolerance)
        }
        let referenceDate = currentPoint?.timestamp ?? query.selectedDate
        let originalBaselineDate = baselinePoint.map { $0.originalTimestamp ?? $0.timestamp }

        return ObserveTimeSeriesTooltipSeriesEntry(
            id: item.id,
            seriesName: item.name,
            color: color,
            currentTimestamp: currentPoint?.timestamp,
            formattedCurrentTimestamp: currentPoint.map {
                ObserveChartTimeAxis.formatTick(
                    $0.timestamp,
                    in: query.xDomain,
                    timeZone: query.timeZone,
                    locale: query.locale
                )
            },
            currentValue: currentPoint?.value,
            formattedCurrentValue: currentPoint.map {
                ObserveChartValueFormatter.formatValue($0.value, unit: query.unit, locale: query.locale)
            },
            hasBaselineSeries: baseline != nil,
            comparisonLabel: baseline?.comparisonLabel ?? query.comparisonLabel,
            baselineOriginalTimestamp: originalBaselineDate,
            formattedBaselineOriginalTimestamp: originalBaselineDate.map {
                ObserveChartTimeAxis.formatHistoricalTimestamp(
                    $0,
                    comparedTo: referenceDate,
                    in: query.xDomain,
                    timeZone: query.timeZone,
                    locale: query.locale
                )
            },
            baselineValue: baselinePoint?.value,
            formattedBaselineValue: baselinePoint.map {
                ObserveChartValueFormatter.formatValue($0.value, unit: query.unit, locale: query.locale)
            },
            isBaselineGap: baseline != nil && baselinePoint == nil
        )
    }

    private static func nearestPoint(
        to targetDate: Date,
        in points: [ObserveChartPoint],
        tolerance: TimeInterval
    ) -> ObserveChartPoint? {
        var best: ObserveChartPoint?
        var bestDistance = TimeInterval.infinity
        for point in points {
            let distance = abs(point.timestamp.timeIntervalSince(targetDate))
            if distance <= tolerance && distance < bestDistance {
                best = point
                bestDistance = distance
            }
        }
        return best
    }

    private static func resolveEffectiveStep(
        explicitStep: TimeInterval?,
        series: [ObserveSegmentedChartSeries],
        baselineSeries: [ObserveBaselineChartSeries]
    ) -> TimeInterval {
        if let explicitStep, explicitStep.isFinite, explicitStep > 0 {
            return explicitStep
        }
        var minDelta = TimeInterval.infinity
        for points in series.map(\.allPoints) + baselineSeries.map(\.allPoints) where points.count >= 2 {
            for index in 1..<points.count {
                let delta = points[index].timestamp.timeIntervalSince(points[index - 1].timestamp)
                if delta > 0 && delta < minDelta {
                    minDelta = delta
                }
            }
        }
        return minDelta.isFinite ? minDelta : 60
    }
}
