// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Stroke dash style for a Mermaid sequence diagram message arrow.
public enum SequenceLineStyle: String, Sendable, Equatable, Hashable {
    case solid
    case dashed
}

/// Endpoint glyph style for a Mermaid sequence diagram message arrow.
public enum SequenceArrowHead: String, Sendable, Equatable, Hashable {
    case none
    case filled
    case open
    case cross
    case halfTop
    case halfBottom
}

/// Complete visual mapping for all 26 official Mermaid `sequenceDiagram` arrow operators.
public struct SequenceArrowStyle: Sendable, Equatable, Hashable {
    public let lineStyle: SequenceLineStyle
    public let startHead: SequenceArrowHead
    public let endHead: SequenceArrowHead
    public let hasCentralConnection: Bool
    public let isStickHalfHead: Bool

    public init(
        lineStyle: SequenceLineStyle,
        startHead: SequenceArrowHead,
        endHead: SequenceArrowHead,
        hasCentralConnection: Bool = false,
        isStickHalfHead: Bool = false
    ) {
        self.lineStyle = lineStyle
        self.startHead = startHead
        self.endHead = endHead
        self.hasCentralConnection = hasCentralConnection
        self.isStickHalfHead = isStickHalfHead
    }

    private struct ArrowTemplate: Sendable {
        let line: SequenceLineStyle
        let start: SequenceArrowHead
        let end: SequenceArrowHead
        let stick: Bool
    }

    private static let templates: [DashboardMermaidSequenceArrowKind: ArrowTemplate] = [
        .solidOpen: ArrowTemplate(line: .solid, start: .none, end: .none, stick: false),
        .dottedOpen: ArrowTemplate(line: .dashed, start: .none, end: .none, stick: false),
        .solid: ArrowTemplate(line: .solid, start: .none, end: .filled, stick: false),
        .dotted: ArrowTemplate(line: .dashed, start: .none, end: .filled, stick: false),
        .bidirectionalSolid: ArrowTemplate(line: .solid, start: .filled, end: .filled, stick: false),
        .bidirectionalDotted: ArrowTemplate(line: .dashed, start: .filled, end: .filled, stick: false),
        .solidCross: ArrowTemplate(line: .solid, start: .none, end: .cross, stick: false),
        .dottedCross: ArrowTemplate(line: .dashed, start: .none, end: .cross, stick: false),
        .solidPoint: ArrowTemplate(line: .solid, start: .none, end: .open, stick: false),
        .dottedPoint: ArrowTemplate(line: .dashed, start: .none, end: .open, stick: false),
        .solidTop: ArrowTemplate(line: .solid, start: .none, end: .halfTop, stick: false),
        .solidBottom: ArrowTemplate(line: .solid, start: .none, end: .halfBottom, stick: false),
        .stickTop: ArrowTemplate(line: .solid, start: .none, end: .halfTop, stick: true),
        .stickBottom: ArrowTemplate(line: .solid, start: .none, end: .halfBottom, stick: true),
        .solidTopDotted: ArrowTemplate(line: .dashed, start: .none, end: .halfTop, stick: false),
        .solidBottomDotted: ArrowTemplate(line: .dashed, start: .none, end: .halfBottom, stick: false),
        .stickTopDotted: ArrowTemplate(line: .dashed, start: .none, end: .halfTop, stick: true),
        .stickBottomDotted: ArrowTemplate(line: .dashed, start: .none, end: .halfBottom, stick: true),
        .solidTopReverse: ArrowTemplate(line: .solid, start: .halfTop, end: .none, stick: false),
        .solidBottomReverse: ArrowTemplate(line: .solid, start: .halfBottom, end: .none, stick: false),
        .stickTopReverse: ArrowTemplate(line: .solid, start: .halfTop, end: .none, stick: true),
        .stickBottomReverse: ArrowTemplate(line: .solid, start: .halfBottom, end: .none, stick: true),
        .solidTopReverseDotted: ArrowTemplate(line: .dashed, start: .halfTop, end: .none, stick: false),
        .solidBottomReverseDotted: ArrowTemplate(line: .dashed, start: .halfBottom, end: .none, stick: false),
        .stickTopReverseDotted: ArrowTemplate(line: .dashed, start: .halfTop, end: .none, stick: true),
        .stickBottomReverseDotted: ArrowTemplate(line: .dashed, start: .halfBottom, end: .none, stick: true),
    ]

    /// Deterministically maps any `DashboardMermaidSequenceArrowKind` and central-connection flag
    /// to its line stroke and arrowhead styling.
    public static func from(
        arrowKind: DashboardMermaidSequenceArrowKind,
        centralConnection: Bool = false
    ) -> SequenceArrowStyle {
        let template = templates[arrowKind] ?? ArrowTemplate(line: .solid, start: .none, end: .filled, stick: false)
        return SequenceArrowStyle(
            lineStyle: template.line,
            startHead: template.start,
            endHead: template.end,
            hasCentralConnection: centralConnection,
            isStickHalfHead: template.stick
        )
    }
}
