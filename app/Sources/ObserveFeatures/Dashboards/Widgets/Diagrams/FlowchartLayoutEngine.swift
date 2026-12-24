// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Pure, deterministic Sugiyama-style layered layout engine for Mermaid flowcharts.
public enum FlowchartLayoutEngine: Sendable {
    internal static let outerMargin: CGFloat = 44
    internal static let horizontalLayerGap: CGFloat = 112
    internal static let verticalLayerGap: CGFloat = 96
    internal static let horizontalPeerGap: CGFloat = 68
    internal static let verticalPeerGap: CGFloat = 76
    internal static let subgraphPadding: CGFloat = 24
    internal static let subgraphHeaderHeight: CGFloat = 26
    internal static let nodeMinWidth: CGFloat = 112
    internal static let nodeMaxWidth: CGFloat = 230
    internal static let nodeBaseHeight: CGFloat = 48

    internal struct PairKey: Hashable {
        let first: String
        let second: String

        init(_ lhs: String, _ rhs: String) {
            if lhs <= rhs {
                self.first = lhs
                self.second = rhs
            } else {
                self.first = rhs
                self.second = lhs
            }
        }
    }

    /// Computes a deterministic layout for `model`.
    public static func layout(_ model: DashboardMermaidFlowchartModel) -> FlowchartLayout {
        let direction = FlowchartLayoutDirection(rawDirection: model.direction)
        guard !model.nodes.isEmpty else {
            return FlowchartLayout(
                direction: direction,
                canvasSize: CGSize(width: 240, height: 140),
                nodes: [],
                edges: [],
                subgraphs: []
            )
        }

        let backEdgeIndices = detectBackEdges(nodes: model.nodes, edges: model.edges)
        let orderedLayers = computeOrderedLayers(model: model, backEdgeIndices: backEdgeIndices)
        let sizesByNode = Dictionary(uniqueKeysWithValues: model.nodes.map { ($0.id, measureNodeSize($0)) })
        let rawFrames = placeNodeFrames(
            orderedLayers: orderedLayers,
            sizesByNode: sizesByNode,
            direction: direction
        )
        let rawSubgraphs = computeSubgraphLayouts(subgraphs: model.subgraphs, nodeFrames: rawFrames)
        let normalized = normalizeOrigin(
            nodes: model.nodes,
            orderedLayers: orderedLayers,
            rawFrames: rawFrames,
            rawSubgraphs: rawSubgraphs
        )
        let nodeFramesByID = Dictionary(uniqueKeysWithValues: normalized.nodes.map { ($0.id, $0.frame) })
        let edgeLayouts = routeEdges(
            edges: model.edges,
            backEdgeIndices: backEdgeIndices,
            nodeFrames: nodeFramesByID,
            direction: direction
        )
        let fitted = fitCanvasToRoutedEdges(
            nodes: normalized.nodes,
            subgraphs: normalized.subgraphs,
            edges: edgeLayouts,
            canvasSize: normalized.canvasSize
        )
        return FlowchartLayout(
            direction: direction,
            canvasSize: fitted.canvasSize,
            nodes: fitted.nodes,
            edges: fitted.edges,
            subgraphs: fitted.subgraphs
        )
    }

    private static func computeOrderedLayers(
        model: DashboardMermaidFlowchartModel,
        backEdgeIndices: Set<Int>
    ) -> [[String]] {
        let declarationOrder = Dictionary(
            uniqueKeysWithValues: model.nodes.enumerated().map { ($0.element.id, $0.offset) }
        )
        let layersByNode = assignLayers(
            nodes: model.nodes,
            edges: model.edges,
            backEdgeIndices: backEdgeIndices
        )
        return orderNodesInLayers(
            nodes: model.nodes,
            edges: model.edges,
            backEdgeIndices: backEdgeIndices,
            layersByNode: layersByNode,
            declarationOrder: declarationOrder
        )
    }

    private static func detectBackEdges(
        nodes: [DashboardMermaidFlowchartNode],
        edges: [DashboardMermaidFlowchartEdge]
    ) -> Set<Int> {
        var outgoing: [String: [(edgeIndex: Int, to: String)]] = [:]
        for (index, edge) in edges.enumerated() {
            outgoing[edge.from, default: []].append((index, edge.to))
        }

        var state: [String: Int] = [:]
        var backEdges: Set<Int> = []

        func visit(_ nodeID: String) {
            state[nodeID] = 1
            for entry in outgoing[nodeID] ?? [] {
                let targetState = state[entry.to] ?? 0
                if targetState == 1 {
                    backEdges.insert(entry.edgeIndex)
                } else if targetState == 0 {
                    visit(entry.to)
                }
            }
            state[nodeID] = 2
        }

        for node in nodes where (state[node.id] ?? 0) == 0 {
            visit(node.id)
        }
        return backEdges
    }

