// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension ArchitectureLayoutEngine {
    internal struct AxisBoundaryContext {
        let coordinates: [String: GridPoint]
        let parentByNode: [String: String]
        let groupDepths: [String: Int]
    }
    private struct GridNeighbor {
        let targetID: String
        let deltaColumn: Int
        let deltaRow: Int
    }

    private struct SidePair: Hashable {
        let outgoing: DashboardMermaidArchitectureSide
        let incoming: DashboardMermaidArchitectureSide
    }

    private static let portDeltaTable: [SidePair: GridPoint] = [
        SidePair(outgoing: .right, incoming: .left): GridPoint(column: 1, row: 0),
        SidePair(outgoing: .left, incoming: .right): GridPoint(column: -1, row: 0),
        SidePair(outgoing: .bottom, incoming: .top): GridPoint(column: 0, row: 1),
        SidePair(outgoing: .top, incoming: .bottom): GridPoint(column: 0, row: -1),
        SidePair(outgoing: .right, incoming: .top): GridPoint(column: 1, row: 1),
        SidePair(outgoing: .right, incoming: .bottom): GridPoint(column: 1, row: -1),
        SidePair(outgoing: .left, incoming: .top): GridPoint(column: -1, row: 1),
        SidePair(outgoing: .left, incoming: .bottom): GridPoint(column: -1, row: -1),
        SidePair(outgoing: .bottom, incoming: .left): GridPoint(column: 1, row: 1),
        SidePair(outgoing: .bottom, incoming: .right): GridPoint(column: -1, row: 1),
        SidePair(outgoing: .top, incoming: .left): GridPoint(column: 1, row: -1),
        SidePair(outgoing: .top, incoming: .right): GridPoint(column: -1, row: -1),
        SidePair(outgoing: .right, incoming: .right): GridPoint(column: 1, row: 0),
        SidePair(outgoing: .left, incoming: .left): GridPoint(column: -1, row: 0),
        SidePair(outgoing: .bottom, incoming: .bottom): GridPoint(column: 0, row: 1),
        SidePair(outgoing: .top, incoming: .top): GridPoint(column: 0, row: -1),
    ]

    internal static func assignGridCoordinates(
        for model: DashboardMermaidArchitectureModel
    ) -> [String: GridPoint] {
        let nodeIDs = model.services.map(\.id) + model.junctions.map(\.id)
        guard !nodeIDs.isEmpty else { return [:] }

        let adjacency = buildAdjacency(for: model, knownNodeIDs: Set(nodeIDs))
        var visited: Set<String> = []
        var components: [[String: GridPoint]] = []

        for startID in nodeIDs where !visited.contains(startID) {
            let component = placeConnectedComponent(
                startingAt: startID,
                adjacency: adjacency,
                visited: &visited
            )
            components.append(component)
        }

        var globalCoordinates = packComponents(components)
        applyAlignments(model.alignments, coordinates: &globalCoordinates)
        return globalCoordinates
    }

    internal static func preferredDelta(
        from outgoingSide: DashboardMermaidArchitectureSide,
        to incomingSide: DashboardMermaidArchitectureSide
    ) -> GridPoint {
        portDeltaTable[SidePair(outgoing: outgoingSide, incoming: incomingSide)]
            ?? GridPoint(column: 1, row: 0)
    }

    private static func buildAdjacency(
        for model: DashboardMermaidArchitectureModel,
        knownNodeIDs: Set<String>
    ) -> [String: [GridNeighbor]] {
        var adjacency: [String: [GridNeighbor]] = [:]
        for edge in model.edges {
            guard knownNodeIDs.contains(edge.leftID), knownNodeIDs.contains(edge.rightID),
                edge.leftID != edge.rightID
            else {
                continue
            }
            let forward = preferredDelta(from: edge.leftSide, to: edge.rightSide)
            adjacency[edge.leftID, default: []].append(
                GridNeighbor(targetID: edge.rightID, deltaColumn: forward.column, deltaRow: forward.row)
            )
            let reverse = preferredDelta(from: edge.rightSide, to: edge.leftSide)
            adjacency[edge.rightID, default: []].append(
                GridNeighbor(targetID: edge.leftID, deltaColumn: reverse.column, deltaRow: reverse.row)
            )
        }

        for alignment in model.alignments where alignment.members.count >= 2 {
            let isRow = alignment.direction == "row"
            for index in 0..<(alignment.members.count - 1) {
                let leftID = alignment.members[index]
                let rightID = alignment.members[index + 1]
                guard knownNodeIDs.contains(leftID), knownNodeIDs.contains(rightID), leftID != rightID else {
                    continue
                }
                let deltaColumn = isRow ? 1 : 0
                let deltaRow = isRow ? 0 : 1
                adjacency[leftID, default: []].append(
                    GridNeighbor(targetID: rightID, deltaColumn: deltaColumn, deltaRow: deltaRow)
                )
                adjacency[rightID, default: []].append(
                    GridNeighbor(targetID: leftID, deltaColumn: -deltaColumn, deltaRow: -deltaRow)
                )
            }
        }
        return adjacency
    }

    private static func placeConnectedComponent(
        startingAt startID: String,
        adjacency: [String: [GridNeighbor]],
        visited: inout Set<String>
    ) -> [String: GridPoint] {
        var coordinates: [String: GridPoint] = [startID: GridPoint(column: 0, row: 0)]
        var occupied: Set<GridPoint> = [GridPoint(column: 0, row: 0)]
        var queue: [String] = [startID]
        visited.insert(startID)

        var cursor = 0
        while cursor < queue.count {
            let currentID = queue[cursor]
            cursor += 1
            guard let origin = coordinates[currentID] else { continue }

            for neighbor in adjacency[currentID] ?? [] where !visited.contains(neighbor.targetID) {
                visited.insert(neighbor.targetID)
                let desired = GridPoint(
                    column: origin.column + neighbor.deltaColumn,
                    row: origin.row + neighbor.deltaRow
                )
                let resolved = findNearestFreeCell(
                    startingAt: desired,
                    preferredDelta: GridPoint(column: neighbor.deltaColumn, row: neighbor.deltaRow),
                    occupied: occupied
                )
                coordinates[neighbor.targetID] = resolved
                occupied.insert(resolved)
                queue.append(neighbor.targetID)
            }
        }
        return coordinates
    }

    private static func findNearestFreeCell(
        startingAt desired: GridPoint,
        preferredDelta: GridPoint,
        occupied: Set<GridPoint>
    ) -> GridPoint {
        if !occupied.contains(desired) {
            return desired
        }
        let stepColumn = preferredDelta.column == 0 ? 0 : (preferredDelta.column > 0 ? 1 : -1)
        let stepRow = preferredDelta.row == 0 ? 0 : (preferredDelta.row > 0 ? 1 : -1)
        if stepColumn != 0 || stepRow != 0 {
            for distance in 1...8 {
                let candidate = GridPoint(
                    column: desired.column + stepColumn * distance,
                    row: desired.row + stepRow * distance
                )
                if !occupied.contains(candidate) {
                    return candidate
                }
            }
        }
        for radius in 1...64 {
            for offsetRow in -radius...radius {
                for offsetColumn in -radius...radius where abs(offsetRow) == radius || abs(offsetColumn) == radius {
                    let candidate = GridPoint(
                        column: desired.column + offsetColumn,
                        row: desired.row + offsetRow
                    )
                    if !occupied.contains(candidate) {
                        return candidate
                    }
                }
            }
        }
        return desired
    }

    private static func packComponents(_ components: [[String: GridPoint]]) -> [String: GridPoint] {
        var packed: [String: GridPoint] = [:]
        var nextColumnOffset = 0

        for component in components {
            let columns = component.values.map(\.column)
            let rows = component.values.map(\.row)
            guard let minColumn = columns.min(),
                let maxColumn = columns.max(),
                let minRow = rows.min()
            else {
                continue
            }
            for (nodeID, point) in component {
                packed[nodeID] = GridPoint(
                    column: point.column - minColumn + nextColumnOffset,
                    row: point.row - minRow
                )
            }
            nextColumnOffset += (maxColumn - minColumn) + 2
        }
        return packed
    }

    private static func applyAlignments(
        _ alignments: [DashboardMermaidArchitectureAlignment],
        coordinates: inout [String: GridPoint]
    ) {
        for alignment in alignments {
            let validMembers = alignment.members.filter { coordinates[$0] != nil }
            guard let anchorID = validMembers.first, let anchorPoint = coordinates[anchorID] else {
                continue
            }
            if alignment.direction == "row" {
                alignMembersOnRow(validMembers, targetRow: anchorPoint.row, coordinates: &coordinates)
            } else if alignment.direction == "column" {
                alignMembersOnColumn(validMembers, targetColumn: anchorPoint.column, coordinates: &coordinates)
            }
        }
    }

    private static func alignMembersOnRow(
        _ members: [String],
        targetRow: Int,
        coordinates: inout [String: GridPoint]
    ) {
        let memberSet = Set(members)
        var occupiedOnRow = Set(
            coordinates
                .filter { !memberSet.contains($0.key) && $0.value.row == targetRow }
                .map(\.value.column)
        )
        var minimumNextColumn = Int.min
        for memberID in members {
            guard let current = coordinates[memberID] else { continue }
            var column = max(current.column, minimumNextColumn)
            while occupiedOnRow.contains(column) {
                column += 1
            }
            coordinates[memberID] = GridPoint(column: column, row: targetRow)
            occupiedOnRow.insert(column)
            minimumNextColumn = column + 1
        }
    }

    private static func alignMembersOnColumn(
        _ members: [String],
        targetColumn: Int,
        coordinates: inout [String: GridPoint]
    ) {
        let memberSet = Set(members)
        var occupiedOnColumn = Set(
            coordinates
                .filter { !memberSet.contains($0.key) && $0.value.column == targetColumn }
                .map(\.value.row)
        )
        var minimumNextRow = Int.min
        for memberID in members {
            guard let current = coordinates[memberID] else { continue }
            var row = max(current.row, minimumNextRow)
            while occupiedOnColumn.contains(row) {
                row += 1
            }
            coordinates[memberID] = GridPoint(column: targetColumn, row: row)
            occupiedOnColumn.insert(row)
            minimumNextRow = row + 1
        }
    }

    internal static func computeColumnWidths(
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

    internal static func computeRowHeights(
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

    internal static func buildNodeParentMap(model: DashboardMermaidArchitectureModel) -> [String: String] {
        var map: [String: String] = [:]
        for service in model.services {
            map[service.id] = service.parentID
        }
        for junction in model.junctions {
            map[junction.id] = junction.parentID
        }
        return map
    }

    internal static func boundaryCrossingCount(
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

    internal static func computeAxisCenters(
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
