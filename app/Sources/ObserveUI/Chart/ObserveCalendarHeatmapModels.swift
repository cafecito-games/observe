// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

/// Gregorian calendar day identifier `(year, month, day)` independent of wall-clock offsets.
public struct CalendarDayKey: Sendable, Hashable, Comparable, CustomStringConvertible {
    public let year: Int
    public let month: Int
    public let day: Int

    public var description: String {
        String(format: "%04d-%02d-%02d", year, month, day)
    }

    public init(year: Int, month: Int, day: Int) {
        self.year = year
        self.month = month
        self.day = day
    }

    /// Resolves the local Gregorian calendar day for `date` in `timeZone`.
    public init(date: Date, in timeZone: TimeZone) {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        let components = calendar.dateComponents([.year, .month, .day], from: date)
        self.year = components.year ?? 1970
        self.month = components.month ?? 1
        self.day = components.day ?? 1
    }

    public static func < (lhs: CalendarDayKey, rhs: CalendarDayKey) -> Bool {
        if lhs.year != rhs.year {
            return lhs.year < rhs.year
        }
        if lhs.month != rhs.month {
            return lhs.month < rhs.month
        }
        return lhs.day < rhs.day
    }

    /// Returns local midnight for this calendar day in `timeZone`.
    public func startDate(in timeZone: TimeZone) -> Date? {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        var components = DateComponents()
        components.year = year
        components.month = month
        components.day = day
        components.hour = 0
        components.minute = 0
        components.second = 0
        guard let resolved = calendar.date(from: components) else {
            return nil
        }
        return calendar.startOfDay(for: resolved)
    }

    /// Returns the Gregorian weekday (`1 = Sunday ... 7 = Saturday`) in `timeZone`.
    public func gregorianWeekday(in timeZone: TimeZone) -> Int {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        guard let date = startDate(in: timeZone) else {
            return 2
        }
        return calendar.component(.weekday, from: date)
    }

    /// Advances by `offset` Gregorian calendar days using calendar arithmetic (DST-safe).
    public func addingDays(_ offset: Int, in timeZone: TimeZone) -> CalendarDayKey? {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        guard let start = startDate(in: timeZone),
            let next = calendar.date(byAdding: .day, value: offset, to: start)
        else {
            return nil
        }
        return CalendarDayKey(date: next, in: timeZone)
    }
}

/// First day of each 7-row week column in ``ObserveCalendarHeatmapChart``.
public enum ObserveCalendarHeatmapWeekStart: String, Sendable, Hashable, CaseIterable {
    case monday
    case sunday

    public var weekdayShortLabels: [String] {
        switch self {
        case .monday:
            return ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]
        case .sunday:
            return ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"]
        }
    }

    public var weekdayFullLabels: [String] {
        switch self {
        case .monday:
            return ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]
        case .sunday:
            return ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]
        }
    }

    /// Maps Gregorian weekday (`1 = Sunday ... 7 = Saturday`) to a `0...6` row index.
    public func rowIndex(forGregorianWeekday weekday: Int) -> Int {
        let clamped = min(max(weekday, 1), 7)
        switch self {
        case .monday:
            return (clamped + 5) % 7
        case .sunday:
            return clamped - 1
        }
    }
}

/// Perceptually ordered luminance colour scale for ``ObserveCalendarHeatmapChart``.
public enum ObserveCalendarHeatmapColourScale: String, Sendable, Hashable, CaseIterable {
    case sequential
    case severity

    private static let severityDarkColors: [ObserveRGBColor] = [
        ObserveRGBColor(hex: 0x361E14),
        ObserveRGBColor(hex: 0x662F1B),
        ObserveRGBColor(hex: 0xA34224),
        ObserveRGBColor(hex: 0xE65C3E),
        ObserveRGBColor(hex: 0xFFA58A),
    ]

    private static let severityLightColors: [ObserveRGBColor] = [
        ObserveRGBColor(hex: 0xFDE9C8),
        ObserveRGBColor(hex: 0xF5BE74),
        ObserveRGBColor(hex: 0xDF7A32),
        ObserveRGBColor(hex: 0xBA3622),
        ObserveRGBColor(hex: 0x78110B),
    ]

