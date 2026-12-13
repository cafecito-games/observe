// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension CalendarHeatmapWidgetPresentationBuilder {
    private static let shortMonthNames = [
        "Jan", "Feb", "Mar", "Apr", "May", "Jun",
        "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
    ]

    private struct DayCounts {
        var active: Int = 0
        var zero: Int = 0
        var missing: Int = 0
    }

    internal static func makeLoadedPresentation(
        pendingDays: [PendingDay],
        firstDay: CalendarDayKey,
        lastDay: CalendarDayKey,
        context: RollupContext
    ) -> MetricWidgetOutcome<CalendarHeatmapWidgetPresentation> {
        let calendarModel = assembleModel(
            pendingDays: pendingDays,
            firstDay: firstDay,
            lastDay: lastDay,
            context: context
        )
        let summary = ObserveCalendarHeatmapAccessibilityModel(
            title: context.title,
            model: calendarModel
        ).makeSummary()
        let subtitle = "\(firstDay.description) – \(lastDay.description) · \(context.zoneIdentifier)"

        return .loaded(
            CalendarHeatmapWidgetPresentation(
                calendarModel: calendarModel,
                subtitle: subtitle,
                accessibilitySummary: summary
            )
        )
    }

    private static func assembleModel(
        pendingDays: [PendingDay],
        firstDay: CalendarDayKey,
        lastDay: CalendarDayKey,
        context: RollupContext
    ) -> ObserveCalendarHeatmapModel {
        let positiveValues = pendingDays.compactMap(\.rawValue).filter { $0 > 0 }
        let minPositive = positiveValues.min()
        let maxPositive = positiveValues.max()

        let leadingPad = context.weekStart.rowIndex(
            forGregorianWeekday: firstDay.gregorianWeekday(in: context.timeZone)
        )
        let totalUnpadded = leadingPad + pendingDays.count
        let trailingPad = (7 - (totalUnpadded % 7)) % 7
        let weekCount = (totalUnpadded + trailingPad) / 7

        var counts = DayCounts()
        let inRange = makeInRangeCells(
            pendingDays: pendingDays, leadingPad: leadingPad,
            bounds: (minPositive, maxPositive), context: context, counts: &counts
        )
        let trailing = makeTrailingPaddingCells(
            lastDay: lastDay, startIndex: leadingPad + pendingDays.count,
            trailingPad: trailingPad, context: context
        )
        var flatCells = makeLeadingPaddingCells(firstDay: firstDay, leadingPad: leadingPad, context: context)
        flatCells.reserveCapacity(weekCount * 7)
        flatCells.append(contentsOf: inRange)
        flatCells.append(contentsOf: trailing)

        let weeks = (0..<weekCount).map { weekIndex in
            ObserveCalendarHeatmapWeek(
                weekIndex: weekIndex,
                cells: Array(flatCells[(weekIndex * 7)..<((weekIndex + 1) * 7)])
            )
        }

        let formattedMin = minPositive.map { ObserveChartValueFormatter.formatValue($0, unit: context.unit) }
        let formattedMax = maxPositive.map { ObserveChartValueFormatter.formatValue($0, unit: context.unit) }
        return ObserveCalendarHeatmapModel(
            weeks: weeks, monthHeaders: buildMonthHeaders(weeks: weeks), weekStart: context.weekStart,
            colourScale: context.colourScale, timeZoneIdentifier: context.zoneIdentifier, unit: context.unit,
            firstDay: firstDay, lastDay: lastDay, minPositiveValue: minPositive, maxPositiveValue: maxPositive,
            formattedMinPositiveValue: formattedMin, formattedMaxPositiveValue: formattedMax,
            formattedZeroValue: ObserveChartValueFormatter.formatValue(0, unit: context.unit),
            missingLabel: context.missingLabel, activeDayCount: counts.active,
            zeroDayCount: counts.zero, missingDayCount: counts.missing
        )
    }

    private static func makeInRangeCells(
        pendingDays: [PendingDay],
        leadingPad: Int,
        bounds: (min: Double?, max: Double?),
        context: RollupContext,
        counts: inout DayCounts
    ) -> [ObserveCalendarHeatmapCell] {
        pendingDays.enumerated().map { index, day in
            let absoluteIndex = leadingPad + index
            let state = classifyDayState(
                rawValue: day.rawValue,
                bounds: bounds,
                unit: context.unit,
                counts: &counts
            )
            return ObserveCalendarHeatmapCell(
                dayKey: day.dayKey,
                weekIndex: absoluteIndex / 7,
                weekdayIndex: absoluteIndex % 7,
                weekdayName: day.weekdayName,
                state: state,
                isPartial: day.isPartial,
                partialCoverageSummary: day.partialCoverageSummary,
                missingLabel: context.missingLabel
            )
        }
    }

    private static func makeLeadingPaddingCells(
        firstDay: CalendarDayKey,
        leadingPad: Int,
        context: RollupContext
    ) -> [ObserveCalendarHeatmapCell] {
        (0..<leadingPad).map { slot in
            let paddedKey = firstDay.addingDays(slot - leadingPad, in: context.timeZone) ?? firstDay
            return ObserveCalendarHeatmapCell(
                dayKey: paddedKey,
                weekIndex: 0,
                weekdayIndex: slot,
                weekdayName: context.weekStart.weekdayFullLabels[slot],
                state: .outOfRange,
                isPartial: false,
                missingLabel: context.missingLabel
            )
        }
    }

    private static func makeTrailingPaddingCells(
        lastDay: CalendarDayKey,
        startIndex: Int,
        trailingPad: Int,
        context: RollupContext
    ) -> [ObserveCalendarHeatmapCell] {
        (0..<trailingPad).map { offset in
            let absoluteIndex = startIndex + offset
            let weekdayIndex = absoluteIndex % 7
            let paddedKey = lastDay.addingDays(offset + 1, in: context.timeZone) ?? lastDay
            return ObserveCalendarHeatmapCell(
                dayKey: paddedKey,
                weekIndex: absoluteIndex / 7,
                weekdayIndex: weekdayIndex,
                weekdayName: context.weekStart.weekdayFullLabels[weekdayIndex],
                state: .outOfRange,
                isPartial: false,
                missingLabel: context.missingLabel
            )
        }
    }

    private static func classifyDayState(
        rawValue: Double?,
        bounds: (min: Double?, max: Double?),
        unit: ObserveChartUnit,
        counts: inout DayCounts
    ) -> ObserveCalendarHeatmapCellState {
        guard let value = rawValue else {
            counts.missing += 1
            return .missing
        }
        if value == 0 {
            counts.zero += 1
            return .zero
        }
        counts.active += 1
        let minVal = bounds.min ?? value
        let maxVal = bounds.max ?? value
        let span = maxVal - minVal
        let normalized = span > 1e-12 ? min(max((value - minVal) / span, 0.0), 1.0) : 0.5
        let tier = ObserveHeatmapIntensityTier.from(normalizedIntensity: normalized)
        return .value(
            value,
            formattedValue: ObserveChartValueFormatter.formatValue(value, unit: unit),
            normalizedIntensity: normalized,
            tier: tier
        )
    }

    private static func buildMonthHeaders(
        weeks: [ObserveCalendarHeatmapWeek]
    ) -> [ObserveCalendarHeatmapMonthHeader] {
        var headers: [ObserveCalendarHeatmapMonthHeader] = []
        var lastYear: Int?
        var lastMonth: Int?

        for (index, week) in weeks.enumerated() {
            let inRange = week.cells.filter { $0.state != .outOfRange }
            guard
                let firstNew = inRange.first(where: { cell in
                    cell.dayKey.year != lastYear || cell.dayKey.month != lastMonth
                })
            else {
                continue
            }
            let firstYear = firstNew.dayKey.year
            let firstMonth = firstNew.dayKey.month
            let firstLabel = formatMonthLabel(year: firstYear, month: firstMonth, previousYear: lastYear)

            if let trailing = trailingUnrepresentedMonth(
                in: inRange, after: index, weeks: weeks, first: (firstYear, firstMonth)
            ) {
                let secondLabel = formatMonthLabel(
                    year: trailing.year, month: trailing.month, previousYear: firstYear
                )
                headers.append(
                    ObserveCalendarHeatmapMonthHeader(
                        weekIndex: week.weekIndex,
                        label: "\(firstLabel) / \(secondLabel)",
                        year: trailing.year,
                        month: trailing.month
                    )
                )
                lastYear = trailing.year
                lastMonth = trailing.month
            } else {
                headers.append(
                    ObserveCalendarHeatmapMonthHeader(
                        weekIndex: week.weekIndex,
                        label: firstLabel,
                        year: firstYear,
                        month: firstMonth
                    )
                )
                lastYear = firstYear
                lastMonth = firstMonth
            }
        }
        return headers
    }

    private static func trailingUnrepresentedMonth(
        in inRange: [ObserveCalendarHeatmapCell],
        after weekIndex: Int,
        weeks: [ObserveCalendarHeatmapWeek],
        first: (year: Int, month: Int)
    ) -> (year: Int, month: Int)? {
        guard let lastCell = inRange.last else {
            return nil
        }
        let trailingYear = lastCell.dayKey.year
        let trailingMonth = lastCell.dayKey.month
        guard trailingYear != first.year || trailingMonth != first.month else {
            return nil
        }
        let nextIndex = weekIndex + 1
        if nextIndex < weeks.count {
            let nextHasMonth = weeks[nextIndex].cells.contains { cell in
                cell.state != .outOfRange && cell.dayKey.year == trailingYear && cell.dayKey.month == trailingMonth
            }
            if nextHasMonth {
                return nil
            }
        }
        return (trailingYear, trailingMonth)
    }

    private static func formatMonthLabel(year: Int, month: Int, previousYear: Int?) -> String {
        let monthName = shortMonthNames[min(max(month - 1, 0), 11)]
        if let previousYear, previousYear != year {
            return "\(monthName) '\(String(format: "%02d", year % 100))"
        }
        return monthName
    }

    internal static func formatPartialCoverage(
        observedStart: Date,
        observedEnd: Date,
        nextDayStart: Date,
        in timeZone: TimeZone
    ) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone

        let startComponents = calendar.dateComponents([.hour, .minute], from: observedStart)
        let startLabel = String(
            format: "%02d:%02d",
            startComponents.hour ?? 0,
            startComponents.minute ?? 0
        )

        let endLabel: String
        if observedEnd >= nextDayStart {
            endLabel = "24:00"
        } else {
            let endComponents = calendar.dateComponents([.hour, .minute], from: observedEnd)
            endLabel = String(
                format: "%02d:%02d",
                endComponents.hour ?? 0,
                endComponents.minute ?? 0
            )
        }
        return "Partial day (\(startLabel)–\(endLabel))"
    }
}
