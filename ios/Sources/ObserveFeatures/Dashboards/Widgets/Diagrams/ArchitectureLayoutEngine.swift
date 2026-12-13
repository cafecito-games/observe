// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Pure, deterministic layout solver for Mermaid `architecture-beta` / `architecture` models.
///
/// Layout coordinates, service card frames, nested group bounds, junction centers, and orthogonal
/// edge paths depend strictly on `DashboardMermaidArchitectureModel` structure—never on live
/// telemetry readings or severity states—so refreshing metrics never causes layout shifts.
public enum ArchitectureLayoutEngine: Sendable {
    internal enum Constants {
        static let serviceMinWidth: CGFloat = 156
        static let serviceMaxWidth: CGFloat = 212
        static let serviceHeight: CGFloat = 86
        static let junctionSize: CGFloat = 14

        static let horizontalGap: CGFloat = 104
        static let verticalGap: CGFloat = 92
        static let groupBoundaryExtraHorizontalGap: CGFloat = 40
        static let groupBoundaryExtraVerticalGap: CGFloat = 56

        static let groupPaddingHorizontal: CGFloat = 24
        static let groupHeaderHeight: CGFloat = 40
        static let groupPaddingTop: CGFloat = 14
        static let groupPaddingBottom: CGFloat = 22
        static let groupMinWidth: CGFloat = 220
        static let groupEmptyHeight: CGFloat = 104
        static let siblingClearance: CGFloat = 24

        static let portStubLength: CGFloat = 22
        static let parallelPortSpread: CGFloat = 18
        static let bypassLaneSpacing: CGFloat = 26
        static let labelCollisionHalfWidth: CGFloat = 56
        static let labelCollisionHalfHeight: CGFloat = 16

        static let outerMargin: CGFloat = 32
        static let titleBannerHeight: CGFloat = 32
        static let minCanvasWidth: CGFloat = 260
        static let minCanvasHeight: CGFloat = 160
    }

    internal struct GridPoint: Hashable, Sendable {
        let column: Int
        let row: Int
    }

    internal struct PlacedGeometry {
        var serviceFrames: [String: CGRect]
        var junctionFrames: [String: CGRect]
        var groupFrames: [String: CGRect]
        var groupDepths: [String: Int]
    }

    internal struct CanvasMetadata {
        let title: String?
        let accTitle: String?
        let accDescr: String?
    }

    /// Computes a deterministic, non-overlapping layout for `model`.
    public static func layout(_ model: DashboardMermaidArchitectureModel) -> ArchitectureLayout {
        let metadata = CanvasMetadata(
            title: nonEmptyTrimmed(model.title),
            accTitle: nonEmptyTrimmed(model.accTitle),
            accDescr: nonEmptyTrimmed(model.accDescr)
        )
        let gridCoordinates = assignGridCoordinates(for: model)
        var geometry = buildInitialPixelGeometry(for: model, coordinates: gridCoordinates)
        resolveNestedGroupsAndOverlaps(for: model, geometry: &geometry)

        let rawEdges = routeEdges(for: model, geometry: geometry)
        return normalizeToCanvas(
            model: model,
            geometry: geometry,
            edges: rawEdges,
            metadata: metadata
        )
    }

    internal static func nonEmptyTrimmed(_ raw: String) -> String? {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    internal static func portAnchors(for frame: CGRect) -> [DashboardMermaidArchitectureSide: CGPoint] {
        [
            .left: CGPoint(x: frame.minX, y: frame.midY),
            .right: CGPoint(x: frame.maxX, y: frame.midY),
            .top: CGPoint(x: frame.midX, y: frame.minY),
            .bottom: CGPoint(x: frame.midX, y: frame.maxY),
        ]
    }

    internal static func serviceFrameWidth(for service: DashboardMermaidArchitectureService) -> CGFloat {
        let displayLabel = service.label.isEmpty ? service.id : service.label
        let estimated = 72 + CGFloat(displayLabel.count) * 7.2
        return min(Constants.serviceMaxWidth, max(Constants.serviceMinWidth, estimated))
    }

    internal static func groupMinimumWidth(for group: DashboardMermaidArchitectureGroup) -> CGFloat {
        let displayLabel = group.label.isEmpty ? group.id : group.label
        let estimated = 136 + CGFloat(displayLabel.count) * 7.4
        return max(Constants.groupMinWidth, estimated)
    }

    internal static func computeGroupDepths(for groups: [DashboardMermaidArchitectureGroup]) -> [String: Int] {
        let parentByGroup = Dictionary(uniqueKeysWithValues: groups.map { ($0.id, $0.parentID) })
        var depths: [String: Int] = [:]
        for group in groups {
            var depth = 0
            var currentParent = group.parentID
            var seen: Set<String> = [group.id]
            while !currentParent.isEmpty, !seen.contains(currentParent) {
                seen.insert(currentParent)
                depth += 1
                currentParent = parentByGroup[currentParent] ?? ""
            }
            depths[group.id] = depth
        }
        return depths
    }
}

extension ArchitectureLayoutEngine {
    internal static func normalizeToCanvas(
        model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry,
        edges: [ArchitectureEdgeLayout],
        metadata: CanvasMetadata
    ) -> ArchitectureLayout {
        let contentBounds = computeContentBounds(geometry: geometry, edges: edges)
        let topOffset =
            metadata.title != nil ? Constants.outerMargin + Constants.titleBannerHeight : Constants.outerMargin
        let shift: CGVector =
            (contentBounds.isNull || contentBounds.isEmpty)
            ? CGVector(dx: Constants.outerMargin, dy: topOffset)
            : CGVector(dx: Constants.outerMargin - contentBounds.minX, dy: topOffset - contentBounds.minY)

        let groups = buildNormalizedGroups(model: model, geometry: geometry, shift: shift)
        let services = buildNormalizedServices(model: model, geometry: geometry, shift: shift)
        let junctions = buildNormalizedJunctions(model: model, geometry: geometry, shift: shift)
        let shiftedEdges = shiftEdges(edges, by: shift)

        let canvasSize: CGSize
        if contentBounds.isNull || contentBounds.isEmpty {
            canvasSize = CGSize(width: Constants.minCanvasWidth, height: Constants.minCanvasHeight)
        } else {
            canvasSize = CGSize(
                width: ceil(max(Constants.minCanvasWidth, contentBounds.width + Constants.outerMargin * 2)),
                height: ceil(max(Constants.minCanvasHeight, contentBounds.height + topOffset + Constants.outerMargin))
            )
        }

        return ArchitectureLayout(
            title: metadata.title,
            accTitle: metadata.accTitle,
            accDescr: metadata.accDescr,
            groups: groups,
            services: services,
            junctions: junctions,
            edges: shiftedEdges,
            canvasSize: canvasSize
        )
    }

