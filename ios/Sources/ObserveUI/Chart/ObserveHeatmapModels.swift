// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Five perceptually ordered intensity tiers supplying non-color luminance and glyph cues for heatmaps.
public enum ObserveHeatmapIntensityTier: Int, Sendable, CaseIterable, Comparable, Hashable {
    case veryLow = 0
    case low = 1
    case medium = 2
    case high = 3
    case peak = 4

    private static let darkColors: [ObserveRGBColor] = [
        ObserveRGBColor(hex: 0x1A2338),
        ObserveRGBColor(hex: 0x264170),
        ObserveRGBColor(hex: 0x3D6BB8),
        ObserveRGBColor(hex: 0x6BA1FF),
        ObserveRGBColor(hex: 0xB8D4FF),
    ]

    private static let lightColors: [ObserveRGBColor] = [
        ObserveRGBColor(hex: 0xDCE7FF),
        ObserveRGBColor(hex: 0xA3C1FF),
        ObserveRGBColor(hex: 0x5B8CFF),
        ObserveRGBColor(hex: 0x2654C4),
        ObserveRGBColor(hex: 0x112B70),
    ]

    public static func < (lhs: ObserveHeatmapIntensityTier, rhs: ObserveHeatmapIntensityTier) -> Bool {
        lhs.rawValue < rhs.rawValue
    }

    /// Maps a normalized `0...1` intensity onto one of five discrete tiers.
    public static func from(normalizedIntensity: Double) -> ObserveHeatmapIntensityTier {
        guard normalizedIntensity.isFinite else {
            return .veryLow
        }
        let clamped = min(max(normalizedIntensity, 0.0), 1.0)
        switch clamped {
        case ..<0.2:
            return .veryLow
        case ..<0.4:
            return .low
        case ..<0.6:
            return .medium
        case ..<0.8:
            return .high
        default:
            return .peak
        }
    }

    /// Spoken intensity label for VoiceOver cell descriptions and legend swatches.
    public var accessibilityLabel: String {
        switch self {
        case .veryLow:
            return "very low intensity"
        case .low:
            return "low intensity"
        case .medium:
            return "medium intensity"
        case .high:
            return "high intensity"
        case .peak:
            return "peak intensity"
        }
    }

    /// Compact non-color glyph indicating tier density independently of hue.
    public var indicatorGlyph: String {
        switch self {
        case .veryLow:
            return "·"
        case .low:
            return "•"
        case .medium:
            return "▪"
        case .high:
            return "▲"
        case .peak:
            return "◆"
        }
    }

    /// Perceptually monotonic RGB color in dark or light mode so grayscale rendering preserves tier order.
    public func rgbColor(for colorScheme: ColorScheme) -> ObserveRGBColor {
        switch colorScheme {
        case .light:
            return Self.lightColors[rawValue]
        case .dark:
            return Self.darkColors[rawValue]
        @unknown default:
            return Self.darkColors[rawValue]
        }
    }

    /// Dynamic SwiftUI color adapting automatically to light and dark appearance.
    public var color: Color {
        let lightColor = rgbColor(for: .light).uiColor
        let darkColor = rgbColor(for: .dark).uiColor
        return Color(
            uiColor: UIColor { traitCollection in
                traitCollection.userInterfaceStyle == .dark ? darkColor : lightColor
            }
        )
    }

    /// High-contrast foreground color for the non-color intensity mark drawn on top of this tier's fill.
    public var indicatorColor: Color {
        switch self {
        case .veryLow, .low:
            return ObserveColors.textSecondary
        case .medium:
            return ObserveColors.textPrimary
        case .high, .peak:
            return ObserveColors.textOnAccent
        }
    }
}

/// One finite cell in an ``ObserveHeatmapModel``.
public struct ObserveHeatmapCell: Sendable, Hashable, Identifiable {
    public let id: String
    public let rowIndex: Int
    public let columnIndex: Int
    public let rowLabel: String
    public let timestamp: Date
    public let value: Double
    public let formattedValue: String
    public let normalizedIntensity: Double
    public let intensityTier: ObserveHeatmapIntensityTier

    public init(
        rowIndex: Int,
        columnIndex: Int,
        rowLabel: String,
        timestamp: Date,
        value: Double,
        formattedValue: String,
        normalizedIntensity: Double
    ) {
        self.id = "\(rowIndex):\(columnIndex)"
        self.rowIndex = rowIndex
        self.columnIndex = columnIndex
        self.rowLabel = rowLabel
        self.timestamp = timestamp
        self.value = value
        self.formattedValue = formattedValue
        self.normalizedIntensity = min(max(normalizedIntensity, 0.0), 1.0)
        self.intensityTier = ObserveHeatmapIntensityTier.from(normalizedIntensity: self.normalizedIntensity)
    }

    /// Spoken VoiceOver description combining series name, formatted timestamp, value, and intensity tier.
    public func accessibilityLabel(
        in timeDomain: ClosedRange<Date>,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        let timeText = ObserveChartTimeAxis.formatTick(
            timestamp,
            in: timeDomain,
            timeZone: timeZone,
            locale: locale
        )
        return "\(rowLabel), \(timeText): \(formattedValue), \(intensityTier.accessibilityLabel)"
    }
}

