// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation

/// Pure deterministic Bruls-Huizing-van Wijk squarified treemap layout engine.
///
/// Guarantees exact outer rectangle area proportionality (`node.value / parent.value`),
/// total area conservation within floating-point epsilon (`<= 1e-6`), zero overlap among
/// siblings, and recursive child subdivision inside parent content rectangles.
public enum ObserveTreemapLayout: Sendable {
    /// Minimum parent outer width required to show a parent header strip.
    public static let minimumHeaderWidth: CGFloat = 64

    /// Minimum content height required below a parent header strip before reserving header space.
    public static let minimumContentHeight: CGFloat = 20

    /// Default header strip height for multi-level parent containers.
    public static let defaultHeaderHeight: CGFloat = 22

    /// Default inner padding between a parent container border and its child tiles.
    public static let defaultChildInset: CGFloat = 2

    private struct LayoutConfiguration {
        let colourMode: ObserveTreemapColourMode
        let headerHeight: CGFloat
        let childInset: CGFloat
    }

    /// Computes laid-out rectangles for every parent and leaf node in deterministic pre-order.
    public static func layout(
        nodes: [ObserveTreemapNode],
        in bounds: CGRect,
        colourMode: ObserveTreemapColourMode = .parent,
        headerHeight: CGFloat = defaultHeaderHeight,
        childInset: CGFloat = defaultChildInset
    ) -> [ObserveTreemapRect] {
        guard bounds.width > 0, bounds.height > 0 else {
            return []
        }
        let configuration = LayoutConfiguration(
            colourMode: colourMode,
            headerHeight: headerHeight,
            childInset: childInset
        )
        var output: [ObserveTreemapRect] = []
        layoutLevel(
            nodes: nodes,
            in: bounds,
            topLevelPaletteIndex: nil,
            configuration: configuration,
            into: &output
        )
        return output
    }

    private static func layoutLevel(
        nodes: [ObserveTreemapNode],
        in container: CGRect,
        topLevelPaletteIndex: Int?,
        configuration: LayoutConfiguration,
        into output: inout [ObserveTreemapRect]
    ) {
        let positiveNodes = nodes.filter { $0.value.isFinite && $0.value > 0 }
        guard !positiveNodes.isEmpty, container.width > 0, container.height > 0 else {
            return
        }

        let placed = squarify(nodes: positiveNodes, in: container)
        for (node, outerFrame) in placed {
            let rootPaletteIndex = topLevelPaletteIndex ?? node.paletteIndex
            let token = makeColourToken(
                for: node,
                rootPaletteIndex: rootPaletteIndex,
                colourMode: configuration.colourMode
            )

            if node.isLeaf {
                output.append(
                    ObserveTreemapRect(
                        node: node,
                        outerFrame: outerFrame,
                        headerFrame: nil,
                        innerContentFrame: outerFrame,
                        colourToken: token
                    )
                )
                continue
            }

            let (headerFrame, innerContentFrame) = partitionParentFrame(
                outerFrame,
                headerHeight: configuration.headerHeight,
                childInset: configuration.childInset
            )
            output.append(
                ObserveTreemapRect(
                    node: node,
                    outerFrame: outerFrame,
                    headerFrame: headerFrame,
                    innerContentFrame: innerContentFrame,
                    colourToken: token
                )
            )
            layoutLevel(
                nodes: node.children,
                in: innerContentFrame,
                topLevelPaletteIndex: rootPaletteIndex,
                configuration: configuration,
                into: &output
            )
        }
    }

    private static func makeColourToken(
        for node: ObserveTreemapNode,
        rootPaletteIndex: Int,
        colourMode: ObserveTreemapColourMode
    ) -> ObserveTreemapColourToken {
        switch colourMode {
        case .parent:
            return ObserveTreemapColourToken(
                paletteIndex: rootPaletteIndex,
                shadeStep: node.depth == 0 ? 0 : node.siblingIndex,
                isOther: node.isOther
            )
        case .leaf:
            return ObserveTreemapColourToken(
                paletteIndex: node.paletteIndex,
                shadeStep: 0,
                isOther: node.isOther
            )
        }
    }

    private static func partitionParentFrame(
        _ outerFrame: CGRect,
        headerHeight: CGFloat,
        childInset: CGFloat
    ) -> (headerFrame: CGRect?, innerContentFrame: CGRect) {
        let fitsHeader =
            outerFrame.width >= minimumHeaderWidth
            && outerFrame.height >= headerHeight + minimumContentHeight
        let headerFrame: CGRect? =
            fitsHeader
            ? CGRect(
                x: outerFrame.minX,
                y: outerFrame.minY,
                width: outerFrame.width,
                height: headerHeight
            )
            : nil

        let contentTop = fitsHeader ? outerFrame.minY + headerHeight : outerFrame.minY
        let rawContentHeight = max(outerFrame.maxY - contentTop, 0)
        let insetX = min(childInset, outerFrame.width * 0.1)
        let insetY = min(childInset, rawContentHeight * 0.1)
        let innerWidth = outerFrame.width - insetX * 2
        let innerHeight = rawContentHeight - insetY * 2

        guard innerWidth > 0, innerHeight > 0 else {
            let fallback = CGRect(
                x: outerFrame.minX,
                y: contentTop,
                width: outerFrame.width,
                height: rawContentHeight
            )
            return (headerFrame, fallback)
        }

        let innerContentFrame = CGRect(
            x: outerFrame.minX + insetX,
            y: contentTop + insetY,
            width: innerWidth,
            height: innerHeight
        )
        return (headerFrame, innerContentFrame)
    }
}

