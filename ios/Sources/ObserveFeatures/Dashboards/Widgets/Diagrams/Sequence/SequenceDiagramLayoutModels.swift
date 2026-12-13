// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit

/// Positioned grouping container for a Mermaid `box ... end` block.
public struct SequenceBoxFrame: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let color: String
    public let participantIDs: [String]
    public let frame: CGRect
    public let labelFrame: CGRect

    public init(
        id: String,
        label: String,
        color: String,
        participantIDs: [String],
        frame: CGRect,
        labelFrame: CGRect
    ) {
        self.id = id
        self.label = label
        self.color = color
        self.participantIDs = participantIDs
        self.frame = frame
        self.labelFrame = labelFrame
    }
}

/// Positioned participant column including header, optional footer, badge anchor, and lifecycle markers.
public struct SequenceParticipantColumn: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let kind: DashboardMermaidSequenceParticipantKind
    public let centerX: CGFloat
    public let headerFrame: CGRect
    public let footerFrame: CGRect?
    public let badgeAnchor: CGPoint
    public let isCreatedInline: Bool
    public let destroyMarkerCenter: CGPoint?

    public init(
        id: String,
        label: String,
        kind: DashboardMermaidSequenceParticipantKind,
        centerX: CGFloat,
        headerFrame: CGRect,
        footerFrame: CGRect?,
        badgeAnchor: CGPoint,
        isCreatedInline: Bool,
        destroyMarkerCenter: CGPoint?
    ) {
        self.id = id
        self.label = label
        self.kind = kind
        self.centerX = centerX
        self.headerFrame = headerFrame
        self.footerFrame = footerFrame
        self.badgeAnchor = badgeAnchor
        self.isCreatedInline = isCreatedInline
        self.destroyMarkerCenter = destroyMarkerCenter
    }
}

/// Vertical dashed lifeline segment running along a participant column.
public struct SequenceLifelineSegment: Sendable, Equatable, Hashable, Identifiable {
    public var id: String { participantID }
    public let participantID: String
    public let x: CGFloat
    public let startY: CGFloat
    public let endY: CGFloat

    public init(participantID: String, x: CGFloat, startY: CGFloat, endY: CGFloat) {
        self.participantID = participantID
        self.x = x
        self.startY = startY
        self.endY = endY
    }
}

/// Positioned activation bar along a participant lifeline, offset for nested activations.
public struct SequenceActivationBar: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let participantID: String
    public let nestingDepth: Int
    public let frame: CGRect

    public init(id: String, participantID: String, nestingDepth: Int, frame: CGRect) {
        self.id = id
        self.participantID = participantID
        self.nestingDepth = nestingDepth
        self.frame = frame
    }
}

/// Positioned background highlight frame for a Mermaid `rect ... end` block.
public struct SequenceRectFrame: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let color: String
    public let nestingDepth: Int
    public let frame: CGRect

    public init(id: String, color: String, nestingDepth: Int, frame: CGRect) {
        self.id = id
        self.color = color
        self.nestingDepth = nestingDepth
        self.frame = frame
    }
}

/// Horizontal dashed section divider (`else`, `and`, `option`) inside a combined fragment.
public struct SequenceFragmentDivider: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let label: String
    public let y: CGFloat
    public let startX: CGFloat
    public let endX: CGFloat
    public let labelFrame: CGRect

    public init(
        id: String,
        label: String,
        y: CGFloat,
        startX: CGFloat,
        endX: CGFloat,
        labelFrame: CGRect
    ) {
        self.id = id
        self.label = label
        self.y = y
        self.startX = startX
        self.endX = endX
        self.labelFrame = labelFrame
    }
}

/// Positioned combined fragment frame (`loop`, `alt`, `opt`, `par`, `par_over`, `critical`, `break`).
public struct SequenceFragmentFrame: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let kind: String
    public let label: String
    public let nestingDepth: Int
    public let frame: CGRect
    public let operatorBadgeFrame: CGRect
    public let headerLabelFrame: CGRect
    public let dividers: [SequenceFragmentDivider]

    public init(
        id: String,
        kind: String,
        label: String,
        nestingDepth: Int,
        frame: CGRect,
        operatorBadgeFrame: CGRect,
        headerLabelFrame: CGRect,
        dividers: [SequenceFragmentDivider]
    ) {
        self.id = id
        self.kind = kind
        self.label = label
        self.nestingDepth = nestingDepth
        self.frame = frame
        self.operatorBadgeFrame = operatorBadgeFrame
        self.headerLabelFrame = headerLabelFrame
        self.dividers = dividers
    }
}

