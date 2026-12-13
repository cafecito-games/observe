// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation

extension ArchitectureLayoutEngine {
    private struct HananState: Hashable {
        let xIndex: Int
        let yIndex: Int
        let direction: Int  // 0 = horizontal, 1 = vertical, 2 = start
    }

    private struct HananStep {
        let deltaX: Int
        let deltaY: Int
        let direction: Int
    }

    private struct HananGrid {
        let xCoords: [CGFloat]
        let yCoords: [CGFloat]
        let blocked: [CGRect]
    }

    private struct HananQueueNode {
        let cost: CGFloat
        let state: HananState
    }

    private struct HananMinHeap {
        private var elements: [HananQueueNode] = []

        var isEmpty: Bool { elements.isEmpty }

        mutating func push(_ node: HananQueueNode) {
            elements.append(node)
            siftUp(from: elements.count - 1)
        }

        mutating func pop() -> HananQueueNode? {
            guard !elements.isEmpty else { return nil }
            let first = elements[0]
            let last = elements.removeLast()
            if !elements.isEmpty {
                elements[0] = last
                siftDown(from: 0)
            }
            return first
        }

        private func isOrderedBefore(_ left: HananQueueNode, _ right: HananQueueNode) -> Bool {
            if abs(left.cost - right.cost) > 1e-6 {
                return left.cost < right.cost
            }
            if left.state.xIndex != right.state.xIndex {
                return left.state.xIndex < right.state.xIndex
            }
            if left.state.yIndex != right.state.yIndex {
                return left.state.yIndex < right.state.yIndex
            }
            return left.state.direction < right.state.direction
        }

        private mutating func siftUp(from index: Int) {
            var child = index
            while child > 0 {
                let parent = (child - 1) / 2
                if isOrderedBefore(elements[child], elements[parent]) {
                    elements.swapAt(child, parent)
                    child = parent
                } else {
                    break
                }
            }
        }

        private mutating func siftDown(from index: Int) {
            var parent = index
            while true {
                let left = parent * 2 + 1
                let right = left + 1
                var smallest = parent
                if left < elements.count && isOrderedBefore(elements[left], elements[smallest]) {
                    smallest = left
                }
                if right < elements.count && isOrderedBefore(elements[right], elements[smallest]) {
                    smallest = right
                }
                if smallest == parent {
                    break
                }
                elements.swapAt(parent, smallest)
                parent = smallest
            }
        }
    }