extension ObserveTreemapLayout {
    private struct LayoutBox {
        var originX: Double
        var originY: Double
        var width: Double
        var height: Double

        init(_ rect: CGRect) {
            self.originX = Double(rect.minX)
            self.originY = Double(rect.minY)
            self.width = Double(rect.width)
            self.height = Double(rect.height)
        }

        var shortSide: Double {
            min(width, height)
        }
    }

    private struct WeightedItem {
        let node: ObserveTreemapNode
        let area: Double
    }

    internal static func squarify(
        nodes: [ObserveTreemapNode],
        in container: CGRect
    ) -> [(ObserveTreemapNode, CGRect)] {
        let totalWeight = nodes.reduce(0.0) { $0 + $1.value }
        let totalArea = Double(container.width) * Double(container.height)
        guard totalWeight > 0, totalArea > 0 else {
            return []
        }

        let items = nodes.map { node in
            WeightedItem(node: node, area: (node.value / totalWeight) * totalArea)
        }

        var remaining = LayoutBox(container)
        var currentRow: [WeightedItem] = []
        var result: [(ObserveTreemapNode, CGRect)] = []
        result.reserveCapacity(items.count)

        for item in items {
            let shortSide = remaining.shortSide
            guard shortSide > 0 else { break }

            if currentRow.isEmpty {
                currentRow.append(item)
                continue
            }

            let currentWorst = worstAspectRatio(row: currentRow, sideLength: shortSide)
            let candidateRow = currentRow + [item]
            let candidateWorst = worstAspectRatio(row: candidateRow, sideLength: shortSide)

            if candidateWorst <= currentWorst {
                currentRow.append(item)
            } else {
                commitRow(currentRow, into: &remaining, isFinalRow: false, output: &result)
                currentRow = [item]
            }
        }

        if !currentRow.isEmpty {
            commitRow(currentRow, into: &remaining, isFinalRow: true, output: &result)
        }

        return result
    }

    private static func worstAspectRatio(row: [WeightedItem], sideLength: Double) -> Double {
        guard !row.isEmpty, sideLength > 0 else {
            return .infinity
        }
        var areaSum = 0.0
        var maxArea = 0.0
        var minArea = Double.infinity
        for entry in row {
            areaSum += entry.area
            if entry.area > maxArea { maxArea = entry.area }
            if entry.area < minArea { minArea = entry.area }
        }
        guard areaSum > 0, minArea > 0 else {
            return .infinity
        }
        let sideSquared = sideLength * sideLength
        let sumSquared = areaSum * areaSum
        return max((sideSquared * maxArea) / sumSquared, sumSquared / (sideSquared * minArea))
    }

    private static func commitRow(
        _ row: [WeightedItem],
        into remaining: inout LayoutBox,
        isFinalRow: Bool,
        output: inout [(ObserveTreemapNode, CGRect)]
    ) {
        let rowArea = row.reduce(0.0) { $0 + $1.area }
        guard rowArea > 0, remaining.width > 0, remaining.height > 0 else {
            return
        }

        if remaining.width >= remaining.height {
            let stripWidth = isFinalRow ? remaining.width : min(rowArea / remaining.height, remaining.width)
            let maxY = remaining.originY + remaining.height
            var cursorY = remaining.originY

            for (index, entry) in row.enumerated() {
                let tileHeight: Double
                if index == row.count - 1 {
                    tileHeight = max(maxY - cursorY, 0)
                } else {
                    tileHeight = stripWidth > 0 ? min(entry.area / stripWidth, max(maxY - cursorY, 0)) : 0
                }
                let frame = CGRect(
                    x: remaining.originX,
                    y: cursorY,
                    width: stripWidth,
                    height: tileHeight
                )
                output.append((entry.node, frame))
                cursorY += tileHeight
            }
            remaining.originX += stripWidth
            remaining.width = max(remaining.width - stripWidth, 0)
        } else {
            let stripHeight = isFinalRow ? remaining.height : min(rowArea / remaining.width, remaining.height)
            let maxX = remaining.originX + remaining.width
            var cursorX = remaining.originX

            for (index, entry) in row.enumerated() {
                let tileWidth: Double
                if index == row.count - 1 {
                    tileWidth = max(maxX - cursorX, 0)
                } else {
                    tileWidth = stripHeight > 0 ? min(entry.area / stripHeight, max(maxX - cursorX, 0)) : 0
                }
                let frame = CGRect(
                    x: cursorX,
                    y: remaining.originY,
                    width: tileWidth,
                    height: stripHeight
                )
                output.append((entry.node, frame))
                cursorX += tileWidth
            }
            remaining.originY += stripHeight
            remaining.height = max(remaining.height - stripHeight, 0)
        }
    }
}
