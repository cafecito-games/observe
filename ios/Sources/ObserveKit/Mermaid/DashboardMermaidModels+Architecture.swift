// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

public enum DashboardMermaidArchitectureSide: String, Sendable, Hashable, CaseIterable, Codable {
    case left = "L"
    case right = "R"
    case top = "T"
    case bottom = "B"
}

public struct DashboardMermaidArchitectureModel: Sendable, Equatable, Hashable {
    public let groups: [DashboardMermaidArchitectureGroup]
    public let services: [DashboardMermaidArchitectureService]
    public let junctions: [DashboardMermaidArchitectureJunction]
    public let edges: [DashboardMermaidArchitectureEdge]
    public let alignments: [DashboardMermaidArchitectureAlignment]
    public let title: String
    public let accTitle: String
    public let accDescr: String

    public init(
        groups: [DashboardMermaidArchitectureGroup],
        services: [DashboardMermaidArchitectureService],
        junctions: [DashboardMermaidArchitectureJunction],
        edges: [DashboardMermaidArchitectureEdge],
        alignments: [DashboardMermaidArchitectureAlignment],
        title: String,
        accTitle: String,
        accDescr: String
    ) {
        self.groups = groups
        self.services = services
        self.junctions = junctions
        self.edges = edges
        self.alignments = alignments
        self.title = title
        self.accTitle = accTitle
        self.accDescr = accDescr
    }
}

public struct DashboardMermaidArchitectureGroup: Sendable, Equatable, Hashable {
    public let id: String
    public let icon: String
    public let label: String
    public let labelMarkdown: Bool
    public let parentID: String
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        icon: String,
        label: String,
        labelMarkdown: Bool,
        parentID: String,
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.icon = icon
        self.label = label
        self.labelMarkdown = labelMarkdown
        self.parentID = parentID
        self.span = span
    }
}

public struct DashboardMermaidArchitectureService: Sendable, Equatable, Hashable {
    public let id: String
    public let icon: String
    public let iconText: String
    public let label: String
    public let labelMarkdown: Bool
    public let parentID: String
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        icon: String,
        iconText: String,
        label: String,
        labelMarkdown: Bool,
        parentID: String,
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.icon = icon
        self.iconText = iconText
        self.label = label
        self.labelMarkdown = labelMarkdown
        self.parentID = parentID
        self.span = span
    }
}

public struct DashboardMermaidArchitectureJunction: Sendable, Equatable, Hashable {
    public let id: String
    public let parentID: String
    public let span: DashboardMermaidSpan

    public init(id: String, parentID: String, span: DashboardMermaidSpan) {
        self.id = id
        self.parentID = parentID
        self.span = span
    }
}

public struct DashboardMermaidArchitectureEdge: Sendable, Equatable, Hashable {
    public let selector: String
    public let leftID: String
    public let leftSide: DashboardMermaidArchitectureSide
    public let leftArrow: Bool
    public let leftGroup: Bool
    public let rightID: String
    public let rightSide: DashboardMermaidArchitectureSide
    public let rightArrow: Bool
    public let rightGroup: Bool
    public let label: String
    public let labelMarkdown: Bool
    public let span: DashboardMermaidSpan

    public init(
        selector: String,
        leftID: String,
        leftSide: DashboardMermaidArchitectureSide,
        leftArrow: Bool,
        leftGroup: Bool,
        rightID: String,
        rightSide: DashboardMermaidArchitectureSide,
        rightArrow: Bool,
        rightGroup: Bool,
        label: String,
        labelMarkdown: Bool,
        span: DashboardMermaidSpan
    ) {
        self.selector = selector
        self.leftID = leftID
        self.leftSide = leftSide
        self.leftArrow = leftArrow
        self.leftGroup = leftGroup
        self.rightID = rightID
        self.rightSide = rightSide
        self.rightArrow = rightArrow
        self.rightGroup = rightGroup
        self.label = label
        self.labelMarkdown = labelMarkdown
        self.span = span
    }
}

public struct DashboardMermaidArchitectureAlignment: Sendable, Equatable, Hashable {
    public let direction: String
    public let members: [String]
    public let span: DashboardMermaidSpan

    public init(direction: String, members: [String], span: DashboardMermaidSpan) {
        self.direction = direction
        self.members = members
        self.span = span
    }
}
