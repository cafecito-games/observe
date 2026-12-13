// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Canonical state diagram layout direction derived from `DashboardMermaidStateModel.direction`
/// or a composite/region `direction` override.
public enum StateDiagramLayoutDirection: String, Sendable, Equatable, Hashable {
    case topToBottom = "TB"
    case bottomToTop = "BT"
    case leftToRight = "LR"
    case rightToLeft = "RL"

    public var isHorizontal: Bool {
        self == .leftToRight || self == .rightToLeft
    }

    public var isReversed: Bool {
        self == .bottomToTop || self == .rightToLeft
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

/// Deterministic geometric layout of one state, composite container, or pseudostate node.
public struct StateNodeLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let kind: DashboardMermaidStateKind
    public let title: String
    public let descriptions: [String]
    public let showsDescriptionDivider: Bool
    public let parentID: String
    public let direction: StateDiagramLayoutDirection
    public let frame: CGRect
    public let headerHeight: CGFloat
    public let depth: Int

    /// Reports whether live telemetry bindings can attach to this state (`plain` or `composite`).
    public var isBindable: Bool {
        kind == .plain || kind == .composite
    }

    public init(
        id: String,
        kind: DashboardMermaidStateKind,
        title: String,
        descriptions: [String],
        showsDescriptionDivider: Bool,
        parentID: String,
        direction: StateDiagramLayoutDirection,
        frame: CGRect,
        headerHeight: CGFloat,
        depth: Int
    ) {
        self.id = id
        self.kind = kind
        self.title = title
        self.descriptions = descriptions
        self.showsDescriptionDivider = showsDescriptionDivider
        self.parentID = parentID
        self.direction = direction
        self.frame = frame
        self.headerHeight = headerHeight
        self.depth = depth
    }
}

/// Deterministic geometric bounding frame of one concurrency region (`--`) inside a composite state.
public struct StateRegionLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let parentID: String
    public let direction: StateDiagramLayoutDirection
    public let frame: CGRect

    public init(
        id: String,
        parentID: String,
        direction: StateDiagramLayoutDirection,
        frame: CGRect
    ) {
        self.id = id
        self.parentID = parentID
        self.direction = direction
        self.frame = frame
    }
}

/// Dashed divider line separating adjacent concurrency regions (`--`) inside a composite state.
public struct StateRegionDividerLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let compositeID: String
    public let start: CGPoint
    public let end: CGPoint

    public init(id: String, compositeID: String, start: CGPoint, end: CGPoint) {
        self.id = id
        self.compositeID = compositeID
        self.start = start
        self.end = end
    }
}

/// Deterministic geometric route and label anchor for one state diagram transition.
public struct StateTransitionLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let selector: String
    public let from: String
    public let to: String
    public let fromDisplay: String
    public let toDisplay: String
    public let labelText: String?
    public let points: [CGPoint]
    public let labelCenter: CGPoint
    public let isBackEdge: Bool
    public let isSelfLoop: Bool
    public let parallelSlotIndex: Int
    public let parallelSlotCount: Int

    public init(
        id: String,
        selector: String,
        from: String,
        to: String,
        fromDisplay: String,
        toDisplay: String,
        labelText: String?,
        points: [CGPoint],
        labelCenter: CGPoint,
        isBackEdge: Bool,
        isSelfLoop: Bool,
        parallelSlotIndex: Int,
        parallelSlotCount: Int
    ) {
        self.id = id
        self.selector = selector
        self.from = from
        self.to = to
        self.fromDisplay = fromDisplay
        self.toDisplay = toDisplay
        self.labelText = labelText
        self.points = points
        self.labelCenter = labelCenter
        self.isBackEdge = isBackEdge
        self.isSelfLoop = isSelfLoop
        self.parallelSlotIndex = parallelSlotIndex
        self.parallelSlotCount = parallelSlotCount
    }
}

/// Deterministic geometric layout of an attached or floating state diagram note.
public struct StateNoteLayout: Sendable, Equatable, Identifiable {
    public let id: String
    public let target: String
    public let side: String
    public let text: String
    public let floating: Bool
    public let frame: CGRect
    public let connectorStart: CGPoint?
    public let connectorEnd: CGPoint?

    public init(
        id: String,
        target: String,
        side: String,
        text: String,
        floating: Bool,
        frame: CGRect,
        connectorStart: CGPoint?,
        connectorEnd: CGPoint?
    ) {
        self.id = id
        self.target = target
        self.side = side
        self.text = text
        self.floating = floating
        self.frame = frame
        self.connectorStart = connectorStart
        self.connectorEnd = connectorEnd
    }
}

/// Complete deterministic layout produced strictly from a parsed ``DashboardMermaidStateModel``.
///
/// Coordinates depend solely on parsed AST structure (never live telemetry values), guaranteeing
/// zero layout shift across periodic metric refreshes.
public struct StateDiagramLayout: Sendable, Equatable {
    public let direction: StateDiagramLayoutDirection
    public let canvasSize: CGSize
    public let states: [StateNodeLayout]
    public let regions: [StateRegionLayout]
    public let regionDividers: [StateRegionDividerLayout]
    public let transitions: [StateTransitionLayout]
    public let notes: [StateNoteLayout]
    public let accTitle: String
    public let accDescr: String

    public init(
        direction: StateDiagramLayoutDirection,
        canvasSize: CGSize,
        states: [StateNodeLayout],
        regions: [StateRegionLayout],
        regionDividers: [StateRegionDividerLayout],
        transitions: [StateTransitionLayout],
        notes: [StateNoteLayout],
        accTitle: String,
        accDescr: String
    ) {
        self.direction = direction
        self.canvasSize = canvasSize
        self.states = states
        self.regions = regions
        self.regionDividers = regionDividers
        self.transitions = transitions
        self.notes = notes
        self.accTitle = accTitle
        self.accDescr = accDescr
    }
}