    /// Perceptually monotonic RGB colour in dark or light mode for a positive intensity tier.
    public func rgbColor(
        for tier: ObserveHeatmapIntensityTier,
        colorScheme: ColorScheme
    ) -> ObserveRGBColor {
        switch self {
        case .sequential:
            return tier.rgbColor(for: colorScheme)
        case .severity:
            switch colorScheme {
            case .light:
                return Self.severityLightColors[tier.rawValue]
            case .dark:
                return Self.severityDarkColors[tier.rawValue]
            @unknown default:
                return Self.severityDarkColors[tier.rawValue]
            }
        }
    }

    /// Dynamic SwiftUI colour adapting automatically to dark and light appearances.
    public func color(for tier: ObserveHeatmapIntensityTier) -> Color {
        switch self {
        case .sequential:
            return tier.color
        case .severity:
            let lightColor = rgbColor(for: tier, colorScheme: .light).uiColor
            let darkColor = rgbColor(for: tier, colorScheme: .dark).uiColor
            return Color(
                uiColor: UIColor { traitCollection in
                    traitCollection.userInterfaceStyle == .dark ? darkColor : lightColor
                }
            )
        }
    }

    /// High-contrast foreground colour for the non-colour intensity glyph drawn on top of this tier.
    public func indicatorColor(for tier: ObserveHeatmapIntensityTier) -> Color {
        tier.indicatorColor
    }
}

/// Mutually exclusive visual and semantic state of a single calendar grid cell.
public enum ObserveCalendarHeatmapCellState: Sendable, Hashable {
    case outOfRange
    case missing
    case zero
    case value(
        Double,
        formattedValue: String,
        normalizedIntensity: Double,
        tier: ObserveHeatmapIntensityTier
    )

    public var numericValue: Double? {
        switch self {
        case .outOfRange, .missing:
            return nil
        case .zero:
            return 0
        case .value(let rawValue, _, _, _):
            return rawValue
        }
    }
}

/// One weekday slot inside an ``ObserveCalendarHeatmapWeek``.
public struct ObserveCalendarHeatmapCell: Sendable, Hashable, Identifiable {
    public let id: String
    public let dayKey: CalendarDayKey
    public let weekIndex: Int
    public let weekdayIndex: Int
    public let weekdayName: String
    public let state: ObserveCalendarHeatmapCellState
    public let isPartial: Bool
    public let partialCoverageSummary: String?
    public let missingLabel: String

    public var isSelectable: Bool {
        state != .outOfRange
    }

    public init(
        dayKey: CalendarDayKey,
        weekIndex: Int,
        weekdayIndex: Int,
        weekdayName: String,
        state: ObserveCalendarHeatmapCellState,
        isPartial: Bool,
        partialCoverageSummary: String? = nil,
        missingLabel: String = "No data"
    ) {
        self.id = "\(weekIndex):\(weekdayIndex):\(dayKey.description)"
        self.dayKey = dayKey
        self.weekIndex = weekIndex
        self.weekdayIndex = weekdayIndex
        self.weekdayName = weekdayName
        self.state = state
        self.isPartial = isPartial
        self.partialCoverageSummary = partialCoverageSummary
        self.missingLabel = missingLabel
    }

    /// Concise value or state label shown in the selection strip and spoken by VoiceOver.
    public func displayValueLabel(formattedZero: String) -> String {
        switch state {
        case .outOfRange:
            return "Outside window"
        case .missing:
            return missingLabel
        case .zero:
            return formattedZero
        case .value(_, let formattedValue, _, _):
            return formattedValue
        }
    }

    /// Full spoken VoiceOver label combining weekday, ISO date, value/state, intensity, partial-day flag, and zone.
    public func accessibilityLabel(
        formattedZero: String,
        timeZoneIdentifier: String
    ) -> String {
        var segments = ["\(weekdayName), \(dayKey.description)"]
        switch state {
        case .outOfRange:
            segments.append("outside window")
        case .missing:
            segments.append(missingLabel)
        case .zero:
            segments.append("\(formattedZero), zero activity")
        case .value(_, let formattedValue, _, let tier):
            segments.append("\(formattedValue), \(tier.accessibilityLabel)")
        }
        if isPartial {
            if let partialCoverageSummary {
                segments.append(partialCoverageSummary)
            } else {
                segments.append("partial day")
            }
        }
        segments.append(timeZoneIdentifier)
        return segments.joined(separator: ", ")
    }
}

