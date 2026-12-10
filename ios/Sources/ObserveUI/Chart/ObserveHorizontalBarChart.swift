// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Single ranked horizontal bar row rendered by ``ObserveHorizontalBarChart``.
public struct ObserveHorizontalBarItem: Sendable, Hashable, Identifiable {
    public let id: String
    public let rank: Int
    public let label: String
    public let value: Double
    public let formattedValue: String
    public let severity: ObserveSeverity

    public init(
        id: String,
        rank: Int,
        label: String,
        value: Double,
        formattedValue: String,
        severity: ObserveSeverity = .neutral
    ) {
        self.id = id
        self.rank = rank
        self.label = label
        self.value = value
        self.formattedValue = formattedValue
        self.severity = severity
    }

    /// Spoken VoiceOver description including rank, label, value, and non-neutral severity.
    public var accessibilitySummary: String {
        var parts = ["Rank \(rank), \(label): \(formattedValue)"]
        if severity != .neutral {
            parts.append(severity.accessibilityLabel.lowercased())
        }
        return parts.joined(separator: ", ")
    }
}

/// Pure geometric helper computing proportional horizontal bar fractions and value ranges.
public enum ObserveHorizontalBarGeometry: Sendable {
    /// Returns the bar fill fraction in `0...1` for `value` against the maximum finite magnitude in `items`.
    public static func fillFraction(for value: Double, maxMagnitude: Double) -> Double {
        guard value.isFinite, maxMagnitude.isFinite, maxMagnitude > 0 else {
            return 0
        }
        return min(max(abs(value) / maxMagnitude, 0.0), 1.0)
    }

    /// Maximum finite absolute value across `items`, or `0` when empty.
    public static func maximumMagnitude(in items: [ObserveHorizontalBarItem]) -> Double {
        items.map(\.value).filter(\.isFinite).map(abs).max() ?? 0
    }

    /// Computes a clean numeric Y-axis range for Audio Graphs covering all finite bar values.
    public static func valueRange(in items: [ObserveHorizontalBarItem]) -> ClosedRange<Double> {
        let finiteValues = items.map(\.value).filter(\.isFinite)
        let minValue = min(0, finiteValues.min() ?? 0)
        let maxValue = max(finiteValues.max() ?? 1, minValue + 1)
        return minValue...maxValue
    }
}

/// Immutable accessibility model backing ``ObserveHorizontalBarChart`` for VoiceOver and Audio Graphs.
public struct ObserveHorizontalBarAccessibilityModel: Sendable {
    public let title: String
    public let items: [ObserveHorizontalBarItem]
    public let unit: ObserveChartUnit
    public let locale: Locale

    public init(
        title: String,
        items: [ObserveHorizontalBarItem],
        unit: ObserveChartUnit = .count,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.items = items
        self.unit = unit
        self.locale = locale
    }

    /// Spoken VoiceOver summary reporting item count and top-ranked bar.
    public func makeSummary() -> String {
        guard let top = items.first else {
            return "\(title), no bars available."
        }
        let itemWord = items.count == 1 ? "item" : "items"
        var summary = "\(title), \(items.count) \(itemWord), top \(top.label) at \(top.formattedValue)"
        if top.severity != .neutral {
            summary += " (\(top.severity.accessibilityLabel.lowercased()))"
        }
        return summary + "."
    }

    /// Generates an `AXChartDescriptor` with categorical category labels and formatted numeric values.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedUnit = unit
        let capturedLocale = locale
        let categories = items.map(\.label)

        let xAxis = AXCategoricalDataAxisDescriptor(
            title: "Series",
            categoryOrder: categories
        )
        let yAxisTitle = unit.unitLabel.isEmpty ? "Value" : "Value (\(unit.unitLabel))"
        let yAxis = AXNumericDataAxisDescriptor(
            title: yAxisTitle,
            range: ObserveHorizontalBarGeometry.valueRange(in: items),
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }

        let dataPoints = items.map { item in
            AXDataPoint(
                x: item.label,
                y: item.value.isFinite ? item.value : 0,
                label: item.accessibilitySummary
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

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveHorizontalBarChart``.
public struct ObserveHorizontalBarAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveHorizontalBarAccessibilityModel

    public init(model: ObserveHorizontalBarAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}

/// Horizontal ranked bar chart designed for long categorical labels, severity badges,
/// Dynamic Type wrapping, and non-color visual distinction.
@MainActor
public struct ObserveHorizontalBarChart: View {
    public let items: [ObserveHorizontalBarItem]
    public let unit: ObserveChartUnit
    public let accessibilityTitle: String

    public init(
        items: [ObserveHorizontalBarItem],
        unit: ObserveChartUnit = .count,
        accessibilityTitle: String = "Bar chart"
    ) {
        self.items = items
        self.unit = unit
        self.accessibilityTitle = accessibilityTitle
    }

    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveHorizontalBarAccessibilityModel {
        ObserveHorizontalBarAccessibilityModel(
            title: accessibilityTitle,
            items: items,
            unit: unit,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(locale: locale).makeChartDescriptor()
    }

    public var body: some View {
        let model = accessibilityModel()
        let maxMagnitude = ObserveHorizontalBarGeometry.maximumMagnitude(in: items)

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ForEach(items) { item in
                barRow(
                    item: item,
                    fraction: ObserveHorizontalBarGeometry.fillFraction(
                        for: item.value,
                        maxMagnitude: maxMagnitude
                    )
                )
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(model.makeSummary())
        .accessibilityChartDescriptor(ObserveHorizontalBarAXBridge(model: model))
    }

    private func barRow(item: ObserveHorizontalBarItem, fraction: Double) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    if let symbol = severitySymbol(for: item.severity) {
                        Image(systemName: symbol)
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(item.severity.color)
                            .accessibilityHidden(true)
                    }

                    Text(item.label)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: ObserveSpacing.sm)

                Text(item.formattedValue)
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(valueColor(for: item.severity))
                    .lineLimit(1)
            }

            GeometryReader { geometry in
                let width = max(geometry.size.width, 0)
                let barWidth = width * CGFloat(fraction)

                ZStack(alignment: .leading) {
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .fill(ObserveColors.surfaceTrack)

                    if barWidth > 0 {
                        RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                            .fill(barFillColor(for: item.severity))
                            .frame(width: max(barWidth, 3))
                    }
                }
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                        .stroke(barBorderColor(for: item.severity), lineWidth: borderWidth(for: item.severity))
                )
            }
            .frame(height: 8)
            .accessibilityHidden(true)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(item.accessibilitySummary)
    }

    private func severitySymbol(for severity: ObserveSeverity) -> String? {
        switch severity {
        case .critical:
            return "exclamationmark.octagon.fill"
        case .warning:
            return "exclamationmark.triangle.fill"
        case .healthy:
            return "checkmark.circle.fill"
        case .neutral:
            return nil
        }
    }

    private func barFillColor(for severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.accent : severity.color
    }

    private func valueColor(for severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy, .neutral:
            return ObserveColors.textPrimary
        }
    }

    private func barBorderColor(for severity: ObserveSeverity) -> Color {
        severity == .neutral ? ObserveColors.borderSubtle : severity.borderColor
    }

    private func borderWidth(for severity: ObserveSeverity) -> CGFloat {
        switch severity {
        case .critical, .warning:
            return 1.25
        case .healthy, .neutral:
            return 0.75
        }
    }
}
