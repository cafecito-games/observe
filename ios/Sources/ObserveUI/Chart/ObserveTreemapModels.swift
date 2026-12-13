// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import SwiftUI

/// Tile label display mode for ``ObserveTreemapChart``.
public enum ObserveTreemapLabelMode: String, Sendable, Hashable, CaseIterable {
    case both
    case value
    case percent
    case name
    case none
}

/// Categorical colouring mode for ``ObserveTreemapChart``.
public enum ObserveTreemapColourMode: String, Sendable, Hashable, CaseIterable {
    case parent
    case leaf
}

/// Resolved visual colour token for a laid-out treemap rectangle.
public struct ObserveTreemapColourToken: Sendable, Hashable {
    public let paletteIndex: Int
    public let shadeStep: Int
    public let isOther: Bool

    public init(paletteIndex: Int, shadeStep: Int = 0, isOther: Bool = false) {
        self.paletteIndex = paletteIndex
        self.shadeStep = max(shadeStep, 0)
        self.isOther = isOther
    }

    /// Resolves the SwiftUI fill colour for a leaf tile.
    public func resolvedLeafColor() -> Color {
        if isOther {
            return ObserveColors.chartNeutralBar
        }
        let base = ObserveColors.chartSeries(at: paletteIndex)
        let clampedStep = min(shadeStep, 5)
        let opacity = max(0.55, 0.92 - Double(clampedStep) * 0.07)
        return base.opacity(opacity)
    }

    /// Resolves the SwiftUI header tint for an internal parent container.
    public func resolvedParentTint() -> Color {
        if isOther {
            return ObserveColors.chartNeutralBar.opacity(0.28)
        }
        return ObserveColors.chartSeries(at: paletteIndex).opacity(0.18)
    }

    /// Resolves the SwiftUI border colour for a parent container.
    public func resolvedParentBorder() -> Color {
        if isOther {
            return ObserveColors.borderStrong
        }
        return ObserveColors.chartSeries(at: paletteIndex).opacity(0.55)
    }
}

/// Single parent or leaf node inside an ``ObserveTreemapChart`` hierarchy.
public struct ObserveTreemapNode: Sendable, Hashable, Identifiable {
    public let id: String
    public let name: String
    public let dimensionName: String
    public let path: [String]
    public let displayPath: String
    public let value: Double
    public let shareOfTotal: Double
    public let shareOfParent: Double
    public let formattedValue: String
    public let formattedShareOfTotal: String
    public let formattedShareOfParent: String
    public let depth: Int
    public let isOther: Bool
    public let groupedCount: Int
    public let paletteIndex: Int
    public let siblingIndex: Int
    public let children: [ObserveTreemapNode]

    public var isLeaf: Bool {
        children.isEmpty
    }

    public init(
        id: String,
        name: String,
        dimensionName: String = "",
        path: [String],
        value: Double,
        shareOfTotal: Double,
        shareOfParent: Double,
        formattedValue: String,
        formattedShareOfTotal: String,
        formattedShareOfParent: String,
        depth: Int = 0,
        isOther: Bool = false,
        groupedCount: Int = 1,
        paletteIndex: Int = 0,
        siblingIndex: Int = 0,
        children: [ObserveTreemapNode] = []
    ) {
        self.id = id
        self.name = name
        self.dimensionName = dimensionName
        self.path = path
        self.displayPath = path.joined(separator: " / ")
        self.value = value
        self.shareOfTotal = shareOfTotal
        self.shareOfParent = shareOfParent
        self.formattedValue = formattedValue
        self.formattedShareOfTotal = formattedShareOfTotal
        self.formattedShareOfParent = formattedShareOfParent
        self.depth = depth
        self.isOther = isOther
        self.groupedCount = max(groupedCount, 1)
        self.paletteIndex = paletteIndex
        self.siblingIndex = siblingIndex
        self.children = children
    }

    /// Concise leaf tile lines for `mode` before spatial elision.
    public func leafLabelLines(for mode: ObserveTreemapLabelMode) -> [String] {
        switch mode {
        case .both:
            return [name, "\(formattedValue) · \(formattedShareOfTotal)"]
        case .value:
            return [name, formattedValue]
        case .percent:
            return [name, formattedShareOfTotal]
        case .name:
            return [name]
        case .none:
            return []
        }
    }

    /// Spoken VoiceOver description for either a parent rollup or a leaf tile.
    public var accessibilitySummary: String {
        if !isLeaf {
            let childWord = children.count == 1 ? "child" : "children"
            return "\(displayPath), total \(formattedValue), "
                + "\(formattedShareOfTotal) of total, \(children.count) \(childWord)"
        }
        let label = isOther && groupedCount > 1 ? "\(displayPath) (\(groupedCount) items)" : displayPath
        if depth > 0 {
            return "\(label): \(formattedValue), \(formattedShareOfParent) of parent, "
                + "\(formattedShareOfTotal) of total"
        }
        return "\(label): \(formattedValue), \(formattedShareOfTotal) of total"
    }
}

/// Geometry and styling computed for one node by ``ObserveTreemapLayout``.
public struct ObserveTreemapRect: Sendable, Hashable, Identifiable {
    public var id: String {
        node.id
    }