/// One 7-row weekday column in an ``ObserveCalendarHeatmapModel``.
public struct ObserveCalendarHeatmapWeek: Sendable, Hashable, Identifiable {
    public var id: Int {
        weekIndex
    }

    public let weekIndex: Int
    public let cells: [ObserveCalendarHeatmapCell]

    public init(weekIndex: Int, cells: [ObserveCalendarHeatmapCell]) {
        self.weekIndex = weekIndex
        self.cells = cells
    }
}

/// Positioned month header aligned above the week column where that month begins.
public struct ObserveCalendarHeatmapMonthHeader: Sendable, Hashable, Identifiable {
    public var id: String {
        "\(year)-\(month)-\(weekIndex)"
    }

    public let weekIndex: Int
    public let label: String
    public let year: Int
    public let month: Int

    public init(weekIndex: Int, label: String, year: Int, month: Int) {
        self.weekIndex = weekIndex
        self.label = label
        self.year = year
        self.month = month
    }
}

/// Pure calendar heatmap chart model carrying week columns, month headers, scale bounds, and counts.
public struct ObserveCalendarHeatmapModel: Sendable, Hashable {
    public let weeks: [ObserveCalendarHeatmapWeek]
    public let monthHeaders: [ObserveCalendarHeatmapMonthHeader]
    public let weekStart: ObserveCalendarHeatmapWeekStart
    public let colourScale: ObserveCalendarHeatmapColourScale
    public let timeZoneIdentifier: String
    public let unit: ObserveChartUnit
    public let firstDay: CalendarDayKey
    public let lastDay: CalendarDayKey
    public let minPositiveValue: Double?
    public let maxPositiveValue: Double?
    public let formattedMinPositiveValue: String?
    public let formattedMaxPositiveValue: String?
    public let formattedZeroValue: String
    public let missingLabel: String
    public let activeDayCount: Int
    public let zeroDayCount: Int
    public let missingDayCount: Int

    public var inRangeDayCount: Int {
        activeDayCount + zeroDayCount + missingDayCount
    }

    public var inRangeCells: [ObserveCalendarHeatmapCell] {
        weeks.flatMap(\.cells).filter { $0.state != .outOfRange }
    }

    public init(
        weeks: [ObserveCalendarHeatmapWeek],
        monthHeaders: [ObserveCalendarHeatmapMonthHeader],
        weekStart: ObserveCalendarHeatmapWeekStart,
        colourScale: ObserveCalendarHeatmapColourScale,
        timeZoneIdentifier: String,
        unit: ObserveChartUnit,
        firstDay: CalendarDayKey,
        lastDay: CalendarDayKey,
        minPositiveValue: Double?,
        maxPositiveValue: Double?,
        formattedMinPositiveValue: String?,
        formattedMaxPositiveValue: String?,
        formattedZeroValue: String,
        missingLabel: String,
        activeDayCount: Int,
        zeroDayCount: Int,
        missingDayCount: Int
    ) {
        self.weeks = weeks
        self.monthHeaders = monthHeaders
        self.weekStart = weekStart
        self.colourScale = colourScale
        self.timeZoneIdentifier = timeZoneIdentifier
        self.unit = unit
        self.firstDay = firstDay
        self.lastDay = lastDay
        self.minPositiveValue = minPositiveValue
        self.maxPositiveValue = maxPositiveValue
        self.formattedMinPositiveValue = formattedMinPositiveValue
        self.formattedMaxPositiveValue = formattedMaxPositiveValue
        self.formattedZeroValue = formattedZeroValue
        self.missingLabel = missingLabel
        self.activeDayCount = activeDayCount
        self.zeroDayCount = zeroDayCount
        self.missingDayCount = missingDayCount
    }
}