    /// Finds a deterministic, minimal-bend, obstacle-free orthogonal polyline from `startStub` to
    /// `endStub` on a sparse Hanan visibility grid covering all gap channels and outer perimeters.
    internal static func routeOnHananGrid(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect],
        laneOffset: CGFloat
    ) -> [CGPoint]? {
        let startStub = request.startStub
        let endStub = request.endStub
        let allFrames = obstacles + request.endpointFrames
        let blocked = buildBlockedRects(obstacles: obstacles, endpointFrames: request.endpointFrames)

        let xCoords = buildGridAxis(
            required: [startStub.x, endStub.x],
            spans: allFrames.map { ($0.minX, $0.maxX) },
            laneOffset: laneOffset
        )
        let yCoords = buildGridAxis(
            required: [startStub.y, endStub.y],
            spans: allFrames.map { ($0.minY, $0.maxY) },
            laneOffset: laneOffset
        )

        guard let startXI = nearestIndex(for: startStub.x, in: xCoords),
            let startYI = nearestIndex(for: startStub.y, in: yCoords),
            let endXI = nearestIndex(for: endStub.x, in: xCoords),
            let endYI = nearestIndex(for: endStub.y, in: yCoords)
        else {
            return nil
        }

        let grid = HananGrid(xCoords: xCoords, yCoords: yCoords, blocked: blocked)
        let startState = HananState(xIndex: startXI, yIndex: startYI, direction: 2)
        guard let gridPath = runHananDijkstra(startState: startState, targetX: endXI, targetY: endYI, grid: grid)
        else {
            return nil
        }

        var fullPath: [CGPoint] = [request.start]
        fullPath.append(contentsOf: gridPath)
        fullPath.append(request.end)
        return fullPath
    }

    private static func buildBlockedRects(
        obstacles: [CGRect],
        endpointFrames: [CGRect]
    ) -> [CGRect] {
        var blocked = obstacles.map { $0.insetBy(dx: -4, dy: -4) }
        for frame in endpointFrames {
            let interior = frame.insetBy(dx: 1, dy: 1)
            if !interior.isEmpty {
                blocked.append(interior)
            }
        }
        return blocked
    }

    private static func buildGridAxis(
        required: [CGFloat],
        spans: [(min: CGFloat, max: CGFloat)],
        laneOffset: CGFloat
    ) -> [CGFloat] {
        let clearance: CGFloat = 14
        var values = required
        let allMin = (spans.map(\.min) + required).min() ?? 0
        let allMax = (spans.map(\.max) + required).max() ?? 0
        let perimeterMargin = 26 + laneOffset
        values.append(allMin - perimeterMargin)
        values.append(allMax + perimeterMargin)

        for span in spans {
            values.append(span.min - clearance)
            values.append(span.max + clearance)
        }

        let sortedSpans = spans.sorted { left, right in
            left.min != right.min ? left.min < right.min : left.max < right.max
        }
        var runningMax = sortedSpans.first?.max ?? 0
        for span in sortedSpans.dropFirst() {
            if span.min - runningMax > 4 {
                values.append((runningMax + span.min) / 2)
            }
            runningMax = max(runningMax, span.max)
        }

        return deduplicateSortedAxis(values, preserving: required)
    }

    private static func deduplicateSortedAxis(
        _ rawValues: [CGFloat],
        preserving required: [CGFloat]
    ) -> [CGFloat] {
        let sorted = rawValues.sorted()
        var merged: [CGFloat] = []
        for value in sorted {
            if let last = merged.last, abs(value - last) < 1.0 {
                if required.contains(where: { abs($0 - value) < 0.01 }) {
                    merged[merged.count - 1] = value
                }
                continue
            }
            merged.append(value)
        }
        return merged
    }

    private static func nearestIndex(for target: CGFloat, in axis: [CGFloat]) -> Int? {
        axis.indices.min { abs(axis[$0] - target) < abs(axis[$1] - target) }
    }

    private static func runHananDijkstra(
        startState: HananState,
        targetX: Int,
        targetY: Int,
        grid: HananGrid
    ) -> [CGPoint]? {
        let bendPenalty: CGFloat = 18
        var bestCost: [HananState: CGFloat] = [startState: 0]
        var parent: [HananState: HananState] = [:]
        var heap = HananMinHeap()
        heap.push(HananQueueNode(cost: 0, state: startState))

        let steps = [
            HananStep(deltaX: 1, deltaY: 0, direction: 0),
            HananStep(deltaX: -1, deltaY: 0, direction: 0),
            HananStep(deltaX: 0, deltaY: 1, direction: 1),
            HananStep(deltaX: 0, deltaY: -1, direction: 1),
        ]

        while let current = heap.pop() {
            if let known = bestCost[current.state], current.cost > known + 1e-6 {
                continue
            }
            if current.state.xIndex == targetX && current.state.yIndex == targetY {
                return reconstructHananPath(endState: current.state, parent: parent, grid: grid)
            }

            let fromPoint = CGPoint(x: grid.xCoords[current.state.xIndex], y: grid.yCoords[current.state.yIndex])
            for step in steps {
                let nextX = current.state.xIndex + step.deltaX
                let nextY = current.state.yIndex + step.deltaY
                guard grid.xCoords.indices.contains(nextX), grid.yCoords.indices.contains(nextY) else { continue }
                let toPoint = CGPoint(x: grid.xCoords[nextX], y: grid.yCoords[nextY])
                guard isGridSegmentClear(fromPoint, toPoint, blocked: grid.blocked) else { continue }

                let segmentLength = abs(toPoint.x - fromPoint.x) + abs(toPoint.y - fromPoint.y)
                let turnCost: CGFloat =
                    (current.state.direction != 2 && current.state.direction != step.direction) ? bendPenalty : 0
                let nextCost = current.cost + segmentLength + turnCost
                let nextState = HananState(xIndex: nextX, yIndex: nextY, direction: step.direction)
                if let previousBest = bestCost[nextState], nextCost >= previousBest - 1e-6 {
                    continue
                }
                bestCost[nextState] = nextCost
                parent[nextState] = current.state
                heap.push(HananQueueNode(cost: nextCost, state: nextState))
            }
        }
        return nil
    }

    private static func isGridSegmentClear(
        _ first: CGPoint,
        _ second: CGPoint,
        blocked: [CGRect]
    ) -> Bool {
        let segmentRect = CGRect(
            x: min(first.x, second.x) - 0.5,
            y: min(first.y, second.y) - 0.5,
            width: max(1, abs(second.x - first.x) + 1),
            height: max(1, abs(second.y - first.y) + 1)
        )
        return !blocked.contains(where: { $0.intersects(segmentRect) })
    }

    private static func reconstructHananPath(
        endState: HananState,
        parent: [HananState: HananState],
        grid: HananGrid
    ) -> [CGPoint] {
        var reversed: [CGPoint] = []
        var cursor: HananState? = endState
        while let state = cursor {
            reversed.append(CGPoint(x: grid.xCoords[state.xIndex], y: grid.yCoords[state.yIndex]))
            cursor = parent[state]
        }
        return reversed.reversed()
    }
}
