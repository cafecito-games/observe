// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension StateDiagramLayoutEngine {
    internal static func detectBackEdges(
        nodeIDs: [String],
        edges: [DirectedEdge]
    ) -> Set<Int> {
        var outgoing: [String: [(edgeIndex: Int, to: String)]] = [:]
        for (index, edge) in edges.enumerated() {
            outgoing[edge.from, default: []].append((index, edge.to))
        }

        var visitState: [String: Int] = [:]
        var backEdges: Set<Int> = []

        func visit(_ nodeID: String) {
            visitState[nodeID] = 1
            for entry in outgoing[nodeID] ?? [] {
                let targetState = visitState[entry.to] ?? 0
                if targetState == 1 {
                    backEdges.insert(entry.edgeIndex)
                } else if targetState == 0 {
                    visit(entry.to)
                }
            }
            visitState[nodeID] = 2
        }

        for nodeID in nodeIDs where (visitState[nodeID] ?? 0) == 0 {
            visit(nodeID)
        }
        return backEdges
    }

    internal static func assignLayers(
        nodeIDs: [String],
        edges: [DirectedEdge],
        backEdgeIndices: Set<Int>
    ) -> [String: Int] {
        var incomingCount: [String: Int] = Dictionary(uniqueKeysWithValues: nodeIDs.map { ($0, 0) })
        var outgoing: [String: [String]] = [:]
        let validNodeIDs = Set(nodeIDs)

        for (index, edge) in edges.enumerated() where !backEdgeIndices.contains(index) {
            guard validNodeIDs.contains(edge.from), validNodeIDs.contains(edge.to), edge.from != edge.to else {
                continue
            }
            outgoing[edge.from, default: []].append(edge.to)
            incomingCount[edge.to, default: 0] += 1
        }

        var queue = nodeIDs.filter { (incomingCount[$0] ?? 0) == 0 }
        var layer: [String: Int] = Dictionary(uniqueKeysWithValues: nodeIDs.map { ($0, 0) })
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

    internal static func orderNodesInLayers(
        nodeIDs: [String],
        edges: [DirectedEdge],
        backEdgeIndices: Set<Int>,
        layersByNode: [String: Int],
        declarationOrder: [String: Int]
    ) -> [[String]] {
        let maxLayer = layersByNode.values.max() ?? 0
        var layers = Array(repeating: [String](), count: maxLayer + 1)
        for nodeID in nodeIDs {
            layers[layersByNode[nodeID] ?? 0].append(nodeID)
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

    internal static func placeFramesInLayers(
        orderedLayers: [[String]],
        sizesByNode: [String: CGSize],
        direction: StateDiagramLayoutDirection
    ) -> [String: CGRect] {
        let isHorizontal = direction.isHorizontal
        let effectiveLayers = direction.isReversed ? Array(orderedLayers.reversed()) : orderedLayers
        let peerGap = isHorizontal ? verticalPeerGap : horizontalPeerGap
        let layerGap = isHorizontal ? horizontalLayerGap : verticalLayerGap

        let layerDepths: [CGFloat] = effectiveLayers.map { layer in
            layer.map { nodeID in
                let size = sizesByNode[nodeID] ?? CGSize(width: plainMinWidth, height: 68)
                return isHorizontal ? size.width : size.height
            }.max() ?? (isHorizontal ? plainMinWidth : 68)
        }
        let layerSpans: [CGFloat] = effectiveLayers.map { layer in
            let sum = layer.reduce(CGFloat(0)) { partial, nodeID in
                let size = sizesByNode[nodeID] ?? CGSize(width: plainMinWidth, height: 68)
                return partial + (isHorizontal ? size.height : size.width)
            }
            return sum + peerGap * CGFloat(max(0, layer.count - 1))
        }
        let maxCrossSpan = layerSpans.max() ?? 0

        var frames: [String: CGRect] = [:]
        var primaryCursor: CGFloat = 0

        for (layerIndex, layer) in effectiveLayers.enumerated() {
            let depth = layerDepths[layerIndex]
            let span = layerSpans[layerIndex]
            var crossCursor = (maxCrossSpan - span) / 2

            for nodeID in layer {
                let size = sizesByNode[nodeID] ?? CGSize(width: plainMinWidth, height: 68)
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

    internal static func fitCanvasToLayout(_ input: LayoutCanvasInput) -> StateDiagramLayout {
        guard
            let bounds = combinedBounds(
                states: input.states,
                regions: input.regions,
                dividers: input.dividers,
                transitions: input.transitions,
                notes: input.notes
            )
        else {
            return StateDiagramLayout(
                direction: input.direction,
                canvasSize: CGSize(width: 240, height: 140),
                states: input.states,
                regions: input.regions,
                regionDividers: input.dividers,
                transitions: input.transitions,
                notes: input.notes,
                accTitle: input.accTitle,
                accDescr: input.accDescr
            )
        }

        let shift = CGPoint(x: outerMargin - bounds.minX, y: outerMargin - bounds.minY)
        let canvasSize = CGSize(
            width: max(260, bounds.width + outerMargin * 2),
            height: max(180, bounds.height + outerMargin * 2)
        )
        return StateDiagramLayout(
            direction: input.direction,
            canvasSize: canvasSize,
            states: shiftStates(input.states, by: shift),
            regions: shiftRegions(input.regions, by: shift),
            regionDividers: shiftDividers(input.dividers, by: shift),
            transitions: shiftTransitions(input.transitions, by: shift),
            notes: shiftNotes(input.notes, by: shift),
            accTitle: input.accTitle,
            accDescr: input.accDescr
        )
    }

    private static func combinedBounds(
        states: [StateNodeLayout],
        regions: [StateRegionLayout],
        dividers: [StateRegionDividerLayout],
        transitions: [StateTransitionLayout],
        notes: [StateNoteLayout]
    ) -> CGRect? {
        var bounds: CGRect?
        func include(_ rect: CGRect) {
            bounds = bounds?.union(rect) ?? rect
        }
        for state in states { include(state.frame) }
        for region in regions { include(region.frame) }
        for divider in dividers {
            include(CGRect(x: divider.start.x - 2, y: divider.start.y - 2, width: 4, height: 4))
            include(CGRect(x: divider.end.x - 2, y: divider.end.y - 2, width: 4, height: 4))
        }
        for transition in transitions {
            for point in transition.points {
                include(CGRect(x: point.x - 6, y: point.y - 6, width: 12, height: 12))
            }
            include(
                estimatedTransitionLabelRect(
                    center: transition.labelCenter,
                    labelText: transition.labelText
                )
            )
        }
        for note in notes {
            include(note.frame)
        }
        return bounds
    }

    private static func shiftStates(_ states: [StateNodeLayout], by shift: CGPoint) -> [StateNodeLayout] {
        states.map { state in
            StateNodeLayout(
                id: state.id,
                kind: state.kind,
                title: state.title,
                descriptions: state.descriptions,
                showsDescriptionDivider: state.showsDescriptionDivider,
                parentID: state.parentID,
                direction: state.direction,
                frame: state.frame.offsetBy(dx: shift.x, dy: shift.y),
                headerHeight: state.headerHeight,
                depth: state.depth
            )
        }
    }

    private static func shiftRegions(_ regions: [StateRegionLayout], by shift: CGPoint) -> [StateRegionLayout] {
        regions.map { region in
            StateRegionLayout(
                id: region.id,
                parentID: region.parentID,
                direction: region.direction,
                frame: region.frame.offsetBy(dx: shift.x, dy: shift.y)
            )
        }
    }

    private static func shiftDividers(
        _ dividers: [StateRegionDividerLayout],
        by shift: CGPoint
    ) -> [StateRegionDividerLayout] {
        dividers.map { divider in
            StateRegionDividerLayout(
                id: divider.id,
                compositeID: divider.compositeID,
                start: CGPoint(x: divider.start.x + shift.x, y: divider.start.y + shift.y),
                end: CGPoint(x: divider.end.x + shift.x, y: divider.end.y + shift.y)
            )
        }
    }

    private static func shiftTransitions(
        _ transitions: [StateTransitionLayout],
        by shift: CGPoint
    ) -> [StateTransitionLayout] {
        transitions.map { transition in
            StateTransitionLayout(
                id: transition.id,
                selector: transition.selector,
                from: transition.from,
                to: transition.to,
                fromDisplay: transition.fromDisplay,
                toDisplay: transition.toDisplay,
                labelText: transition.labelText,
                points: transition.points.map { CGPoint(x: $0.x + shift.x, y: $0.y + shift.y) },
                labelCenter: CGPoint(x: transition.labelCenter.x + shift.x, y: transition.labelCenter.y + shift.y),
                isBackEdge: transition.isBackEdge,
                isSelfLoop: transition.isSelfLoop,
                parallelSlotIndex: transition.parallelSlotIndex,
                parallelSlotCount: transition.parallelSlotCount
            )
        }
    }

    private static func shiftNotes(_ notes: [StateNoteLayout], by shift: CGPoint) -> [StateNoteLayout] {
        notes.map { note in
            StateNoteLayout(
                id: note.id,
                target: note.target,
                side: note.side,
                text: note.text,
                floating: note.floating,
                frame: note.frame.offsetBy(dx: shift.x, dy: shift.y),
                connectorStart: note.connectorStart.map { CGPoint(x: $0.x + shift.x, y: $0.y + shift.y) },
                connectorEnd: note.connectorEnd.map { CGPoint(x: $0.x + shift.x, y: $0.y + shift.y) }
            )
        }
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
