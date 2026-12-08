// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Pure, deterministic builder that reconstructs a parentage-faithful ``TraceWaterfall`` from
/// a ``TraceBundle``.
///
/// Parent-child nesting is derived strictly from `parentSpanID` references rather than input array
/// order. Out-of-order spans, multiple root transactions, orphan spans referencing missing parents,
/// self-parenting spans, and cyclic parent chains are all handled deterministically without recursion
/// so deeply nested traces cannot overflow the call stack.
public enum TraceWaterfallBuilder: Sendable {
    /// Non-critical `ObserveColors.chartSeries` palette slots reserved for healthy service coloring.
    ///
    /// Index `3` (`ObserveColorPalette.chartSeries[3]`, coral/red) is intentionally omitted so no
    /// healthy service ever collides with `ObserveSeverity.critical` error spans.
    public static let servicePaletteIndices: [Int] = [0, 2, 1, 4, 5]

    /// Reconstructs the waterfall tree, timing metrics, service legend, and span correlations
    /// for `bundle`.
    public static func build(from bundle: TraceBundle) -> TraceWaterfall {
        let collected = collectDeduplicatedNodes(from: bundle)
        let title = resolveTitle(for: bundle)

        guard !collected.isEmpty else {
            return emptyWaterfall(for: bundle, title: title)
        }

        let nodesByID = Dictionary(uniqueKeysWithValues: collected.map { ($0.spanID, $0) })
        let graph = buildGraph(nodes: collected, nodesByID: nodesByID)
        let orderedEntries = traverseDepthFirst(nodes: collected, nodesByID: nodesByID, graph: graph)

        let traceStart = collected.map(\.span.startTimestamp).min() ?? Date(timeIntervalSince1970: 0)
        let traceEnd = collected.map(\.span.endTimestamp).max() ?? traceStart
        let totalDurationMilliseconds = max(traceEnd.timeIntervalSince(traceStart) * 1_000, 0)

        let serviceAssignment = assignServices(orderedEntries: orderedEntries, nodesByID: nodesByID)
        let context = RowBuildContext(
            nodesByID: nodesByID,
            childrenByParentID: graph.childrenByParentID,
            traceStart: traceStart,
            servicePaletteByService: serviceAssignment.paletteByService,
            logsBySpanID: groupLogsBySpanID(bundle.logs),
            eventsIndex: indexEvents(bundle.events)
        )

        let rows = buildRows(orderedEntries: orderedEntries, context: context)
        let errorSpanCount = rows.reduce(into: 0) { count, row in
            if row.isError {
                count += 1
            }
        }

        return TraceWaterfall(
            traceID: bundle.traceID,
            title: title,
            startTimestamp: traceStart,
            endTimestamp: traceEnd,
            totalDurationMilliseconds: totalDurationMilliseconds,
            rows: rows,
            serviceLegend: serviceAssignment.legend,
            errorSpanCount: errorSpanCount,
            totalLogCount: bundle.logs.count,
            totalEventCount: bundle.events.count,
            defaultSelectedSpanID: rows.first(where: \.isError)?.spanID ?? rows.first?.spanID
        )
    }

    // MARK: - Internal Pipeline Types

    internal struct RawSpanNode {
        let spanID: String
        let parentSpanID: String?
        let span: TraceSpan
        let isTransactionRoot: Bool
        let transactionName: String?
    }

    internal struct SpanGraph {
        let childrenByParentID: [String: [String]]
        let initialRoots: [String]
        let orphanSpanIDs: Set<String>
    }

    internal struct OrderedSpanEntry {
        let spanID: String
        let depth: Int
        let isOrphan: Bool
        let hasBrokenCycleParent: Bool
        let visitedChildIDs: Set<String>
    }

    internal struct ServiceAssignment {
        let legend: [TraceServiceLegendItem]
        let paletteByService: [String: Int]
    }

    internal struct EventIndex {
        let bySpanID: [String: [EventRecord]]
        let traceLevelEvents: [EventRecord]
        let allIssueEvents: [EventRecord]
    }

    internal struct RowBuildContext {
        let nodesByID: [String: RawSpanNode]
        let childrenByParentID: [String: [String]]
        let traceStart: Date
        let servicePaletteByService: [String: Int]
        let logsBySpanID: [String: [LogRecord]]
        let eventsIndex: EventIndex
    }

    // MARK: - Collection & Graph Traversal

    private static func emptyWaterfall(for bundle: TraceBundle, title: String) -> TraceWaterfall {
        TraceWaterfall(
            traceID: bundle.traceID,
            title: title,
            startTimestamp: nil,
            endTimestamp: nil,
            totalDurationMilliseconds: 0,
            rows: [],
            serviceLegend: [],
            errorSpanCount: 0,
            totalLogCount: bundle.logs.count,
            totalEventCount: bundle.events.count,
            defaultSelectedSpanID: nil
        )
    }

