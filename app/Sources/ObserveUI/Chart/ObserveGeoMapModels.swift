// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveKit
import SwiftUI

/// Visual fill mode for a mapped region on an ``ObserveGeoMapChart``.
public enum ObserveGeoMapFillStyle: Sendable, Hashable {
    /// Perceptually ordered 5-tier sequential intensity ramp (matching heatmap luminance ordering).
    case sequential(ObserveHeatmapIntensityTier)
    /// Explicit threshold severity band driven by widget `colour_by`.
    case severity(ObserveSeverity)

    /// Fill color rendered inside the region's polygons and swatch.
    public var fillColor: Color {
        switch self {
        case .sequential(let tier):
            return tier.color
        case .severity(let severity):
            return severity.color
        }
    }

    /// Non-color indicator glyph accompanying color cues for accessibility.
    public var indicatorGlyph: String {
        switch self {
        case .sequential(let tier):
            return tier.indicatorGlyph
        case .severity(let severity):
            switch severity {
            case .critical:
                return "◆"
            case .warning:
                return "▲"
            case .healthy:
                return "●"
            case .neutral:
                return "▪"
            }
        }
    }

    /// Non-color VoiceOver label describing intensity or severity tier.
    public var accessibilityTierLabel: String {
        switch self {
        case .sequential(let tier):
            return tier.accessibilityLabel
        case .severity(let severity):
            return "\(severity.accessibilityLabel.lowercased()) severity"
        }
    }
}

/// Explicit reason why a grouped telemetry label could not be joined to the map scope's boundaries.
public enum ObserveGeoMapUnmappedReason: String, Sendable, Hashable, CaseIterable {
    case outsideScope = "outside_scope"
    case invalidFormat = "invalid_format"
    case unknownCode = "unknown_code"
    case blankLabel = "blank_label"

    /// Human-readable short reason displayed in the expandable unmapped breakdown.
    public var displayLabel: String {
        switch self {
        case .outsideScope:
            return "Outside map scope"
        case .invalidFormat:
            return "Not an ISO region code"
        case .unknownCode:
            return "Unknown region code"
        case .blankLabel:
            return "Empty region label"
        }
    }
}

/// One telemetry series whose label did not join to any boundary in the active map scope.
public struct ObserveGeoMapUnmappedEntry: Sendable, Hashable, Identifiable {
    public let id: String
    public let rawLabel: String
    public let normalizedCode: String
    public let value: Double
    public let formattedValue: String
    public let reason: ObserveGeoMapUnmappedReason

    public var displayLabel: String {
        rawLabel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "(blank)" : rawLabel
    }

    public init(
        id: String,
        rawLabel: String,
        normalizedCode: String,
        value: Double,
        formattedValue: String,
        reason: ObserveGeoMapUnmappedReason
    ) {
        self.id = id
        self.rawLabel = rawLabel
        self.normalizedCode = normalizedCode
        self.value = value
        self.formattedValue = formattedValue
        self.reason = reason
    }
}

/// One telemetry series joined cleanly onto a region in the active ``ObserveGeoMapScopeCatalog``.
public struct ObserveGeoMapMappedRegion: Sendable, Hashable, Identifiable {
    public var id: String { code }
    public let code: String
    public let name: String
    public let rawLabelValue: String
    public let value: Double
    public let formattedValue: String
    public let rank: Int
    public let totalMappedCount: Int
    public let fillStyle: ObserveGeoMapFillStyle

    public init(
        code: String,
        name: String,
        rawLabelValue: String,
        value: Double,
        formattedValue: String,
        rank: Int,
        totalMappedCount: Int,
        fillStyle: ObserveGeoMapFillStyle
    ) {
        self.code = code
        self.name = name
        self.rawLabelValue = rawLabelValue
        self.value = value
        self.formattedValue = formattedValue
        self.rank = rank
        self.totalMappedCount = totalMappedCount
        self.fillStyle = fillStyle
    }

    /// Spoken VoiceOver description covering name, code, value, rank, and non-color tier.
    public var accessibilityLabel: String {
        "\(name) (\(code)), \(formattedValue), rank \(rank) of \(totalMappedCount), \(fillStyle.accessibilityTierLabel)"
    }
}

/// One swatch entry in a severity legend for a `colour_by`-configured `geo_map`.
public struct ObserveGeoMapLegendBand: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let severity: ObserveSeverity
    public let indicatorGlyph: String

    public init(
        id: String,
        label: String,
        severity: ObserveSeverity,
        indicatorGlyph: String
    ) {
        self.id = id
        self.label = label
        self.severity = severity
        self.indicatorGlyph = indicatorGlyph
    }
}

/// Unit legend descriptor for ``ObserveGeoMapChart`` covering sequential ramps or severity thresholds
/// plus an explicit "No data" swatch distinct from mapped zero values.
public struct ObserveGeoMapLegend: Sendable, Hashable {
    public enum Mode: Sendable, Hashable {
        case sequential(minLabel: String, maxLabel: String)
        case severity(bands: [ObserveGeoMapLegendBand])
    }

    public let mode: Mode
    public let noDataLabel: String
    public let accessibilitySummary: String

