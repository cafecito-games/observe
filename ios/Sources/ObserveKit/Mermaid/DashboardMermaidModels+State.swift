// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

public enum DashboardMermaidStateKind: String, Sendable, Hashable, CaseIterable, Codable {
    case plain
    case composite
    case start
    case end
    case fork
    case join
    case choice
}

public struct DashboardMermaidStateModel: Sendable, Equatable, Hashable {
    public let direction: String
    public let states: [DashboardMermaidStateNode]
    public let regions: [DashboardMermaidStateRegion]
    public let transitions: [DashboardMermaidStateTransition]
    public let notes: [DashboardMermaidStateNote]
    public let classes: [DashboardMermaidStateClassDef]
    public let hideEmptyDescription: Bool
    public let accTitle: String
    public let accDescr: String

    public init(
        direction: String,
        states: [DashboardMermaidStateNode],
        regions: [DashboardMermaidStateRegion],
        transitions: [DashboardMermaidStateTransition],
        notes: [DashboardMermaidStateNote],
        classes: [DashboardMermaidStateClassDef],
        hideEmptyDescription: Bool,
        accTitle: String,
        accDescr: String
    ) {
        self.direction = direction
        self.states = states
        self.regions = regions
        self.transitions = transitions
        self.notes = notes
        self.classes = classes
        self.hideEmptyDescription = hideEmptyDescription
        self.accTitle = accTitle
        self.accDescr = accDescr
    }
}

public struct DashboardMermaidStateNode: Sendable, Equatable, Hashable {
    public let id: String
    public let kind: DashboardMermaidStateKind
    public let descriptions: [String]
    public let parentID: String
    public let direction: String
    public let classes: [String]
    public let styles: [String]
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        kind: DashboardMermaidStateKind,
        descriptions: [String],
        parentID: String,
        direction: String,
        classes: [String],
        styles: [String],
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.kind = kind
        self.descriptions = descriptions
        self.parentID = parentID
        self.direction = direction
        self.classes = classes
        self.styles = styles
        self.span = span
    }
}

public struct DashboardMermaidStateRegion: Sendable, Equatable, Hashable {
    public let id: String
    public let parentID: String
    public let direction: String
    public let span: DashboardMermaidSpan

    public init(id: String, parentID: String, direction: String, span: DashboardMermaidSpan) {
        self.id = id
        self.parentID = parentID
        self.direction = direction
        self.span = span
    }
}

public struct DashboardMermaidStateTransition: Sendable, Equatable, Hashable {
    public let selector: String
    public let from: String
    public let to: String
    public let fromDisplay: String
    public let toDisplay: String
    public let label: String
    public let span: DashboardMermaidSpan

    public init(
        selector: String,
        from: String,
        to: String,
        fromDisplay: String,
        toDisplay: String,
        label: String,
        span: DashboardMermaidSpan
    ) {
        self.selector = selector
        self.from = from
        self.to = to
        self.fromDisplay = fromDisplay
        self.toDisplay = toDisplay
        self.label = label
        self.span = span
    }
}

public struct DashboardMermaidStateNote: Sendable, Equatable, Hashable {
    public let target: String
    public let side: String
    public let text: String
    public let floating: Bool
    public let span: DashboardMermaidSpan

    public init(target: String, side: String, text: String, floating: Bool, span: DashboardMermaidSpan) {
        self.target = target
        self.side = side
        self.text = text
        self.floating = floating
        self.span = span
    }
}

public struct DashboardMermaidStateClassDef: Sendable, Equatable, Hashable {
    public let id: String
    public let styles: [String]
    public let span: DashboardMermaidSpan

    public init(id: String, styles: [String], span: DashboardMermaidSpan) {
        self.id = id
        self.styles = styles
        self.span = span
    }
}