/// Pure, bounded heatmap model with deterministic cell capping (`maxCells`, default `5_000`).
public struct ObserveHeatmapModel: Sendable, Hashable {
    public static let defaultMaxCells = 5_000

    public let rows: [String]
    public let columns: [Date]
    public let cells: [ObserveHeatmapCell]
    public let minValue: Double?
    public let maxValue: Double?
    public let formattedMinValue: String?
    public let formattedMaxValue: String?
    public let unit: ObserveChartUnit
    public let timeDomain: ClosedRange<Date>
    public let totalFiniteCellCount: Int
    public let maxCellsLimit: Int
    public let wasTruncated: Bool
    public let truncationNotice: String?

    public var renderedCellCount: Int {
        cells.count
    }

    public init(
        rows: [String],
        columns: [Date],
        cells: [ObserveHeatmapCell],
        minValue: Double?,
        maxValue: Double?,
        formattedMinValue: String?,
        formattedMaxValue: String?,
        unit: ObserveChartUnit,
        timeDomain: ClosedRange<Date>,
        totalFiniteCellCount: Int,
        maxCellsLimit: Int = ObserveHeatmapModel.defaultMaxCells,
        wasTruncated: Bool,
        truncationNotice: String?
    ) {
        self.rows = rows
        self.columns = columns
        self.cells = cells
        self.minValue = minValue
        self.maxValue = maxValue
        self.formattedMinValue = formattedMinValue
        self.formattedMaxValue = formattedMaxValue
        self.unit = unit
        self.timeDomain = timeDomain
        self.totalFiniteCellCount = totalFiniteCellCount
        self.maxCellsLimit = maxCellsLimit
        self.wasTruncated = wasTruncated
        self.truncationNotice = truncationNotice
    }
}

/// Immutable accessibility model backing ``ObserveHeatmapChart`` for VoiceOver and Audio Graphs.
public struct ObserveHeatmapAccessibilityModel: Sendable {
    public let title: String
    public let heatmap: ObserveHeatmapModel
    public let timeZone: TimeZone
    public let locale: Locale

    public init(
        title: String,
        heatmap: ObserveHeatmapModel,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.heatmap = heatmap
        self.timeZone = timeZone
        self.locale = locale
    }

    /// Spoken VoiceOver summary reporting row/column dimensions, min/max range, and truncation status.
    public func makeSummary() -> String {
        guard !heatmap.cells.isEmpty else {
            return "\(title), no heatmap data available."
        }
        let bucketWord = heatmap.columns.count == 1 ? "time bucket" : "time buckets"
        var parts = [
            "\(title), \(heatmap.rows.count) series across \(heatmap.columns.count) \(bucketWord)",
            "\(heatmap.renderedCellCount) cells",
        ]
        if let minText = heatmap.formattedMinValue, let maxText = heatmap.formattedMaxValue {
            parts.append("range \(minText) to \(maxText)")
        }
        if heatmap.wasTruncated, let notice = heatmap.truncationNotice {
            parts.append(notice)
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` over time buckets, series rows, and finite cell values.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let origin = heatmap.timeDomain.lowerBound
        let duration = max(heatmap.timeDomain.upperBound.timeIntervalSince(origin), 1.0)
        let capturedRange = heatmap.timeDomain
        let capturedTimeZone = timeZone
        let capturedLocale = locale
        let capturedUnit = heatmap.unit

        let xAxis = AXNumericDataAxisDescriptor(title: "Time", range: 0...duration, gridlinePositions: []) { offset in
            ObserveChartTimeAxis.formatTick(
                origin.addingTimeInterval(offset),
                in: capturedRange,
                timeZone: capturedTimeZone,
                locale: capturedLocale
            )
        }
        let minVal = heatmap.minValue ?? 0
        let maxVal = max(heatmap.maxValue ?? 1, minVal + 1e-6)
        let yAxisTitle = heatmap.unit.unitLabel.isEmpty ? "Value" : "Value (\(heatmap.unit.unitLabel))"
        let yAxis = AXNumericDataAxisDescriptor(title: yAxisTitle, range: minVal...maxVal, gridlinePositions: []) {
            ObserveChartValueFormatter.formatValue($0, unit: capturedUnit, locale: capturedLocale)
        }
        let seriesAxis = AXCategoricalDataAxisDescriptor(title: "Series", categoryOrder: heatmap.rows)
        let dataPoints = heatmap.cells.map { cell in
            AXDataPoint(
                x: cell.timestamp.timeIntervalSince(origin),
                y: cell.value,
                additionalValues: [.category(cell.rowLabel)],
                label: cell.accessibilityLabel(in: capturedRange, timeZone: capturedTimeZone, locale: capturedLocale)
            )
        }
        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [seriesAxis],
            series: [AXDataSeriesDescriptor(name: title, isContinuous: false, dataPoints: dataPoints)]
        )
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveHeatmapChart``.
public struct ObserveHeatmapAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveHeatmapAccessibilityModel

    public init(model: ObserveHeatmapAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
