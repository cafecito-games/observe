// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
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

                    let delta = siblingSeparationDelta(
                        firstFrame: firstFrame,
                        secondFrame: secondFrame,
                        movingItem: items[secondIndex],
                        model: model
                    )
                    shiftSubtree(items[secondIndex], by: delta, model: model, geometry: &geometry)
                    shiftedAny = true
                }
            }
            if !shiftedAny {
                break
            }
        }
    }

    private static func siblingSeparationDelta(
        firstFrame: CGRect,
        secondFrame: CGRect,
        movingItem: SiblingItem,
        model: DashboardMermaidArchitectureModel
    ) -> CGVector {
        let rawShiftRight = (firstFrame.maxX + Constants.siblingClearance) - secondFrame.minX
        let rawShiftDown = (firstFrame.maxY + Constants.siblingClearance) - secondFrame.minY
        let shiftRight = max(Constants.siblingClearance, rawShiftRight)
        let shiftDown = max(Constants.siblingClearance, rawShiftDown)
        let locks = alignmentAxisLocks(for: movingItem, in: model)
        if locks.lockY && !locks.lockX {
            return CGVector(dx: shiftRight, dy: 0)
        }
        if locks.lockX && !locks.lockY {
            return CGVector(dx: 0, dy: shiftDown)
        }
        return shiftRight <= shiftDown ? CGVector(dx: shiftRight, dy: 0) : CGVector(dx: 0, dy: shiftDown)
    }

    private static func alignmentAxisLocks(
        for item: SiblingItem,
        in model: DashboardMermaidArchitectureModel
    ) -> (lockX: Bool, lockY: Bool) {
        guard !model.alignments.isEmpty else { return (false, false) }
        let subtreeNodes = descendantNodeIDs(of: item, in: model)
        guard !subtreeNodes.isEmpty else { return (false, false) }

        var lockX = false
        var lockY = false
        for alignment in model.alignments {
            let hasInside = alignment.members.contains { subtreeNodes.contains($0) }
            let hasOutside = alignment.members.contains { !subtreeNodes.contains($0) }
            guard hasInside && hasOutside else { continue }
            if alignment.direction == "row" {
                lockY = true
            } else if alignment.direction == "column" {
                lockX = true
            }
        }
        return (lockX, lockY)
    }

    private static func descendantNodeIDs(
        of item: SiblingItem,
        in model: DashboardMermaidArchitectureModel
    ) -> Set<String> {
        switch item {
        case .service(let id), .junction(let id):
            return [id]
        case .group(let groupID):
            var result: Set<String> = []
            for service in model.services where service.parentID == groupID {
                result.insert(service.id)
            }
            for junction in model.junctions where junction.parentID == groupID {
                result.insert(junction.id)
            }
            for childGroup in model.groups where childGroup.parentID == groupID {
                result.formUnion(descendantNodeIDs(of: .group(childGroup.id), in: model))
            }
            return result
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
}
