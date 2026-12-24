// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Charts
import CoreGraphics
import Foundation
import ObserveKit

/// Distinct non-color point marker shapes so scatter groups remain distinguishable without color.
public enum ObserveScatterSymbol: String, Sendable, CaseIterable, Hashable {
    case circle
    case square
    case triangle
    case diamond
    case cross
    case plus

    /// Swift Charts built-in symbol shape matching this scatter marker.
    public var chartSymbolShape: BasicChartSymbolShape {
        switch self {
        case .circle:
            return .circle
        case .square:
            return .square
        case .triangle:
            return .triangle
        case .diamond:
            return .diamond
        case .cross:
            return .cross
        case .plus:
            return .plus
        }
    }

    /// SF Symbol icon matching this marker shape for legends and inspection badges.
    public var systemImageName: String {
        switch self {
        case .circle:
            return "circle.fill"
        case .square:
            return "square.fill"
        case .triangle:
            return "triangle.fill"
        case .diamond:
            return "diamond.fill"
        case .cross:
            return "xmark"
        case .plus:
            return "plus"
        }
    }

    /// Spoken marker shape description for VoiceOver users.
    public var accessibilityDescription: String {
        rawValue
    }

    /// Deterministic symbol assignment cycling through all available shapes.
    public static func symbol(at index: Int) -> ObserveScatterSymbol {
        let symbols = Self.allCases
        let safeIndex = ((index % symbols.count) + symbols.count) % symbols.count
        return symbols[safeIndex]
    }
}

/// One paired `(x, y)` metric sample for an exact `(bucket timestamp, full group key)` tuple.
public struct ObserveScatterPoint: Sendable, Hashable, Identifiable {
    public let id: String
    public let groupID: String
    public let groupLabel: String
    public let dimensions: [String: String]
    public let timestamp: Date
    public let xValue: Double
    public let yValue: Double

    public init(
        id: String,
        groupID: String,
        groupLabel: String,
        dimensions: [String: String] = [:],
        timestamp: Date,
        xValue: Double,
        yValue: Double
    ) {
        self.id = id
        self.groupID = groupID
        self.groupLabel = groupLabel
        self.dimensions = dimensions
        self.timestamp = timestamp
        self.xValue = xValue
        self.yValue = yValue
    }
}

/// Distinct group/series metadata rendered with a deterministic color and point symbol.
public struct ObserveScatterGroup: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let colorIndex: Int
    public let symbol: ObserveScatterSymbol
    public let pointCount: Int

    public init(
        id: String,
        label: String,
        colorIndex: Int,
        symbol: ObserveScatterSymbol,
        pointCount: Int
    ) {
        self.id = id
        self.label = label
        self.colorIndex = colorIndex
        self.symbol = symbol
        self.pointCount = pointCount
    }
}

/// Formatted readout for an inspected scatter point, including full untruncated dimensions.
public struct ObserveScatterSelectionDetail: Sendable, Hashable {
    public let point: ObserveScatterPoint
    public let groupLabel: String
    public let dimensionEntries: [String]
    public let formattedTimestamp: String
    public let formattedXValue: String
    public let formattedYValue: String
    public let summaryText: String

    public init(
        point: ObserveScatterPoint,
        groupLabel: String,
        dimensionEntries: [String],
        formattedTimestamp: String,
        formattedXValue: String,
        formattedYValue: String,
        summaryText: String
    ) {
        self.point = point
        self.groupLabel = groupLabel
        self.dimensionEntries = dimensionEntries
        self.formattedTimestamp = formattedTimestamp
        self.formattedXValue = formattedXValue
        self.formattedYValue = formattedYValue
        self.summaryText = summaryText
    }
}

/// Immutable, deterministic presentation model consumed by ``ObserveScatterChart``.
public struct ObserveScatterModel: Sendable, Hashable {
    /// Default deterministic cap on plotted paired points.
    public static let defaultMaxPoints = 500
    /// Upper bound accepted for `max_points`.
    public static let maxAllowedPoints = 5_000

    public let points: [ObserveScatterPoint]
    public let groups: [ObserveScatterGroup]
    public let xAxisTitle: String
    public let yAxisTitle: String
    public let xUnit: ObserveChartUnit
    public let yUnit: ObserveChartUnit
    public let totalMatchedPairCount: Int
    public let cappedPairCount: Int
    public let unpairedXCount: Int
    public let unpairedYCount: Int
    public let droppedPairsNotice: String?
    public let effectiveMaxPoints: Int

