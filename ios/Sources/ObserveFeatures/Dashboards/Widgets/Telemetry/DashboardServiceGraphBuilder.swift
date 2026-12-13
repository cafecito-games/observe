// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI

/// Pure, deterministic builder transforming a ``ServiceGraph`` domain model into a
/// ``DashboardServiceGraphPresentation`` with separated bidirectional arcs, dense-graph overview
/// capping, exact units, and honest sampling/coverage/truncation indicators.
public enum DashboardServiceGraphBuilder: Sendable {
    /// Maximum distinct service nodes drawn simultaneously in the interactive canvas overview.
    public static let maxDiagramNodes = 12
    /// Maximum directed edges drawn simultaneously in the interactive canvas overview.
    public static let maxDiagramEdges = 24
    /// Maximum directed edge rows rendered in non-interactive Glance mode.
    public static let maxGlanceEdgeRows = 4

    internal static let criticalErrorFractionThreshold = 0.05

    /// Builds a deterministic presentation model for `graph`.
    public static func build(from graph: ServiceGraph) -> DashboardServiceGraphPresentation {
        let rankedNodes = extractRankedNodes(from: graph.edges)
        let diagramNodes = layoutNodes(Array(rankedNodes.prefix(maxDiagramNodes)))
        let positionsByName = Dictionary(uniqueKeysWithValues: diagramNodes.map { ($0.name, $0.normalizedPosition) })

        let allEdgeIDs = Set(graph.edges.map(\.id))
        let eligibleDiagramEdgeIDs = selectDiagramEdgeIDs(
            edges: graph.edges,
            diagramNodeNames: Set(diagramNodes.map(\.name))
        )
        let edgeRows = graph.edges.map { edge in
            buildEdgeRow(
                edge: edge,
                allEdgeIDs: allEdgeIDs,
                eligibleDiagramEdgeIDs: eligibleDiagramEdgeIDs,
                positionsByName: positionsByName
            )
        }
        let diagramEdges = edgeRows.filter(\.isShownInDiagram)
        let isDenseDiagramCapped = diagramEdges.count < edgeRows.count || diagramNodes.count < rankedNodes.count
        let status = buildStatusMetadata(
            graph: graph,
            edgeRows: edgeRows,
            shownDiagramEdges: diagramEdges.count,
            totalNodeCount: rankedNodes.count,
            isDenseDiagramCapped: isDenseDiagramCapped
        )

        return DashboardServiceGraphPresentation(
            graph: graph,
            diagramNodes: diagramNodes,
            edges: edgeRows,
            diagramEdges: diagramEdges,
            totalNodeCount: rankedNodes.count,
            isDenseDiagramCapped: isDenseDiagramCapped,
            denseDiagramNotice: status.denseDiagramNotice,
            glanceDenseNotice: status.glanceDenseNotice,
            defaultSelectedEdgeID: selectDefaultEdgeID(from: edgeRows),
            samplingNotice: status.samplingNotice,
            truncationBanners: status.truncationBanners,
            coverageItems: status.coverageItems,
            coverageSummary: status.coverageSummary,
            overallSeverity: status.overallSeverity,
            subtitle: status.subtitle,
            accessibilitySummary: status.accessibilitySummary
        )
    }

    // MARK: - Nodes & Deterministic Layout

    private struct NodeAccumulator {
        var incomingCalls = 0
        var outgoingCalls = 0

        var totalIncidentCalls: Int {
            Self.saturatingAdd(incomingCalls, outgoingCalls)
        }

        mutating func addIncoming(_ calls: Int) {
            incomingCalls = Self.saturatingAdd(incomingCalls, max(0, calls))
        }

        mutating func addOutgoing(_ calls: Int) {
            outgoingCalls = Self.saturatingAdd(outgoingCalls, max(0, calls))
        }

        private static func saturatingAdd(_ lhs: Int, _ rhs: Int) -> Int {
            let (sum, overflow) = lhs.addingReportingOverflow(rhs)
            return overflow ? Int.max : sum
        }
    }

    private struct RankedNode {
        let name: String
        let incomingCalls: Int
        let outgoingCalls: Int
        let paletteIndex: Int
    }

    private static func extractRankedNodes(from edges: [ServiceGraphEdge]) -> [RankedNode] {
        var countsByService: [String: NodeAccumulator] = [:]
        for edge in edges {
            countsByService[edge.source, default: NodeAccumulator()].addOutgoing(edge.calls)
            countsByService[edge.target, default: NodeAccumulator()].addIncoming(edge.calls)
        }

        let ordered = countsByService.sorted { lhs, rhs in
            if lhs.value.totalIncidentCalls != rhs.value.totalIncidentCalls {
                return lhs.value.totalIncidentCalls > rhs.value.totalIncidentCalls
            }
            return lhs.key < rhs.key
        }

        let paletteSlots = TraceWaterfallBuilder.servicePaletteIndices
        return ordered.enumerated().map { index, entry in
            RankedNode(
                name: entry.key,
                incomingCalls: entry.value.incomingCalls,
                outgoingCalls: entry.value.outgoingCalls,
                paletteIndex: paletteSlots[index % paletteSlots.count]
            )
        }
    }

    private static func layoutNodes(_ nodes: [RankedNode]) -> [DashboardServiceGraphNode] {
        let positions = deterministicNodePositions(count: nodes.count)
        return zip(nodes, positions).map { node, position in
            let incomingText = "\(DashboardTelemetryFormatting.formatCount(node.incomingCalls)) incoming"
            let outgoingText = "\(DashboardTelemetryFormatting.formatCount(node.outgoingCalls)) outgoing"
            return DashboardServiceGraphNode(
                name: node.name,
                paletteIndex: node.paletteIndex,
                incomingCalls: node.incomingCalls,
                outgoingCalls: node.outgoingCalls,
                normalizedPosition: position,
                accessibilityLabel: "Service \(node.name), \(outgoingText), \(incomingText)"
            )
        }
    }

