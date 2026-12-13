// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Axis direction for `bar` dashboard charts.
public enum ObserveBarOrientation: String, Sendable, Hashable, CaseIterable {
    case horizontal
    case vertical
}

/// Series arrangement mode for `bar` dashboard charts.
public enum ObserveBarLayoutMode: String, Sendable, Hashable, CaseIterable {
    case ranked
    case grouped
    case stacked
    case stackedPercent = "stacked_percent"

    /// Whether this layout compares multiple series within each category.
    public var isMultiSeries: Bool {
        switch self {
        case .ranked:
            return false
        case .grouped, .stacked, .stackedPercent:
            return true
        }
    }

    /// Whether this layout stacks series additively per category.
    public var isStacked: Bool {
        switch self {
        case .ranked, .grouped:
            return false
        case .stacked, .stackedPercent:
            return true
        }
    }
}

/// Stable legend entry describing one series across all categories in a multi-series bar chart.
public struct ObserveBarSeriesEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let paletteIndex: Int
    public let strokePattern: ObserveChartStrokePattern

    public init(
        id: String,
        label: String,
        paletteIndex: Int,
        strokePattern: ObserveChartStrokePattern? = nil
    ) {
        self.id = id
        self.label = label
        self.paletteIndex = paletteIndex
        self.strokePattern = strokePattern ?? ObserveChartStrokePattern.pattern(at: paletteIndex)
    }
}

/// Single rendered bar or stacked bar segment for one `(category, series)` entry.
public struct ObserveBarSegment: Sendable, Hashable, Identifiable {
    public let id: String
    public let categoryID: String
    public let categoryLabel: String
    public let seriesID: String
    public let seriesLabel: String
    public let paletteIndex: Int
    public let value: Double
    public let formattedValue: String
    public let sharePercent: Double?
    public let formattedSharePercent: String?
    public let start: Double
    public let end: Double
    public let severity: ObserveSeverity

    public init(
        id: String,
        categoryID: String,
        categoryLabel: String,
        seriesID: String,
        seriesLabel: String,
        paletteIndex: Int,
        value: Double,
        formattedValue: String,
        sharePercent: Double? = nil,
        formattedSharePercent: String? = nil,
        start: Double,
        end: Double,
        severity: ObserveSeverity = .neutral
    ) {
        self.id = id
        self.categoryID = categoryID
        self.categoryLabel = categoryLabel
        self.seriesID = seriesID
        self.seriesLabel = seriesLabel
        self.paletteIndex = paletteIndex
        self.value = value
        self.formattedValue = formattedValue
        self.sharePercent = sharePercent
        self.formattedSharePercent = formattedSharePercent
        self.start = start
        self.end = end
        self.severity = severity
    }
}

/// Ordered category along the category axis of ``ObserveCategoricalBarChart``.
public struct ObserveBarCategory: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let segments: [ObserveBarSegment]
    public let total: Double
    public let formattedTotal: String
    public let hasPercentages: Bool

    public init(
        id: String,
        label: String,
        segments: [ObserveBarSegment],
        total: Double,
        formattedTotal: String,
        hasPercentages: Bool
    ) {
        self.id = id
        self.label = label
        self.segments = segments
        self.total = total
        self.formattedTotal = formattedTotal
        self.hasPercentages = hasPercentages
    }
}

/// Pure geometric helper computing grouped, stacked, and 100% stacked bar bounds and axis domains.
public enum ObserveCategoricalBarGeometry: Sendable {
    /// Raw per-series entry within a single category prior to stacking or share calculation.
    public struct RawEntry: Sendable, Hashable {
        public let seriesID: String
        public let seriesLabel: String
        public let paletteIndex: Int
        public let value: Double
        public let formattedValue: String
        public let severity: ObserveSeverity

        public init(
            seriesID: String,
            seriesLabel: String,
            paletteIndex: Int,
            value: Double,
            formattedValue: String,
            severity: ObserveSeverity = .neutral
        ) {
            self.seriesID = seriesID
            self.seriesLabel = seriesLabel
            self.paletteIndex = paletteIndex
            self.value = value
            self.formattedValue = formattedValue
            self.severity = severity
        }
    }

    /// Normalizes signed zero (`-0.0`) to `0.0`.
    public static func normalizeZero(_ value: Double) -> Double {
        value == 0 ? 0 : value
    }

