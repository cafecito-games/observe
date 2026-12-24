// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension FlowchartLayoutEngine {
    internal struct NormalizedPlacement {
        let nodes: [FlowchartNodeLayout]
        let subgraphs: [FlowchartSubgraphLayout]
        let canvasSize: CGSize
    }

    internal static func placeNodeFrames(
        orderedLayers: [[String]],
        sizesByNode: [String: CGSize],
        direction: FlowchartLayoutDirection
    ) -> [String: CGRect] {
        let isHorizontal = direction.isHorizontal
        let isReversed = direction == .rightToLeft || direction == .bottomToTop
        let effectiveLayers = isReversed ? Array(orderedLayers.reversed()) : orderedLayers

        let layerDepths: [CGFloat] = effectiveLayers.map { layer in
            layer.map { nodeID in
                let size = sizesByNode[nodeID] ?? CGSize(width: nodeMinWidth, height: nodeBaseHeight)
                return isHorizontal ? size.width : size.height
            }.max() ?? (isHorizontal ? nodeMinWidth : nodeBaseHeight)
        }

        let peerGap = isHorizontal ? verticalPeerGap : horizontalPeerGap
        let layerSpans: [CGFloat] = effectiveLayers.map { layer in
            let sum = layer.reduce(CGFloat(0)) { partial, nodeID in
                let size = sizesByNode[nodeID] ?? CGSize(width: nodeMinWidth, height: nodeBaseHeight)
                return partial + (isHorizontal ? size.height : size.width)
            }
            return sum + peerGap * CGFloat(max(0, layer.count - 1))
        }
        let maxCrossSpan = layerSpans.max() ?? 0

        var frames: [String: CGRect] = [:]
        var primaryCursor: CGFloat = outerMargin
        let layerGap = isHorizontal ? horizontalLayerGap : verticalLayerGap

        for (layerIndex, layer) in effectiveLayers.enumerated() {
            let depth = layerDepths[layerIndex]
            let span = layerSpans[layerIndex]
            var crossCursor = outerMargin + (maxCrossSpan - span) / 2

            for nodeID in layer {
                let size = sizesByNode[nodeID] ?? CGSize(width: nodeMinWidth, height: nodeBaseHeight)
                if isHorizontal {
                    let originX = primaryCursor + (depth - size.width) / 2
                    frames[nodeID] = CGRect(x: originX, y: crossCursor, width: size.width, height: size.height)
                    crossCursor += size.height + peerGap
                } else {
                    let originY = primaryCursor + (depth - size.height) / 2
                    frames[nodeID] = CGRect(x: crossCursor, y: originY, width: size.width, height: size.height)
                    crossCursor += size.width + peerGap
                }
            }
            primaryCursor += depth + layerGap
        }
        return frames
    }

    internal static func computeSubgraphLayouts(
        subgraphs: [DashboardMermaidFlowchartSubgraph],
        nodeFrames: [String: CGRect]
    ) -> [FlowchartSubgraphLayout] {
        guard !subgraphs.isEmpty else {
            return []
        }
        let subgraphByID = Dictionary(uniqueKeysWithValues: subgraphs.map { ($0.id, $0) })
        let depths = Dictionary(
            uniqueKeysWithValues: subgraphs.map { ($0.id, subgraphDepth($0, lookup: subgraphByID)) }
        )
        let framesByID = computeSubgraphFrames(
            subgraphs: subgraphs,
            depths: depths,
            nodeFrames: nodeFrames
        )

        return subgraphs.compactMap { subgraph in
            guard let frame = framesByID[subgraph.id] else { return nil }
            let title = subgraph.title.text.trimmingCharacters(in: .whitespacesAndNewlines)
            return FlowchartSubgraphLayout(
                id: subgraph.id,
                title: title.isEmpty ? subgraph.id : title,
                parentID: subgraph.parentID,
                frame: frame,
                depth: depths[subgraph.id] ?? 0
            )
        }.sorted { lhs, rhs in
            lhs.depth != rhs.depth ? lhs.depth < rhs.depth : lhs.id < rhs.id
        }
    }

    private static func computeSubgraphFrames(
        subgraphs: [DashboardMermaidFlowchartSubgraph],
        depths: [String: Int],
        nodeFrames: [String: CGRect]
    ) -> [String: CGRect] {
        let sortedBottomUp = subgraphs.sorted { lhs, rhs in
            let lhsDepth = depths[lhs.id] ?? 0
            let rhsDepth = depths[rhs.id] ?? 0
            return lhsDepth != rhsDepth ? lhsDepth > rhsDepth : lhs.id < rhs.id
        }

        var framesByID: [String: CGRect] = [:]
        for subgraph in sortedBottomUp {
            var memberRects = subgraph.nodeIDs.compactMap { nodeFrames[$0] }
            for child in subgraphs where child.parentID == subgraph.id {
                if let childRect = framesByID[child.id] {
                    memberRects.append(childRect)
                }
            }
            guard var unionRect = memberRects.first else { continue }
            for rect in memberRects.dropFirst() {
                unionRect = unionRect.union(rect)
            }
            framesByID[subgraph.id] = CGRect(
                x: unionRect.minX - subgraphPadding,
                y: unionRect.minY - subgraphPadding - subgraphHeaderHeight,
                width: unionRect.width + subgraphPadding * 2,
                height: unionRect.height + subgraphPadding * 2 + subgraphHeaderHeight + 18
            )
        }
        return framesByID
    }

    private static func subgraphDepth(
        _ subgraph: DashboardMermaidFlowchartSubgraph,
        lookup: [String: DashboardMermaidFlowchartSubgraph]
    ) -> Int {
        var depth = 0
        var currentParent = subgraph.parentID
        var visited: Set<String> = [subgraph.id]
        while !currentParent.isEmpty, visited.insert(currentParent).inserted {
            depth += 1
            currentParent = lookup[currentParent]?.parentID ?? ""
        }
        return depth
    }

    internal static func normalizeOrigin(
        nodes: [DashboardMermaidFlowchartNode],
        orderedLayers: [[String]],
        rawFrames: [String: CGRect],
        rawSubgraphs: [FlowchartSubgraphLayout]
    ) -> NormalizedPlacement {
        let allRects = Array(rawFrames.values) + rawSubgraphs.map(\.frame)
        guard var bounds = allRects.first else {
            return NormalizedPlacement(nodes: [], subgraphs: [], canvasSize: CGSize(width: 240, height: 140))
        }
        for rect in allRects.dropFirst() {
            bounds = bounds.union(rect)
        }

        let shiftX = outerMargin - bounds.minX
        let shiftY = outerMargin - bounds.minY
        var layerAndOrder: [String: (layer: Int, order: Int)] = [:]
        for (layerIndex, layer) in orderedLayers.enumerated() {
            for (orderIndex, nodeID) in layer.enumerated() {
                layerAndOrder[nodeID] = (layerIndex, orderIndex)
            }
        }

        let shiftedNodes: [FlowchartNodeLayout] = nodes.map { node in
            let raw =
                rawFrames[node.id]
                ?? CGRect(x: outerMargin, y: outerMargin, width: nodeMinWidth, height: nodeBaseHeight)
            let position = layerAndOrder[node.id] ?? (0, 0)
            let labelText = node.label.text.trimmingCharacters(in: .whitespacesAndNewlines)
            return FlowchartNodeLayout(
                id: node.id,
                label: labelText.isEmpty ? node.id : labelText,
                shape: node.shape,
                frame: raw.offsetBy(dx: shiftX, dy: shiftY),
                layer: position.layer,
                order: position.order,
                subgraphID: node.subgraphID
            )
        }

        let shiftedSubgraphs = rawSubgraphs.map { subgraph in
            FlowchartSubgraphLayout(
                id: subgraph.id,
                title: subgraph.title,
                parentID: subgraph.parentID,
                frame: subgraph.frame.offsetBy(dx: shiftX, dy: shiftY),
                depth: subgraph.depth
            )
        }

        // Reserve extra vertical breathing room below bottom nodes for metric overlay pills.
        let canvasSize = CGSize(
            width: max(260, bounds.width + outerMargin * 2),
            height: max(160, bounds.height + outerMargin * 2 + 28)
        )
        return NormalizedPlacement(nodes: shiftedNodes, subgraphs: shiftedSubgraphs, canvasSize: canvasSize)
    }

    internal static func fitCanvasToRoutedEdges(
        nodes: [FlowchartNodeLayout],
        subgraphs: [FlowchartSubgraphLayout],
        edges: [FlowchartEdgeLayout],
        canvasSize: CGSize
    ) -> RoutedLayoutResult {
        guard let bounds = combinedBounds(nodes: nodes, subgraphs: subgraphs, edges: edges) else {
            return RoutedLayoutResult(nodes: nodes, subgraphs: subgraphs, edges: edges, canvasSize: canvasSize)
        }
        let shift = CGPoint(x: max(0, outerMargin - bounds.minX), y: max(0, outerMargin - bounds.minY))
        return shiftRoutedLayout(
            nodes: nodes,
            subgraphs: subgraphs,
            edges: edges,
            shift: shift,
            canvasSize: CGSize(
                width: max(canvasSize.width, bounds.maxX + shift.x + outerMargin),
                height: max(canvasSize.height, bounds.maxY + shift.y + outerMargin)
            )
        )
    }

    private static func combinedBounds(
        nodes: [FlowchartNodeLayout],
        subgraphs: [FlowchartSubgraphLayout],
        edges: [FlowchartEdgeLayout]
    ) -> CGRect? {
        var bounds: CGRect?
        func include(_ rect: CGRect) {
            bounds = bounds?.union(rect) ?? rect
        }
        for node in nodes { include(node.frame) }
        for subgraph in subgraphs { include(subgraph.frame) }
        for edge in edges where edge.stroke != "invisible" {
            for point in edge.points {
                include(CGRect(x: point.x - 4, y: point.y - 4, width: 8, height: 8))
            }
            if edge.labelText != nil || edge.userDefinedID {
                include(
                    estimatedEdgeLabelRect(
                        center: edge.labelCenter,
                        labelText: edge.labelText,
                        hasExplicitID: edge.userDefinedID
                    )
                )
            }
        }
        return bounds
    }

    private static func shiftRoutedLayout(
        nodes: [FlowchartNodeLayout],
        subgraphs: [FlowchartSubgraphLayout],
        edges: [FlowchartEdgeLayout],
        shift: CGPoint,
        canvasSize: CGSize
    ) -> RoutedLayoutResult {
        let shiftedNodes = nodes.map { node in
            FlowchartNodeLayout(
                id: node.id,
                label: node.label,
                shape: node.shape,
                frame: node.frame.offsetBy(dx: shift.x, dy: shift.y),
                layer: node.layer,
                order: node.order,
                subgraphID: node.subgraphID
            )
        }
        let shiftedSubgraphs = subgraphs.map { subgraph in
            FlowchartSubgraphLayout(
                id: subgraph.id,
                title: subgraph.title,
                parentID: subgraph.parentID,
                frame: subgraph.frame.offsetBy(dx: shift.x, dy: shift.y),
                depth: subgraph.depth
            )
        }
        let shiftedEdges = edges.map { edge in
            FlowchartEdgeLayout(
                id: edge.id,
                userDefinedID: edge.userDefinedID,
                from: edge.from,
                to: edge.to,
                stroke: edge.stroke,
                arrowType: edge.arrowType,
                labelText: edge.labelText,
                points: edge.points.map { CGPoint(x: $0.x + shift.x, y: $0.y + shift.y) },
                labelCenter: CGPoint(x: edge.labelCenter.x + shift.x, y: edge.labelCenter.y + shift.y),
                isBackEdge: edge.isBackEdge
            )
        }
        return RoutedLayoutResult(
            nodes: shiftedNodes,
            subgraphs: shiftedSubgraphs,
            edges: shiftedEdges,
            canvasSize: canvasSize
        )
    }
}
