// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    internal static func buildInitialPixelGeometry(
        for model: DashboardMermaidArchitectureModel,
        coordinates: [String: GridPoint]
    ) -> PlacedGeometry {
        let depths = computeGroupDepths(for: model.groups)
        let boundaryContext = AxisBoundaryContext(
            coordinates: coordinates,
            parentByNode: buildNodeParentMap(model: model),
            groupDepths: depths
        )
        let columnCenters = computeAxisCenters(
            indices: Array(Set(coordinates.values.map(\.column))).sorted(),
            sizes: computeColumnWidths(model: model, coordinates: coordinates),
            baseGap: Constants.horizontalGap,
            extraBoundaryGap: Constants.groupBoundaryExtraHorizontalGap
        ) { leftIndex, rightIndex in
            boundaryCrossingCount(axisA: leftIndex, axisB: rightIndex, isColumn: true, context: boundaryContext)
        }
        let rowCenters = computeAxisCenters(
            indices: Array(Set(coordinates.values.map(\.row))).sorted(),
            sizes: computeRowHeights(model: model, coordinates: coordinates),
            baseGap: Constants.verticalGap,
            extraBoundaryGap: Constants.groupBoundaryExtraVerticalGap
        ) { topIndex, bottomIndex in
            boundaryCrossingCount(axisA: topIndex, axisB: bottomIndex, isColumn: false, context: boundaryContext)
        }

        return PlacedGeometry(
            serviceFrames: buildServiceFrames(
                services: model.services,
                coordinates: coordinates,
                columnCenters: columnCenters,
                rowCenters: rowCenters
            ),
            junctionFrames: buildJunctionFrames(
                junctions: model.junctions,
                coordinates: coordinates,
                columnCenters: columnCenters,
                rowCenters: rowCenters
            ),
            groupFrames: [:],
            groupDepths: depths
        )
    }

    internal static func resolveNestedGroupsAndOverlaps(
        for model: DashboardMermaidArchitectureModel,
        geometry: inout PlacedGeometry
    ) {
        recomputeAllGroupFrames(for: model, geometry: &geometry)

        let maxDepth = geometry.groupDepths.values.max() ?? 0
        var parentLevels: [[String]] = Array(repeating: [], count: maxDepth + 2)
        parentLevels[0] = [""]
        for group in model.groups {
            let depth = geometry.groupDepths[group.id] ?? 0
            parentLevels[depth + 1].append(group.id)
        }

        for level in stride(from: parentLevels.count - 1, through: 0, by: -1) {
            for parentID in parentLevels[level] {
                resolveSiblingOverlaps(inside: parentID, model: model, geometry: &geometry)
                recomputeAllGroupFrames(for: model, geometry: &geometry)
            }
        }
    }

    private static func buildServiceFrames(
        services: [DashboardMermaidArchitectureService],
        coordinates: [String: GridPoint],
        columnCenters: [Int: CGFloat],
        rowCenters: [Int: CGFloat]
    ) -> [String: CGRect] {
        var frames: [String: CGRect] = [:]
        for service in services {
            guard let point = coordinates[service.id],
                let centerX = columnCenters[point.column],
                let centerY = rowCenters[point.row]
            else {
                continue
            }
            let width = serviceFrameWidth(for: service)
            frames[service.id] = CGRect(
                x: centerX - width / 2,
                y: centerY - Constants.serviceHeight / 2,
                width: width,
                height: Constants.serviceHeight
            )
        }
        return frames
    }

    private static func buildJunctionFrames(
        junctions: [DashboardMermaidArchitectureJunction],
        coordinates: [String: GridPoint],
        columnCenters: [Int: CGFloat],
        rowCenters: [Int: CGFloat]
    ) -> [String: CGRect] {
        var frames: [String: CGRect] = [:]
        for junction in junctions {
            guard let point = coordinates[junction.id],
                let centerX = columnCenters[point.column],
                let centerY = rowCenters[point.row]
            else {
                continue
            }
            let size = Constants.junctionSize
            frames[junction.id] = CGRect(
                x: centerX - size / 2,
                y: centerY - size / 2,
                width: size,
                height: size
            )
        }
        return frames
    }

    private static func recomputeAllGroupFrames(
        for model: DashboardMermaidArchitectureModel,
        geometry: inout PlacedGeometry
    ) {
        var computedFrames: [String: CGRect] = [:]
        let groupsDeepestFirst = model.groups.sorted { left, right in
            let leftDepth = geometry.groupDepths[left.id] ?? 0
            let rightDepth = geometry.groupDepths[right.id] ?? 0
            if leftDepth != rightDepth {
                return leftDepth > rightDepth
            }
            let leftIndex = model.groups.firstIndex { $0.id == left.id } ?? 0
            let rightIndex = model.groups.firstIndex { $0.id == right.id } ?? 0
            return leftIndex < rightIndex
        }

        let allNodeMaxX = geometry.serviceFrames.values.map(\.maxX) + geometry.junctionFrames.values.map(\.maxX)
        var emptyFallbackX: CGFloat = allNodeMaxX.max() ?? 0
        if emptyFallbackX > 0 {
            emptyFallbackX += Constants.horizontalGap
        }

        for group in groupsDeepestFirst {
            let childUnion = unionOfDirectChildren(
                groupID: group.id,
                model: model,
                geometry: geometry,
                computedGroups: computedFrames
            )
            computedFrames[group.id] = resolveGroupFrame(
                for: group,
                childUnion: childUnion,
                existingFrame: geometry.groupFrames[group.id],
                emptyFallbackX: &emptyFallbackX
            )
        }
        geometry.groupFrames = computedFrames
    }

    private static func resolveGroupFrame(
        for group: DashboardMermaidArchitectureGroup,
        childUnion: CGRect,
        existingFrame: CGRect?,
        emptyFallbackX: inout CGFloat
    ) -> CGRect {
        let minWidth = groupMinimumWidth(for: group)
        if childUnion.isNull || childUnion.isEmpty {
            if let existingFrame {
                return existingFrame
            }
            let emptyFrame = CGRect(
                x: emptyFallbackX,
                y: 0,
                width: minWidth,
                height: Constants.groupEmptyHeight
            )
            emptyFallbackX = emptyFrame.maxX + Constants.siblingClearance * 2
            return emptyFrame
        }
        let rawWidth = childUnion.width + Constants.groupPaddingHorizontal * 2
        let width = max(minWidth, rawWidth)
        let extraWidth = width - rawWidth
        return CGRect(
            x: childUnion.minX - Constants.groupPaddingHorizontal - extraWidth / 2,
            y: childUnion.minY - Constants.groupHeaderHeight - Constants.groupPaddingTop,
            width: width,
            height: childUnion.height
                + Constants.groupHeaderHeight
                + Constants.groupPaddingTop
                + Constants.groupPaddingBottom
        )
    }

    private static func unionOfDirectChildren(
        groupID: String,
        model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry,
        computedGroups: [String: CGRect]
    ) -> CGRect {
        var childUnion = CGRect.null
        for service in model.services where service.parentID == groupID {
            if let frame = geometry.serviceFrames[service.id] {
                childUnion = childUnion.union(frame)
            }
        }
        for junction in model.junctions where junction.parentID == groupID {
            if let frame = geometry.junctionFrames[junction.id] {
                childUnion = childUnion.union(frame)
            }
        }
        for childGroup in model.groups where childGroup.parentID == groupID {
            if let frame = computedGroups[childGroup.id] {
                childUnion = childUnion.union(frame)
            }
        }
        return childUnion
    }
}