    /// Builds an ``ObserveBarCategory`` with explicit segment bounds for `mode`.
    ///
    /// - In `.ranked` and `.grouped` modes, each entry has `start == 0` and `end == value`.
    /// - In `.stacked` mode, segments accumulate from `0` in entry order with `total == sum(values)`.
    /// - In `.stackedPercent` mode, when `total > 0`, shares normalize to `0...100` with the final
    ///   positive segment closing cleanly at `100.0`; when `total <= 0`, `hasPercentages` is `false`
    ///   and `segments` is empty so no bar segments or invented percentages are emitted.
    public static func buildCategory(
        id: String,
        label: String,
        mode: ObserveBarLayoutMode,
        entries: [RawEntry],
        formattedTotal: String,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveBarCategory {
        let total = normalizeZero(entries.reduce(0.0) { $0 + ($1.value.isFinite ? normalizeZero($1.value) : 0.0) })
        switch mode {
        case .ranked, .grouped:
            return buildFlatCategory(
                id: id, label: label, entries: entries, total: total, formattedTotal: formattedTotal
            )
        case .stacked:
            return buildStackedCategory(
                id: id, label: label, entries: entries, total: total, formattedTotal: formattedTotal
            )
        case .stackedPercent:
            return buildStackedPercentCategory(
                identity: (id: id, label: label),
                entries: entries,
                total: total,
                formattedTotal: formattedTotal,
                locale: locale
            )
        }
    }

    private static func buildFlatCategory(
        id: String,
        label: String,
        entries: [RawEntry],
        total: Double,
        formattedTotal: String
    ) -> ObserveBarCategory {
        let segments = entries.map { entry in
            let value = normalizeZero(entry.value)
            return ObserveBarSegment(
                id: "\(id)::\(entry.seriesID)",
                categoryID: id,
                categoryLabel: label,
                seriesID: entry.seriesID,
                seriesLabel: entry.seriesLabel,
                paletteIndex: entry.paletteIndex,
                value: value,
                formattedValue: entry.formattedValue,
                start: 0,
                end: value,
                severity: entry.severity
            )
        }
        return ObserveBarCategory(
            id: id, label: label, segments: segments, total: total, formattedTotal: formattedTotal,
            hasPercentages: false
        )
    }

    private static func buildStackedCategory(
        id: String,
        label: String,
        entries: [RawEntry],
        total: Double,
        formattedTotal: String
    ) -> ObserveBarCategory {
        var cursor = 0.0
        let segments = entries.map { entry in
            let value = normalizeZero(entry.value)
            let start = cursor
            let end = normalizeZero(cursor + value)
            cursor = end
            return ObserveBarSegment(
                id: "\(id)::\(entry.seriesID)",
                categoryID: id,
                categoryLabel: label,
                seriesID: entry.seriesID,
                seriesLabel: entry.seriesLabel,
                paletteIndex: entry.paletteIndex,
                value: value,
                formattedValue: entry.formattedValue,
                start: start,
                end: end
            )
        }
        return ObserveBarCategory(
            id: id, label: label, segments: segments, total: total, formattedTotal: formattedTotal,
            hasPercentages: false
        )
    }

    private static func buildStackedPercentCategory(
        identity: (id: String, label: String),
        entries: [RawEntry],
        total: Double,
        formattedTotal: String,
        locale: Locale
    ) -> ObserveBarCategory {
        guard total > 0 else {
            return ObserveBarCategory(
                id: identity.id,
                label: identity.label,
                segments: [],
                total: 0,
                formattedTotal: formattedTotal,
                hasPercentages: false
            )
        }
        let lastPositiveIndex = entries.lastIndex { $0.value > 0 }
        var cursor = 0.0
        let segments = entries.enumerated().map { index, entry in
            let value = normalizeZero(entry.value)
            let share = normalizeZero((value / total) * 100.0)
            let start = cursor
            let end = index == lastPositiveIndex ? 100.0 : min(normalizeZero(cursor + share), 100.0)
            cursor = end
            return ObserveBarSegment(
                id: "\(identity.id)::\(entry.seriesID)",
                categoryID: identity.id,
                categoryLabel: identity.label,
                seriesID: entry.seriesID,
                seriesLabel: entry.seriesLabel,
                paletteIndex: entry.paletteIndex,
                value: value,
                formattedValue: entry.formattedValue,
                sharePercent: share,
                formattedSharePercent: formatPercent(share, locale: locale),
                start: start,
                end: end
            )
        }
        return ObserveBarCategory(
            id: identity.id,
            label: identity.label,
            segments: segments,
            total: total,
            formattedTotal: formattedTotal,
            hasPercentages: true
        )
    }

    /// Computes the numeric value-axis domain covering all categories for `mode`.
    public static func valueDomain(
        categories: [ObserveBarCategory],
        mode: ObserveBarLayoutMode
    ) -> ClosedRange<Double> {
        if mode == .stackedPercent {
            return 0...100
        }
        let bounds = categories.flatMap { category in
            category.segments.flatMap { [$0.start, $0.end] }.filter(\.isFinite)
        }
        let minValue = min(0, bounds.min() ?? 0)
        let maxValue = max(0, bounds.max() ?? 0)
        if maxValue <= minValue {
            return minValue...(minValue + 1)
        }
        return minValue...maxValue
    }

    /// Formats a percentage share cleanly without unnecessary trailing fractional zeros.
    public static func formatPercent(
        _ value: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard value.isFinite else {
            return "0%"
        }
        let normalized = normalizeZero(value)
        let roundedInt = normalized.rounded()
        if abs(normalized - roundedInt) < 0.05 {
            return "\(Int(roundedInt))%"
        }
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.minimumFractionDigits = 0
        formatter.maximumFractionDigits = 1
        formatter.usesGroupingSeparator = false
        let text = formatter.string(from: NSNumber(value: normalized)) ?? String(format: "%.1f", normalized)
        return "\(text)%"
    }
}
