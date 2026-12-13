// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension StateDiagramLayoutEngine {
    private struct TransitionRoutingContext {
        let index: Int
        let transition: DashboardMermaidStateTransition
        let fromFrame: CGRect
        let toFrame: CGRect
        let isBackEdge: Bool
        let parallelSlotIndex: Int
        let parallelSlotCount: Int
        let direction: StateDiagramLayoutDirection
        let labelText: String?
    }

    private struct TransitionObstacles {
        let intermediateNodeRects: [CGRect]
        let placedLabelRects: [CGRect]
    }

    /// Estimates the fixed bounding rectangle reserved at a transition's label anchor for its
    /// optional text label and live metric pill so metric updates never cause layout shift.
    public static func estimatedTransitionLabelRect(
        center: CGPoint,
        labelText: String?
    ) -> CGRect {
        let characterCount = (labelText?.count ?? 0) + 12
        let width = max(112, CGFloat(characterCount) * 7.0 + 24)
        let height: CGFloat = 30
        return CGRect(
            x: center.x - width / 2,
            y: center.y - height / 2,
            width: width,
            height: height
        )
    }

    internal static func routeTransitions(
        model: DashboardMermaidStateModel,
        index: HierarchyIndex,
        stateFrames: [String: CGRect],
        rootDirection: StateDiagramLayoutDirection
    ) -> [StateTransitionLayout] {
        let allStateIDs = model.states.map(\.id)
        let globalEdges = model.transitions.map { DirectedEdge(from: $0.from, to: $0.to) }
        let backEdgeIndices = detectBackEdges(nodeIDs: allStateIDs, edges: globalEdges)

        var pairCounts: [PairKey: Int] = [:]
        for transition in model.transitions {
            pairCounts[PairKey(transition.from, transition.to), default: 0] += 1
        }
        let nodeObstacles = buildNodeObstacles(from: stateFrames)
        var pairCursor: [PairKey: Int] = [:]
        var placedLabelRects: [CGRect] = []

        return model.transitions.enumerated().compactMap { transitionIndex, transition -> StateTransitionLayout? in
            guard let fromFrame = stateFrames[transition.from], let toFrame = stateFrames[transition.to] else {
                return nil
            }
            let pairKey = PairKey(transition.from, transition.to)
            let slotIndex = pairCursor[pairKey] ?? 0
            pairCursor[pairKey] = slotIndex + 1
            let slotCount = pairCounts[pairKey] ?? 1
            let trimmedLabel = transition.label.trimmingCharacters(in: .whitespacesAndNewlines)
            let normalizedLabel = trimmedLabel.isEmpty ? nil : trimmedLabel
            let effectiveDirection = resolveTransitionDirection(
                transition: transition,
                index: index,
                rootDirection: rootDirection
            )

            let context = TransitionRoutingContext(
                index: transitionIndex,
                transition: transition,
                fromFrame: fromFrame,
                toFrame: toFrame,
                isBackEdge: backEdgeIndices.contains(transitionIndex),
                parallelSlotIndex: slotIndex,
                parallelSlotCount: slotCount,
                direction: effectiveDirection,
                labelText: normalizedLabel
            )
            return routeSingleTransition(
                context: context,
                index: index,
                nodeObstacles: nodeObstacles,
                placedLabelRects: &placedLabelRects
            )
        }
    }

    private static func resolveTransitionDirection(
        transition: DashboardMermaidStateTransition,
        index: HierarchyIndex,
        rootDirection: StateDiagramLayoutDirection
    ) -> StateDiagramLayoutDirection {
        guard let fromNode = index.stateByID[transition.from],
            let toNode = index.stateByID[transition.to],
            fromNode.parentID == toNode.parentID,
            !fromNode.parentID.isEmpty
        else {
            return rootDirection
        }
        if let region = index.regionByID[fromNode.parentID], !region.direction.isEmpty {
            return StateDiagramLayoutDirection(rawDirection: region.direction)
        }
        if let composite = index.stateByID[fromNode.parentID], !composite.direction.isEmpty {
            return StateDiagramLayoutDirection(rawDirection: composite.direction)
        }
        if let region = index.regionByID[fromNode.parentID] {
            let parentDirection = index.stateByID[region.parentID]?.direction ?? ""
            if !parentDirection.isEmpty {
                return StateDiagramLayoutDirection(rawDirection: parentDirection)
            }
        }
        return rootDirection
    }

    private static func routeSingleTransition(
        context: TransitionRoutingContext,
        index: HierarchyIndex,
        nodeObstacles: [String: CGRect],
        placedLabelRects: inout [CGRect]
    ) -> StateTransitionLayout {
        let obstacles = TransitionObstacles(
            intermediateNodeRects: intermediateObstacles(
                for: context.transition,
                index: index,
                nodeObstacles: nodeObstacles
            ),
            placedLabelRects: placedLabelRects
        )
        let isSelfLoop = context.transition.from == context.transition.to
        let routed =
            isSelfLoop
            ? routeSelfLoop(context: context, obstacles: obstacles)
            : routeDistinctEndpointTransition(context: context, obstacles: obstacles)

        placedLabelRects.append(
            estimatedTransitionLabelRect(center: routed.labelCenter, labelText: context.labelText)
        )

        return StateTransitionLayout(
            id: "\(context.index):\(context.transition.selector)",
            selector: context.transition.selector,
            from: context.transition.from,
            to: context.transition.to,
            fromDisplay: context.transition.fromDisplay,
            toDisplay: context.transition.toDisplay,
            labelText: context.labelText,
            points: routed.points,
            labelCenter: routed.labelCenter,
            isBackEdge: context.isBackEdge && !isSelfLoop,
            isSelfLoop: isSelfLoop,
            parallelSlotIndex: context.parallelSlotIndex,
            parallelSlotCount: context.parallelSlotCount
        )
    }

    private static func buildNodeObstacles(from stateFrames: [String: CGRect]) -> [String: CGRect] {
        stateFrames.mapValues { frame in
            frame.insetBy(dx: -8, dy: -8)
        }
    }

    private static func intermediateObstacles(
        for transition: DashboardMermaidStateTransition,
        index: HierarchyIndex,
        nodeObstacles: [String: CGRect]
    ) -> [CGRect] {
        var excluded: Set<String> = [transition.from, transition.to]
        excluded.formUnion(index.ancestorStateIDs(of: transition.from))
        excluded.formUnion(index.ancestorStateIDs(of: transition.to))
        if index.stateByID[transition.from]?.kind == .composite {
            excluded.formUnion(index.descendantStateIDs(of: transition.from))
        }
        if index.stateByID[transition.to]?.kind == .composite {
            excluded.formUnion(index.descendantStateIDs(of: transition.to))
        }
        return nodeObstacles.compactMap { stateID, rect in
            excluded.contains(stateID) ? nil : rect
        }
    }

    private static func routeSelfLoop(
        context: TransitionRoutingContext,
        obstacles: TransitionObstacles
    ) -> (points: [CGPoint], labelCenter: CGPoint) {
        let frame = context.fromFrame
        let baseReach: CGFloat = 46 + CGFloat(context.parallelSlotIndex) * 58
        let verticalSpread: CGFloat = min(22, max(12, frame.height * 0.28))
        let labelHalfWidth = estimatedTransitionLabelRect(center: .zero, labelText: context.labelText).width / 2

        for attempt in 0..<12 {
            let reach = baseReach + CGFloat(attempt) * 44
            let start = CGPoint(x: frame.maxX, y: frame.midY - verticalSpread)
            let control1 = CGPoint(x: frame.maxX + reach, y: frame.midY - verticalSpread - 24)
            let control2 = CGPoint(x: frame.maxX + reach, y: frame.midY + verticalSpread + 24)
            let end = CGPoint(x: frame.maxX, y: frame.midY + verticalSpread)
            let labelCenter = CGPoint(
                x: frame.maxX + reach * 0.78 + labelHalfWidth + 8,
                y: frame.midY
            )
            let labelRect = estimatedTransitionLabelRect(center: labelCenter, labelText: context.labelText)
                .insetBy(dx: -4, dy: -4)
            let collides = (obstacles.intermediateNodeRects + obstacles.placedLabelRects).contains { rect in
                labelRect.intersects(rect)
            }
            if !collides || attempt == 11 {
                return ([start, control1, control2, end], labelCenter)
            }
        }
        let fallbackStart = CGPoint(x: frame.maxX, y: frame.midY - verticalSpread)
        let fallbackEnd = CGPoint(x: frame.maxX, y: frame.midY + verticalSpread)
        let fallbackLabel = CGPoint(x: frame.maxX + baseReach + labelHalfWidth + 8, y: frame.midY)
        return (
            [
                fallbackStart,
                CGPoint(x: frame.maxX + baseReach, y: frame.midY - verticalSpread - 24),
                CGPoint(x: frame.maxX + baseReach, y: frame.midY + verticalSpread + 24),
                fallbackEnd,
            ],
            fallbackLabel
        )
    }

    private static func routeDistinctEndpointTransition(
        context: TransitionRoutingContext,
        obstacles: TransitionObstacles
    ) -> (points: [CGPoint], labelCenter: CGPoint) {
        let (start, end) = transitionEndpoints(for: context)
        let parallelOffset =
            CGFloat(context.parallelSlotIndex) - CGFloat(context.parallelSlotCount - 1) / 2.0
        let parallelSpread: CGFloat = context.direction.isHorizontal ? 76 : 132
        let baseOffset = parallelOffset * parallelSpread + (context.isBackEdge ? 72 : 0)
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
        context: TransitionRoutingContext,
        obstacles: TransitionObstacles
    ) -> [CGFloat] {
        let stepSize: CGFloat = 56
        let labelRect = estimatedTransitionLabelRect(center: .zero, labelText: context.labelText)
        let halfSpan = (context.direction.isHorizontal ? labelRect.height : labelRect.width) / 2 + 16
        let chordMid = context.direction.isHorizontal ? (start.y + end.y) / 2 : (start.x + end.x) / 2

        var maxDisplacement: CGFloat = 0
        for rect in obstacles.intermediateNodeRects + obstacles.placedLabelRects {
            let minCoord = context.direction.isHorizontal ? rect.minY : rect.minX
            let maxCoord = context.direction.isHorizontal ? rect.maxY : rect.maxX
            maxDisplacement = max(maxDisplacement, max(maxCoord - chordMid, chordMid - minCoord) + halfSpan)
        }
        // Bezier midpoint displaces by 0.5 * offset and quarter points by 0.375 * offset.
        let requiredOffset = ceil(maxDisplacement / 0.375) + abs(baseOffset) + stepSize
        let maxSteps = max(8, min(220, Int(ceil(requiredOffset / stepSize))))

        var offsets: [CGFloat] = [baseOffset]
        offsets.reserveCapacity(1 + maxSteps * 2)
        for step in 1...maxSteps {
            let delta = CGFloat(step) * stepSize
            offsets.append(baseOffset + delta)
            offsets.append(baseOffset - delta)
        }
        return offsets
    }

    private static func transitionEndpoints(for context: TransitionRoutingContext) -> (CGPoint, CGPoint) {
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
        direction: StateDiagramLayoutDirection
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
        context: TransitionRoutingContext,
        obstacles: TransitionObstacles
    ) -> CGFloat {
        let labelRect = estimatedTransitionLabelRect(
            center: candidate.labelCenter,
            labelText: context.labelText
        ).insetBy(dx: -4, dy: -4)

        var penalty: CGFloat = 0
        for nodeRect in obstacles.intermediateNodeRects {
            let overlap = labelRect.intersection(nodeRect)
            if !overlap.isNull && !overlap.isEmpty {
                penalty += overlap.width * overlap.height + 120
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
        for placedRect in obstacles.placedLabelRects {
            let overlap = labelRect.intersection(placedRect)
            if !overlap.isNull && !overlap.isEmpty {
                penalty += overlap.width * overlap.height + 120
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
