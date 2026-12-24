// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Pure, deterministic recursive layered layout engine for Mermaid `stateDiagram` and
/// `stateDiagram-v2` models.
///
/// Consumes only parsed ``DashboardMermaidStateModel`` structure (never live telemetry values),
/// guaranteeing bit-for-bit identical coordinates across periodic metric refreshes.
public enum StateDiagramLayoutEngine: Sendable {
    internal static let outerMargin: CGFloat = 48
    internal static let horizontalLayerGap: CGFloat = 116
    internal static let verticalLayerGap: CGFloat = 100
    internal static let horizontalPeerGap: CGFloat = 72
    internal static let verticalPeerGap: CGFloat = 68
    internal static let compositePadding: CGFloat = 24
    internal static let compositeHeaderHeight: CGFloat = 40
    internal static let compositeReservedBadgeWidth: CGFloat = 96
    internal static let regionGap: CGFloat = 28
    internal static let plainMinWidth: CGFloat = 148
    internal static let plainMaxWidth: CGFloat = 236
    internal static let plainHeaderHeight: CGFloat = 30
    internal static let plainBadgeTrayHeight: CGFloat = 28
    internal static let startMarkerDiameter: CGFloat = 22
    internal static let endMarkerDiameter: CGFloat = 26
    internal static let forkBarLength: CGFloat = 84
    internal static let forkBarThickness: CGFloat = 10
    internal static let choiceDiamondSide: CGFloat = 44
    internal static let noteGap: CGFloat = 32
    internal static let noteMinWidth: CGFloat = 124
    internal static let noteMaxWidth: CGFloat = 216

    internal struct PairKey: Hashable {
        let first: String
        let second: String

        init(_ lhs: String, _ rhs: String) {
            if lhs <= rhs {
                self.first = lhs
                self.second = rhs
            } else {
                self.first = rhs
                self.second = lhs
            }
        }
    }

    internal struct DirectedEdge {
        let from: String
        let to: String
    }

    internal struct LayoutCanvasInput {
        let direction: StateDiagramLayoutDirection
        let states: [StateNodeLayout]
        let regions: [StateRegionLayout]
        let dividers: [StateRegionDividerLayout]
        let transitions: [StateTransitionLayout]
        let notes: [StateNoteLayout]
        let accTitle: String
        let accDescr: String
    }

    internal struct ScopeLayoutResult {
        var size: CGSize
        var states: [StateNodeLayout]
        var regions: [StateRegionLayout]
        var dividers: [StateRegionDividerLayout]

        func translated(by offset: CGPoint) -> ScopeLayoutResult {
            ScopeLayoutResult(
                size: size,
                states: states.map { state in
                    StateNodeLayout(
                        id: state.id,
                        kind: state.kind,
                        title: state.title,
                        descriptions: state.descriptions,
                        showsDescriptionDivider: state.showsDescriptionDivider,
                        parentID: state.parentID,
                        direction: state.direction,
                        frame: state.frame.offsetBy(dx: offset.x, dy: offset.y),
                        headerHeight: state.headerHeight,
                        depth: state.depth
                    )
                },
                regions: regions.map { region in
                    StateRegionLayout(
                        id: region.id,
                        parentID: region.parentID,
                        direction: region.direction,
                        frame: region.frame.offsetBy(dx: offset.x, dy: offset.y)
                    )
                },
                dividers: dividers.map { divider in
                    StateRegionDividerLayout(
                        id: divider.id,
                        compositeID: divider.compositeID,
                        start: CGPoint(x: divider.start.x + offset.x, y: divider.start.y + offset.y),
                        end: CGPoint(x: divider.end.x + offset.x, y: divider.end.y + offset.y)
                    )
                }
            )
        }
    }

    /// Computes a deterministic layout strictly from `model`.
    public static func layout(_ model: DashboardMermaidStateModel) -> StateDiagramLayout {
        let rootDirection = StateDiagramLayoutDirection(rawDirection: model.direction)
        guard !model.states.isEmpty else {
            return makeEmptyLayout(direction: rootDirection, model: model)
        }

        let index = HierarchyIndex(model: model)
        let rootScope = layoutContainerScope(scopeID: "", direction: rootDirection, depth: 0, index: index)
        var seenStateIDs: Set<String> = []
        let sortedStates = rootScope.states
            .sorted { lhs, rhs in
                if lhs.depth != rhs.depth {
                    return lhs.depth < rhs.depth
                }
                return (index.declarationOrder[lhs.id] ?? 0) < (index.declarationOrder[rhs.id] ?? 0)
            }
            .filter { seenStateIDs.insert($0.id).inserted }
        let stateFramesByID = Dictionary(
            sortedStates.map { ($0.id, $0.frame) },
            uniquingKeysWith: { first, _ in first }
        )
        let transitions = routeTransitions(
            model: model,
            index: index,
            stateFrames: stateFramesByID,
            rootDirection: rootDirection
        )
        let notes = placeNotes(model: model, index: index, states: sortedStates, transitions: transitions)
        return fitCanvasToLayout(
            LayoutCanvasInput(
                direction: rootDirection,
                states: sortedStates,
                regions: rootScope.regions,
                dividers: rootScope.dividers,
                transitions: transitions,
                notes: notes,
                accTitle: model.accTitle,
                accDescr: model.accDescr
            )
        )
    }

