// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    internal enum SiblingItem: Hashable {
        case group(String)
        case service(String)
        case junction(String)
    }

    private struct SiblingClusterMove {
        let items: [SiblingItem]
        let delta: CGVector
    }

    internal static func resolveSiblingOverlaps(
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

                    let move = resolveSiblingClusterMove(
                        firstItem: items[firstIndex],
                        secondItem: items[secondIndex],
                        allSiblings: items,
                        model: model,
                        geometry: geometry
                    )
                    for item in move.items {
                        shiftSubtree(item, by: move.delta, model: model, geometry: &geometry)
                    }
                    shiftedAny = true
                }
            }
            if !shiftedAny {
                break
            }
        }
    }

    private static func resolveSiblingClusterMove(
        firstItem: SiblingItem,
        secondItem: SiblingItem,
        allSiblings: [SiblingItem],
        model: DashboardMermaidArchitectureModel,
        geometry: PlacedGeometry
    ) -> SiblingClusterMove {
        let firstFrame = frame(for: firstItem, in: geometry) ?? .zero
        let secondFrame = frame(for: secondItem, in: geometry) ?? .zero
        let rawShiftRight = (firstFrame.maxX + Constants.siblingClearance) - secondFrame.minX
        let rawShiftDown = (firstFrame.maxY + Constants.siblingClearance) - secondFrame.minY
        let shiftRight = max(Constants.siblingClearance, rawShiftRight)
        let shiftDown = max(Constants.siblingClearance, rawShiftDown)

        let horizontalCluster = alignedSiblingCluster(
            startingAt: secondItem,
            excluding: firstItem,
            alignmentDirection: "column",
            allSiblings: allSiblings,
            model: model
        )
        let verticalCluster = alignedSiblingCluster(
            startingAt: secondItem,
            excluding: firstItem,
            alignmentDirection: "row",
            allSiblings: allSiblings,
            model: model
        )

        if let horizontalCluster, verticalCluster == nil {
            return SiblingClusterMove(items: horizontalCluster, delta: CGVector(dx: shiftRight, dy: 0))
        }
        if let verticalCluster, horizontalCluster == nil {
            return SiblingClusterMove(items: verticalCluster, delta: CGVector(dx: 0, dy: shiftDown))
        }
        if let horizontalCluster, let verticalCluster {
            if shiftRight <= shiftDown {
                return SiblingClusterMove(items: horizontalCluster, delta: CGVector(dx: shiftRight, dy: 0))
            }
            return SiblingClusterMove(items: verticalCluster, delta: CGVector(dx: 0, dy: shiftDown))
        }
        let fallbackDelta =
            shiftRight <= shiftDown ? CGVector(dx: shiftRight, dy: 0) : CGVector(dx: 0, dy: shiftDown)
        return SiblingClusterMove(items: [secondItem], delta: fallbackDelta)
    }

    private static func alignedSiblingCluster(
        startingAt seed: SiblingItem,
        excluding anchor: SiblingItem,
        alignmentDirection: String,
        allSiblings: [SiblingItem],
        model: DashboardMermaidArchitectureModel
    ) -> [SiblingItem]? {
        let nodesBySibling = Dictionary(
            uniqueKeysWithValues: allSiblings.map { ($0, descendantNodeIDs(of: $0, in: model)) }
        )
        let relevantAlignments = model.alignments.filter { $0.direction == alignmentDirection }
        var clusterSet: Set<SiblingItem> = [seed]
        var clusterNodes = nodesBySibling[seed] ?? []

        var expanded = true
        while expanded {
            expanded = false
            for alignment in relevantAlignments {
                guard alignment.members.contains(where: { clusterNodes.contains($0) }) else { continue }
                let memberSet = Set(alignment.members)
                for sibling in allSiblings where !clusterSet.contains(sibling) {
                    let siblingNodes = nodesBySibling[sibling] ?? []
                    if !siblingNodes.isDisjoint(with: memberSet) {
                        if sibling == anchor {
                            return nil
                        }
                        clusterSet.insert(sibling)
                        clusterNodes.formUnion(siblingNodes)
                        expanded = true
                    }
                }
            }
        }

        for alignment in relevantAlignments where alignment.members.contains(where: { clusterNodes.contains($0) }) {
            if alignment.members.contains(where: { !clusterNodes.contains($0) }) {
                return nil
            }
        }
        return allSiblings.filter { clusterSet.contains($0) }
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
