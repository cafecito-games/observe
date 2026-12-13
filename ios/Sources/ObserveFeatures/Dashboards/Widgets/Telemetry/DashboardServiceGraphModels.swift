// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Deterministic service node positioned inside the normalized `0...1` graph diagram coordinate space.
public struct DashboardServiceGraphNode: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let paletteIndex: Int
    public let incomingCalls: Int
    public let outgoingCalls: Int
    public let normalizedPosition: CGPoint
    public let accessibilityLabel: String

    public var totalIncidentCalls: Int {
        let (sum, overflow) = max(0, incomingCalls).addingReportingOverflow(max(0, outgoingCalls))
        return overflow ? Int.max : sum
    }

    public init(
        name: String,
        paletteIndex: Int,
        incomingCalls: Int,
        outgoingCalls: Int,
        normalizedPosition: CGPoint,
        accessibilityLabel: String
    ) {
        self.name = name
        self.paletteIndex = paletteIndex
        self.incomingCalls = incomingCalls
        self.outgoingCalls = outgoingCalls
        self.normalizedPosition = normalizedPosition
        self.accessibilityLabel = accessibilityLabel
    }
}

/// Deterministic quadratic Bézier geometry for one directed service dependency arc (`source -> target`).
///
/// Opposing edges (`A -> B` and `B -> A`) receive symmetric opposite-side control-point offsets so
/// their rendered paths, arrowheads, and selection hit targets remain visually and interactively distinct.
public struct DashboardServiceGraphEdgeGeometry: Sendable, Hashable {
    public let startPoint: CGPoint
    public let controlPoint: CGPoint
    public let endPoint: CGPoint
    public let midpoint: CGPoint
    public let hasReverseEdge: Bool

    public init(
        startPoint: CGPoint,
        controlPoint: CGPoint,
        endPoint: CGPoint,
        midpoint: CGPoint,
        hasReverseEdge: Bool
    ) {
        self.startPoint = startPoint
        self.controlPoint = controlPoint
        self.endPoint = endPoint
        self.midpoint = midpoint
        self.hasReverseEdge = hasReverseEdge
    }

    /// Evaluates the quadratic Bézier curve at `parameter` in `0...1` scaled into `size`.
    public func point(at parameter: CGFloat, in size: CGSize) -> CGPoint {
        let clamped = min(max(parameter, 0), 1)
        let inverse = 1 - clamped
        let xValue =
            inverse * inverse * startPoint.x
            + 2 * inverse * clamped * controlPoint.x
            + clamped * clamped * endPoint.x
        let yValue =
            inverse * inverse * startPoint.y
            + 2 * inverse * clamped * controlPoint.y
            + clamped * clamped * endPoint.y
        return CGPoint(x: xValue * size.width, y: yValue * size.height)
    }

    /// Evaluates the curve tangent angle at `parameter` in `0...1` scaled into `size`.
    public func tangentAngle(at parameter: CGFloat, in size: CGSize) -> Angle {
        let clamped = min(max(parameter, 0), 1)
        let dx =
            (2 * (1 - clamped) * (controlPoint.x - startPoint.x)
                + 2 * clamped * (endPoint.x - controlPoint.x)) * size.width
        let dy =
            (2 * (1 - clamped) * (controlPoint.y - startPoint.y)
                + 2 * clamped * (endPoint.y - controlPoint.y)) * size.height
        return Angle(radians: Double(atan2(dy, dx)))
    }
}

/// Formatted presentation row for one directed service dependency edge.
public struct DashboardServiceGraphEdgeRow: Sendable, Hashable, Identifiable {
    public var id: ServiceGraphEdge.DirectedEdgeID {
        edge.id
    }

    public let edge: ServiceGraphEdge
    public let severity: ObserveSeverity
    public let severitySymbolName: String
    public let formattedCalls: String
    public let formattedThroughput: String
    public let formattedErrorFraction: String
    public let formattedP95: String
    public let unknownOutcomesNote: String?
    public let missingDurationsNote: String?
    public let hasReverseEdge: Bool
    public let isShownInDiagram: Bool
    public let geometry: DashboardServiceGraphEdgeGeometry?
    public let accessibilityLabel: String

