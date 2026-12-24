// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import CoreGraphics
import Foundation
import SwiftUI

/// Responsive squarified treemap chart with parent headers, adaptive tile label elision,
/// parent/leaf categorical colouring, interactive path/total selection callouts, compact
/// hierarchical breakdown fallback, VoiceOver accessibility, and Audio Graphs support.
@MainActor
public struct ObserveTreemapChart: View {
    /// Minimum tile width required to draw any text inside a leaf tile.
    public nonisolated static let minimumLabelWidth: CGFloat = 38

    /// Minimum tile height required to draw a single text line inside a leaf tile.
    public nonisolated static let minimumSingleLineHeight: CGFloat = 20

    /// Minimum tile width required to draw both name and value/percentage lines.
    public nonisolated static let minimumMultiLineWidth: CGFloat = 68

    /// Minimum tile height required to draw both name and value/percentage lines.
    public nonisolated static let minimumMultiLineHeight: CGFloat = 38

    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @State internal var selectedNodeID: String?

    public let roots: [ObserveTreemapNode]
    public let dimensions: [String]
    public let labelMode: ObserveTreemapLabelMode
    public let colourMode: ObserveTreemapColourMode
    public let total: Double
    public let formattedTotal: String
    public let unit: ObserveChartUnit
    public let accessibilityTitle: String

    public init(
        roots: [ObserveTreemapNode],
        dimensions: [String] = [],
        labelMode: ObserveTreemapLabelMode = .both,
        colourMode: ObserveTreemapColourMode = .parent,
        total: Double,
        formattedTotal: String,
        unit: ObserveChartUnit = .count,
        accessibilityTitle: String = "Treemap"
    ) {
        self.roots = roots
        self.dimensions = dimensions
        self.labelMode = labelMode
        self.colourMode = colourMode
        self.total = total
        self.formattedTotal = formattedTotal
        self.unit = unit
        self.accessibilityTitle = accessibilityTitle
    }

    /// Computes the elided text lines that fit cleanly inside a leaf tile's `frame`.
    public nonisolated static func visibleLabelLines(
        for node: ObserveTreemapNode,
        in frame: CGRect,
        mode: ObserveTreemapLabelMode
    ) -> [String] {
        guard mode != .none,
            frame.width >= minimumLabelWidth,
            frame.height >= minimumSingleLineHeight
        else {
            return []
        }
        let lines = node.leafLabelLines(for: mode)
        guard !lines.isEmpty else {
            return []
        }
        if frame.width >= minimumMultiLineWidth && frame.height >= minimumMultiLineHeight {
            return lines
        }
        return [lines[0]]
    }

    /// Accessibility descriptor emitted on the canvas for every parent and leaf rectangle,
    /// including small intermediate parents whose visual header strip is omitted.
    public struct CanvasAccessibilityDescriptor: Equatable, Sendable {
        public let nodeID: String
        public let label: String
        public let hint: String
        public let usesHeaderButton: Bool
        public let isLeaf: Bool
    }

    /// Computes the VoiceOver descriptor emitted on the canvas for a laid-out rectangle.
    public nonisolated static func canvasAccessibilityDescriptor(
        for item: ObserveTreemapRect
    ) -> CanvasAccessibilityDescriptor {
        CanvasAccessibilityDescriptor(
            nodeID: item.node.id,
            label: item.node.accessibilitySummary,
            hint: item.node.isLeaf
                ? "Select to inspect full path and share"
                : "Select to inspect parent path and totals",
            usesHeaderButton: !item.node.isLeaf && item.headerFrame != nil,
            isLeaf: item.node.isLeaf
        )
    }

