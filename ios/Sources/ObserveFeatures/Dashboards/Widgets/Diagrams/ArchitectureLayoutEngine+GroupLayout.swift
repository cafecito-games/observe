// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    private struct AxisBoundaryContext {
        let coordinates: [String: GridPoint]
        let parentByNode: [String: String]
        let groupDepths: [String: Int]
    }

    private enum SiblingItem {
        case group(String)
        case service(String)
        case junction(String)
    }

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
            let minWidth = groupMinimumWidth(for: group)
            if childUnion.isNull || childUnion.isEmpty {
                let emptyFrame = CGRect(
                    x: emptyFallbackX,
                    y: 0,
                    width: minWidth,
                    height: Constants.groupEmptyHeight
                )
                computedFrames[group.id] = emptyFrame
                emptyFallbackX = emptyFrame.maxX + Constants.siblingClearance * 2
            } else {
                let rawWidth = childUnion.width + Constants.groupPaddingHorizontal * 2
                let width = max(minWidth, rawWidth)
                let extraWidth = width - rawWidth
                computedFrames[group.id] = CGRect(
                    x: childUnion.minX - Constants.groupPaddingHorizontal - extraWidth / 2,
                    y: childUnion.minY - Constants.groupHeaderHeight - Constants.groupPaddingTop,
                    width: width,
                    height: childUnion.height
                        + Constants.groupHeaderHeight
                        + Constants.groupPaddingTop
                        + Constants.groupPaddingBottom
                )
            }
        }
        geometry.groupFrames = computedFrames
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

    private static func resolveSiblingOverlaps(
        inside parentID: String,
        model: DashboardMermaidArchitectureModel,
        geometry: inout PlacedGeometry
    ) {
        let items: [SiblingItem] =
            model.groups.filter { $0.parentID == parentID }.map { .group($0.id) }
            + model.services.filter { $0.parentID == parentID }.map { .service($0.id) }
            + model.junctions.filter { $0.parentID == parentID }.map { .junction($0.id) }

        guard items.count >= 2 else { return }

        let maxPasses = items.count * 2
        for _ in 0..<maxPasses {
            var shiftedAny = false
            for firstIndex in 0..<(items.count - 1) {
                for secondIndex in (firstIndex + 1)..<items.count {
                    guard let firstFrame = frame(for: items[firstIndex], in: geometry),
                        let secondFrame = frame(for: items[secondIndex], in: geometry)
                    else {
                        continue
                    }
                    let halfClearance = -Constants.siblingClearance / 2
                    let expandedFirst = firstFrame.insetBy(dx: halfClearance, dy: halfClearance)
                    let expandedSecond = secondFrame.insetBy(dx: halfClearance, dy: halfClearance)
                    guard expandedFirst.intersects(expandedSecond) else { continue }

                    let shiftRight = (firstFrame.maxX + Constants.siblingClearance) - secondFrame.minX
                    let shiftDown = (firstFrame.maxY + Constants.siblingClearance) - secondFrame.minY
                    let delta: CGVector =
                        shiftRight <= shiftDown
                        ? CGVector(dx: max(Constants.siblingClearance, shiftRight), dy: 0)
                        : CGVector(dx: 0, dy: max(Constants.siblingClearance, shiftDown))

                    shiftSubtree(items[secondIndex], by: delta, model: model, geometry: &geometry)
                    shiftedAny = true
                }
            }
            if !shiftedAny {
                break
            }
        }
    }

    private static func frame(for item: SiblingItem, in geometry: PlacedGeometry) -> CGRect? {
        switch item {
        case .group(let id): return geometry.groupFrames[id]
        case .service(let id): return geometry.serviceFrames[id]
        case .junction(let id): return geometry.junctionFrames[id]
        }
    }

    private static func shiftSubtree(
        _ item: SiblingItem,
        by delta: CGVector,
        model: DashboardMermaidArchitectureModel,
        geometry: inout PlacedGeometry
    ) {
        switch item {
        case .service(let id):
            if let existing = geometry.serviceFrames[id] {
                geometry.serviceFrames[id] = existing.offsetBy(dx: delta.dx, dy: delta.dy)
            }
        case .junction(let id):
            if let existing = geometry.junctionFrames[id] {
                geometry.junctionFrames[id] = existing.offsetBy(dx: delta.dx, dy: delta.dy)
            }
        case .group(let groupID):
            if let existing = geometry.groupFrames[groupID] {
                geometry.groupFrames[groupID] = existing.offsetBy(dx: delta.dx, dy: delta.dy)
            }
            for service in model.services where service.parentID == groupID {
                shiftSubtree(.service(service.id), by: delta, model: model, geometry: &geometry)
            }
            for junction in model.junctions where junction.parentID == groupID {
                shiftSubtree(.junction(junction.id), by: delta, model: model, geometry: &geometry)
            }
            for childGroup in model.groups where childGroup.parentID == groupID {
                shiftSubtree(.group(childGroup.id), by: delta, model: model, geometry: &geometry)
            }
        }
    }

    private static func computeColumnWidths(
        model: DashboardMermaidArchitectureModel,
        coordinates: [String: GridPoint]
    ) -> [Int: CGFloat] {
        var widths: [Int: CGFloat] = [:]
        for service in model.services {
            if let point = coordinates[service.id] {
                widths[point.column] = max(widths[point.column] ?? 0, serviceFrameWidth(for: service))
            }
        }
        for junction in model.junctions {
            if let point = coordinates[junction.id] {
                widths[point.column] = max(widths[point.column] ?? 0, Constants.junctionSize * 3)
            }
        }
        return widths
    }

    private static func computeRowHeights(
        model: DashboardMermaidArchitectureModel,
        coordinates: [String: GridPoint]
    ) -> [Int: CGFloat] {
        var heights: [Int: CGFloat] = [:]
        for service in model.services {
            if let point = coordinates[service.id] {
                heights[point.row] = max(heights[point.row] ?? 0, Constants.serviceHeight)
            }
        }
        for junction in model.junctions {
            if let point = coordinates[junction.id] {
                heights[point.row] = max(heights[point.row] ?? 0, Constants.junctionSize * 3)
            }
        }
        return heights
    }

    private static func buildNodeParentMap(model: DashboardMermaidArchitectureModel) -> [String: String] {
        var map: [String: String] = [:]
        for service in model.services {
            map[service.id] = service.parentID
        }
        for junction in model.junctions {
            map[junction.id] = junction.parentID
        }
        return map
    }

    private static func boundaryCrossingCount(
        axisA: Int,
        axisB: Int,
        isColumn: Bool,
        context: AxisBoundaryContext
    ) -> Int {
        var maxCrossing = 0
        let nodesA = context.coordinates.filter { (isColumn ? $0.value.column : $0.value.row) == axisA }.map(\.key)
        let nodesB = context.coordinates.filter { (isColumn ? $0.value.column : $0.value.row) == axisB }.map(\.key)
        for nodeA in nodesA {
            let parentA = context.parentByNode[nodeA] ?? ""
            for nodeB in nodesB {
                let parentB = context.parentByNode[nodeB] ?? ""
                if parentA != parentB {
                    let depthA = parentA.isEmpty ? 0 : (context.groupDepths[parentA] ?? 0) + 1
                    let depthB = parentB.isEmpty ? 0 : (context.groupDepths[parentB] ?? 0) + 1
                    maxCrossing = max(maxCrossing, max(depthA, depthB))
                }
            }
        }
        return maxCrossing
    }

    private static func computeAxisCenters(
        indices: [Int],
        sizes: [Int: CGFloat],
        baseGap: CGFloat,
        extraBoundaryGap: CGFloat,
        boundaryCrossings: (Int, Int) -> Int
    ) -> [Int: CGFloat] {
        var centers: [Int: CGFloat] = [:]
        var cursor: CGFloat = 0
        for (offset, index) in indices.enumerated() {
            let size = sizes[index] ?? Constants.serviceMinWidth
            if offset > 0 {
                let crossings = boundaryCrossings(indices[offset - 1], index)
                cursor += baseGap + CGFloat(crossings) * extraBoundaryGap
            }
            centers[index] = cursor + size / 2
            cursor += size
        }
        return centers
    }
}
