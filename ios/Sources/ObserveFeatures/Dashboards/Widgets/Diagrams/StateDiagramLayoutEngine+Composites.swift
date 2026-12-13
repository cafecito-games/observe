// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

extension StateDiagramLayoutEngine {
    private struct RegionEntry {
        let region: DashboardMermaidStateRegion
        let direction: StateDiagramLayoutDirection
        let result: ScopeLayoutResult
    }

    private struct ScopeAssemblyContext {
        let directChildren: [DashboardMermaidStateNode]
        let placedFrames: [String: CGRect]
        let childSubtrees: [String: ScopeLayoutResult]
        let direction: StateDiagramLayoutDirection
        let depth: Int
        let hideEmptyDescription: Bool
    }

    internal static func layoutContainerScope(
        scopeID: String,
        direction: StateDiagramLayoutDirection,
        depth: Int,
        index: HierarchyIndex
    ) -> ScopeLayoutResult {
        let directChildren = index.childrenByParent[scopeID] ?? []
        guard !directChildren.isEmpty else {
            return ScopeLayoutResult(
                size: CGSize(width: 120, height: 60),
                states: [],
                regions: [],
                dividers: []
            )
        }

        let (childSubtrees, sizesByNode) = measureScopeChildren(
            directChildren,
            direction: direction,
            depth: depth,
            index: index
        )
        let projectedEdges = projectScopeEdges(scopeID: scopeID, index: index)
        let childIDs = directChildren.map(\.id)
        let backEdges = detectBackEdges(nodeIDs: childIDs, edges: projectedEdges)
        let layers = assignLayers(nodeIDs: childIDs, edges: projectedEdges, backEdgeIndices: backEdges)
        let orderedLayers = orderNodesInLayers(
            nodeIDs: childIDs,
            edges: projectedEdges,
            backEdgeIndices: backEdges,
            layersByNode: layers,
            declarationOrder: index.declarationOrder
        )
        let placedFrames = placeFramesInLayers(
            orderedLayers: orderedLayers,
            sizesByNode: sizesByNode,
            direction: direction
        )

        return assembleScopeResult(
            ScopeAssemblyContext(
                directChildren: directChildren,
                placedFrames: placedFrames,
                childSubtrees: childSubtrees,
                direction: direction,
                depth: depth,
                hideEmptyDescription: index.model.hideEmptyDescription
            )
        )
    }

    private static func measureScopeChildren(
        _ directChildren: [DashboardMermaidStateNode],
        direction: StateDiagramLayoutDirection,
        depth: Int,
        index: HierarchyIndex
    ) -> ([String: ScopeLayoutResult], [String: CGSize]) {
        var childSubtrees: [String: ScopeLayoutResult] = [:]
        var sizesByNode: [String: CGSize] = [:]
        for child in directChildren {
            if child.kind == .composite {
                let compositeResult = layoutCompositeState(
                    child,
                    inheritedDirection: direction,
                    depth: depth,
                    index: index
                )
                childSubtrees[child.id] = compositeResult
                sizesByNode[child.id] = compositeResult.size
            } else {
                sizesByNode[child.id] = measureLeafStateSize(
                    child,
                    containerDirection: direction,
                    hideEmptyDescription: index.model.hideEmptyDescription
                )
            }
        }
        return (childSubtrees, sizesByNode)
    }

    private static func layoutCompositeState(
        _ node: DashboardMermaidStateNode,
        inheritedDirection: StateDiagramLayoutDirection,
        depth: Int,
        index: HierarchyIndex
    ) -> ScopeLayoutResult {
        let compositeDirection =
            node.direction.isEmpty
            ? inheritedDirection
            : StateDiagramLayoutDirection(rawDirection: node.direction)
        let compositeRegions = index.regionsByComposite[node.id] ?? []
        let innerResult =
            !compositeRegions.isEmpty
            ? layoutCompositeRegions(
                compositeID: node.id,
                regions: compositeRegions,
                compositeDirection: compositeDirection,
                depth: depth + 1,
                index: index
            )
            : layoutContainerScope(
                scopeID: node.id,
                direction: compositeDirection,
                depth: depth + 1,
                index: index
            )

        let displayTitle = resolvedCompositeTitle(for: node)
        let extraDescriptions = extraCompositeDescriptions(for: node)
        let headerHeight = compositeHeaderHeight + CGFloat(extraDescriptions.count) * 16
        let headerMinWidth = CGFloat(displayTitle.count) * 8.2 + 32 + compositeReservedBadgeWidth
        let totalWidth = max(headerMinWidth, max(innerResult.size.width, 120) + compositePadding * 2)
        let totalHeight = headerHeight + compositePadding + max(innerResult.size.height, 64) + compositePadding

        let innerOrigin = CGPoint(
            x: (totalWidth - innerResult.size.width) / 2,
            y: headerHeight + compositePadding
        )
        let shiftedInner = innerResult.translated(by: innerOrigin)
        let containerLayout = StateNodeLayout(
            id: node.id,
            kind: .composite,
            title: displayTitle,
            descriptions: extraDescriptions,
            showsDescriptionDivider: false,
            parentID: node.parentID,
            direction: compositeDirection,
            frame: CGRect(x: 0, y: 0, width: totalWidth, height: totalHeight),
            headerHeight: headerHeight,
            depth: depth
        )

        return ScopeLayoutResult(
            size: CGSize(width: totalWidth, height: totalHeight),
            states: [containerLayout] + shiftedInner.states,
            regions: shiftedInner.regions,
            dividers: shiftedInner.dividers
        )
    }