    public init(
        edge: ServiceGraphEdge,
        severity: ObserveSeverity,
        severitySymbolName: String,
        formattedCalls: String,
        formattedThroughput: String,
        formattedErrorFraction: String,
        formattedP95: String,
        unknownOutcomesNote: String?,
        missingDurationsNote: String?,
        hasReverseEdge: Bool,
        isShownInDiagram: Bool,
        geometry: DashboardServiceGraphEdgeGeometry?,
        accessibilityLabel: String
    ) {
        self.edge = edge
        self.severity = severity
        self.severitySymbolName = severitySymbolName
        self.formattedCalls = formattedCalls
        self.formattedThroughput = formattedThroughput
        self.formattedErrorFraction = formattedErrorFraction
        self.formattedP95 = formattedP95
        self.unknownOutcomesNote = unknownOutcomesNote
        self.missingDurationsNote = missingDurationsNote
        self.hasReverseEdge = hasReverseEdge
        self.isShownInDiagram = isShownInDiagram
        self.geometry = geometry
        self.accessibilityLabel = accessibilityLabel
    }
}

/// Non-zero span coverage diagnostic counter surfaced in the expandable coverage summary.
public struct DashboardServiceGraphCoverageItem: Sendable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let spanCount: Int

    public init(id: String, label: String, spanCount: Int) {
        self.id = id
        self.label = label
        self.spanCount = spanCount
    }
}

/// Honest status or truncation notice rendered alongside the service dependency graph.
public struct DashboardServiceGraphStatusBanner: Sendable, Hashable, Identifiable {
    public let id: String
    public let systemImage: String
    public let title: String
    public let detail: String?
    public let severity: ObserveSeverity

    public init(
        id: String,
        systemImage: String,
        title: String,
        detail: String? = nil,
        severity: ObserveSeverity
    ) {
        self.id = id
        self.systemImage = systemImage
        self.title = title
        self.detail = detail
        self.severity = severity
    }
}

/// Complete pure presentation model for the `service_graph` dashboard widget.
public struct DashboardServiceGraphPresentation: Sendable, Hashable {
    public let graph: ServiceGraph
    public let diagramNodes: [DashboardServiceGraphNode]
    public let edges: [DashboardServiceGraphEdgeRow]
    public let diagramEdges: [DashboardServiceGraphEdgeRow]
    public let totalNodeCount: Int
    public let isDenseDiagramCapped: Bool
    public let denseDiagramNotice: String?
    public let glanceDenseNotice: String?
    public let defaultSelectedEdgeID: ServiceGraphEdge.DirectedEdgeID?
    public let samplingNotice: String?
    public let truncationBanners: [DashboardServiceGraphStatusBanner]
    public let coverageItems: [DashboardServiceGraphCoverageItem]
    public let coverageSummary: String?
    public let overallSeverity: ObserveSeverity
    public let subtitle: String
    public let accessibilitySummary: String

    public var isEmpty: Bool {
        edges.isEmpty
    }

    public var hasStatusNotices: Bool {
        hasStatusNotices(for: .viewer)
    }

    /// Returns the dense-graph or edge-cap notice appropriate for `presentationMode`.
    public func denseNotice(for presentationMode: DashboardPresentationMode) -> String? {
        switch presentationMode {
        case .viewer:
            return denseDiagramNotice
        case .glance:
            return glanceDenseNotice
        }
    }

    /// Indicates whether any status notice should be displayed for `presentationMode`.
    public func hasStatusNotices(for presentationMode: DashboardPresentationMode) -> Bool {
        samplingNotice != nil
            || !truncationBanners.isEmpty
            || coverageSummary != nil
            || denseNotice(for: presentationMode) != nil
    }

    public func edgeRow(for id: ServiceGraphEdge.DirectedEdgeID?) -> DashboardServiceGraphEdgeRow? {
        guard let id else {
            return nil
        }
        return edges.first { $0.id == id }
    }
}