    private static func makeEmptyLayout(
        direction: StateDiagramLayoutDirection,
        model: DashboardMermaidStateModel
    ) -> StateDiagramLayout {
        StateDiagramLayout(
            direction: direction,
            canvasSize: CGSize(width: 240, height: 140),
            states: [],
            regions: [],
            regionDividers: [],
            transitions: [],
            notes: [],
            accTitle: model.accTitle,
            accDescr: model.accDescr
        )
    }
}

extension StateDiagramLayoutEngine {
    internal struct HierarchyIndex {
        let model: DashboardMermaidStateModel
        let stateByID: [String: DashboardMermaidStateNode]
        let regionByID: [String: DashboardMermaidStateRegion]
        let childrenByParent: [String: [DashboardMermaidStateNode]]
        let regionsByComposite: [String: [DashboardMermaidStateRegion]]
        let declarationOrder: [String: Int]

        init(model: DashboardMermaidStateModel) {
            self.model = model
            var stateLookup: [String: DashboardMermaidStateNode] = [:]
            var children: [String: [DashboardMermaidStateNode]] = [:]
            var order: [String: Int] = [:]
            for (index, state) in model.states.enumerated() {
                stateLookup[state.id] = state
                children[state.parentID, default: []].append(state)
                order[state.id] = index
            }
            var regionLookup: [String: DashboardMermaidStateRegion] = [:]
            var regionsForParent: [String: [DashboardMermaidStateRegion]] = [:]
            var regionIndexInParent: [String: Int] = [:]
            for region in model.regions {
                if let existing = regionLookup[region.id] {
                    if existing.direction.isEmpty && !region.direction.isEmpty {
                        regionLookup[region.id] = region
                        if let existingSlot = regionIndexInParent[region.id] {
                            regionsForParent[existing.parentID]?[existingSlot] = region
                        }
                    }
                    continue
                }
                regionLookup[region.id] = region
                let nextSlot = regionsForParent[region.parentID]?.count ?? 0
                regionIndexInParent[region.id] = nextSlot
                regionsForParent[region.parentID, default: []].append(region)
            }
            self.stateByID = stateLookup
            self.regionByID = regionLookup
            self.childrenByParent = children
            self.regionsByComposite = regionsForParent
            self.declarationOrder = order
        }

        func ancestorStateIDs(of nodeID: String) -> Set<String> {
            var ancestors: Set<String> = []
            var visited: Set<String> = [nodeID]
            var currentParent = parentContainerID(of: nodeID)
            while !currentParent.isEmpty, visited.insert(currentParent).inserted {
                if stateByID[currentParent] != nil {
                    ancestors.insert(currentParent)
                }
                currentParent = parentContainerID(of: currentParent)
            }
            return ancestors
        }

        func descendantStateIDs(of compositeID: String) -> Set<String> {
            var descendants: Set<String> = []
            var queue: [String] = [compositeID]
            var cursor = 0
            while cursor < queue.count {
                let container = queue[cursor]
                cursor += 1
                for region in regionsByComposite[container] ?? [] {
                    queue.append(region.id)
                }
                for child in childrenByParent[container] ?? [] where descendants.insert(child.id).inserted {
                    queue.append(child.id)
                }
            }
            return descendants
        }

        func directChild(of scopeID: String, containing stateID: String) -> String? {
            var current = stateID
            var visited: Set<String> = [stateID]
            while !current.isEmpty {
                let parent = parentContainerID(of: current)
                if parent == scopeID {
                    return stateByID[current] != nil ? current : nil
                }
                if parent.isEmpty || !visited.insert(parent).inserted {
                    return nil
                }
                current = parent
            }
            return nil
        }

        /// Walks up the enclosing region and composite parent chain from `containerID` until the
        /// nearest explicit direction override is found, falling back to `rootDirection`.
        func effectiveDirection(
            forContainerID containerID: String,
            rootDirection: StateDiagramLayoutDirection
        ) -> StateDiagramLayoutDirection {
            var current = containerID
            var visited: Set<String> = []
            while !current.isEmpty, visited.insert(current).inserted {
                if let region = regionByID[current] {
                    if !region.direction.isEmpty {
                        return StateDiagramLayoutDirection(rawDirection: region.direction)
                    }
                    current = region.parentID
                    continue
                }
                if let state = stateByID[current] {
                    if !state.direction.isEmpty {
                        return StateDiagramLayoutDirection(rawDirection: state.direction)
                    }
                    current = state.parentID
                    continue
                }
                break
            }
            return rootDirection
        }

        /// Returns the lowest common enclosing container ID shared by `firstStateID` and
        /// `secondStateID`, or `""` when only the root scope is shared.
        func lowestCommonContainerID(between firstStateID: String, and secondStateID: String) -> String {
            var firstChain: Set<String> = []
            var cursor = parentContainerID(of: firstStateID)
            while !cursor.isEmpty, firstChain.insert(cursor).inserted {
                cursor = parentContainerID(of: cursor)
            }
            var secondCursor = parentContainerID(of: secondStateID)
            var visitedSecond: Set<String> = []
            while !secondCursor.isEmpty, visitedSecond.insert(secondCursor).inserted {
                if firstChain.contains(secondCursor) {
                    return secondCursor
                }
                secondCursor = parentContainerID(of: secondCursor)
            }
            return ""
        }

        private func parentContainerID(of containerOrStateID: String) -> String {
            if let state = stateByID[containerOrStateID] {
                return state.parentID
            }
            if let region = regionByID[containerOrStateID] {
                return region.parentID
            }
            return ""
        }
    }
}
