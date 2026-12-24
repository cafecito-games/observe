// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    internal struct PortKey: Hashable {
        let ownerID: String
        let side: DashboardMermaidArchitectureSide
    }

    internal struct ResolvedEndpoint {
        let ownerID: String
        let frame: CGRect
        let referenceCenter: CGPoint
        let side: DashboardMermaidArchitectureSide
        let isGroupBorder: Bool
    }

    internal struct EdgeRoutingState {
        let portUsageCounts: [PortKey: Int]
        let staticObstacles: [CGRect]
        var portUsageCursor: [PortKey: Int] = [:]
        var bypassLaneCount = 0
        var occupiedLabelRects: [CGRect] = []
    }

    internal static func routeEdges(
        for model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry
    ) -> [ArchitectureEdgeLayout] {
        guard !model.edges.isEmpty else { return [] }

        let (resolvedPairs, portUsageCounts) = resolveAllEndpoints(for: model, geometry: geometry)
        var state = EdgeRoutingState(
            portUsageCounts: portUsageCounts,
            staticObstacles: buildStaticObstacles(geometry: geometry)
        )

        var layouts: [ArchitectureEdgeLayout] = []
        layouts.reserveCapacity(model.edges.count)
        for (index, edge) in model.edges.enumerated() {
            let layout = routeSingleEdge(
                edge,
                index: index,
                endpoints: resolvedPairs[index],
                geometry: geometry,
                state: &state
            )
            layouts.append(layout)
        }
        return layouts
    }

    private static func resolveAllEndpoints(
        for model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry
    ) -> (pairs: [(left: ResolvedEndpoint, right: ResolvedEndpoint)], counts: [PortKey: Int]) {
        let parentByNode = buildParentLookup(for: model)
        var pairs: [(left: ResolvedEndpoint, right: ResolvedEndpoint)] = []
        pairs.reserveCapacity(model.edges.count)
        var counts: [PortKey: Int] = [:]

        for edge in model.edges {
            let left = resolveEndpoint(
                id: edge.leftID,
                side: edge.leftSide,
                isGroupModifier: edge.leftGroup,
                parentByNode: parentByNode,
                geometry: geometry
            )
            let right = resolveEndpoint(
                id: edge.rightID,
                side: edge.rightSide,
                isGroupModifier: edge.rightGroup,
                parentByNode: parentByNode,
                geometry: geometry
            )
            pairs.append((left, right))
            counts[PortKey(ownerID: left.ownerID, side: left.side), default: 0] += 1
            counts[PortKey(ownerID: right.ownerID, side: right.side), default: 0] += 1
        }
        return (pairs, counts)
    }

    private static func routeSingleEdge(
        _ edge: DashboardMermaidArchitectureEdge,
        index: Int,
        endpoints: (left: ResolvedEndpoint, right: ResolvedEndpoint),
        geometry: PlacedGeometry,
        state: inout EdgeRoutingState
    ) -> ArchitectureEdgeLayout {
        let leftAnchor = anchorPoint(
            for: endpoints.left,
            counts: state.portUsageCounts,
            cursors: &state.portUsageCursor
        )
        let rightAnchor = anchorPoint(
            for: endpoints.right,
            counts: state.portUsageCounts,
            cursors: &state.portUsageCursor
        )
        let excludedIDs: Set<String> = [edge.leftID, edge.rightID, endpoints.left.ownerID, endpoints.right.ownerID]
        let obstacles = geometry.serviceFrames.compactMap { key, rect in
            excludedIDs.contains(key) ? nil : rect
        }

        let request = OrthogonalRouteRequest(
            start: leftAnchor,
            startSide: endpoints.left.side,
            startFrame: endpoints.left.frame,
            end: rightAnchor,
            endSide: endpoints.right.side,
            endFrame: endpoints.right.frame
        )
        let points = buildOrthogonalPolyline(
            request: request,
            obstacles: obstacles,
            bypassLane: &state.bypassLaneCount
        )
        let labelCenter = computeCollisionFreeLabelCenter(
            for: points,
            staticObstacles: state.staticObstacles,
            occupiedLabels: &state.occupiedLabelRects
        )

        return ArchitectureEdgeLayout(
            id: "\(index):\(edge.selector)",
            selector: edge.selector,
            leftID: edge.leftID,
            rightID: edge.rightID,
            leftSide: edge.leftSide,
            rightSide: edge.rightSide,
            leftArrow: edge.leftArrow,
            rightArrow: edge.rightArrow,
            leftGroup: edge.leftGroup,
            rightGroup: edge.rightGroup,
            labelText: nonEmptyTrimmed(edge.label),
            points: points,
            labelCenter: labelCenter
        )
    }

    private static func buildParentLookup(for model: DashboardMermaidArchitectureModel) -> [String: String] {
        var lookup: [String: String] = [:]
        for service in model.services {
            lookup[service.id] = service.parentID
        }
        for junction in model.junctions {
            lookup[junction.id] = junction.parentID
        }
        return lookup
    }

    private static func resolveEndpoint(
        id: String,
        side: DashboardMermaidArchitectureSide,
        isGroupModifier: Bool,
        parentByNode: [String: String],
        geometry: PlacedGeometry
    ) -> ResolvedEndpoint {
        let nodeFrame = geometry.serviceFrames[id] ?? geometry.junctionFrames[id] ?? geometry.groupFrames[id] ?? .zero
        let nodeCenter = CGPoint(x: nodeFrame.midX, y: nodeFrame.midY)

        if isGroupModifier {
            let parentID = parentByNode[id] ?? ""
            if !parentID.isEmpty, let groupFrame = geometry.groupFrames[parentID] {
                return ResolvedEndpoint(
                    ownerID: "group:\(parentID)",
                    frame: groupFrame,
                    referenceCenter: nodeCenter,
                    side: side,
                    isGroupBorder: true
                )
            }
            if let directGroupFrame = geometry.groupFrames[id] {
                return ResolvedEndpoint(
                    ownerID: "group:\(id)",
                    frame: directGroupFrame,
                    referenceCenter: nodeCenter,
                    side: side,
                    isGroupBorder: true
                )
            }
        }
        return ResolvedEndpoint(
            ownerID: id,
            frame: nodeFrame,
            referenceCenter: nodeCenter,
            side: side,
            isGroupBorder: false
        )
    }

    private static func anchorPoint(
        for endpoint: ResolvedEndpoint,
        counts: [PortKey: Int],
        cursors: inout [PortKey: Int]
    ) -> CGPoint {
        let key = PortKey(ownerID: endpoint.ownerID, side: endpoint.side)
        let total = counts[key] ?? 1
        let slot = cursors[key, default: 0]
        cursors[key] = slot + 1

        let offsetMultiplier = CGFloat(slot) - CGFloat(total - 1) / 2.0
        let rawOffset = offsetMultiplier * Constants.parallelPortSpread
        let frame = endpoint.frame

        switch endpoint.side {
        case .left:
            let baseY = endpoint.isGroupBorder ? clampY(endpoint.referenceCenter.y, in: frame) : frame.midY
            return CGPoint(x: frame.minX, y: clampY(baseY + rawOffset, in: frame))
        case .right:
            let baseY = endpoint.isGroupBorder ? clampY(endpoint.referenceCenter.y, in: frame) : frame.midY
            return CGPoint(x: frame.maxX, y: clampY(baseY + rawOffset, in: frame))
        case .top:
            let baseX = endpoint.isGroupBorder ? clampX(endpoint.referenceCenter.x, in: frame) : frame.midX
            return CGPoint(x: clampX(baseX + rawOffset, in: frame), y: frame.minY)
        case .bottom:
            let baseX = endpoint.isGroupBorder ? clampX(endpoint.referenceCenter.x, in: frame) : frame.midX
            return CGPoint(x: clampX(baseX + rawOffset, in: frame), y: frame.maxY)
        }
    }

    private static func clampX(_ value: CGFloat, in frame: CGRect) -> CGFloat {
        let inset = min(14, frame.width / 4)
        return min(frame.maxX - inset, max(frame.minX + inset, value))
    }

    private static func clampY(_ value: CGFloat, in frame: CGRect) -> CGFloat {
        let inset = min(14, frame.height / 4)
        return min(frame.maxY - inset, max(frame.minY + inset, value))
    }

    private static func buildStaticObstacles(geometry: PlacedGeometry) -> [CGRect] {
        var obstacles: [CGRect] = Array(geometry.serviceFrames.values)
        obstacles.append(contentsOf: geometry.junctionFrames.values)
        for groupFrame in geometry.groupFrames.values {
            obstacles.append(
                CGRect(
                    x: groupFrame.minX,
                    y: groupFrame.minY,
                    width: groupFrame.width,
                    height: Constants.groupHeaderHeight
                )
            )
        }
        return obstacles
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

    internal static func polylineHitsObstacles(_ points: [CGPoint], obstacles: [CGRect]) -> Bool {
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

    internal static func interiorSegmentsHitEndpointFrames(
        _ points: [CGPoint],
        request: OrthogonalRouteRequest
    ) -> Bool {
        guard points.count >= 4 else { return false }
        let startInterior = request.startFrame.insetBy(dx: 1, dy: 1)
        let endInterior = request.endFrame.insetBy(dx: 1, dy: 1)

        if !endInterior.isEmpty && segmentIntersects(points[0], points[1], rect: endInterior) {
            return true
        }
        let lastStart = points[points.count - 2]
        let lastEnd = points[points.count - 1]
        if !startInterior.isEmpty && segmentIntersects(lastStart, lastEnd, rect: startInterior) {
            return true
        }

        let interiors = [startInterior, endInterior].filter { !$0.isEmpty }
        for index in 1..<(points.count - 2) {
            for interior in interiors where segmentIntersects(points[index], points[index + 1], rect: interior) {
                return true
            }
        }
        return false
    }

    private static func segmentIntersects(_ first: CGPoint, _ second: CGPoint, rect: CGRect) -> Bool {
        let segmentRect = CGRect(
            x: min(first.x, second.x),
            y: min(first.y, second.y),
            width: max(1, abs(second.x - first.x)),
            height: max(1, abs(second.y - first.y))
        )
        return rect.intersects(segmentRect)
    }

    internal static func simplifyPolyline(_ points: [CGPoint]) -> [CGPoint] {
        var result: [CGPoint] = []
        for point in points {
            if let last = result.last, hypot(point.x - last.x, point.y - last.y) < 0.5 {
                continue
            }
            while result.count >= 2 {
                let first = result[result.count - 2]
                let middle = result[result.count - 1]
                let deltaOneX = middle.x - first.x
                let deltaOneY = middle.y - first.y
                let deltaTwoX = point.x - middle.x
                let deltaTwoY = point.y - middle.y
                let sameDirection = (deltaOneX * deltaTwoX + deltaOneY * deltaTwoY) >= 0
                let collinearX = abs(deltaOneX) < 0.5 && abs(deltaTwoX) < 0.5
                let collinearY = abs(deltaOneY) < 0.5 && abs(deltaTwoY) < 0.5
                if sameDirection && (collinearX || collinearY) {
                    result.removeLast()
                } else {
                    break
                }
            }
            result.append(point)
        }
        return result
    }
}