    public init(
        points: [ObserveScatterPoint],
        groups: [ObserveScatterGroup],
        xAxisTitle: String,
        yAxisTitle: String,
        xUnit: ObserveChartUnit,
        yUnit: ObserveChartUnit,
        totalMatchedPairCount: Int? = nil,
        cappedPairCount: Int = 0,
        unpairedXCount: Int = 0,
        unpairedYCount: Int = 0,
        droppedPairsNotice: String? = nil,
        effectiveMaxPoints: Int = ObserveScatterModel.defaultMaxPoints
    ) {
        self.points = points
        self.groups = groups
        self.xAxisTitle = xAxisTitle
        self.yAxisTitle = yAxisTitle
        self.xUnit = xUnit
        self.yUnit = yUnit
        self.totalMatchedPairCount = totalMatchedPairCount ?? (points.count + cappedPairCount)
        self.cappedPairCount = max(0, cappedPairCount)
        self.unpairedXCount = max(0, unpairedXCount)
        self.unpairedYCount = max(0, unpairedYCount)
        self.droppedPairsNotice = droppedPairsNotice
        self.effectiveMaxPoints = effectiveMaxPoints
    }

    /// Formats a full X-axis value with its configured unit.
    public func formatXValue(
        _ value: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: xUnit, locale: locale)
    }

    /// Formats a full Y-axis value with its configured unit.
    public func formatYValue(
        _ value: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        ObserveChartValueFormatter.formatValue(value, unit: yUnit, locale: locale)
    }

    /// Formats a compact X-axis tick label.
    public func formatXAxisTick(
        _ value: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        ObserveChartValueFormatter.formatAxisTick(value, unit: xUnit, locale: locale)
    }

    /// Formats a compact Y-axis tick label.
    public func formatYAxisTick(
        _ value: Double,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> String {
        ObserveChartValueFormatter.formatAxisTick(value, unit: yUnit, locale: locale)
    }

    /// Formats the complete inspection readout for `point` without truncating dimensions.
    public func selectionDetail(
        for point: ObserveScatterPoint,
        locale: Locale = Locale(identifier: "en_US_POSIX"),
        timeZone: TimeZone = TimeZone(secondsFromGMT: 0) ?? .current
    ) -> ObserveScatterSelectionDetail {
        let formattedX = formatXValue(point.xValue, locale: locale)
        let formattedY = formatYValue(point.yValue, locale: locale)
        let formattedTimestamp = Self.formatPointTimestamp(point.timestamp, locale: locale, timeZone: timeZone)
        let dimensionEntries = point.dimensions.keys.sorted().map { key in
            "\(key)=\(point.dimensions[key] ?? "")"
        }
        let groupSummary = dimensionEntries.isEmpty ? point.groupLabel : dimensionEntries.joined(separator: ", ")
        let summaryText =
            "\(groupSummary) at \(formattedTimestamp): "
            + "\(xAxisTitle) \(formattedX), \(yAxisTitle) \(formattedY)"
        return ObserveScatterSelectionDetail(
            point: point,
            groupLabel: point.groupLabel,
            dimensionEntries: dimensionEntries,
            formattedTimestamp: formattedTimestamp,
            formattedXValue: formattedX,
            formattedYValue: formattedY,
            summaryText: summaryText
        )
    }

    private static func formatPointTimestamp(
        _ date: Date,
        locale: Locale,
        timeZone: TimeZone
    ) -> String {
        let formatter = DateFormatter()
        formatter.locale = locale
        formatter.timeZone = timeZone
        formatter.dateFormat = "MMM d, HH:mm:ss"
        return formatter.string(from: date)
    }
}

/// Adaptive layout metrics for ``ObserveScatterChart`` across compact and regular widths.
public struct ObserveScatterLayoutMetrics: Sendable, Hashable {
    public let chartHeight: CGFloat
    public let xTickCount: Int
    public let yTickCount: Int
    public let pointSymbolSize: CGFloat
    public let useScrollableLegend: Bool