    private static func buildNormalizedGroups(
        model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry,
        shift: CGVector
    ) -> [ArchitectureGroupLayout] {
        let ordered = model.groups.sorted { left, right in
            let leftDepth = geometry.groupDepths[left.id] ?? 0
            let rightDepth = geometry.groupDepths[right.id] ?? 0
            if leftDepth != rightDepth {
                return leftDepth < rightDepth
            }
            let leftIndex = model.groups.firstIndex { $0.id == left.id } ?? 0
            let rightIndex = model.groups.firstIndex { $0.id == right.id } ?? 0
            return leftIndex < rightIndex
        }
        return ordered.compactMap { group in
            guard let rawFrame = geometry.groupFrames[group.id] else { return nil }
            let shifted = rawFrame.offsetBy(dx: shift.dx, dy: shift.dy)
            let header = CGRect(
                x: shifted.minX,
                y: shifted.minY,
                width: shifted.width,
                height: Constants.groupHeaderHeight
            )
            return ArchitectureGroupLayout(
                id: group.id,
                label: group.label.isEmpty ? group.id : group.label,
                icon: group.icon,
                parentID: group.parentID,
                depth: geometry.groupDepths[group.id] ?? 0,
                frame: shifted,
                headerFrame: header
            )
        }
    }

    private static func buildNormalizedServices(
        model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry,
        shift: CGVector
    ) -> [ArchitectureServiceLayout] {
        model.services.compactMap { service in
            guard let rawFrame = geometry.serviceFrames[service.id] else { return nil }
            let shifted = rawFrame.offsetBy(dx: shift.dx, dy: shift.dy)
            return ArchitectureServiceLayout(
                id: service.id,
                label: service.label.isEmpty ? service.id : service.label,
                icon: service.icon,
                iconText: service.iconText,
                parentID: service.parentID,
                frame: shifted,
                portAnchors: portAnchors(for: shifted)
            )
        }
    }

    private static func buildNormalizedJunctions(
        model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry,
        shift: CGVector
    ) -> [ArchitectureJunctionLayout] {
        model.junctions.compactMap { junction in
            guard let rawFrame = geometry.junctionFrames[junction.id] else { return nil }
            let shifted = rawFrame.offsetBy(dx: shift.dx, dy: shift.dy)
            return ArchitectureJunctionLayout(
                id: junction.id,
                parentID: junction.parentID,
                center: CGPoint(x: shifted.midX, y: shifted.midY),
                frame: shifted
            )
        }
    }

    private static func shiftEdges(
        _ edges: [ArchitectureEdgeLayout],
        by shift: CGVector
    ) -> [ArchitectureEdgeLayout] {
        edges.map { edge in
            ArchitectureEdgeLayout(
                id: edge.id,
                selector: edge.selector,
                leftID: edge.leftID,
                rightID: edge.rightID,
                leftSide: edge.leftSide,
                rightSide: edge.rightSide,
                leftArrow: edge.leftArrow,
                rightArrow: edge.rightArrow,
                leftGroup: edge.leftGroup,
                rightGroup: edge.rightGroup,
                labelText: edge.labelText,
                points: edge.points.map { CGPoint(x: $0.x + shift.dx, y: $0.y + shift.dy) },
                labelCenter: CGPoint(x: edge.labelCenter.x + shift.dx, y: edge.labelCenter.y + shift.dy)
            )
        }
    }

    private static func computeContentBounds(
        geometry: PlacedGeometry,
        edges: [ArchitectureEdgeLayout]
    ) -> CGRect {
        var bounds = CGRect.null
        for frame in geometry.groupFrames.values {
            bounds = bounds.union(frame)
        }
        for frame in geometry.serviceFrames.values {
            bounds = bounds.union(frame)
        }
        for frame in geometry.junctionFrames.values {
            bounds = bounds.union(frame)
        }
        for edge in edges {
            for point in edge.points {
                bounds = bounds.union(CGRect(x: point.x - 10, y: point.y - 10, width: 20, height: 20))
            }
            let pillRect = CGRect(
                x: edge.labelCenter.x - Constants.labelCollisionHalfWidth,
                y: edge.labelCenter.y - Constants.labelCollisionHalfHeight,
                width: Constants.labelCollisionHalfWidth * 2,
                height: Constants.labelCollisionHalfHeight * 2
            )
            bounds = bounds.union(pillRect)
        }
        return bounds
    }
}