    public init(
        mode: Mode,
        noDataLabel: String = "No data",
        accessibilitySummary: String
    ) {
        self.mode = mode
        self.noDataLabel = noDataLabel
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Complete render model consumed by ``ObserveGeoMapChart``.
public struct ObserveGeoMapModel: Sendable, Hashable {
    public let title: String
    public let scope: DashboardGeoMapScope
    public let scopeCatalog: ObserveGeoMapScopeCatalog
    public let regionDimension: String
    public let mappedRegions: [ObserveGeoMapMappedRegion]
    public let mappedRegionsByCode: [String: ObserveGeoMapMappedRegion]
    public let visibleRankedRegions: [ObserveGeoMapMappedRegion]
    public let unmappedEntries: [ObserveGeoMapUnmappedEntry]
    public let legend: ObserveGeoMapLegend
    public let unit: ObserveChartUnit
    public let canDrillDown: Bool

    public var totalMappedCount: Int {
        mappedRegions.count
    }

    public var unmappedCount: Int {
        unmappedEntries.count
    }

    public var mappedRegionCodes: [String] {
        mappedRegions.map(\.code)
    }

    public var showingPartialRankedList: Bool {
        visibleRankedRegions.count < totalMappedCount
    }

    public var rankedListFooterText: String? {
        guard showingPartialRankedList else {
            return nil
        }
        return "Showing top \(visibleRankedRegions.count) of \(totalMappedCount) regions"
    }

    public init(
        title: String,
        scope: DashboardGeoMapScope,
        scopeCatalog: ObserveGeoMapScopeCatalog,
        regionDimension: String,
        mappedRegions: [ObserveGeoMapMappedRegion],
        visibleRankedRegions: [ObserveGeoMapMappedRegion],
        unmappedEntries: [ObserveGeoMapUnmappedEntry],
        legend: ObserveGeoMapLegend,
        unit: ObserveChartUnit,
        canDrillDown: Bool
    ) {
        self.title = title
        self.scope = scope
        self.scopeCatalog = scopeCatalog
        self.regionDimension = regionDimension
        self.mappedRegions = mappedRegions
        self.mappedRegionsByCode = Dictionary(uniqueKeysWithValues: mappedRegions.map { ($0.code, $0) })
        self.visibleRankedRegions = visibleRankedRegions
        self.unmappedEntries = unmappedEntries
        self.legend = legend
        self.unit = unit
        self.canDrillDown = canDrillDown
    }
}

/// Accessibility descriptor and VoiceOver text generator for ``ObserveGeoMapChart``.
public struct ObserveGeoMapAccessibilityModel: Sendable, Hashable {
    public let model: ObserveGeoMapModel

    public init(model: ObserveGeoMapModel) {
        self.model = model
    }

    public var scopeDisplayName: String {
        switch model.scope {
        case .world:
            return "World"
        case .usStates:
            return "United States"
        case .europe:
            return "Europe"
        }
    }

    /// Spoken region label explicitly distinguishing mapped values (including 0) from missing/no-data regions.
    public func regionLabel(for region: ObserveGeoMapBoundaryRegion) -> String {
        if let mapped = model.mappedRegionsByCode[region.code] {
            return mapped.accessibilityLabel
        }
        return "\(region.name) (\(region.code)), no data"
    }

    /// Concise VoiceOver summary covering scope, mapped region count, top region, and unmapped count.
    public func makeSummary() -> String {
        var parts: [String] = []
        let regionWord = model.totalMappedCount == 1 ? "region" : "regions"
        parts.append("\(scopeDisplayName) map with \(model.totalMappedCount) mapped \(regionWord)")
        if let leader = model.mappedRegions.first {
            parts.append("highest \(leader.name) (\(leader.code)) at \(leader.formattedValue)")
        }
        if model.unmappedCount > 0 {
            let unmappedWord = model.unmappedCount == 1 ? "unmapped series" : "unmapped series"
            parts.append("\(model.unmappedCount) \(unmappedWord)")
        }
        parts.append(model.legend.accessibilitySummary)
        return parts.joined(separator: ", ") + "."
    }

    /// Builds an Apple Accessibility `AXChartDescriptor` exposing ranked regions to VoiceOver & Audio Graphs.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let regions = model.mappedRegions
        let xAxis = AXCategoricalDataAxisDescriptor(
            title: "Region",
            categoryOrder: regions.map { "\($0.name) (\($0.code))" }
        )

        let values = regions.map(\.value)
        let minValue = values.min() ?? 0
        let maxValue = values.max() ?? 1
        let upperBound = maxValue > minValue ? maxValue : minValue + 1
        let unit = model.unit
        let yAxis = AXNumericDataAxisDescriptor(
            title: "Value",
            range: minValue...upperBound,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: unit)
        }

        let points = regions.map { region in
            AXDataPoint(
                x: "\(region.name) (\(region.code))",
                y: region.value,
                additionalValues: [
                    .category("Rank #\(region.rank) of \(region.totalMappedCount)"),
                    .category(region.fillStyle.accessibilityTierLabel),
                ],
                label: region.accessibilityLabel
            )
        }

        let series = AXDataSeriesDescriptor(
            name: model.title,
            isContinuous: false,
            dataPoints: points
        )

        return AXChartDescriptor(
            title: model.title,
            summary: makeSummary(),
            xAxis: xAxis,
            yAxis: yAxis,
            additionalAxes: [],
            series: [series]
        )
    }
}

/// Bridges ``ObserveGeoMapAccessibilityModel`` onto SwiftUI's `AXChartDescriptorRepresentable`.
public struct ObserveGeoMapAXBridge: AXChartDescriptorRepresentable {
    public let model: ObserveGeoMapAccessibilityModel

    public init(model: ObserveGeoMapAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