    private static func deterministicNodePositions(count: Int) -> [CGPoint] {
        guard count > 0 else {
            return []
        }
        if count == 1 {
            return [CGPoint(x: 0.5, y: 0.5)]
        }
        if count == 2 {
            return [CGPoint(x: 0.22, y: 0.5), CGPoint(x: 0.78, y: 0.5)]
        }
        let radius: Double = count == 3 ? 0.31 : 0.36
        let centerY: Double = count == 3 ? 0.54 : 0.5
        let startAngle = -Double.pi / 2
        return (0..<count).map { index in
            let angle = startAngle + (2 * Double.pi * Double(index) / Double(count))
            return CGPoint(x: 0.5 + radius * cos(angle), y: centerY + radius * sin(angle))
        }
    }

    // MARK: - Directed Edge Selection & Geometry

    private static func selectDiagramEdgeIDs(
        edges: [ServiceGraphEdge],
        diagramNodeNames: Set<String>
    ) -> Set<ServiceGraphEdge.DirectedEdgeID> {
        var selected: Set<ServiceGraphEdge.DirectedEdgeID> = []
        for edge in edges {
            guard diagramNodeNames.contains(edge.source), diagramNodeNames.contains(edge.target) else {
                continue
            }
            if selected.count >= maxDiagramEdges {
                break
            }
            selected.insert(edge.id)
        }
        return selected
    }

    private static func buildEdgeRow(
        edge: ServiceGraphEdge,
        allEdgeIDs: Set<ServiceGraphEdge.DirectedEdgeID>,
        eligibleDiagramEdgeIDs: Set<ServiceGraphEdge.DirectedEdgeID>,
        positionsByName: [String: CGPoint]
    ) -> DashboardServiceGraphEdgeRow {
        let reverseID = ServiceGraphEdge.DirectedEdgeID(source: edge.target, target: edge.source)
        let hasReverseEdge = allEdgeIDs.contains(reverseID)
        let isShownInDiagram = eligibleDiagramEdgeIDs.contains(edge.id)
        let geometry: DashboardServiceGraphEdgeGeometry?
        if isShownInDiagram, let start = positionsByName[edge.source], let end = positionsByName[edge.target] {
            geometry = makeEdgeGeometry(
                start: start,
                end: end,
                hasReverseEdge: eligibleDiagramEdgeIDs.contains(reverseID)
            )
        } else {
            geometry = nil
        }

        let severity = classifySeverity(errorFraction: edge.errorFraction)
        let formattedThroughput = DashboardTelemetryFormatting.formatThroughput(perSecond: edge.callsPerSecond)
        let formattedErrorFraction = DashboardTelemetryFormatting.formatRatioPercent(
            edge.errorFraction,
            hasNonZeroRemainder: edge.errors < edge.knownOutcomes,
            hasNonZeroNumerator: edge.errors > 0
        )
        let formattedP95 = edge.p95Milliseconds.map(DashboardTelemetryFormatting.formatDurationMilliseconds) ?? "—"

        return DashboardServiceGraphEdgeRow(
            edge: edge,
            severity: severity,
            severitySymbolName: symbolName(for: severity),
            formattedCalls: formatCalls(edge.calls),
            formattedThroughput: formattedThroughput,
            formattedErrorFraction: formattedErrorFraction,
            formattedP95: formattedP95,
            unknownOutcomesNote: formatNote(
                count: edge.unknownOutcomes,
                singular: "unknown outcome",
                plural: "unknown outcomes"
            ),
            missingDurationsNote: formatNote(
                count: edge.missingDurations,
                singular: "missing duration",
                plural: "missing durations"
            ),
            hasReverseEdge: hasReverseEdge,
            isShownInDiagram: isShownInDiagram,
            geometry: geometry,
            accessibilityLabel: makeEdgeAccessibilityLabel(
                edge: edge,
                formattedThroughput: formattedThroughput,
                formattedErrorFraction: formattedErrorFraction,
                formattedP95: formattedP95
            )
        )
    }

    internal static func makeEdgeGeometry(
        start: CGPoint,
        end: CGPoint,
        hasReverseEdge: Bool
    ) -> DashboardServiceGraphEdgeGeometry {
        let dx = end.x - start.x
        let dy = end.y - start.y
        let chordLength = max(hypot(dx, dy), 0.0001)
        let normalX = -dy / chordLength
        let normalY = dx / chordLength
        let offsetMagnitude: CGFloat = hasReverseEdge ? 0.16 : 0.03

        let controlX = min(max((start.x + end.x) / 2 + normalX * offsetMagnitude, 0.06), 0.94)
        let controlY = min(max((start.y + end.y) / 2 + normalY * offsetMagnitude, 0.06), 0.94)
        let controlPoint = CGPoint(x: controlX, y: controlY)
        let midpoint = CGPoint(
            x: 0.25 * start.x + 0.5 * controlPoint.x + 0.25 * end.x,
            y: 0.25 * start.y + 0.5 * controlPoint.y + 0.25 * end.y
        )
        return DashboardServiceGraphEdgeGeometry(
            startPoint: start,
            controlPoint: controlPoint,
            endPoint: end,
            midpoint: midpoint,
            hasReverseEdge: hasReverseEdge
        )
    }
}