    private static func layoutCompositeRegions(
        compositeID: String,
        regions: [DashboardMermaidStateRegion],
        compositeDirection: StateDiagramLayoutDirection,
        depth: Int,
        index: HierarchyIndex
    ) -> ScopeLayoutResult {
        let entries = regions.map { region in
            let regionDirection =
                region.direction.isEmpty
                ? compositeDirection
                : StateDiagramLayoutDirection(rawDirection: region.direction)
            let result = layoutContainerScope(
                scopeID: region.id,
                direction: regionDirection,
                depth: depth,
                index: index
            )
            return RegionEntry(region: region, direction: regionDirection, result: result)
        }
        if !compositeDirection.isHorizontal {
            return arrangeRegionsSideBySide(compositeID: compositeID, entries: entries)
        }
        return arrangeRegionsStacked(compositeID: compositeID, entries: entries)
    }

    private static func arrangeRegionsSideBySide(
        compositeID: String,
        entries: [RegionEntry]
    ) -> ScopeLayoutResult {
        var states: [StateNodeLayout] = []
        var regions: [StateRegionLayout] = []
        var dividers: [StateRegionDividerLayout] = []
        let uniformHeight = entries.map(\.result.size.height).max() ?? 64
        var cursorX: CGFloat = 0

        for (regionIndex, entry) in entries.enumerated() {
            if regionIndex > 0 {
                let dividerX = cursorX - regionGap / 2
                dividers.append(
                    StateRegionDividerLayout(
                        id: "\(compositeID)-divider-\(regionIndex)",
                        compositeID: compositeID,
                        start: CGPoint(x: dividerX, y: 0),
                        end: CGPoint(x: dividerX, y: uniformHeight)
                    )
                )
            }
            let offsetY = (uniformHeight - entry.result.size.height) / 2
            let shifted = entry.result.translated(by: CGPoint(x: cursorX, y: offsetY))
            states.append(contentsOf: shifted.states)
            regions.append(
                StateRegionLayout(
                    id: entry.region.id,
                    parentID: compositeID,
                    direction: entry.direction,
                    frame: CGRect(x: cursorX, y: 0, width: entry.result.size.width, height: uniformHeight)
                )
            )
            regions.append(contentsOf: shifted.regions)
            dividers.append(contentsOf: shifted.dividers)
            cursorX += entry.result.size.width + regionGap
        }
        return ScopeLayoutResult(
            size: CGSize(width: max(120, cursorX - regionGap), height: uniformHeight),
            states: states,
            regions: regions,
            dividers: dividers
        )
    }

    private static func arrangeRegionsStacked(
        compositeID: String,
        entries: [RegionEntry]
    ) -> ScopeLayoutResult {
        var states: [StateNodeLayout] = []
        var regions: [StateRegionLayout] = []
        var dividers: [StateRegionDividerLayout] = []
        let uniformWidth = entries.map(\.result.size.width).max() ?? 120
        var cursorY: CGFloat = 0

        for (regionIndex, entry) in entries.enumerated() {
            if regionIndex > 0 {
                let dividerY = cursorY - regionGap / 2
                dividers.append(
                    StateRegionDividerLayout(
                        id: "\(compositeID)-divider-\(regionIndex)",
                        compositeID: compositeID,
                        start: CGPoint(x: 0, y: dividerY),
                        end: CGPoint(x: uniformWidth, y: dividerY)
                    )
                )
            }
            let offsetX = (uniformWidth - entry.result.size.width) / 2
            let shifted = entry.result.translated(by: CGPoint(x: offsetX, y: cursorY))
            states.append(contentsOf: shifted.states)
            regions.append(
                StateRegionLayout(
                    id: entry.region.id,
                    parentID: compositeID,
                    direction: entry.direction,
                    frame: CGRect(x: 0, y: cursorY, width: uniformWidth, height: entry.result.size.height)
                )
            )
            regions.append(contentsOf: shifted.regions)
            dividers.append(contentsOf: shifted.dividers)
            cursorY += entry.result.size.height + regionGap
        }
        return ScopeLayoutResult(
            size: CGSize(width: uniformWidth, height: max(64, cursorY - regionGap)),
            states: states,
            regions: regions,
            dividers: dividers
        )
    }