    public let node: ObserveTreemapNode
    public let outerFrame: CGRect
    public let headerFrame: CGRect?
    public let innerContentFrame: CGRect
    public let colourToken: ObserveTreemapColourToken

    public init(
        node: ObserveTreemapNode,
        outerFrame: CGRect,
        headerFrame: CGRect?,
        innerContentFrame: CGRect,
        colourToken: ObserveTreemapColourToken
    ) {
        self.node = node
        self.outerFrame = outerFrame
        self.headerFrame = headerFrame
        self.innerContentFrame = innerContentFrame
        self.colourToken = colourToken
    }
}

/// Immutable accessibility model backing ``ObserveTreemapChart`` for VoiceOver and Audio Graphs.
public struct ObserveTreemapAccessibilityModel: Sendable {
    public let title: String
    public let roots: [ObserveTreemapNode]
    public let dimensions: [String]
    public let total: Double
    public let formattedTotal: String
    public let unit: ObserveChartUnit
    public let locale: Locale

    public init(
        title: String,
        roots: [ObserveTreemapNode],
        dimensions: [String] = [],
        total: Double,
        formattedTotal: String,
        unit: ObserveChartUnit = .count,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) {
        self.title = title
        self.roots = roots
        self.dimensions = dimensions
        self.total = total
        self.formattedTotal = formattedTotal
        self.unit = unit
        self.locale = locale
    }

    /// All internal parent nodes in deterministic pre-order traversal.
    public var parentNodes: [ObserveTreemapNode] {
        var collected: [ObserveTreemapNode] = []
        for root in roots {
            collectParents(from: root, into: &collected)
        }
        return collected
    }

    /// All leaf nodes in deterministic traversal order.
    public var leafNodes: [ObserveTreemapNode] {
        var collected: [ObserveTreemapNode] = []
        for root in roots {
            collectLeaves(from: root, into: &collected)
        }
        return collected
    }

    /// Spoken summaries for every parent rollup.
    public var parentSummaries: [String] {
        parentNodes.map(\.accessibilitySummary)
    }

    /// Spoken summaries for every leaf tile.
    public var leafSummaries: [String] {
        leafNodes.map(\.accessibilitySummary)
    }

    /// Spoken VoiceOver summary reporting hierarchy levels, group counts, total, and largest group.
    public func makeSummary() -> String {
        guard let largestRoot = roots.first else {
            return "\(title), no treemap data available."
        }
        let leaves = leafNodes
        let groupWord = roots.count == 1 ? "group" : "groups"
        let tileWord = leaves.count == 1 ? "tile" : "tiles"
        let largestSummary =
            "largest \(largestRoot.displayPath) at "
            + "\(largestRoot.formattedShareOfTotal) (\(largestRoot.formattedValue))"
        var parts = [
            "\(title), treemap",
            "\(roots.count) top-level \(groupWord)",
            "\(leaves.count) \(tileWord)",
            "total \(formattedTotal)",
            largestSummary,
        ]
        if !dimensions.isEmpty {
            parts.append("hierarchy \(dimensions.joined(separator: " then "))")
        }
        return parts.joined(separator: ", ") + "."
    }

    /// Generates an `AXChartDescriptor` exposing every leaf path and its formatted numeric value.
    public func makeChartDescriptor() -> AXChartDescriptor {
        let capturedUnit = unit
        let capturedLocale = locale
        let leaves = leafNodes
        let categories = leaves.map(\.displayPath)

        let xAxis = AXCategoricalDataAxisDescriptor(
            title: dimensions.isEmpty ? "Path" : dimensions.joined(separator: " / "),
            categoryOrder: categories
        )
        let yAxisTitle = unit.unitLabel.isEmpty ? "Value" : "Value (\(unit.unitLabel))"
        let upperBound = max(total.isFinite ? total : 1, leaves.map(\.value).filter(\.isFinite).max() ?? 1, 1)
        let yAxis = AXNumericDataAxisDescriptor(
            title: yAxisTitle,
            range: 0...upperBound,
            gridlinePositions: []
        ) { value in
            ObserveChartValueFormatter.formatValue(value, unit: capturedUnit, locale: capturedLocale)
        }

        let dataPoints = leaves.map { leaf in
            AXDataPoint(
                x: leaf.displayPath,
                y: leaf.value.isFinite ? leaf.value : 0,
                label: leaf.accessibilitySummary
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

    private func collectParents(from node: ObserveTreemapNode, into result: inout [ObserveTreemapNode]) {
        guard !node.isLeaf else { return }
        result.append(node)
        for child in node.children {
            collectParents(from: child, into: &result)
        }
    }

    private func collectLeaves(from node: ObserveTreemapNode, into result: inout [ObserveTreemapNode]) {
        if node.isLeaf {
            result.append(node)
            return
        }
        for child in node.children {
            collectLeaves(from: child, into: &result)
        }
    }
}

/// SwiftUI `AXChartDescriptorRepresentable` bridge for ``ObserveTreemapChart``.
public struct ObserveTreemapAXBridge: AXChartDescriptorRepresentable, Sendable {
    public let model: ObserveTreemapAccessibilityModel

    public init(model: ObserveTreemapAccessibilityModel) {
        self.model = model
    }

    public func makeChartDescriptor() -> AXChartDescriptor {
        model.makeChartDescriptor()
    }
}
