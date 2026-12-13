// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Visual variant for ``ObservePieChart``: solid pie or hollow donut ring.
public enum ObservePieStyle: String, Sendable, Hashable, CaseIterable {
    case pie
    case donut

    /// Inner cutout ratio passed to Swift Charts `SectorMark`.
    public var innerRadiusRatio: CGFloat {
        switch self {
        case .pie:
            return 0
        case .donut:
            return 0.60
        }
    }

    /// Spoken chart variant name for VoiceOver summaries.
    public var accessibilityDescription: String {
        switch self {
        case .pie:
            return "pie chart"
        case .donut:
            return "donut chart"
        }
    }
}

/// On-slice annotation display mode for ``ObservePieChart``.
public enum ObservePieLabelMode: String, Sendable, Hashable, CaseIterable {
    case percent
    case value
    case both
    case none
}

/// Single ranked proportional slice rendered by ``ObservePieChart``.
public struct ObservePieSlice: Sendable, Hashable, Identifiable {
    public let id: String
    public let rank: Int
    public let label: String
    public let value: Double
    public let share: Double
    public let formattedValue: String
    public let formattedPercentage: String
    public let isOther: Bool
    public let groupedCount: Int
    public let paletteIndex: Int

    public init(
        id: String,
        rank: Int,
        label: String,
        value: Double,
        share: Double,
        formattedValue: String,
        formattedPercentage: String,
        isOther: Bool = false,
        groupedCount: Int = 1,
        paletteIndex: Int
    ) {
        self.id = id
        self.rank = rank
        self.label = label
        self.value = value
        self.share = share
        self.formattedValue = formattedValue
        self.formattedPercentage = formattedPercentage
        self.isOther = isOther
        self.groupedCount = max(groupedCount, 1)
        self.paletteIndex = paletteIndex
    }

    /// Returns the concise on-slice annotation text for `mode`, or `nil` when hidden.
    public func annotationText(for mode: ObservePieLabelMode) -> String? {
        switch mode {
        case .percent:
            return formattedPercentage
        case .value:
            return formattedValue
        case .both:
            return "\(formattedPercentage) (\(formattedValue))"
        case .none:
            return nil
        }
    }

    /// Spoken VoiceOver description including rank, label, optional grouped count, share, and raw value.
    public var accessibilitySummary: String {
        let displayLabel = isOther && groupedCount > 1 ? "\(label) (\(groupedCount) groups)" : label
        return "Rank \(rank), \(displayLabel): \(formattedPercentage), \(formattedValue)"
    }
}

/// Pure formatting helpers for proportional share percentages on pie and donut charts.
public enum ObservePieFormatting: Sendable {
    /// Formats a fractional share in `0...1` as a display percentage.
    ///
    /// Whole percentages within `0.05` of an integer format with 0 decimals (`"60%"`, `"25%"`, `"15%"`);
    /// non-integer shares `>= 0.1%` format with 1 decimal (`"33.3%"`, `"12.5%"`);
    /// positive shares `< 0.1%` format as `"<0.1%"` so positive slices never display `"0%"`.
    public static func formatPercentage(
        share: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        guard share.isFinite, share > 0 else {
            return "0%"
        }
        let percent = share * 100.0
        guard percent.isFinite else {
            return "0%"
        }
        if percent < 0.1 {
            return "<0.1%"
        }

        let isWholePercent = abs(percent.rounded() - percent) < 0.05
        let formatter = NumberFormatter()
        formatter.locale = locale
        formatter.numberStyle = .decimal
        formatter.usesGroupingSeparator = false
        if isWholePercent {
            formatter.minimumFractionDigits = 0
            formatter.maximumFractionDigits = 0
            let rounded = percent.rounded()
            let formatted = formatter.string(from: NSNumber(value: rounded)) ?? String(format: "%.0f", rounded)
            return "\(formatted)%"
        }
        formatter.minimumFractionDigits = 1
        formatter.maximumFractionDigits = 1
        let formatted = formatter.string(from: NSNumber(value: percent)) ?? String(format: "%.1f", percent)
        return "\(formatted)%"
    }
}

/// Immutable accessibility model backing ``ObservePieChart`` for VoiceOver and Audio Graphs.
public struct ObservePieAccessibilityModel: Sendable {
    public let title: String
    public let style: ObservePieStyle
    public let slices: [ObservePieSlice]
    public let total: Double
    public let formattedTotal: String
    public let unit: ObserveChartUnit
    public let locale: Locale

    public init(
        title: String,
        style: ObservePieStyle = .pie,
        slices: [ObservePieSlice],
        total: Double,
        formattedTotal: String,
        unit: ObserveChartUnit = .count,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.style = style
        self.slices = slices
        self.total = total
        self.formattedTotal = formattedTotal
        self.unit = unit
        self.locale = locale
    }

    /// Spoken VoiceOver summary reporting chart variant, slice count, window total, and top slice.
    public func makeSummary() -> String {
        guard let top = slices.first else {
            return "\(title), no slices available."
        }
        let sliceWord = slices.count == 1 ? "slice" : "slices"
        var parts = [
            "\(title), \(style.accessibilityDescription)",
            "\(slices.count) \(sliceWord)",
            "total \(formattedTotal)",
            "top \(top.label) at \(top.formattedPercentage) (\(top.formattedValue))",
        ]
        if let other = slices.first(where: \.isOther), other.id != top.id {
            parts.append("Other at \(other.formattedPercentage) (\(other.formattedValue))")
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` with categorical slice labels and formatted numeric values.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedUnit = unit
        let capturedLocale = locale
        let categories = slices.map(\.label)

        let xAxis = AXCategoricalDataAxisDescriptor(
            title: "Slice",
            categoryOrder: categories
        )
        let yAxisTitle = unit.unitLabel.isEmpty ? "Value" : "Value (\(unit.unitLabel))"
        let upperBound = max(total.isFinite ? total : 1, slices.map(\.value).filter(\.isFinite).max() ?? 1, 1)
        let yAxis = AXNumericDataAxisDescriptor(
            title: yAxisTitle,
            range: 0...upperBound,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }

        let dataPoints = slices.map { slice in
            AXDataPoint(
                x: slice.label,
                y: slice.value.isFinite ? slice.value : 0,
                label: slice.accessibilitySummary
            )
        }
        let series = AXDataSeriesDescriptor(name: title, isContinuous: false, dataPoints: dataPoints)

        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: [series]
        )
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObservePieChart``.
public struct ObservePieAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObservePieAccessibilityModel

    public init(model: ObservePieAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
