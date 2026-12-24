// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Syntactic origin of a diagram label matching Go `mermaid.LabelKind`.
public enum DashboardMermaidLabelKind: String, Sendable, Hashable, Codable {
    case text
    case string
    case markdown
}

/// Normalized diagram label text and its syntactic origin.
public struct DashboardMermaidLabel: Sendable, Equatable, Hashable, Codable {
    public let text: String
    public let kind: DashboardMermaidLabelKind

    public init(text: String, kind: DashboardMermaidLabelKind) {
        self.text = text
        self.kind = kind
    }
}

/// Typed AST and bindable target inventory produced by `DashboardMermaidParser.parse(_:options:)`.
public struct DashboardMermaidDocument: Sendable, Equatable, Hashable {
    public let syntax: DashboardMermaidSyntax
    public let headerKeyword: String
    public let flowchart: DashboardMermaidFlowchartModel?
    public let architecture: DashboardMermaidArchitectureModel?
    public let sequence: DashboardMermaidSequenceModel?
    public let state: DashboardMermaidStateModel?
    public let targets: DashboardMermaidTargetInventory

    public init(
        syntax: DashboardMermaidSyntax,
        headerKeyword: String,
        flowchart: DashboardMermaidFlowchartModel? = nil,
        architecture: DashboardMermaidArchitectureModel? = nil,
        sequence: DashboardMermaidSequenceModel? = nil,
        state: DashboardMermaidStateModel? = nil,
        targets: DashboardMermaidTargetInventory = DashboardMermaidTargetInventory()
    ) {
        self.syntax = syntax
        self.headerKeyword = headerKeyword
        self.flowchart = flowchart
        self.architecture = architecture
        self.sequence = sequence
        self.state = state
        self.targets = targets
    }
}

public struct DashboardMermaidFlowchartModel: Sendable, Equatable, Hashable {
    public let direction: String
    public let nodes: [DashboardMermaidFlowchartNode]
    public let edges: [DashboardMermaidFlowchartEdge]
    public let subgraphs: [DashboardMermaidFlowchartSubgraph]
    public let classes: [DashboardMermaidFlowchartClassDef]
    public let accTitle: String
    public let accDescr: String

    public init(
        direction: String,
        nodes: [DashboardMermaidFlowchartNode],
        edges: [DashboardMermaidFlowchartEdge],
        subgraphs: [DashboardMermaidFlowchartSubgraph],
        classes: [DashboardMermaidFlowchartClassDef],
        accTitle: String,
        accDescr: String
    ) {
        self.direction = direction
        self.nodes = nodes
        self.edges = edges
        self.subgraphs = subgraphs
        self.classes = classes
        self.accTitle = accTitle
        self.accDescr = accDescr
    }
}

public struct DashboardMermaidFlowchartNode: Sendable, Equatable, Hashable {
    public let id: String
    public let label: DashboardMermaidLabel
    public let shape: String
    public let classes: [String]
    public let styles: [String]
    public let subgraphID: String
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        label: DashboardMermaidLabel,
        shape: String,
        classes: [String],
        styles: [String],
        subgraphID: String,
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.label = label
        self.shape = shape
        self.classes = classes
        self.styles = styles
        self.subgraphID = subgraphID
        self.span = span
    }
}

public struct DashboardMermaidFlowchartEdge: Sendable, Equatable, Hashable {
    public let id: String
    public let userDefinedID: Bool
    public let from: String
    public let to: String
    public let stroke: String
    public let arrowType: String
    public let length: Int
    public let label: DashboardMermaidLabel?
    public let styles: [String]
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        userDefinedID: Bool,
        from: String,
        to: String,
        stroke: String,
        arrowType: String,
        length: Int,
        label: DashboardMermaidLabel?,
        styles: [String],
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.userDefinedID = userDefinedID
        self.from = from
        self.to = to
        self.stroke = stroke
        self.arrowType = arrowType
        self.length = length
        self.label = label
        self.styles = styles
        self.span = span
    }
}

public struct DashboardMermaidFlowchartSubgraph: Sendable, Equatable, Hashable {
    public let id: String
    public let title: DashboardMermaidLabel
    public let direction: String
    public let parentID: String
    public let nodeIDs: [String]
    public let classes: [String]
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        title: DashboardMermaidLabel,
        direction: String,
        parentID: String,
        nodeIDs: [String],
        classes: [String],
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.title = title
        self.direction = direction
        self.parentID = parentID
        self.nodeIDs = nodeIDs
        self.classes = classes
        self.span = span
    }
}

public struct DashboardMermaidFlowchartClassDef: Sendable, Equatable, Hashable {
    public let id: String
    public let styles: [String]
    public let span: DashboardMermaidSpan

    public init(id: String, styles: [String], span: DashboardMermaidSpan) {
        self.id = id
        self.styles = styles
        self.span = span
    }
}