    private static func collectDeduplicatedNodes(from bundle: TraceBundle) -> [RawSpanNode] {
        var nodesByID: [String: RawSpanNode] = [:]
        var insertionOrder: [String] = []

        for transaction in bundle.transactions {
            let root = normalizeSpan(transaction.rootSpan, fallbackTraceID: bundle.traceID)
            let rootNode = RawSpanNode(
                spanID: root.spanID,
                parentSpanID: sanitizedParentID(root.parentSpanID, selfSpanID: root.spanID),
                span: root,
                isTransactionRoot: true,
                transactionName: trimmedNonEmpty(transaction.name)
            )
            insertOrMerge(rootNode, into: &nodesByID, order: &insertionOrder)

            for child in transaction.spans {
                let normalizedChild = normalizeSpan(child, fallbackTraceID: bundle.traceID)
                let childNode = RawSpanNode(
                    spanID: normalizedChild.spanID,
                    parentSpanID: sanitizedParentID(normalizedChild.parentSpanID, selfSpanID: normalizedChild.spanID),
                    span: normalizedChild,
                    isTransactionRoot: false,
                    transactionName: nil
                )
                insertOrMerge(childNode, into: &nodesByID, order: &insertionOrder)
            }
        }

        return insertionOrder.compactMap { nodesByID[$0] }
    }

    private static func normalizeSpan(_ span: TraceSpan, fallbackTraceID: String) -> TraceSpan {
        let trimmedSpanID = span.spanID.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTraceID = trimmedNonEmpty(span.traceID) ?? fallbackTraceID
        return TraceSpan(
            spanID: trimmedSpanID,
            parentSpanID: trimmedNonEmpty(span.parentSpanID),
            traceID: resolvedTraceID,
            operation: trimmedNonEmpty(span.operation),
            description: trimmedNonEmpty(span.description),
            status: span.status,
            startTimestamp: span.startTimestamp,
            endTimestamp: max(span.endTimestamp, span.startTimestamp),
            service: trimmedNonEmpty(span.service),
            attributes: span.attributes
        )
    }

    private static func insertOrMerge(
        _ incoming: RawSpanNode,
        into map: inout [String: RawSpanNode],
        order: inout [String]
    ) {
        guard !incoming.spanID.isEmpty else {
            return
        }
        guard let existing = map[incoming.spanID] else {
            map[incoming.spanID] = incoming
            order.append(incoming.spanID)
            return
        }

        let primary = incoming.isTransactionRoot && !existing.isTransactionRoot ? incoming : existing
        let secondary = incoming.isTransactionRoot && !existing.isTransactionRoot ? existing : incoming

        var mergedAttributes = secondary.span.attributes
        mergedAttributes.merge(primary.span.attributes) { _, preferred in preferred }

        let mergedSpan = TraceSpan(
            spanID: primary.spanID,
            parentSpanID: primary.parentSpanID ?? secondary.parentSpanID,
            traceID: primary.span.traceID,
            operation: primary.span.operation ?? secondary.span.operation,
            description: primary.span.description ?? secondary.span.description,
            status: primary.span.status ?? secondary.span.status,
            startTimestamp: min(primary.span.startTimestamp, secondary.span.startTimestamp),
            endTimestamp: max(primary.span.endTimestamp, secondary.span.endTimestamp),
            service: primary.span.service ?? secondary.span.service,
            attributes: mergedAttributes
        )

        map[incoming.spanID] = RawSpanNode(
            spanID: primary.spanID,
            parentSpanID: primary.parentSpanID ?? secondary.parentSpanID,
            span: mergedSpan,
            isTransactionRoot: primary.isTransactionRoot || secondary.isTransactionRoot,
            transactionName: primary.transactionName ?? secondary.transactionName
        )
    }

    internal static func sanitizedParentID(_ rawParentID: String?, selfSpanID: String) -> String? {
        guard let trimmed = trimmedNonEmpty(rawParentID), trimmed != selfSpanID else {
            return nil
        }
        return trimmed
    }

    internal static func trimmedNonEmpty(_ value: String?) -> String? {
        guard let value else {
            return nil
        }
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}

// MARK: - Graph Construction & Iterative DFS

extension TraceWaterfallBuilder {
    private struct TraversalFrame {
        let spanID: String
        let depth: Int
        let parentID: String?
        let isOrphan: Bool
        let brokenCycle: Bool
    }

