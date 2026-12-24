// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation

/// Canonical flowchart layout direction derived from `DashboardMermaidFlowchartModel.direction`.
public enum FlowchartLayoutDirection: String, Sendable, Equatable, Hashable {
    case leftToRight = "LR"
    case rightToLeft = "RL"
    case topToBottom = "TD"
    case bottomToTop = "BT"

    public var isHorizontal: Bool {
        self == .leftToRight || self == .rightToLeft
    }

    public init(rawDirection: String) {
        switch rawDirection.uppercased() {
        case "LR":
            self = .leftToRight
        case "RL":
            self = .rightToLeft
        case "BT":
            self = .bottomToTop
        default:
            self = .topToBottom
        }
    }
}

/// Deterministic geometric layout of one flowchart vertex.
public struct FlowchartNodeLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let label: String
    public let shape: String
    public let frame: CGRect
    public let layer: Int
    public let order: Int
    public let subgraphID: String

    public init(
        id: String,
        label: String,
        shape: String,
        frame: CGRect,
        layer: Int,
        order: Int,
        subgraphID: String
    ) {
        self.id = id
        self.label = label
        self.shape = shape
        self.frame = frame
        self.layer = layer
        self.order = order
        self.subgraphID = subgraphID
    }
}

/// Deterministic geometric layout of one flowchart edge and its label/overlay anchor.
public struct FlowchartEdgeLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let userDefinedID: Bool
    public let from: String
    public let to: String
    public let stroke: String
    public let arrowType: String
    public let labelText: String?
    public let points: [CGPoint]
    public let labelCenter: CGPoint
    public let isBackEdge: Bool

    public init(
        id: String,
        userDefinedID: Bool,
        from: String,
        to: String,
        stroke: String,
        arrowType: String,
        labelText: String?,
        points: [CGPoint],
        labelCenter: CGPoint,
        isBackEdge: Bool
    ) {
        self.id = id
        self.userDefinedID = userDefinedID
        self.from = from
        self.to = to
        self.stroke = stroke
        self.arrowType = arrowType
        self.labelText = labelText
        self.points = points
        self.labelCenter = labelCenter
        self.isBackEdge = isBackEdge
    }
}

/// Deterministic geometric bounding frame of one flowchart subgraph container.
public struct FlowchartSubgraphLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let title: String
    public let parentID: String
    public let frame: CGRect
    public let depth: Int

    public init(
        id: String,
        title: String,
        parentID: String,
        frame: CGRect,
        depth: Int
    ) {
        self.id = id
        self.title = title
        self.parentID = parentID
        self.frame = frame
        self.depth = depth
    }
}

/// Complete deterministic layout produced strictly from a parsed ``DashboardMermaidFlowchartModel``.
///
/// Coordinates depend solely on parsed AST structure (never live telemetry values), guaranteeing
/// zero layout shift across periodic metric refreshes.
public struct FlowchartLayout: Sendable, Equatable {
    public let direction: FlowchartLayoutDirection
    public let canvasSize: CGSize
    public let nodes: [FlowchartNodeLayout]
    public let edges: [FlowchartEdgeLayout]
    public let subgraphs: [FlowchartSubgraphLayout]

    public init(
        direction: FlowchartLayoutDirection,
        canvasSize: CGSize,
        nodes: [FlowchartNodeLayout],
        edges: [FlowchartEdgeLayout],
        subgraphs: [FlowchartSubgraphLayout]
    ) {
        self.direction = direction
        self.canvasSize = canvasSize
        self.nodes = nodes
        self.edges = edges
        self.subgraphs = subgraphs
    }
}
