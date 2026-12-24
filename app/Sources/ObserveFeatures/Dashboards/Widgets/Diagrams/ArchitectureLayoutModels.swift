// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Deterministic, layout-invariant frame and header geometry for an architecture group container.
public struct ArchitectureGroupLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let label: String
    public let icon: String
    public let parentID: String
    public let depth: Int
    public let frame: CGRect
    public let headerFrame: CGRect

    public init(
        id: String,
        label: String,
        icon: String,
        parentID: String,
        depth: Int,
        frame: CGRect,
        headerFrame: CGRect
    ) {
        self.id = id
        self.label = label
        self.icon = icon
        self.parentID = parentID
        self.depth = depth
        self.frame = frame
        self.headerFrame = headerFrame
    }
}

/// Deterministic, layout-invariant frame and cardinal port anchors for an architecture service card.
public struct ArchitectureServiceLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let label: String
    public let icon: String
    public let iconText: String
    public let parentID: String
    public let frame: CGRect
    public let portAnchors: [DashboardMermaidArchitectureSide: CGPoint]

    public init(
        id: String,
        label: String,
        icon: String,
        iconText: String,
        parentID: String,
        frame: CGRect,
        portAnchors: [DashboardMermaidArchitectureSide: CGPoint]
    ) {
        self.id = id
        self.label = label
        self.icon = icon
        self.iconText = iconText
        self.parentID = parentID
        self.frame = frame
        self.portAnchors = portAnchors
    }
}

/// Deterministic layout point for a compact structural architecture junction.
public struct ArchitectureJunctionLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let parentID: String
    public let center: CGPoint
    public let frame: CGRect

    public init(id: String, parentID: String, center: CGPoint, frame: CGRect) {
        self.id = id
        self.parentID = parentID
        self.center = center
        self.frame = frame
    }
}

/// Deterministic orthogonal polyline, arrowhead flags, and collision-free label anchor for an edge.
public struct ArchitectureEdgeLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let selector: String
    public let leftID: String
    public let rightID: String
    public let leftSide: DashboardMermaidArchitectureSide
    public let rightSide: DashboardMermaidArchitectureSide
    public let leftArrow: Bool
    public let rightArrow: Bool
    public let leftGroup: Bool
    public let rightGroup: Bool
    public let labelText: String?
    public let points: [CGPoint]
    public let labelCenter: CGPoint

    public init(
        id: String,
        selector: String,
        leftID: String,
        rightID: String,
        leftSide: DashboardMermaidArchitectureSide,
        rightSide: DashboardMermaidArchitectureSide,
        leftArrow: Bool,
        rightArrow: Bool,
        leftGroup: Bool,
        rightGroup: Bool,
        labelText: String?,
        points: [CGPoint],
        labelCenter: CGPoint
    ) {
        self.id = id
        self.selector = selector
        self.leftID = leftID
        self.rightID = rightID
        self.leftSide = leftSide
        self.rightSide = rightSide
        self.leftArrow = leftArrow
        self.rightArrow = rightArrow
        self.leftGroup = leftGroup
        self.rightGroup = rightGroup
        self.labelText = labelText
        self.points = points
        self.labelCenter = labelCenter
    }
}

/// Complete deterministic layout geometry computed solely from `DashboardMermaidArchitectureModel`.
public struct ArchitectureLayout: Sendable, Equatable {
    public let title: String?
    public let accTitle: String?
    public let accDescr: String?
    public let groups: [ArchitectureGroupLayout]
    public let services: [ArchitectureServiceLayout]
    public let junctions: [ArchitectureJunctionLayout]
    public let edges: [ArchitectureEdgeLayout]
    public let canvasSize: CGSize

    public init(
        title: String?,
        accTitle: String?,
        accDescr: String?,
        groups: [ArchitectureGroupLayout],
        services: [ArchitectureServiceLayout],
        junctions: [ArchitectureJunctionLayout],
        edges: [ArchitectureEdgeLayout],
        canvasSize: CGSize
    ) {
        self.title = title
        self.accTitle = accTitle
        self.accDescr = accDescr
        self.groups = groups
        self.services = services
        self.junctions = junctions
        self.edges = edges
        self.canvasSize = canvasSize
    }
}
