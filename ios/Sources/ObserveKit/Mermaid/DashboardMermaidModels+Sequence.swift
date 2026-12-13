// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

public enum DashboardMermaidSequenceParticipantKind: String, Sendable, Hashable, CaseIterable, Codable {
    case participant
    case actor
    case boundary
    case control
    case entity
    case database
    case collections
    case queue
}

public enum DashboardMermaidSequenceArrowKind: String, Sendable, Hashable, CaseIterable, Codable {
    case solidOpen = "solid_open"
    case dottedOpen = "dotted_open"
    case solid
    case solidTop = "solid_top"
    case solidBottom = "solid_bottom"
    case stickTop = "stick_top"
    case stickBottom = "stick_bottom"
    case solidTopDotted = "solid_top_dotted"
    case solidBottomDotted = "solid_bottom_dotted"
    case stickTopDotted = "stick_top_dotted"
    case stickBottomDotted = "stick_bottom_dotted"
    case solidTopReverse = "solid_arrow_top_reverse"
    case solidBottomReverse = "solid_arrow_bottom_reverse"
    case stickTopReverse = "stick_arrow_top_reverse"
    case stickBottomReverse = "stick_arrow_bottom_reverse"
    case solidTopReverseDotted = "solid_arrow_top_reverse_dotted"
    case solidBottomReverseDotted = "solid_arrow_bottom_reverse_dotted"
    case stickTopReverseDotted = "stick_arrow_top_reverse_dotted"
    case stickBottomReverseDotted = "stick_arrow_bottom_reverse_dotted"
    case bidirectionalSolid = "bidirectional_solid"
    case dotted
    case bidirectionalDotted = "bidirectional_dotted"
    case solidCross = "solid_cross"
    case dottedCross = "dotted_cross"
    case solidPoint = "solid_point"
    case dottedPoint = "dotted_point"
}

public struct DashboardMermaidSequenceModel: Sendable, Equatable, Hashable {
    public let participants: [DashboardMermaidSequenceParticipant]
    public let boxes: [DashboardMermaidSequenceBox]
    public let statements: [DashboardMermaidSequenceStatement]
    public let title: String
    public let accTitle: String
    public let accDescr: String

    public init(
        participants: [DashboardMermaidSequenceParticipant],
        boxes: [DashboardMermaidSequenceBox],
        statements: [DashboardMermaidSequenceStatement],
        title: String,
        accTitle: String,
        accDescr: String
    ) {
        self.participants = participants
        self.boxes = boxes
        self.statements = statements
        self.title = title
        self.accTitle = accTitle
        self.accDescr = accDescr
    }
}

public struct DashboardMermaidSequenceParticipant: Sendable, Equatable, Hashable {
    public let id: String
    public let label: String
    public let kind: DashboardMermaidSequenceParticipantKind
    public let boxIndex: Int?
    public let created: Bool
    public let destroyed: Bool
    public let span: DashboardMermaidSpan

    public init(
        id: String,
        label: String,
        kind: DashboardMermaidSequenceParticipantKind,
        boxIndex: Int?,
        created: Bool,
        destroyed: Bool,
        span: DashboardMermaidSpan
    ) {
        self.id = id
        self.label = label
        self.kind = kind
        self.boxIndex = boxIndex
        self.created = created
        self.destroyed = destroyed
        self.span = span
    }
}

public struct DashboardMermaidSequenceBox: Sendable, Equatable, Hashable {
    public let label: String
    public let color: String
    public let participantIDs: [String]
    public let span: DashboardMermaidSpan

    public init(label: String, color: String, participantIDs: [String], span: DashboardMermaidSpan) {
        self.label = label
        self.color = color
        self.participantIDs = participantIDs
        self.span = span
    }
}

public indirect enum DashboardMermaidSequenceStatement: Sendable, Equatable, Hashable {
    case message(DashboardMermaidSequenceMessage)
    case note(DashboardMermaidSequenceNote)
    case activation(DashboardMermaidSequenceActivation)
    case fragment(DashboardMermaidSequenceFragment)
    case rect(DashboardMermaidSequenceRect)
    case autonumber(DashboardMermaidSequenceAutonumber)
}

public struct DashboardMermaidSequenceMessage: Sendable, Equatable, Hashable {
    public let observeID: String
    public let from: String
    public let to: String
    public let arrow: DashboardMermaidSequenceArrowKind
    public let text: String
    public let activateTarget: Bool
    public let deactivateSource: Bool
    public let centralConnection: Bool
    public let span: DashboardMermaidSpan

    public init(
        observeID: String,
        from: String,
        to: String,
        arrow: DashboardMermaidSequenceArrowKind,
        text: String,
        activateTarget: Bool,
        deactivateSource: Bool,
        centralConnection: Bool,
        span: DashboardMermaidSpan
    ) {
        self.observeID = observeID
        self.from = from
        self.to = to
        self.arrow = arrow
        self.text = text
        self.activateTarget = activateTarget
        self.deactivateSource = deactivateSource
        self.centralConnection = centralConnection
        self.span = span
    }
}

public struct DashboardMermaidSequenceNote: Sendable, Equatable, Hashable {
    public let placement: String
    public let participants: [String]
    public let text: String
    public let span: DashboardMermaidSpan

    public init(placement: String, participants: [String], text: String, span: DashboardMermaidSpan) {
        self.placement = placement
        self.participants = participants
        self.text = text
        self.span = span
    }
}

public struct DashboardMermaidSequenceActivation: Sendable, Equatable, Hashable {
    public let active: Bool
    public let participant: String
    public let span: DashboardMermaidSpan

    public init(active: Bool, participant: String, span: DashboardMermaidSpan) {
        self.active = active
        self.participant = participant
        self.span = span
    }
}

public struct DashboardMermaidSequenceFragment: Sendable, Equatable, Hashable {
    public let kind: String
    public let label: String
    public let sections: [DashboardMermaidSequenceFragmentSection]
    public let span: DashboardMermaidSpan

    public init(
        kind: String,
        label: String,
        sections: [DashboardMermaidSequenceFragmentSection],
        span: DashboardMermaidSpan
    ) {
        self.kind = kind
        self.label = label
        self.sections = sections
        self.span = span
    }
}

public struct DashboardMermaidSequenceFragmentSection: Sendable, Equatable, Hashable {
    public let label: String
    public let statements: [DashboardMermaidSequenceStatement]

    public init(label: String, statements: [DashboardMermaidSequenceStatement]) {
        self.label = label
        self.statements = statements
    }
}

public struct DashboardMermaidSequenceRect: Sendable, Equatable, Hashable {
    public let color: String
    public let statements: [DashboardMermaidSequenceStatement]
    public let span: DashboardMermaidSpan

    public init(color: String, statements: [DashboardMermaidSequenceStatement], span: DashboardMermaidSpan) {
        self.color = color
        self.statements = statements
        self.span = span
    }
}

public struct DashboardMermaidSequenceAutonumber: Sendable, Equatable, Hashable {
    public let visible: Bool
    public let start: Int?
    public let step: Int?
    public let span: DashboardMermaidSpan

    public init(visible: Bool, start: Int?, step: Int?, span: DashboardMermaidSpan) {
        self.visible = visible
        self.start = start
        self.step = step
        self.span = span
    }
}