    private static func assignLayers(
        nodes: [DashboardMermaidFlowchartNode],
        edges: [DashboardMermaidFlowchartEdge],
        backEdgeIndices: Set<Int>
    ) -> [String: Int] {
        var incomingCount: [String: Int] = Dictionary(uniqueKeysWithValues: nodes.map { ($0.id, 0) })
        var outgoing: [String: [String]] = [:]
        let validNodeIDs = Set(nodes.map(\.id))

        for (index, edge) in edges.enumerated() where !backEdgeIndices.contains(index) {
            guard validNodeIDs.contains(edge.from), validNodeIDs.contains(edge.to), edge.from != edge.to else {
                continue
            }
            outgoing[edge.from, default: []].append(edge.to)
            incomingCount[edge.to, default: 0] += 1
        }

        var queue = nodes.map(\.id).filter { (incomingCount[$0] ?? 0) == 0 }
        var layer: [String: Int] = Dictionary(uniqueKeysWithValues: nodes.map { ($0.id, 0) })
        var cursor = 0

        while cursor < queue.count {
            let current = queue[cursor]
            cursor += 1
            let currentLayer = layer[current] ?? 0
            for next in outgoing[current] ?? [] {
                layer[next] = max(layer[next] ?? 0, currentLayer + 1)
                let remaining = (incomingCount[next] ?? 1) - 1
                incomingCount[next] = remaining
                if remaining == 0 {
                    queue.append(next)
                }
            }
        }
        return layer
    }

    private static func orderNodesInLayers(
        nodes: [DashboardMermaidFlowchartNode],
        edges: [DashboardMermaidFlowchartEdge],
        backEdgeIndices: Set<Int>,
        layersByNode: [String: Int],
        declarationOrder: [String: Int]
    ) -> [[String]] {
        let maxLayer = layersByNode.values.max() ?? 0
        var layers = Array(repeating: [String](), count: maxLayer + 1)
        for node in nodes {
            layers[layersByNode[node.id] ?? 0].append(node.id)
        }

        var predecessors: [String: [String]] = [:]
        var successors: [String: [String]] = [:]
        for (edgeIndex, edge) in edges.enumerated() where !backEdgeIndices.contains(edgeIndex) {
            guard edge.from != edge.to else { continue }
            predecessors[edge.to, default: []].append(edge.from)
            successors[edge.from, default: []].append(edge.to)
        }

        guard layers.count > 1 else {
            return layers
        }

        for _ in 0..<4 {
            for layerIndex in 1..<layers.count {
                let prevRank = rankMap(for: layers[layerIndex - 1])
                layers[layerIndex] = sortByBarycenter(
                    layers[layerIndex],
                    neighbors: predecessors,
                    neighborRank: prevRank,
                    declarationOrder: declarationOrder
                )
            }
            for layerIndex in stride(from: layers.count - 2, through: 0, by: -1) {
                let nextRank = rankMap(for: layers[layerIndex + 1])
                layers[layerIndex] = sortByBarycenter(
                    layers[layerIndex],
                    neighbors: successors,
                    neighborRank: nextRank,
                    declarationOrder: declarationOrder
                )
            }
        }
        return layers
    }

    private static func rankMap(for layer: [String]) -> [String: Double] {
        Dictionary(uniqueKeysWithValues: layer.enumerated().map { ($0.element, Double($0.offset)) })
    }

    private static func sortByBarycenter(
        _ nodeIDs: [String],
        neighbors: [String: [String]],
        neighborRank: [String: Double],
        declarationOrder: [String: Int]
    ) -> [String] {
        let currentRanks = rankMap(for: nodeIDs)
        return nodeIDs.sorted { lhs, rhs in
            let lhsScore = barycenterScore(
                neighbors: neighbors[lhs] ?? [],
                neighborRank: neighborRank,
                fallbackRank: currentRanks[lhs] ?? 0
            )
            let rhsScore = barycenterScore(
                neighbors: neighbors[rhs] ?? [],
                neighborRank: neighborRank,
                fallbackRank: currentRanks[rhs] ?? 0
            )
            if abs(lhsScore - rhsScore) > 1e-6 {
                return lhsScore < rhsScore
            }
            return (declarationOrder[lhs] ?? 0) < (declarationOrder[rhs] ?? 0)
        }
    }

    private static func barycenterScore(
        neighbors: [String],
        neighborRank: [String: Double],
        fallbackRank: Double
    ) -> Double {
        let ranks = neighbors.compactMap { neighborRank[$0] }
        guard !ranks.isEmpty else {
            return fallbackRank
        }
        return ranks.reduce(0, +) / Double(ranks.count)
    }
}

extension FlowchartLayoutEngine {
    internal static func measureNodeSize(_ node: DashboardMermaidFlowchartNode) -> CGSize {
        let text = node.label.text.trimmingCharacters(in: .whitespacesAndNewlines)
        let displayText = text.isEmpty ? node.id : text
        let lines = displayText.split(separator: "\n", omittingEmptySubsequences: false)
        let longestLine = lines.map(\.count).max() ?? displayText.count
        let estimatedWidth = CGFloat(longestLine) * 8.2 + 36
        let clampedWidth = min(nodeMaxWidth, max(nodeMinWidth, estimatedWidth))
        let lineCount = max(1, lines.count)
        var height = nodeBaseHeight + CGFloat(lineCount - 1) * 18

        switch node.shape {
        case "diam":
            return CGSize(width: max(clampedWidth + 24, 130), height: max(height + 26, 74))
        case "circle", "dbl-circ":
            let side = max(68, min(116, max(clampedWidth * 0.72, height + 18)))
            return CGSize(width: side, height: side)
        case "cyl":
            height += 12
            return CGSize(width: clampedWidth, height: height)
        default:
            return CGSize(width: clampedWidth, height: height)
        }
    }
}