    private struct VisitedRecord {
        let spanID: String
        let depth: Int
        let isOrphan: Bool
        let brokenCycle: Bool
    }

    private struct TraversalState {
        var visited: Set<String> = []
        var ordered: [VisitedRecord] = []
        var actualChildren: [String: Set<String>] = [:]
    }

    internal static func buildGraph(
        nodes: [RawSpanNode],
        nodesByID: [String: RawSpanNode]
    ) -> SpanGraph {
        var childrenByParentID: [String: [String]] = [:]
        var initialRoots: [String] = []
        var orphanSpanIDs: Set<String> = []

        for node in nodes {
            if let parentID = node.parentSpanID {
                if nodesByID[parentID] != nil {
                    childrenByParentID[parentID, default: []].append(node.spanID)
                } else {
                    orphanSpanIDs.insert(node.spanID)
                    initialRoots.append(node.spanID)
                }
            } else {
                initialRoots.append(node.spanID)
            }
        }

        let comparator: (String, String) -> Bool = { lhsID, rhsID in
            compareSpanIDs(lhsID, rhsID, nodesByID: nodesByID)
        }
        initialRoots.sort(by: comparator)
        for parentID in childrenByParentID.keys {
            childrenByParentID[parentID]?.sort(by: comparator)
        }

        return SpanGraph(
            childrenByParentID: childrenByParentID,
            initialRoots: initialRoots,
            orphanSpanIDs: orphanSpanIDs
        )
    }

    internal static func traverseDepthFirst(
        nodes: [RawSpanNode],
        nodesByID: [String: RawSpanNode],
        graph: SpanGraph
    ) -> [OrderedSpanEntry] {
        var state = TraversalState()
        state.visited.reserveCapacity(nodes.count)
        state.ordered.reserveCapacity(nodes.count)

        for rootID in graph.initialRoots where !state.visited.contains(rootID) {
            let seed = TraversalFrame(
                spanID: rootID,
                depth: 0,
                parentID: nil,
                isOrphan: graph.orphanSpanIDs.contains(rootID),
                brokenCycle: false
            )
            drainSubtree(from: seed, graph: graph, state: &state)
        }

        if state.visited.count < nodes.count {
            let remaining = nodes.map(\.spanID).sorted { compareSpanIDs($0, $1, nodesByID: nodesByID) }
            for candidateID in remaining where !state.visited.contains(candidateID) {
                let seed = TraversalFrame(
                    spanID: candidateID,
                    depth: 0,
                    parentID: nil,
                    isOrphan: false,
                    brokenCycle: true
                )
                drainSubtree(from: seed, graph: graph, state: &state)
            }
        }

        return state.ordered.map { record in
            OrderedSpanEntry(
                spanID: record.spanID,
                depth: record.depth,
                isOrphan: record.isOrphan,
                hasBrokenCycleParent: record.brokenCycle,
                visitedChildIDs: state.actualChildren[record.spanID] ?? []
            )
        }
    }

    private static func drainSubtree(
        from root: TraversalFrame,
        graph: SpanGraph,
        state: inout TraversalState
    ) {
        var stack = [root]
        while let frame = stack.popLast() {
            guard state.visited.insert(frame.spanID).inserted else {
                continue
            }
            if let parentID = frame.parentID {
                state.actualChildren[parentID, default: []].insert(frame.spanID)
            }
            state.ordered.append(
                VisitedRecord(
                    spanID: frame.spanID,
                    depth: frame.depth,
                    isOrphan: frame.isOrphan,
                    brokenCycle: frame.brokenCycle
                )
            )
            let children = graph.childrenByParentID[frame.spanID] ?? []
            for childID in children.reversed() where !state.visited.contains(childID) {
                stack.append(
                    TraversalFrame(
                        spanID: childID,
                        depth: frame.depth + 1,
                        parentID: frame.spanID,
                        isOrphan: false,
                        brokenCycle: false
                    )
                )
            }
        }
    }

    private static func compareSpanIDs(
        _ lhsID: String,
        _ rhsID: String,
        nodesByID: [String: RawSpanNode]
    ) -> Bool {
        guard let lhs = nodesByID[lhsID], let rhs = nodesByID[rhsID] else {
            return lhsID < rhsID
        }
        if lhs.span.startTimestamp != rhs.span.startTimestamp {
            return lhs.span.startTimestamp < rhs.span.startTimestamp
        }
        if lhs.span.endTimestamp != rhs.span.endTimestamp {
            return lhs.span.endTimestamp > rhs.span.endTimestamp
        }
        if lhs.isTransactionRoot != rhs.isTransactionRoot {
            return lhs.isTransactionRoot && !rhs.isTransactionRoot
        }
        return lhsID < rhsID
    }
}
