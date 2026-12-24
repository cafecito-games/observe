// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Immutable accessibility model backing ``ObserveCategoricalBarChart`` for VoiceOver and Audio Graphs.
public struct ObserveCategoricalBarAccessibilityModel: Sendable {
    public let title: String
    public let orientation: ObserveBarOrientation
    public let mode: ObserveBarLayoutMode
    public let categories: [ObserveBarCategory]
    public let series: [ObserveBarSeriesEntry]
    public let unit: ObserveChartUnit
    public let categoryAxisTitle: String
    public let locale: Locale

    public init(
        title: String,
        orientation: ObserveBarOrientation,
        mode: ObserveBarLayoutMode,
        categories: [ObserveBarCategory],
        series: [ObserveBarSeriesEntry],
        unit: ObserveChartUnit = .count,
        categoryAxisTitle: String = "Category",
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.orientation = orientation
        self.mode = mode
        self.categories = categories
        self.series = series
        self.unit = unit
        self.categoryAxisTitle = categoryAxisTitle
        self.locale = locale
    }

    /// Spoken VoiceOver summary for a single category, preserving exact raw values, totals,
    /// percentage shares, and explicit zero-total/no-percentage wording.
    public func categorySummary(for category: ObserveBarCategory) -> String {
        switch mode {
        case .ranked:
            guard let only = category.segments.first else {
                return "\(category.label): no data"
            }
            var summary = "\(category.label) at \(only.formattedValue)"
            if only.severity != .neutral {
                summary += " (\(only.severity.accessibilityLabel.lowercased()))"
            }
            return summary

        case .grouped:
            let parts = category.segments.map { "\($0.seriesLabel) \($0.formattedValue)" }
            if parts.isEmpty {
                return "\(category.label): no data"
            }
            return "\(category.label): \(parts.joined(separator: ", "))"

        case .stacked:
            let parts = category.segments.map { "\($0.seriesLabel) \($0.formattedValue)" }
            if parts.isEmpty {
                return "\(category.label) total \(category.formattedTotal)"
            }
            return "\(category.label) total \(category.formattedTotal): \(parts.joined(separator: ", "))"

        case .stackedPercent:
            guard category.hasPercentages else {
                return "\(category.label) total 0 (no percentages)"
            }
            let parts = category.segments.map { segment -> String in
                let share = segment.formattedSharePercent ?? "0%"
                return "\(segment.seriesLabel) \(share) (\(segment.formattedValue))"
            }
            return "\(category.label) total \(category.formattedTotal): \(parts.joined(separator: ", "))"
        }
    }

    /// Spoken VoiceOver summary describing chart mode, orientation, dimensions, and top/zero categories.
    public func makeSummary() -> String {
        guard let topCategory = categories.first else {
            return "\(title), no bars available."
        }
        let categoryWord = categories.count == 1 ? "category" : "categories"
        var headerParts = [
            title,
            "\(orientation.rawValue) \(modeDisplayName) bar chart",
            "\(categories.count) \(categoryWord)",
        ]
        if mode.isMultiSeries {
            let seriesWord = series.count == 1 ? "series" : "series"
            headerParts.append("\(series.count) \(seriesWord)")
        }

        var detail = "top \(categorySummary(for: topCategory))"
        if mode == .stackedPercent {
            let otherZeroCategories = categories.dropFirst().filter { !$0.hasPercentages }
            if !otherZeroCategories.isEmpty {
                let zeroDescriptions = otherZeroCategories.map { categorySummary(for: $0) }
                detail += "; " + zeroDescriptions.joined(separator: "; ")
            }
        }
        return headerParts.joined(separator: ", ") + ", " + detail + "."
    }

    /// Generates an `AXChartDescriptor` with categorical axis order, numeric/percent axis,
    /// and per-series descriptors in stable legend order.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedUnit = unit
        let capturedLocale = locale
        let xAxis = AXCategoricalDataAxisDescriptor(
            title: categoryAxisTitle,
            categoryOrder: categories.map(\.label)
        )
        let yAxis: AXNumericDataAxisDescriptor
        if mode == .stackedPercent {
            yAxis = AXNumericDataAxisDescriptor(
                title: "Share (%)",
                range: 0...100,
                gridlinePositions: [0, 25, 50, 75, 100]
            ) { value in
                ObserveCategoricalBarGeometry.formatPercent(value, locale: capturedLocale)
            }
        } else {
            let yAxisTitle = unit.unitLabel.isEmpty ? "Value" : "Value (\(unit.unitLabel))"
            yAxis = AXNumericDataAxisDescriptor(
                title: yAxisTitle,
                range: ObserveCategoricalBarGeometry.valueDomain(categories: categories, mode: mode),
                gridlinePositions: []
            ) { value in
                ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
            }
        }

        let descriptors = makeSeriesDescriptors()
        return AXChartDescriptor(
            title: title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: descriptors
        )
    }

    private func makeSeriesDescriptors() -> [AXDataSeriesDescriptor] {
        guard mode.isMultiSeries else {
            let points = categories.compactMap { category -> AXDataPoint? in
                guard let segment = category.segments.first else {
                    return nil
                }
                return AXDataPoint(
                    x: category.label,
                    y: segment.value.isFinite ? segment.value : 0,
                    label: categorySummary(for: category)
                )
            }
            return [AXDataSeriesDescriptor(name: title, isContinuous: false, dataPoints: points)]
        }

        return series.map { seriesEntry in
            let points = categories.compactMap { category in
                makeMultiSeriesDataPoint(category: category, seriesEntry: seriesEntry)
            }
            return AXDataSeriesDescriptor(
                name: seriesEntry.label,
                isContinuous: false,
                dataPoints: points
            )
        }
    }

    private func makeMultiSeriesDataPoint(
        category: ObserveBarCategory,
        seriesEntry: ObserveBarSeriesEntry
    ) -> AXDataPoint? {
        guard let segment = category.segments.first(where: { $0.seriesID == seriesEntry.id }) else {
            return nil
        }
        let numericValue: Double
        let pointLabel: String
        switch mode {
        case .stackedPercent:
            guard let share = segment.sharePercent else {
                return nil
            }
            numericValue = share
            let shareText =
                segment.formattedSharePercent
                ?? ObserveCategoricalBarGeometry.formatPercent(share, locale: locale)
            pointLabel =
                "\(category.label), \(seriesEntry.label): \(shareText) "
                + "(\(segment.formattedValue) of \(category.formattedTotal))"
        case .stacked:
            numericValue = segment.value
            pointLabel =
                "\(category.label), \(seriesEntry.label): \(segment.formattedValue) "
                + "(total \(category.formattedTotal))"
        case .grouped, .ranked:
            numericValue = segment.value
            pointLabel = "\(category.label), \(seriesEntry.label): \(segment.formattedValue)"
        }
        return AXDataPoint(
            x: category.label,
            y: numericValue.isFinite ? numericValue : 0,
            label: pointLabel
        )
    }

    private var modeDisplayName: String {
        switch mode {
        case .ranked:
            return "ranked"
        case .grouped:
            return "grouped"
        case .stacked:
            return "stacked"
        case .stackedPercent:
            return "100% stacked"
        }
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveCategoricalBarChart``.
public struct ObserveCategoricalBarAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveCategoricalBarAccessibilityModel

    public init(model: ObserveCategoricalBarAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
