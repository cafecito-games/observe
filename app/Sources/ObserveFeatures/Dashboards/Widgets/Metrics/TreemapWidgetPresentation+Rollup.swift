// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TreemapWidgetPresentationBuilder {
    private struct PathKey: Hashable, Comparable {
        let canonicalSegments: [String]

        static func < (lhs: PathKey, rhs: PathKey) -> Bool {
            lhs.canonicalSegments.lexicographicallyPrecedes(rhs.canonicalSegments)
        }
    }

    private struct MergedLeaf {
        let segments: [PathSegment]
        let value: Double
    }

    private final class MutableTreeNode {
        let segment: PathSegment
        let dimensionName: String
        let path: [String]
        let id: String
        let depth: Int
        var value: Double = 0
        var childrenByKey: [String: MutableTreeNode] = [:]

        init(segment: PathSegment, dimensionName: String, path: [String], id: String, depth: Int) {
            self.segment = segment
            self.dimensionName = dimensionName
            self.path = path
            self.id = id
            self.depth = depth
        }
    }

    private struct NodeBuildContext {
        let dimensions: [String]
        let rootTotal: Double
        let topPerParent: Int?
        let colourMode: ObserveTreemapColourMode
        let leafPaletteBySegment: [String: Int]
        let formatterUnit: String?
        let locale: Locale
    }

    private struct ParentScope {
        let id: String?
        let path: [String]
        let total: Double
        let depth: Int
    }

    private enum MergeResult {
        case merged(leaves: [MergedLeaf], rootTotal: Double)
        case failure(title: String, message: String)
    }

    internal static func finalizePresentation(
        _ input: FinalizeInput
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        switch mergeSamples(input.samples) {
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .merged(let leaves, let rootTotal):
            guard rootTotal > 0, !leaves.isEmpty else {
                return .empty(title: "No treemap data", subtitle: "No positive resource usage in this time range.")
            }
            let positiveLeaves = leaves.filter { $0.value > 0 }
            guard !positiveLeaves.isEmpty else {
                return .empty(title: "No treemap data", subtitle: "No positive resource usage in this time range.")
            }
            return buildPresentation(
                input: input,
                positiveLeaves: positiveLeaves,
                rootTotal: rootTotal
            )
        }
    }

    private static func mergeSamples(_ samples: [LeafSample]) -> MergeResult {
        let orderedSamples = samples.sorted { lhs, rhs in
            let leftKey = lhs.segments.map(\.canonicalKey)
            let rightKey = rhs.segments.map(\.canonicalKey)
            if leftKey != rightKey {
                return leftKey.lexicographicallyPrecedes(rightKey)
            }
            return lhs.value < rhs.value
        }

        var totalsByPath: [PathKey: MergedLeaf] = [:]
        totalsByPath.reserveCapacity(orderedSamples.count)

        for sample in orderedSamples {
            let key = PathKey(canonicalSegments: sample.segments.map(\.canonicalKey))
            if let existing = totalsByPath[key] {
                let combined = existing.value + sample.value
                guard combined.isFinite else {
                    return .failure(
                        title: "Invalid treemap data",
                        message: "Combined treemap leaf weight overflowed to a non-finite value."
                    )
                }
                totalsByPath[key] = MergedLeaf(segments: existing.segments, value: combined)
            } else {
                totalsByPath[key] = MergedLeaf(segments: sample.segments, value: sample.value)
            }
        }

        let orderedLeaves = totalsByPath.keys.sorted().compactMap { totalsByPath[$0] }
        var rootTotal = 0.0
        for leaf in orderedLeaves {
            rootTotal += leaf.value
            guard rootTotal.isFinite else {
                return .failure(
                    title: "Invalid treemap data",
                    message: "Combined treemap total overflowed to a non-finite value."
                )
            }
        }
        return .merged(leaves: orderedLeaves, rootTotal: rootTotal)
    }

    private static func buildPresentation(
        input: FinalizeInput,
        positiveLeaves: [MergedLeaf],
        rootTotal: Double
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        let rootChildrenByKey = assembleTree(leaves: positiveLeaves, dimensions: input.config.groupBy)
        let leafSegments = Set(positiveLeaves.compactMap { $0.segments.last?.canonicalKey }).sorted()
        var leafPaletteBySegment: [String: Int] = [:]
        for (index, segment) in leafSegments.enumerated() {
            leafPaletteBySegment[segment] = index
        }

        let labelMode = mapLabelMode(input.widget.effectiveTreemapLabels)
        let colourMode = mapColourMode(input.widget.effectiveTreemapColour)
        let context = NodeBuildContext(
            dimensions: input.config.groupBy,
            rootTotal: rootTotal,
            topPerParent: input.config.top,
            colourMode: colourMode,
            leafPaletteBySegment: leafPaletteBySegment,
            formatterUnit: input.formatterUnit,
            locale: input.locale
        )
        let rootScope = ParentScope(id: nil, path: [], total: rootTotal, depth: 0)
        let roots = buildNodes(from: Array(rootChildrenByKey.values), parent: rootScope, context: context)

        let formattedTotal = MetricWidgetDataExtractor.formatMetricValue(
            rootTotal,
            unit: input.formatterUnit,
            locale: input.locale
        )
        let title = DashboardWidgetDisplayTitle.resolve(for: input.widget)
        let accessibilityModel = ObserveTreemapAccessibilityModel(
            title: title,
            roots: roots,
            dimensions: input.config.groupBy,
            total: rootTotal,
            formattedTotal: formattedTotal,
            unit: input.chartUnit,
            locale: input.locale
        )

        return .loaded(
            TreemapWidgetPresentation(
                roots: roots,
                dimensions: input.config.groupBy,
                labelMode: labelMode,
                colourMode: colourMode,
                total: rootTotal,
                formattedTotal: formattedTotal,
                unit: input.chartUnit,
                aggregation: input.aggregation,
                leafCount: positiveLeaves.count,
                subtitle: input.subtitle,
                accessibilitySummary: accessibilityModel.makeSummary()
            )
        )
    }

    private static func assembleTree(
        leaves: [MergedLeaf],
        dimensions: [String]
    ) -> [String: MutableTreeNode] {
        var rootChildren: [String: MutableTreeNode] = [:]

        for leaf in leaves {
            var currentMap = rootChildren
            var parentNode: MutableTreeNode?
            var currentPath: [String] = []
            var currentKeySegments: [String] = []

            for (depth, segment) in leaf.segments.enumerated() {
                currentPath.append(segment.displayName)
                currentKeySegments.append(segment.canonicalKey)
                let nodeID = currentKeySegments.joined(separator: pathSeparator)
                let dimensionName = depth < dimensions.count ? dimensions[depth] : ""

                let node: MutableTreeNode
                if let existing = currentMap[segment.canonicalKey] {
                    node = existing
                } else {
                    let created = MutableTreeNode(
                        segment: segment,
                        dimensionName: dimensionName,
                        path: currentPath,
                        id: nodeID,
                        depth: depth
                    )
                    if let parentNode {
                        parentNode.childrenByKey[segment.canonicalKey] = created
                    } else {
                        rootChildren[segment.canonicalKey] = created
                    }
                    node = created
                }

                node.value += leaf.value
                parentNode = node
                currentMap = node.childrenByKey
            }
        }
        return rootChildren
    }

    private static func buildNodes(
        from rawNodes: [MutableTreeNode],
        parent: ParentScope,
        context: NodeBuildContext
    ) -> [ObserveTreemapNode] {
        let sorted = rawNodes.sorted { lhs, rhs in
            if lhs.value != rhs.value {
                return lhs.value > rhs.value
            }
            if lhs.segment.displayName != rhs.segment.displayName {
                return lhs.segment.displayName < rhs.segment.displayName
            }
            return lhs.id < rhs.id
        }

        let keptRaw: [MutableTreeNode]
        let remainderRaw: [MutableTreeNode]
        if let topLimit = context.topPerParent, topLimit > 0, sorted.count > topLimit {
            keptRaw = Array(sorted.prefix(topLimit))
            remainderRaw = Array(sorted.dropFirst(topLimit))
        } else {
            keptRaw = sorted
            remainderRaw = []
        }

        var result = keptRaw.enumerated().map { siblingIndex, raw in
            makeKeptNode(raw: raw, siblingIndex: siblingIndex, parent: parent, context: context)
        }
        if !remainderRaw.isEmpty {
            result.append(
                makeOtherNode(
                    remainder: remainderRaw,
                    siblingIndex: keptRaw.count,
                    parent: parent,
                    context: context
                )
            )
        }
        return result
    }

    private static func makeKeptNode(
        raw: MutableTreeNode,
        siblingIndex: Int,
        parent: ParentScope,
        context: NodeBuildContext
    ) -> ObserveTreemapNode {
        let childScope = ParentScope(id: raw.id, path: raw.path, total: raw.value, depth: parent.depth + 1)
        let children = buildNodes(from: Array(raw.childrenByKey.values), parent: childScope, context: context)
        let paletteIndex = resolvePaletteIndex(
            segment: raw.segment.canonicalKey,
            isLeaf: children.isEmpty,
            siblingIndex: siblingIndex,
            context: context
        )
        let shareOfTotal = context.rootTotal > 0 ? raw.value / context.rootTotal : 0
        let shareOfParent = parent.total > 0 ? raw.value / parent.total : 0

        return ObserveTreemapNode(
            id: raw.id,
            name: raw.segment.displayName,
            dimensionName: raw.dimensionName,
            path: raw.path,
            value: raw.value,
            shareOfTotal: shareOfTotal,
            shareOfParent: shareOfParent,
            formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                raw.value,
                unit: context.formatterUnit,
                locale: context.locale
            ),
            formattedShareOfTotal: ObservePieFormatting.formatPercentage(
                share: shareOfTotal,
                locale: context.locale
            ),
            formattedShareOfParent: ObservePieFormatting.formatPercentage(
                share: shareOfParent,
                locale: context.locale
            ),
            depth: parent.depth,
            isOther: false,
            groupedCount: 1,
            paletteIndex: paletteIndex,
            siblingIndex: siblingIndex,
            children: children
        )
    }

    private static func makeOtherNode(
        remainder: [MutableTreeNode],
        siblingIndex: Int,
        parent: ParentScope,
        context: NodeBuildContext
    ) -> ObserveTreemapNode {
        let otherValue = remainder.reduce(0.0) { $0 + $1.value }
        let otherID = parent.id.map { "\($0)\(pathSeparator)\(otherNodeToken)" } ?? otherNodeToken
        let otherPath = parent.path + [otherNodeLabel]
        let shareOfTotal = context.rootTotal > 0 ? otherValue / context.rootTotal : 0
        let shareOfParent = parent.total > 0 ? otherValue / parent.total : 0
        let dimensionName = parent.depth < context.dimensions.count ? context.dimensions[parent.depth] : ""

        return ObserveTreemapNode(
            id: otherID,
            name: otherNodeLabel,
            dimensionName: dimensionName,
            path: otherPath,
            value: otherValue,
            shareOfTotal: shareOfTotal,
            shareOfParent: shareOfParent,
            formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                otherValue,
                unit: context.formatterUnit,
                locale: context.locale
            ),
            formattedShareOfTotal: ObservePieFormatting.formatPercentage(
                share: shareOfTotal,
                locale: context.locale
            ),
            formattedShareOfParent: ObservePieFormatting.formatPercentage(
                share: shareOfParent,
                locale: context.locale
            ),
            depth: parent.depth,
            isOther: true,
            groupedCount: remainder.count,
            paletteIndex: siblingIndex,
            siblingIndex: siblingIndex,
            children: []
        )
    }

    private static func resolvePaletteIndex(
        segment: String,
        isLeaf: Bool,
        siblingIndex: Int,
        context: NodeBuildContext
    ) -> Int {
        if context.colourMode == .leaf && isLeaf {
            return context.leafPaletteBySegment[segment] ?? siblingIndex
        }
        return siblingIndex
    }

    internal static func mapLabelMode(_ labels: DashboardTreemapLabels) -> ObserveTreemapLabelMode {
        switch labels {
        case .both:
            return .both
        case .value:
            return .value
        case .percent:
            return .percent
        case .name:
            return .name
        case .none:
            return .none
        }
    }

    internal static func mapColourMode(_ colour: DashboardTreemapColourMode) -> ObserveTreemapColourMode {
        switch colour {
        case .parent:
            return .parent
        case .leaf:
            return .leaf
        }
    }
}