    public init(
        chartHeight: CGFloat,
        xTickCount: Int,
        yTickCount: Int,
        pointSymbolSize: CGFloat,
        useScrollableLegend: Bool
    ) {
        self.chartHeight = chartHeight
        self.xTickCount = xTickCount
        self.yTickCount = yTickCount
        self.pointSymbolSize = pointSymbolSize
        self.useScrollableLegend = useScrollableLegend
    }

    public static func resolve(
        rowHeight: DashboardRowHeight,
        isCompactWidth: Bool,
        isAccessibilitySize: Bool
    ) -> ObserveScatterLayoutMetrics {
        let baseHeight: CGFloat
        switch rowHeight {
        case .compact:
            baseHeight = isCompactWidth ? 156 : 172
        case .medium:
            baseHeight = isCompactWidth ? 196 : 224
        case .tall:
            baseHeight = isCompactWidth ? 248 : 292
        }
        let adjustedHeight = isAccessibilitySize ? baseHeight + 36 : baseHeight
        let xTicks = (isCompactWidth || isAccessibilitySize) ? 3 : 5
        let yTicks = (rowHeight == .compact || isAccessibilitySize) ? 3 : 4
        let symbolSize: CGFloat = isCompactWidth ? 36 : 48
        return ObserveScatterLayoutMetrics(
            chartHeight: adjustedHeight,
            xTickCount: xTicks,
            yTickCount: yTicks,
            pointSymbolSize: symbolSize,
            useScrollableLegend: isCompactWidth
        )
    }
}

/// Pure geometric calculations for scatter domains, axis ticks, and nearest-point hit testing.
public enum ObserveScatterGeometry: Sendable {
    /// Computes a clean padded quantitative domain covering all finite values.
    public static func axisDomain(values: [Double]) -> ClosedRange<Double> {
        let finiteValues = values.filter(\.isFinite)
        guard let minimum = finiteValues.min(), let maximum = finiteValues.max() else {
            return 0...1
        }
        let span = maximum - minimum
        if span <= 1e-9 {
            let padding = max(abs(maximum) * 0.15, 1.0)
            return (minimum - padding)...(maximum + padding)
        }
        let padding = span * 0.10
        return (minimum - padding)...(maximum + padding)
    }

    public static func xDomain(for model: ObserveScatterModel) -> ClosedRange<Double> {
        axisDomain(values: model.points.map(\.xValue))
    }

    public static func yDomain(for model: ObserveScatterModel) -> ClosedRange<Double> {
        axisDomain(values: model.points.map(\.yValue))
    }

    /// Generates evenly spaced quantitative ticks across `domain`.
    public static func axisTicks(domain: ClosedRange<Double>, maxTicks: Int) -> [Double] {
        let clampedCount = max(2, maxTicks)
        let lower = domain.lowerBound
        let upper = domain.upperBound
        guard lower.isFinite, upper.isFinite, upper > lower else {
            return [lower]
        }
        let step = (upper - lower) / Double(clampedCount - 1)
        return (0..<clampedCount).map { index in
            index == clampedCount - 1 ? upper : lower + (Double(index) * step)
        }
    }

    /// Selects the closest plotted point within `maxDistance` points of `targetLocation`,
    /// breaking exact distance ties deterministically by `point.id`.
    public static func nearestPoint(
        in points: [ObserveScatterPoint],
        targetLocation: CGPoint,
        pointLocations: [String: CGPoint],
        maxDistance: CGFloat = 36
    ) -> ObserveScatterPoint? {
        guard targetLocation.x.isFinite, targetLocation.y.isFinite else {
            return nil
        }
        let maxDistanceSquared = maxDistance * maxDistance
        var bestPoint: ObserveScatterPoint?
        var bestDistanceSquared = CGFloat.greatestFiniteMagnitude

        for point in points {
            guard let location = pointLocations[point.id],
                location.x.isFinite,
                location.y.isFinite
            else {
                continue
            }
            let deltaX = location.x - targetLocation.x
            let deltaY = location.y - targetLocation.y
            let distanceSquared = (deltaX * deltaX) + (deltaY * deltaY)
            guard distanceSquared <= maxDistanceSquared else {
                continue
            }
            let isBetterTie = distanceSquared == bestDistanceSquared && point.id < (bestPoint?.id ?? "")
            if distanceSquared < bestDistanceSquared || isBetterTie {
                bestDistanceSquared = distanceSquared
                bestPoint = point
            }
        }
        return bestPoint
    }
}