    /// Builds the VoiceOver and Audio Graphs accessibility model for this treemap.
    public func accessibilityModel(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveTreemapAccessibilityModel {
        ObserveTreemapAccessibilityModel(
            title: accessibilityTitle,
            roots: roots,
            dimensions: dimensions,
            total: total,
            formattedTotal: formattedTotal,
            unit: unit,
            locale: locale
        )
    }

    /// Builds the `AXChartDescriptor` backing Audio Graphs for this treemap.
    public func makeAccessibilityDescriptor(
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(locale: locale).makeChartDescriptor()
    }

    internal var selectedNode: ObserveTreemapNode? {
        guard let selectedNodeID else { return nil }
        return findNode(id: selectedNodeID, in: roots)
    }

    public var body: some View {
        let model = accessibilityModel()

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            treemapCanvas
                .frame(maxWidth: .infinity)
                .frame(height: horizontalSizeClass == .regular ? 228 : 184)

            if let selected = selectedNode {
                selectionCallout(for: selected)
            }

            if horizontalSizeClass == .regular {
                parentTotalsSummaryStrip
            } else {
                compactHierarchicalBreakdown
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(model.makeSummary())
        .accessibilityChartDescriptor(ObserveTreemapAXBridge(model: model))
    }

    private var treemapCanvas: some View {
        GeometryReader { geometry in
            let bounds = CGRect(origin: .zero, size: geometry.size)
            let rects = ObserveTreemapLayout.layout(
                nodes: roots,
                in: bounds,
                colourMode: colourMode
            )
            ZStack(alignment: .topLeading) {
                ForEach(rects) { item in
                    if item.node.isLeaf {
                        leafTileView(for: item)
                    } else {
                        parentContainerView(for: item)
                    }
                }
            }
            .frame(width: bounds.width, height: bounds.height, alignment: .topLeading)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
            )
        }
    }

    private func parentContainerView(for item: ObserveTreemapRect) -> some View {
        let isSelected = selectedNodeID == item.node.id
        let descriptor = Self.canvasAccessibilityDescriptor(for: item)
        let background = Rectangle()
            .fill(item.colourToken.resolvedParentTint())
            .overlay(
                Rectangle()
                    .stroke(
                        isSelected ? ObserveColors.accent : item.colourToken.resolvedParentBorder(),
                        lineWidth: isSelected ? 2 : 1
                    )
            )

        return ZStack(alignment: .topLeading) {
            if let header = item.headerFrame {
                background
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)

                Button {
                    toggleSelection(for: item.node.id)
                } label: {
                    parentHeaderContent(for: item.node, width: header.width)
                        .frame(width: header.width, height: header.height, alignment: .leading)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(descriptor.label)
                .accessibilityHint(descriptor.hint)
            } else {
                background
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(descriptor.label)
                    .accessibilityHint(descriptor.hint)
                    .accessibilityAddTraits(.isButton)
                    .accessibilityAction {
                        toggleSelection(for: item.node.id)
                    }
            }
        }
        .frame(width: item.outerFrame.width, height: item.outerFrame.height, alignment: .topLeading)
        .offset(x: item.outerFrame.minX, y: item.outerFrame.minY)
    }

    private func leafTileView(for item: ObserveTreemapRect) -> some View {
        let isSelected = selectedNodeID == item.node.id
        let lines = Self.visibleLabelLines(for: item.node, in: item.outerFrame, mode: labelMode)
        let descriptor = Self.canvasAccessibilityDescriptor(for: item)

        return Button {
            toggleSelection(for: item.node.id)
        } label: {
            ZStack(alignment: .topLeading) {
                Rectangle()
                    .fill(item.colourToken.resolvedLeafColor())
                    .overlay(
                        Rectangle()
                            .stroke(
                                isSelected ? ObserveColors.textPrimary : ObserveColors.surfaceCard,
                                lineWidth: isSelected ? 2 : 1
                            )
                    )

                if !lines.isEmpty {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(lines[0])
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .lineLimit(1)
                            .truncationMode(.tail)

                        if lines.count > 1 {
                            Text(lines[1])
                                .font(ObserveTypography.codeCompact)
                                .foregroundStyle(ObserveColors.textPrimary.opacity(0.9))
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                    }
                    .padding(ObserveSpacing.xs)
                }
            }
            .frame(width: item.outerFrame.width, height: item.outerFrame.height, alignment: .topLeading)
        }
        .buttonStyle(.plain)
        .offset(x: item.outerFrame.minX, y: item.outerFrame.minY)
        .accessibilityLabel(descriptor.label)
        .accessibilityHint(descriptor.hint)
    }

    internal func toggleSelection(for nodeID: String) {
        if selectedNodeID == nodeID {
            selectedNodeID = nil
        } else {
            selectedNodeID = nodeID
        }
    }

    private func findNode(id: String, in nodes: [ObserveTreemapNode]) -> ObserveTreemapNode? {
        for node in nodes {
            if node.id == id {
                return node
            }
            if let childMatch = findNode(id: id, in: node.children) {
                return childMatch
            }
        }
        return nil
    }
}
