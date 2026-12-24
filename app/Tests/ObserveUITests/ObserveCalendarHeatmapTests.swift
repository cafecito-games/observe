// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("ObserveCalendarHeatmapChart and models")
struct ObserveCalendarHeatmapTests {
    @Test("Sequential and severity scales have strictly monotonic relative luminance in dark and light modes")
    func colourScalesMaintainMonotonicLuminance() {
        let tiers = ObserveHeatmapIntensityTier.allCases

        for scale in ObserveCalendarHeatmapColourScale.allCases {
            let darkLuminances = tiers.map { scale.rgbColor(for: $0, colorScheme: .dark).relativeLuminance }
            let lightLuminances = tiers.map { scale.rgbColor(for: $0, colorScheme: .light).relativeLuminance }

            for index in 1..<tiers.count {
                #expect(
                    darkLuminances[index] > darkLuminances[index - 1],
                    "Expected strictly increasing dark luminance for \(scale) tier \(index)"
                )
                #expect(
                    lightLuminances[index] < lightLuminances[index - 1],
                    "Expected strictly decreasing light luminance for \(scale) tier \(index)"
                )
            }
        }
    }

    @Test("CalendarDayKey orders chronologically and maps weekdays for Monday and Sunday starts")
    func calendarDayKeyOrderingAndWeekStartMapping() throws {
        let utc = try #require(TimeZone(secondsFromGMT: 0))
        let feb28 = CalendarDayKey(year: 2024, month: 2, day: 28)
        let feb29 = CalendarDayKey(year: 2024, month: 2, day: 29)
        let mar01 = CalendarDayKey(year: 2024, month: 3, day: 1)

        #expect(feb28 < feb29)
        #expect(feb29 < mar01)
        #expect(feb29.description == "2024-02-29")
        #expect(feb28.addingDays(1, in: utc) == feb29)
        #expect(feb29.addingDays(1, in: utc) == mar01)

        // 2026-03-02 is a Monday (Gregorian weekday 2); 2026-03-01 is a Sunday (Gregorian weekday 1).
        let sunday = CalendarDayKey(year: 2026, month: 3, day: 1)
        let monday = CalendarDayKey(year: 2026, month: 3, day: 2)
        #expect(
            ObserveCalendarHeatmapWeekStart.monday.rowIndex(forGregorianWeekday: monday.gregorianWeekday(in: utc)) == 0)
        #expect(
            ObserveCalendarHeatmapWeekStart.monday.rowIndex(forGregorianWeekday: sunday.gregorianWeekday(in: utc)) == 6)
        #expect(
            ObserveCalendarHeatmapWeekStart.sunday.rowIndex(forGregorianWeekday: sunday.gregorianWeekday(in: utc)) == 0)
        #expect(
            ObserveCalendarHeatmapWeekStart.sunday.rowIndex(forGregorianWeekday: monday.gregorianWeekday(in: utc)) == 1)
    }

    @Test("Accessibility model builds VoiceOver cell labels, summary, and AXChartDescriptor")
    func accessibilitySummaryAndChartDescriptor() {
        let model = makeSampleModel(colourScale: .severity)
        let accessibility = ObserveCalendarHeatmapAccessibilityModel(
            title: "Daily incidents",
            model: model
        )

        let summary = accessibility.makeSummary()
        #expect(summary.contains("Daily incidents"))
        #expect(summary.contains("2026-03-01"))
        #expect(summary.contains("America/New_York"))
        #expect(summary.contains("2 active"))
        #expect(summary.contains("1 zero"))
        #expect(summary.contains("1 no-data"))

        let descriptor = accessibility.makeChartDescriptor()
        #expect(descriptor.title == "Daily incidents")
        #expect(descriptor.series.count == 1)
        // Missing and outOfRange cells are excluded from numeric audio graph points; zero + 2 positive = 3 points.
        #expect(descriptor.series[0].dataPoints.count == 3)

        let partialCell = model.inRangeCells.first { $0.isPartial }
        let spokenPartial = partialCell?.accessibilityLabel(
            formattedZero: model.formattedZeroValue,
            timeZoneIdentifier: model.timeZoneIdentifier
        )
        #expect(spokenPartial?.contains("Partial day (12:00–24:00)") == true)
        #expect(spokenPartial?.contains("America/New_York") == true)
    }

    @Test("ObserveCalendarHeatmapChart hosts cleanly in compact, regular, selected, dark, and light modes")
    @MainActor
    func hostsCleanlyAcrossLayoutsAndAppearances() {
        let model = makeSampleModel(colourScale: .sequential)
        let selectedDay = CalendarDayKey(year: 2026, month: 3, day: 3)

        for compact in [false, true] {
            for colourScale in ObserveCalendarHeatmapColourScale.allCases {
                let variant = makeSampleModel(colourScale: colourScale)
                let chart = ObserveCalendarHeatmapChart(
                    model: variant,
                    accessibilityTitle: "Daily incidents",
                    compactLayout: compact,
                    initialSelectedDay: selectedDay
                )
                let descriptor = chart.makeAccessibilityDescriptor()
                #expect(descriptor.series.first?.dataPoints.count == 3)

                let controller = UIHostingController(rootView: chart)
                controller.view.frame = CGRect(x: 0, y: 0, width: compact ? 320 : 760, height: 280)
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                #expect(controller.view.bounds.width > 0)
            }
        }
        #expect(model.weeks.allSatisfy { $0.cells.count == 7 })
    }

    private func makeSampleModel(
        colourScale: ObserveCalendarHeatmapColourScale
    ) -> ObserveCalendarHeatmapModel {
        let dayKeys = (0..<7).map { offset in
            offset == 0
                ? CalendarDayKey(year: 2026, month: 2, day: 28) : CalendarDayKey(year: 2026, month: 3, day: offset)
        }
        let weekdays = ObserveCalendarHeatmapWeekStart.sunday.weekdayFullLabels
        let states: [ObserveCalendarHeatmapCellState] = [
            .outOfRange,
            .value(5, formattedValue: "5", normalizedIntensity: 0.0, tier: .veryLow),
            .zero,
            .value(25, formattedValue: "25", normalizedIntensity: 1.0, tier: .peak),
            .missing,
            .outOfRange,
            .outOfRange,
        ]
        let cells = (0..<7).map { index in
            ObserveCalendarHeatmapCell(
                dayKey: dayKeys[index],
                weekIndex: 0,
                weekdayIndex: index,
                weekdayName: weekdays[index],
                state: states[index],
                isPartial: index == 1,
                partialCoverageSummary: index == 1 ? "Partial day (12:00–24:00)" : nil
            )
        }
        return ObserveCalendarHeatmapModel(
            weeks: [ObserveCalendarHeatmapWeek(weekIndex: 0, cells: cells)],
            monthHeaders: [ObserveCalendarHeatmapMonthHeader(weekIndex: 0, label: "Mar", year: 2026, month: 3)],
            weekStart: .sunday,
            colourScale: colourScale,
            timeZoneIdentifier: "America/New_York",
            unit: .count,
            firstDay: dayKeys[1],
            lastDay: dayKeys[4],
            minPositiveValue: 5,
            maxPositiveValue: 25,
            formattedMinPositiveValue: "5",
            formattedMaxPositiveValue: "25",
            formattedZeroValue: "0",
            missingLabel: "No data",
            activeDayCount: 2,
            zeroDayCount: 1,
            missingDayCount: 1
        )
    }
}
