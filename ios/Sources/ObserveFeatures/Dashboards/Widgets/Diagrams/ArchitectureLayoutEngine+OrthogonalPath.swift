// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    internal struct OrthogonalRouteRequest {
        let start: CGPoint
        let startSide: DashboardMermaidArchitectureSide
        let end: CGPoint
        let endSide: DashboardMermaidArchitectureSide

        var startStub: CGPoint {
            let normal = outwardNormal(for: startSide)
            return CGPoint(
                x: start.x + normal.dx * Constants.portStubLength,
                y: start.y + normal.dy * Constants.portStubLength
            )
        }

        var endStub: CGPoint {
            let normal = outwardNormal(for: endSide)
            return CGPoint(
                x: end.x + normal.dx * Constants.portStubLength,
                y: end.y + normal.dy * Constants.portStubLength
            )
        }

        private func outwardNormal(for side: DashboardMermaidArchitectureSide) -> CGVector {
            switch side {
            case .left: return CGVector(dx: -1, dy: 0)
            case .right: return CGVector(dx: 1, dy: 0)
            case .top: return CGVector(dx: 0, dy: -1)
            case .bottom: return CGVector(dx: 0, dy: 1)
            }
        }
    }

    internal static func buildOrthogonalPolyline(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect],
        bypassLane: inout Int
    ) -> [CGPoint] {
        if let direct = tryStandardRoute(request: request, obstacles: obstacles) {
            return simplifyPolyline(direct)
        }
        bypassLane += 1
        let bypass = buildBypassRoute(request: request, obstacles: obstacles, laneIndex: bypassLane)
        return simplifyPolyline(bypass)
    }

    private static func isHorizontal(_ side: DashboardMermaidArchitectureSide) -> Bool {
        side == .left || side == .right
    }

    private static func tryStandardRoute(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect]
    ) -> [CGPoint]? {
        let startHorizontal = isHorizontal(request.startSide)
        let endHorizontal = isHorizontal(request.endSide)
        if startHorizontal && endHorizontal && request.startSide != request.endSide {
            return tryFacingHorizontalRoute(request: request, obstacles: obstacles)
        }
        if !startHorizontal && !endHorizontal && request.startSide != request.endSide {
            return tryFacingVerticalRoute(request: request, obstacles: obstacles)
        }
        if startHorizontal != endHorizontal {
            let startStub = request.startStub
            let endStub = request.endStub
            let corner =
                startHorizontal
                ? CGPoint(x: endStub.x, y: startStub.y)
                : CGPoint(x: startStub.x, y: endStub.y)
            let candidate = [request.start, startStub, corner, endStub, request.end]
            if !polylineHitsObstacles(candidate, obstacles: obstacles) {
                return candidate
            }
        }
        return nil
    }

    private static func tryFacingHorizontalRoute(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect]
    ) -> [CGPoint]? {
        let startStub = request.startStub
        let endStub = request.endStub
        let facing =
            (request.startSide == .right && startStub.x <= endStub.x)
            || (request.startSide == .left && startStub.x >= endStub.x)
        guard facing else { return nil }

        let candidate: [CGPoint]
        if abs(request.start.y - request.end.y) < 1 {
            candidate = [request.start, request.end]
        } else {
            let midX = (startStub.x + endStub.x) / 2
            candidate = [
                request.start,
                startStub,
                CGPoint(x: midX, y: startStub.y),
                CGPoint(x: midX, y: endStub.y),
                endStub,
                request.end,
            ]
        }
        return polylineHitsObstacles(candidate, obstacles: obstacles) ? nil : candidate
    }

    private static func tryFacingVerticalRoute(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect]
    ) -> [CGPoint]? {
        let startStub = request.startStub
        let endStub = request.endStub
        let facing =
            (request.startSide == .bottom && startStub.y <= endStub.y)
            || (request.startSide == .top && startStub.y >= endStub.y)
        guard facing else { return nil }

        let candidate: [CGPoint]
        if abs(request.start.x - request.end.x) < 1 {
            candidate = [request.start, request.end]
        } else {
            let midY = (startStub.y + endStub.y) / 2
            candidate = [
                request.start,
                startStub,
                CGPoint(x: startStub.x, y: midY),
                CGPoint(x: endStub.x, y: midY),
                endStub,
                request.end,
            ]
        }
        return polylineHitsObstacles(candidate, obstacles: obstacles) ? nil : candidate
    }

    private static func buildBypassRoute(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect],
        laneIndex: Int
    ) -> [CGPoint] {
        let startStub = request.startStub
        let endStub = request.endStub
        let laneOffset = CGFloat(laneIndex) * Constants.bypassLaneSpacing
        let routeHorizontally = isHorizontal(request.startSide) || isHorizontal(request.endSide)

        if routeHorizontally {
            let minY = min(startStub.y, endStub.y)
            let maxY = max(startStub.y, endStub.y)
            let spanMinX = min(startStub.x, endStub.x) - 24
            let spanMaxX = max(startStub.x, endStub.x) + 24
            let intervening = obstacles.filter { $0.maxX >= spanMinX && $0.minX <= spanMaxX }
            let upperBoundY = min(minY, intervening.map(\.minY).min() ?? minY) - 26 - laneOffset
            let lowerBoundY = max(maxY, intervening.map(\.maxY).max() ?? maxY) + 26 + laneOffset
            let channelY = (request.startSide == .bottom || request.endSide == .bottom) ? lowerBoundY : upperBoundY
            return [
                request.start,
                startStub,
                CGPoint(x: startStub.x, y: channelY),
                CGPoint(x: endStub.x, y: channelY),
                endStub,
                request.end,
            ]
        }

        let minX = min(startStub.x, endStub.x)
        let maxX = max(startStub.x, endStub.x)
        let spanMinY = min(startStub.y, endStub.y) - 24
        let spanMaxY = max(startStub.y, endStub.y) + 24
        let intervening = obstacles.filter { $0.maxY >= spanMinY && $0.minY <= spanMaxY }
        let rightBoundX = max(maxX, intervening.map(\.maxX).max() ?? maxX) + 26 + laneOffset
        let leftBoundX = min(minX, intervening.map(\.minX).min() ?? minX) - 26 - laneOffset
        let channelX = (request.startSide == .left || request.endSide == .left) ? leftBoundX : rightBoundX
        return [
            request.start,
            startStub,
            CGPoint(x: channelX, y: startStub.y),
            CGPoint(x: channelX, y: endStub.y),
            endStub,
            request.end,
        ]
    }

    private static func polylineHitsObstacles(_ points: [CGPoint], obstacles: [CGRect]) -> Bool {
        guard points.count >= 2, !obstacles.isEmpty else { return false }
        for index in 0..<(points.count - 1) {
            let segmentRect = CGRect(
                x: min(points[index].x, points[index + 1].x) - 2,
                y: min(points[index].y, points[index + 1].y) - 2,
                width: abs(points[index + 1].x - points[index].x) + 4,
                height: abs(points[index + 1].y - points[index].y) + 4
            )
            if obstacles.contains(where: { $0.insetBy(dx: -4, dy: -4).intersects(segmentRect) }) {
                return true
            }
        }
        return false
    }

    private static func simplifyPolyline(_ points: [CGPoint]) -> [CGPoint] {
        var result: [CGPoint] = []
        for point in points {
            if let last = result.last, hypot(point.x - last.x, point.y - last.y) < 0.5 {
                continue
            }
            while result.count >= 2 {
                let first = result[result.count - 2]
                let middle = result[result.count - 1]
                let collinearX = abs(first.x - middle.x) < 0.5 && abs(middle.x - point.x) < 0.5
                let collinearY = abs(first.y - middle.y) < 0.5 && abs(middle.y - point.y) < 0.5
                if collinearX || collinearY {
                    result.removeLast()
                } else {
                    break
                }
            }
            result.append(point)
        }
        return result
    }

    internal static func computeCollisionFreeLabelCenter(
        for points: [CGPoint],
        staticObstacles: [CGRect],
        occupiedLabels: inout [CGRect]
    ) -> CGPoint {
        guard points.count >= 2 else {
            return points.first ?? .zero
        }
        let segmentRange = points.count >= 4 ? 1..<(points.count - 2) : 0..<(points.count - 1)
        var bestIndex = segmentRange.lowerBound
        var bestLength: CGFloat = -1
        for index in segmentRange {
            let length = hypot(points[index + 1].x - points[index].x, points[index + 1].y - points[index].y)
            if length > bestLength {
                bestLength = length
                bestIndex = index
            }
        }

        let start = points[bestIndex]
        let end = points[bestIndex + 1]
        let midpoint = CGPoint(x: (start.x + end.x) / 2, y: (start.y + end.y) / 2)
        let isHorizontalSegment = abs(end.x - start.x) >= abs(end.y - start.y)

        for offset in [CGFloat(0), -24, 24, -48, 48, -72, 72] {
            let candidate =
                isHorizontalSegment
                ? CGPoint(x: midpoint.x, y: midpoint.y + offset)
                : CGPoint(x: midpoint.x + offset, y: midpoint.y)
            let rect = labelRect(centeredAt: candidate)
            let hitsStatic = staticObstacles.contains(where: { $0.intersects(rect) })
            let hitsLabel = occupiedLabels.contains(where: { $0.intersects(rect) })
            if !hitsStatic && !hitsLabel {
                occupiedLabels.append(rect)
                return candidate
            }
        }
        occupiedLabels.append(labelRect(centeredAt: midpoint))
        return midpoint
    }

    private static func labelRect(centeredAt center: CGPoint) -> CGRect {
        CGRect(
            x: center.x - Constants.labelCollisionHalfWidth,
            y: center.y - Constants.labelCollisionHalfHeight,
            width: Constants.labelCollisionHalfWidth * 2,
            height: Constants.labelCollisionHalfHeight * 2
        )
    }
}
