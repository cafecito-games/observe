// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension CalendarHeatmapWidgetPresentationBuilder {
    internal struct DayAccumulator {
        var bucketCount: Int = 0
        var totalValue: Double = 0
        var rateNumerator: Double = 0
    }

    private struct BucketWindow {
        let firstDay: CalendarDayKey
        let lastDay: CalendarDayKey
        let window: DashboardAbsoluteWindow
        let timeZone: TimeZone
        let stepSeconds: TimeInterval
    }

    internal static func buildCalendarModel(
        payload: SourcePayload,
        context: RollupContext
    ) -> MetricWidgetOutcome<CalendarHeatmapWidgetPresentation> {
        let firstDay = CalendarDayKey(date: context.window.from, in: context.timeZone)
        let lastDay = CalendarDayKey(date: context.window.to, in: context.timeZone)

        guard let allDays = enumerateDays(from: firstDay, through: lastDay, in: context.timeZone) else {
            return .dataError(
                title: "Calendar range too large",
                message: "Calendar heatmap supports at most \(maxCalendarDays) days per view."
            )
        }

        let bucketWindow = BucketWindow(
            firstDay: firstDay,
            lastDay: lastDay,
            window: context.window,
            timeZone: context.timeZone,
            stepSeconds: payload.stepSeconds
        )
        let accumulators: [CalendarDayKey: DayAccumulator]
        switch accumulateBuckets(payload: payload, bucketWindow: bucketWindow) {
        case .failure(let failure):
            return failure.outcome
        case .success(let resolved):
            accumulators = resolved
        }

        let isRate: Bool
        if case .metric(_, let agg, _, _) = payload, agg == .rate {
            isRate = true
        } else {
            isRate = false
        }

        switch resolvePendingDays(days: allDays, accumulators: accumulators, isRate: isRate, context: context) {
        case .failure(let failure):
            return failure.outcome
        case .success(let pendingDays):
            return makeLoadedPresentation(
                pendingDays: pendingDays,
                firstDay: firstDay,
                lastDay: lastDay,
                context: context
            )
        }
    }

    private static func enumerateDays(
        from firstDay: CalendarDayKey,
        through lastDay: CalendarDayKey,
        in timeZone: TimeZone
    ) -> [CalendarDayKey]? {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone

        guard var currentDate = firstDay.startDate(in: timeZone) else {
            return nil
        }

        var days: [CalendarDayKey] = []
        while days.count < maxCalendarDays {
            let currentKey = CalendarDayKey(date: currentDate, in: timeZone)
            days.append(currentKey)
            if currentKey >= lastDay {
                return days
            }
            guard let nextDate = calendar.date(byAdding: .day, value: 1, to: currentDate) else {
                return nil
            }
            currentDate = calendar.startOfDay(for: nextDate)
        }
        return nil
    }

    private static func accumulateBuckets(
        payload: SourcePayload,
        bucketWindow: BucketWindow
    ) -> Result<[CalendarDayKey: DayAccumulator], PayloadError> {
        switch payload {
        case .metric(let points, let aggregation, _, _):
            return accumulateMetricBuckets(points: points, aggregation: aggregation, bucketWindow: bucketWindow)
        case .logBatch(let points, _, _):
            return accumulateLogBuckets(points: points, bucketWindow: bucketWindow)
        }
    }

    private static func accumulateMetricBuckets(
        points: [MetricPoint],
        aggregation: MetricAggregation,
        bucketWindow: BucketWindow
    ) -> Result<[CalendarDayKey: DayAccumulator], PayloadError> {
        var accumulators: [CalendarDayKey: DayAccumulator] = [:]
        for point in points {
            guard let rawValue = point.value(for: aggregation) else {
                if !point.values.isEmpty {
                    return .failure(
                        PayloadError(
                            outcome: .dataError(
                                title: "Missing aggregation",
                                message: "Metric payload omitted requested '\(aggregation.rawValue)' aggregation."
                            )
                        )
                    )
                }
                continue
            }
            let normalized: Double
            switch validateSampleValue(rawValue, label: "metric value") {
            case .failure(let error):
                return .failure(error)
            case .success(let value):
                normalized = value
            }
            recordBucket(timestamp: point.timestamp, value: normalized, bucketWindow: bucketWindow, into: &accumulators)
        }
        return .success(accumulators)
    }

    private static func accumulateLogBuckets(
        points: [BatchMetricPoint],
        bucketWindow: BucketWindow
    ) -> Result<[CalendarDayKey: DayAccumulator], PayloadError> {
        var accumulators: [CalendarDayKey: DayAccumulator] = [:]
        for point in points {
            guard let rawValue = point.value else {
                continue
            }
            let normalized: Double
            switch validateSampleValue(rawValue, label: "log count") {
            case .failure(let error):
                return .failure(error)
            case .success(let value):
                normalized = value
            }
            recordBucket(timestamp: point.timestamp, value: normalized, bucketWindow: bucketWindow, into: &accumulators)
        }
        return .success(accumulators)
    }

    private static func validateSampleValue(_ rawValue: Double, label: String) -> Result<Double, PayloadError> {
        guard rawValue.isFinite else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Invalid \(label)",
                        message: "Calendar heatmap received a non-finite \(label)."
                    )
                )
            )
        }
        let normalized = rawValue == 0 ? 0.0 : rawValue
        guard normalized >= 0 else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Negative value",
                        message: "Calendar heatmaps require non-negative activity values."
                    )
                )
            )
        }
        return .success(normalized)
    }

    private static func recordBucket(
        timestamp: Date,
        value: Double,
        bucketWindow: BucketWindow,
        into accumulators: inout [CalendarDayKey: DayAccumulator]
    ) {
        let dayKey = CalendarDayKey(date: timestamp, in: bucketWindow.timeZone)
        guard dayKey >= bucketWindow.firstDay, dayKey <= bucketWindow.lastDay,
            timestamp <= bucketWindow.window.to,
            timestamp.addingTimeInterval(bucketWindow.stepSeconds) > bucketWindow.window.from
        else {
            return
        }
        var entry = accumulators[dayKey] ?? DayAccumulator()
        entry.bucketCount += 1
        entry.totalValue += value
        entry.rateNumerator += value * bucketWindow.stepSeconds
        accumulators[dayKey] = entry
    }

    private static func resolvePendingDays(
        days: [CalendarDayKey],
        accumulators: [CalendarDayKey: DayAccumulator],
        isRate: Bool,
        context: RollupContext
    ) -> Result<[PendingDay], PayloadError> {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = context.timeZone

        var pending: [PendingDay] = []
        pending.reserveCapacity(days.count)

        for dayKey in days {
            switch resolveSingleDay(
                dayKey: dayKey,
                accumulator: accumulators[dayKey],
                isRate: isRate,
                calendar: calendar,
                context: context
            ) {
            case .failure(let error):
                return .failure(error)
            case .success(let resolved):
                pending.append(resolved)
            }
        }
        return .success(pending)
    }

    private static func resolveSingleDay(
        dayKey: CalendarDayKey,
        accumulator: DayAccumulator?,
        isRate: Bool,
        calendar: Calendar,
        context: RollupContext
    ) -> Result<PendingDay, PayloadError> {
        guard let dayStart = dayKey.startDate(in: context.timeZone),
            let nextDayRaw = calendar.date(byAdding: .day, value: 1, to: dayStart)
        else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Calendar calculation failed",
                        message: "Unable to resolve local calendar bounds for \(dayKey.description)."
                    )
                )
            )
        }
        let nextDayStart = calendar.startOfDay(for: nextDayRaw)
        let observedStart = max(dayStart, context.window.from)
        let observedEnd = min(nextDayStart, context.window.to)
        let coveredSeconds = observedEnd.timeIntervalSince(observedStart)
        let isPartial = (context.window.from > dayStart) || (context.window.to < nextDayStart)
        let partialSummary =
            isPartial
            ? formatPartialCoverage(
                observedStart: observedStart, observedEnd: observedEnd,
                nextDayStart: nextDayStart, in: context.timeZone
            )
            : nil
        let rowIndex = context.weekStart.rowIndex(
            forGregorianWeekday: dayKey.gregorianWeekday(in: context.timeZone)
        )
        let weekdayName = context.weekStart.weekdayFullLabels[rowIndex]

        switch computeDailyValue(accumulator: accumulator, isRate: isRate, coveredSeconds: coveredSeconds) {
        case .failure(let error):
            return .failure(error)
        case .success(let rawValue):
            return .success(
                PendingDay(
                    dayKey: dayKey, weekdayName: weekdayName, isPartial: isPartial,
                    partialCoverageSummary: partialSummary, rawValue: rawValue
                )
            )
        }
    }

    private static func computeDailyValue(
        accumulator: DayAccumulator?,
        isRate: Bool,
        coveredSeconds: TimeInterval
    ) -> Result<Double?, PayloadError> {
        guard let entry = accumulator, entry.bucketCount > 0 else {
            return .success(nil)
        }
        let computed: Double
        if isRate {
            guard coveredSeconds > 0 else {
                return .failure(
                    PayloadError(
                        outcome: .dataError(
                            title: "Invalid rate coverage",
                            message: "Rate buckets fell on a zero-duration boundary interval."
                        )
                    )
                )
            }
            computed = entry.rateNumerator / coveredSeconds
        } else {
            computed = entry.totalValue
        }
        guard computed.isFinite, computed >= 0 else {
            return .failure(
                PayloadError(
                    outcome: .dataError(
                        title: "Invalid daily value",
                        message: "Daily calendar aggregation produced a non-finite or negative value."
                    )
                )
            )
        }
        return .success(computed == 0 ? 0.0 : computed)
    }
}
