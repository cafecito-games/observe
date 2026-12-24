// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    internal struct OrthogonalRouteRequest {
        let start: CGPoint
        let startSide: DashboardMermaidArchitectureSide
        let startFrame: CGRect
        let end: CGPoint
        let endSide: DashboardMermaidArchitectureSide
        let endFrame: CGRect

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

        var endpointFrames: [CGRect] {
            [startFrame, endFrame].filter { !$0.isEmpty }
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

    private static func isOutward(
        _ point: CGPoint,
        from stub: CGPoint,
        side: DashboardMermaidArchitectureSide
    ) -> Bool {
        let tolerance: CGFloat = 0.5
        switch side {
        case .right: return point.x >= stub.x - tolerance
        case .left: return point.x <= stub.x + tolerance
        case .bottom: return point.y >= stub.y - tolerance
        case .top: return point.y <= stub.y + tolerance
        }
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
            return tryMixedAxisRoute(request: request, obstacles: obstacles)
        }
        return nil
    }

    private static func tryMixedAxisRoute(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect]
    ) -> [CGPoint]? {
        let startStub = request.startStub
        let endStub = request.endStub
        let corner =
            isHorizontal(request.startSide)
            ? CGPoint(x: endStub.x, y: startStub.y)
            : CGPoint(x: startStub.x, y: endStub.y)

        guard isOutward(corner, from: startStub, side: request.startSide),
            isOutward(corner, from: endStub, side: request.endSide)
        else {
            return nil
        }

        let candidate = [request.start, startStub, corner, endStub, request.end]
        return isRouteClear(candidate, request: request, obstacles: obstacles) ? candidate : nil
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
        return isRouteClear(candidate, request: request, obstacles: obstacles) ? candidate : nil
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
        return isRouteClear(candidate, request: request, obstacles: obstacles) ? candidate : nil
    }

    private static func buildBypassRoute(
        request: OrthogonalRouteRequest,
        obstacles: [CGRect],
        laneIndex: Int
    ) -> [CGPoint] {
        let allFrames = obstacles + request.endpointFrames
        let laneOffset = CGFloat(laneIndex) * Constants.bypassLaneSpacing
        let candidates = bypassCandidates(request: request, allFrames: allFrames, laneOffset: laneOffset)
        for candidate in candidates where isRouteClear(candidate, request: request, obstacles: obstacles) {
            return candidate
        }
        if let hananRoute = routeOnHananGrid(request: request, obstacles: obstacles, laneOffset: laneOffset) {
            return hananRoute
        }
        for candidate in candidates where !interiorSegmentsHitEndpointFrames(candidate, request: request) {
            return candidate
        }
        return candidates.first ?? [request.start, request.end]
    }

    private static func bypassCandidates(
        request: OrthogonalRouteRequest,
        allFrames: [CGRect],
        laneOffset: CGFloat
    ) -> [[CGPoint]] {
        let startStub = request.startStub
        let endStub = request.endStub
        var candidates: [[CGPoint]] = []

        if let gapY = clearVerticalGapMidY(startFrame: request.startFrame, endFrame: request.endFrame) {
            candidates.append(horizontalChannelRoute(request: request, channelY: gapY))
        }
        if let gapX = clearHorizontalGapMidX(startFrame: request.startFrame, endFrame: request.endFrame) {
            candidates.append(verticalChannelRoute(request: request, channelX: gapX))
        }

        let bounds = exteriorBounds(for: allFrames, startStub: startStub, endStub: endStub, laneOffset: laneOffset)
        let preferBelow = request.startSide == .bottom || request.endSide == .bottom
        let horizontalChannels = preferBelow ? [bounds.lowerY, bounds.upperY] : [bounds.upperY, bounds.lowerY]
        let preferLeft = request.startSide == .left || request.endSide == .left
        let verticalChannels = preferLeft ? [bounds.leftX, bounds.rightX] : [bounds.rightX, bounds.leftX]

        let preferHorizontalFirst = isHorizontal(request.startSide) || isHorizontal(request.endSide)
        let horizontalRoutes = horizontalChannels.map { horizontalChannelRoute(request: request, channelY: $0) }
        let verticalRoutes = verticalChannels.map { verticalChannelRoute(request: request, channelX: $0) }
        if preferHorizontalFirst {
            candidates.append(contentsOf: horizontalRoutes)
            candidates.append(contentsOf: verticalRoutes)
        } else {
            candidates.append(contentsOf: verticalRoutes)
            candidates.append(contentsOf: horizontalRoutes)
        }

        appendPerimeterCandidates(
            request: request,
            verticalChannels: verticalChannels,
            horizontalChannels: horizontalChannels,
            into: &candidates
        )
        return candidates
    }

    private static func appendPerimeterCandidates(
        request: OrthogonalRouteRequest,
        verticalChannels: [CGFloat],
        horizontalChannels: [CGFloat],
        into candidates: inout [[CGPoint]]
    ) {
        let startStub = request.startStub
        let endStub = request.endStub
        for sideX in verticalChannels {
            for sideY in horizontalChannels {
                candidates.append([
                    request.start,
                    startStub,
                    CGPoint(x: sideX, y: startStub.y),
                    CGPoint(x: sideX, y: sideY),
                    CGPoint(x: endStub.x, y: sideY),
                    endStub,
                    request.end,
                ])
                candidates.append([
                    request.start,
                    startStub,
                    CGPoint(x: startStub.x, y: sideY),
                    CGPoint(x: sideX, y: sideY),
                    CGPoint(x: sideX, y: endStub.y),
                    endStub,
                    request.end,
                ])
            }
        }
    }

    private struct ExteriorBounds {
        let upperY: CGFloat
        let lowerY: CGFloat
        let leftX: CGFloat
        let rightX: CGFloat
    }

    private static func exteriorBounds(
        for allFrames: [CGRect],
        startStub: CGPoint,
        endStub: CGPoint,
        laneOffset: CGFloat
    ) -> ExteriorBounds {
        let minY = min(startStub.y, endStub.y, allFrames.map(\.minY).min() ?? startStub.y)
        let maxY = max(startStub.y, endStub.y, allFrames.map(\.maxY).max() ?? startStub.y)
        let minX = min(startStub.x, endStub.x, allFrames.map(\.minX).min() ?? startStub.x)
        let maxX = max(startStub.x, endStub.x, allFrames.map(\.maxX).max() ?? startStub.x)
        return ExteriorBounds(
            upperY: minY - 26 - laneOffset,
            lowerY: maxY + 26 + laneOffset,
            leftX: minX - 26 - laneOffset,
            rightX: maxX + 26 + laneOffset
        )
    }

    private static func horizontalChannelRoute(
        request: OrthogonalRouteRequest,
        channelY: CGFloat
    ) -> [CGPoint] {
        let startStub = request.startStub
        let endStub = request.endStub
        return [
            request.start,
            startStub,
            CGPoint(x: startStub.x, y: channelY),
            CGPoint(x: endStub.x, y: channelY),
            endStub,
            request.end,
        ]
    }

    private static func verticalChannelRoute(
        request: OrthogonalRouteRequest,
        channelX: CGFloat
    ) -> [CGPoint] {
        let startStub = request.startStub
        let endStub = request.endStub
        return [
            request.start,
            startStub,
            CGPoint(x: channelX, y: startStub.y),
            CGPoint(x: channelX, y: endStub.y),
            endStub,
            request.end,
        ]
    }

    private static func clearVerticalGapMidY(startFrame: CGRect, endFrame: CGRect) -> CGFloat? {
        guard !startFrame.isEmpty, !endFrame.isEmpty else { return nil }
        if startFrame.maxY + 8 < endFrame.minY {
            return (startFrame.maxY + endFrame.minY) / 2
        }
        if endFrame.maxY + 8 < startFrame.minY {
            return (endFrame.maxY + startFrame.minY) / 2
        }
        return nil
    }

    private static func clearHorizontalGapMidX(startFrame: CGRect, endFrame: CGRect) -> CGFloat? {
        guard !startFrame.isEmpty, !endFrame.isEmpty else { return nil }
        if startFrame.maxX + 8 < endFrame.minX {
            return (startFrame.maxX + endFrame.minX) / 2
        }
        if endFrame.maxX + 8 < startFrame.minX {
            return (endFrame.maxX + startFrame.minX) / 2
        }
        return nil
    }

    private static func isRouteClear(
        _ points: [CGPoint],
        request: OrthogonalRouteRequest,
        obstacles: [CGRect]
    ) -> Bool {
        !polylineHitsObstacles(points, obstacles: obstacles)
            && !interiorSegmentsHitEndpointFrames(points, request: request)
    }
}