    private static func assembleScopeResult(_ context: ScopeAssemblyContext) -> ScopeLayoutResult {
        var states: [StateNodeLayout] = []
        var regions: [StateRegionLayout] = []
        var dividers: [StateRegionDividerLayout] = []
        var bounds: CGRect?

        for child in context.directChildren {
            let frame = context.placedFrames[child.id] ?? CGRect(x: 0, y: 0, width: plainMinWidth, height: 68)
            bounds = bounds?.union(frame) ?? frame
            if let subtree = context.childSubtrees[child.id] {
                let shifted = subtree.translated(by: frame.origin)
                states.append(contentsOf: shifted.states)
                regions.append(contentsOf: shifted.regions)
                dividers.append(contentsOf: shifted.dividers)
            } else {
                let showsDivider =
                    child.kind == .plain && (!child.descriptions.isEmpty || !context.hideEmptyDescription)
                states.append(
                    StateNodeLayout(
                        id: child.id,
                        kind: child.kind,
                        title: child.id,
                        descriptions: child.descriptions,
                        showsDescriptionDivider: showsDivider,
                        parentID: child.parentID,
                        direction: context.direction,
                        frame: frame,
                        headerHeight: child.kind == .plain ? plainHeaderHeight : 0,
                        depth: context.depth
                    )
                )
            }
        }

        guard let unionBounds = bounds else {
            return ScopeLayoutResult(size: CGSize(width: 120, height: 60), states: [], regions: [], dividers: [])
        }
        return ScopeLayoutResult(
            size: unionBounds.size,
            states: states,
            regions: regions,
            dividers: dividers
        ).translated(by: CGPoint(x: -unionBounds.minX, y: -unionBounds.minY))
    }

    private static func projectScopeEdges(scopeID: String, index: HierarchyIndex) -> [DirectedEdge] {
        var projected: [DirectedEdge] = []
        for transition in index.model.transitions {
            guard let fromChild = index.directChild(of: scopeID, containing: transition.from),
                let toChild = index.directChild(of: scopeID, containing: transition.to),
                fromChild != toChild
            else {
                continue
            }
            projected.append(DirectedEdge(from: fromChild, to: toChild))
        }
        return projected
    }

    internal static func measureLeafStateSize(
        _ node: DashboardMermaidStateNode,
        containerDirection: StateDiagramLayoutDirection,
        hideEmptyDescription: Bool
    ) -> CGSize {
        switch node.kind {
        case .start:
            return CGSize(width: startMarkerDiameter, height: startMarkerDiameter)
        case .end:
            return CGSize(width: endMarkerDiameter, height: endMarkerDiameter)
        case .fork, .join:
            return containerDirection.isHorizontal
                ? CGSize(width: forkBarThickness, height: forkBarLength)
                : CGSize(width: forkBarLength, height: forkBarThickness)
        case .choice:
            return CGSize(width: choiceDiamondSide, height: choiceDiamondSide)
        case .plain, .composite:
            return measurePlainStateSize(node, hideEmptyDescription: hideEmptyDescription)
        }
    }

    private static func measurePlainStateSize(
        _ node: DashboardMermaidStateNode,
        hideEmptyDescription: Bool
    ) -> CGSize {
        let allLines =
            [node.id]
            + node.descriptions.flatMap { description in
                description.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
            }
        let longestCharacters = allLines.map(\.count).max() ?? node.id.count
        let width = min(plainMaxWidth, max(plainMinWidth, CGFloat(longestCharacters) * 8.0 + 36))
        let maxCharsPerLine = max(14, Int((width - 24) / 7.2))

        var descriptionRowCount = 0
        for description in node.descriptions {
            for line in description.split(separator: "\n", omittingEmptySubsequences: false) {
                descriptionRowCount += max(1, Int(ceil(Double(max(1, line.count)) / Double(maxCharsPerLine))))
            }
        }

        if descriptionRowCount > 0 {
            let descriptionHeight = CGFloat(descriptionRowCount) * 16 + 12
            return CGSize(width: width, height: plainHeaderHeight + descriptionHeight + plainBadgeTrayHeight)
        }
        if !hideEmptyDescription {
            return CGSize(width: width, height: plainHeaderHeight + 12 + plainBadgeTrayHeight)
        }
        return CGSize(width: width, height: plainHeaderHeight + plainBadgeTrayHeight)
    }

    private static func resolvedCompositeTitle(for node: DashboardMermaidStateNode) -> String {
        let trimmed = node.descriptions.first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? node.id : trimmed
    }

    private static func extraCompositeDescriptions(for node: DashboardMermaidStateNode) -> [String] {
        let trimmed = node.descriptions.first?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? [] : Array(node.descriptions.dropFirst())
    }
}
