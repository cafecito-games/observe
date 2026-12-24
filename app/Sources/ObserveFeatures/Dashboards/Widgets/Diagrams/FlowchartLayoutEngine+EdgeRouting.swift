// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension FlowchartLayoutEngine {
    internal struct RoutedLayoutResult {
        let nodes: [FlowchartNodeLayout]
        let subgraphs: [FlowchartSubgraphLayout]
        let edges: [FlowchartEdgeLayout]
        let canvasSize: CGSize
    }

    private struct EdgeRoutingContext {
        let edge: DashboardMermaidFlowchartEdge
        let fromFrame: CGRect
        let toFrame: CGRect
        let isBackEdge: Bool
        let parallelOffset: CGFloat
        let direction: FlowchartLayoutDirection
        let labelText: String?
    }

    private struct EdgeObstacles {
        let intermediateNodeRects: [CGRect]
        let placedLabelRects: [CGRect]
    }

    /// Estimates the bounding rectangle occupied by an edge's label and/or live metric pill.
    public static func estimatedEdgeLabelRect(
        center: CGPoint,
        labelText: String?,
        hasExplicitID: Bool
    ) -> CGRect {
        guard labelText != nil || hasExplicitID else {
            return CGRect(x: center.x - 10, y: center.y - 10, width: 20, height: 20)
        }
        let characterCount = max(labelText?.count ?? 0, hasExplicitID ? 10 : 0)
        let width = max(96, CGFloat(characterCount) * 7.2 + 28)
        let height: CGFloat = (labelText != nil && hasExplicitID) ? 44 : 26
        return CGRect(
            x: center.x - width / 2,
            y: center.y - height / 2,
            width: width,
            height: height
        )
    }

    internal static func routeEdges(
        edges: [DashboardMermaidFlowchartEdge],
        backEdgeIndices: Set<Int>,
        nodeFrames: [String: CGRect],
        direction: FlowchartLayoutDirection
    ) -> [FlowchartEdgeLayout] {
        var pairCounts: [PairKey: Int] = [:]
        for edge in edges {
            pairCounts[PairKey(edge.from, edge.to), default: 0] += 1
        }
        let nodeObstacles = buildNodeObstacles(from: nodeFrames)
        var pairCursor: [PairKey: Int] = [:]
        var placedLabelRects: [CGRect] = []

        return edges.enumerated().compactMap { index, edge -> FlowchartEdgeLayout? in
            guard let fromFrame = nodeFrames[edge.from], let toFrame = nodeFrames[edge.to] else {
                return nil
            }
            let pairKey = PairKey(edge.from, edge.to)
            let pairSlot = pairCursor[pairKey] ?? 0
            pairCursor[pairKey] = pairSlot + 1
            let parallelOffset = CGFloat(pairSlot) - CGFloat((pairCounts[pairKey] ?? 1) - 1) / 2.0
            let rawLabel = edge.label?.text.trimmingCharacters(in: .whitespacesAndNewlines)
            let normalizedLabel = (rawLabel?.isEmpty == false) ? rawLabel : nil
            let context = EdgeRoutingContext(
                edge: edge,
                fromFrame: fromFrame,
                toFrame: toFrame,
                isBackEdge: backEdgeIndices.contains(index),
                parallelOffset: parallelOffset,
                direction: direction,
                labelText: normalizedLabel
            )
            return routeSingleEdge(
                context: context,
                nodeObstacles: nodeObstacles,
                placedLabelRects: &placedLabelRects
            )
        }
    }

    private static func routeSingleEdge(
        context: EdgeRoutingContext,
        nodeObstacles: [String: CGRect],
        placedLabelRects: inout [CGRect]
    ) -> FlowchartEdgeLayout {
        let obstacles = EdgeObstacles(
            intermediateNodeRects: intermediateObstacles(for: context.edge, from: nodeObstacles),
            placedLabelRects: placedLabelRects
        )
        let routed = computeEdgePoints(context, obstacles: obstacles)
        if context.edge.stroke != "invisible" && (context.labelText != nil || context.edge.userDefinedID) {
            placedLabelRects.append(
                estimatedEdgeLabelRect(
                    center: routed.labelCenter,
                    labelText: context.labelText,
                    hasExplicitID: context.edge.userDefinedID
                )
            )
        }
        return FlowchartEdgeLayout(
            id: context.edge.id,
            userDefinedID: context.edge.userDefinedID,
            from: context.edge.from,
            to: context.edge.to,
            stroke: context.edge.stroke,
            arrowType: context.edge.arrowType,
            labelText: context.labelText,
            points: routed.points,
            labelCenter: routed.labelCenter,
            isBackEdge: context.isBackEdge
        )
    }

    private static func buildNodeObstacles(from nodeFrames: [String: CGRect]) -> [String: CGRect] {
        nodeFrames.mapValues { frame in
            CGRect(x: frame.minX - 8, y: frame.minY - 8, width: frame.width + 16, height: frame.height + 24)
        }
    }

    private static func intermediateObstacles(
        for edge: DashboardMermaidFlowchartEdge,
        from nodeObstacles: [String: CGRect]
    ) -> [CGRect] {
        nodeObstacles.compactMap { nodeID, rect in
            (nodeID != edge.from && nodeID != edge.to) ? rect : nil
        }
    }

    private static func computeEdgePoints(
        _ context: EdgeRoutingContext,
        obstacles: EdgeObstacles
    ) -> (points: [CGPoint], labelCenter: CGPoint) {
        if context.edge.from == context.edge.to {
            let frame = context.fromFrame
            let start = CGPoint(x: frame.maxX, y: frame.midY - 8)
            let bend1 = CGPoint(x: frame.maxX + 36, y: frame.minY - 20)
            let bend2 = CGPoint(x: frame.midX + 16, y: frame.minY - 28)
            let end = CGPoint(x: frame.midX + 8, y: frame.minY)
            return ([start, bend1, bend2, end], CGPoint(x: frame.maxX + 26, y: frame.minY - 24))
        }

        let (start, end) = edgeEndpoints(for: context)
        let baseOffset: CGFloat = context.parallelOffset * 28 + (context.isBackEdge ? 38 : 0)
        let offsets = candidateOffsets(
            start: start,
            end: end,
            baseOffset: baseOffset,
            context: context,
            obstacles: obstacles
        )

        var bestResult = quadraticCurve(start: start, end: end, offset: baseOffset, direction: context.direction)
        var bestPenalty = CGFloat.greatestFiniteMagnitude

        for offset in offsets {
            let candidate = quadraticCurve(start: start, end: end, offset: offset, direction: context.direction)
            let penalty = routingPenalty(for: candidate, context: context, obstacles: obstacles)
            if penalty == 0 {
                return candidate
            }
            if penalty < bestPenalty {
                bestPenalty = penalty
                bestResult = candidate
            }
        }
        return bestResult
    }

    private static func candidateOffsets(
        start: CGPoint,
        end: CGPoint,
        baseOffset: CGFloat,
        context: EdgeRoutingContext,
        obstacles: EdgeObstacles
    ) -> [CGFloat] {
        let stepSize: CGFloat = 52
        let labelRect = estimatedEdgeLabelRect(
            center: .zero,
            labelText: context.labelText,
            hasExplicitID: context.edge.userDefinedID
        )
        let halfSpan = (context.direction.isHorizontal ? labelRect.height : labelRect.width) / 2 + 12
        let chordMid = context.direction.isHorizontal ? (start.y + end.y) / 2 : (start.x + end.x) / 2
        var maxDisplacement: CGFloat = 0
        for rect in obstacles.intermediateNodeRects + obstacles.placedLabelRects {
            let minCoord = context.direction.isHorizontal ? rect.minY : rect.minX
            let maxCoord = context.direction.isHorizontal ? rect.maxY : rect.maxX
            maxDisplacement = max(maxDisplacement, max(maxCoord - chordMid, chordMid - minCoord) + halfSpan)
        }
        // Bezier midpoint displaces by 0.5 * offset and quarter points by 0.375 * offset.
        let requiredOffset = ceil(maxDisplacement / 0.375) + abs(baseOffset) + stepSize
        let maxSteps = max(6, min(200, Int(ceil(requiredOffset / stepSize))))
        var offsets: [CGFloat] = [baseOffset]
        offsets.reserveCapacity(1 + maxSteps * 2)
        for step in 1...maxSteps {
            let delta = CGFloat(step) * stepSize
            offsets.append(baseOffset + delta)
            offsets.append(baseOffset - delta)
        }
        return offsets
    }

    private static func edgeEndpoints(for context: EdgeRoutingContext) -> (CGPoint, CGPoint) {
        if context.direction.isHorizontal {
            let goingRight = context.toFrame.midX >= context.fromFrame.midX
            let start = CGPoint(
                x: goingRight ? context.fromFrame.maxX : context.fromFrame.minX,
                y: context.fromFrame.midY
            )
            let end = CGPoint(
                x: goingRight ? context.toFrame.minX : context.toFrame.maxX,
                y: context.toFrame.midY
            )
            return (start, end)
        }
        let goingDown = context.toFrame.midY >= context.fromFrame.midY
        let start = CGPoint(
            x: context.fromFrame.midX,
            y: goingDown ? context.fromFrame.maxY : context.fromFrame.minY
        )
        let end = CGPoint(
            x: context.toFrame.midX,
            y: goingDown ? context.toFrame.minY : context.toFrame.maxY
        )
        return (start, end)
    }

    private static func quadraticCurve(
        start: CGPoint,
        end: CGPoint,
        offset: CGFloat,
        direction: FlowchartLayoutDirection
    ) -> (points: [CGPoint], labelCenter: CGPoint) {
        let midX = (start.x + end.x) / 2
        let midY = (start.y + end.y) / 2
        let control =
            direction.isHorizontal
            ? CGPoint(x: midX, y: midY + offset)
            : CGPoint(x: midX + offset, y: midY)
        let labelCenter = CGPoint(
            x: 0.25 * start.x + 0.5 * control.x + 0.25 * end.x,
            y: 0.25 * start.y + 0.5 * control.y + 0.25 * end.y
        )
        return ([start, control, end], labelCenter)
    }

    private static func routingPenalty(
        for candidate: (points: [CGPoint], labelCenter: CGPoint),
        context: EdgeRoutingContext,
        obstacles: EdgeObstacles
    ) -> CGFloat {
        guard context.edge.stroke != "invisible" else { return 0 }
        let labelRect = estimatedEdgeLabelRect(
            center: candidate.labelCenter,
            labelText: context.labelText,
            hasExplicitID: context.edge.userDefinedID
        ).insetBy(dx: -4, dy: -4)

        var penalty: CGFloat = 0
        for nodeRect in obstacles.intermediateNodeRects {
            let overlap = labelRect.intersection(nodeRect)
            if !overlap.isNull && !overlap.isEmpty {
                penalty += overlap.width * overlap.height + 100
            }
            if candidate.points.count == 3 {
                for parameter in [CGFloat(0.25), CGFloat(0.5), CGFloat(0.75)] {
                    let point = quadraticPoint(
                        start: candidate.points[0],
                        control: candidate.points[1],
                        end: candidate.points[2],
                        parameter: parameter
                    )
                    if nodeRect.contains(point) {
                        penalty += 500
                    }
                }
            }
        }
        if context.labelText != nil || context.edge.userDefinedID {
            for placedRect in obstacles.placedLabelRects {
                let overlap = labelRect.intersection(placedRect)
                if !overlap.isNull && !overlap.isEmpty {
                    penalty += overlap.width * overlap.height + 100
                }
            }
        }
        return penalty
    }

    private static func quadraticPoint(
        start: CGPoint,
        control: CGPoint,
        end: CGPoint,
        parameter: CGFloat
    ) -> CGPoint {
        let inverse = 1 - parameter
        return CGPoint(
            x: inverse * inverse * start.x + 2 * inverse * parameter * control.x + parameter * parameter * end.x,
            y: inverse * inverse * start.y + 2 * inverse * parameter * control.y + parameter * parameter * end.y
        )
    }
}