/// Positioned message arrow row including self-loop geometry, autonumber prefix, and overlay anchor.
public struct SequenceMessageRow: Sendable, Equatable, Hashable, Identifiable {
    public var id: String { "message-\(rowIndex)" }
    public let rowIndex: Int
    public let observeID: String?
    public let fromID: String
    public let toID: String
    public let fromX: CGFloat
    public let toX: CGFloat
    public let y: CGFloat
    public let isSelfMessage: Bool
    public let selfLoopRect: CGRect?
    public let arrowStyle: SequenceArrowStyle
    public let autonumberPrefix: String?
    public let displayText: String
    public let labelFrame: CGRect
    public let badgeAnchor: CGPoint
    public let hitFrame: CGRect

    public init(
        rowIndex: Int,
        observeID: String?,
        fromID: String,
        toID: String,
        fromX: CGFloat,
        toX: CGFloat,
        y: CGFloat,
        isSelfMessage: Bool,
        selfLoopRect: CGRect?,
        arrowStyle: SequenceArrowStyle,
        autonumberPrefix: String?,
        displayText: String,
        labelFrame: CGRect,
        badgeAnchor: CGPoint,
        hitFrame: CGRect
    ) {
        self.rowIndex = rowIndex
        self.observeID = observeID
        self.fromID = fromID
        self.toID = toID
        self.fromX = fromX
        self.toX = toX
        self.y = y
        self.isSelfMessage = isSelfMessage
        self.selfLoopRect = selfLoopRect
        self.arrowStyle = arrowStyle
        self.autonumberPrefix = autonumberPrefix
        self.displayText = displayText
        self.labelFrame = labelFrame
        self.badgeAnchor = badgeAnchor
        self.hitFrame = hitFrame
    }
}

/// Positioned structural note frame (`left of`, `right of`, `over`).
public struct SequenceNoteFrame: Sendable, Equatable, Hashable, Identifiable {
    public let id: String
    public let placement: String
    public let participantIDs: [String]
    public let text: String
    public let frame: CGRect

    public init(
        id: String,
        placement: String,
        participantIDs: [String],
        text: String,
        frame: CGRect
    ) {
        self.id = id
        self.placement = placement
        self.participantIDs = participantIDs
        self.text = text
        self.frame = frame
    }
}

/// Interactive hit target for a bindable sequence participant or explicitly annotated message.
public struct SequenceHitTarget: Sendable, Equatable, Hashable, Identifiable {
    public var id: String { "\(targetKind.rawValue)-\(targetID)" }
    public let targetID: String
    public let targetKind: DashboardMermaidTargetKind
    public let frame: CGRect
    public let accessibleLabel: String

    public init(
        targetID: String,
        targetKind: DashboardMermaidTargetKind,
        frame: CGRect,
        accessibleLabel: String
    ) {
        self.targetID = targetID
        self.targetKind = targetKind
        self.frame = frame
        self.accessibleLabel = accessibleLabel
    }
}

/// Complete deterministic layout geometry computed solely from a `DashboardMermaidSequenceModel`
/// and `DashboardLayoutWidthMode`, strictly invariant across live telemetry refreshes.
public struct SequenceDiagramLayout: Sendable, Equatable, Hashable {
    public let canvasSize: CGSize
    public let title: String?
    public let titleFrame: CGRect?
    public let boxes: [SequenceBoxFrame]
    public let participants: [SequenceParticipantColumn]
    public let lifelines: [SequenceLifelineSegment]
    public let activations: [SequenceActivationBar]
    public let rects: [SequenceRectFrame]
    public let fragments: [SequenceFragmentFrame]
    public let messages: [SequenceMessageRow]
    public let notes: [SequenceNoteFrame]
    public let hitTargets: [SequenceHitTarget]
    public let accTitle: String
    public let accDescr: String

    public init(
        canvasSize: CGSize,
        title: String? = nil,
        titleFrame: CGRect?,
        boxes: [SequenceBoxFrame],
        participants: [SequenceParticipantColumn],
        lifelines: [SequenceLifelineSegment],
        activations: [SequenceActivationBar],
        rects: [SequenceRectFrame],
        fragments: [SequenceFragmentFrame],
        messages: [SequenceMessageRow],
        notes: [SequenceNoteFrame],
        hitTargets: [SequenceHitTarget],
        accTitle: String = "",
        accDescr: String = ""
    ) {
        self.canvasSize = canvasSize
        self.title = title
        self.titleFrame = titleFrame
        self.boxes = boxes
        self.participants = participants
        self.lifelines = lifelines
        self.activations = activations
        self.rects = rects
        self.fragments = fragments
        self.messages = messages
        self.notes = notes
        self.hitTargets = hitTargets
        self.accTitle = accTitle
        self.accDescr = accDescr
    }
}
