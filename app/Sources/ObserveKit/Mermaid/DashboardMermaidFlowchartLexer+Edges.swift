// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct FlowchartEdgeLineParts {
    let stroke: String
    let length: Int
    let endHead: Unicode.Scalar?
    let inlineLabel: DashboardMermaidLabel?
}

internal struct FlowchartInlineLabelParts {
    let label: DashboardMermaidLabel
    let endHead: Unicode.Scalar?
    let length: Int
}

extension MermaidFlowchartCursor {
    mutating func tryReadFlowchartEdge() throws -> ParsedFlowchartEdgeOp? {
        let saved = offset
        let edgeStart = offset
        var explicitID = ""
        var idSpan = DashboardMermaidSpan.noSpan

        if !Self.isEdgeOperatorStart(scalars, at: offset), let ch = peek(), Self.isIDStart(ch) {
            var scan = offset
            while scan < scalars.count {
                let current = scalars[scan]
                if isASCIIAlphaNum(current) || current == "_" || current == "-" {
                    scan += 1
                } else {
                    break
                }
            }
            let hasAtEdge =
                scan > offset && scan < scalars.count && scalars[scan] == "@"
                && (scan + 1 >= scalars.count || scalars[scan + 1] != "{")
            guard hasAtEdge else { return nil }
            let candidateID = sliceScalars(scalars, offset, scan)
            let candidateSpan = index.span(startOffset: offset, endOffset: scan)
            offset = scan + 1
            if Self.isEdgeOperatorStart(scalars, at: offset) {
                try MermaidSecurity.validateIdentifier(
                    candidateID,
                    span: candidateSpan,
                    limits: limits,
                    index: index
                )
                explicitID = candidateID
                idSpan = candidateSpan
            } else {
                offset = saved
                return nil
            }
        }

        guard Self.isEdgeOperatorStart(scalars, at: offset) else {
            offset = saved
            return nil
        }
        return try readEdgeOperatorCore(edgeStart: edgeStart, explicitID: explicitID, idSpan: idSpan)
    }

    static func isEdgeOperatorStart(_ scalars: [Unicode.Scalar], at offset: Int) -> Bool {
        guard offset < scalars.count else { return false }
        switch scalars[offset] {
        case "~":
            return offset + 2 < scalars.count && scalars[offset + 1] == "~" && scalars[offset + 2] == "~"
        case "-":
            return offset + 1 < scalars.count && (scalars[offset + 1] == "-" || scalars[offset + 1] == ".")
        case "=":
            return offset + 1 < scalars.count && scalars[offset + 1] == "="
        case "<", "o", "x":
            guard offset + 2 < scalars.count else { return false }
            let next = scalars[offset + 1]
            let after = scalars[offset + 2]
            return (next == "-" && (after == "-" || after == ".")) || (next == "=" && after == "=")
        default:
            return false
        }
    }

    private mutating func readEdgeOperatorCore(
        edgeStart: Int,
        explicitID: String,
        idSpan: DashboardMermaidSpan
    ) throws -> ParsedFlowchartEdgeOp {
        if scalars[offset] == "~" {
            return try readInvisibleEdge(edgeStart: edgeStart, explicitID: explicitID, idSpan: idSpan)
        }
        var startHead: Unicode.Scalar?
        if scalars[offset] == "<" || scalars[offset] == "o" || scalars[offset] == "x" {
            startHead = scalars[offset]
            offset += 1
        }
        let parts = try readEdgeLineAndHeads(edgeStart: edgeStart)
        let arrowType = try Self.resolveArrowType(
            startHead: startHead,
            endHead: parts.endHead,
            span: index.span(startOffset: edgeStart, endOffset: offset)
        )
        var op = ParsedFlowchartEdgeOp(
            explicitID: explicitID,
            idSpan: idSpan,
            stroke: parts.stroke,
            arrowType: arrowType,
            length: parts.length,
            label: parts.inlineLabel,
            span: index.span(startOffset: edgeStart, endOffset: offset)
        )
        try attachOptionalPipeLabel(into: &op, hadInlineLabel: parts.inlineLabel != nil)
        op.span = index.span(startOffset: edgeStart, endOffset: offset)
        return op
    }

    private mutating func readInvisibleEdge(
        edgeStart: Int,
        explicitID: String,
        idSpan: DashboardMermaidSpan
    ) throws -> ParsedFlowchartEdgeOp {
        let tildeStart = offset
        while offset < scalars.count, scalars[offset] == "~" { offset += 1 }
        var op = ParsedFlowchartEdgeOp(
            explicitID: explicitID,
            idSpan: idSpan,
            stroke: "invisible",
            arrowType: "arrow_open",
            length: max(offset - tildeStart - 2, 1),
            label: nil,
            span: index.span(startOffset: edgeStart, endOffset: offset)
        )
        try tryReadPipeLabel(into: &op)
        op.span = index.span(startOffset: edgeStart, endOffset: offset)
        return op
    }

    private mutating func attachOptionalPipeLabel(into op: inout ParsedFlowchartEdgeOp, hadInlineLabel: Bool) throws {
        let beforePipe = offset
        skipHorizontalSpace()
        guard peek() == "|" else {
            offset = beforePipe
            return
        }
        if hadInlineLabel {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "edge cannot specify both inline text and pipe label",
                span: index.span(startOffset: offset, endOffset: offset + 1),
                token: "|"
            )
        }
        try tryReadPipeLabel(into: &op)
    }

    private mutating func readEdgeLineAndHeads(edgeStart: Int) throws -> FlowchartEdgeLineParts {
        if scalars[offset] == "=" {
            return try readRepeatedLineEdge(edgeStart: edgeStart, stroke: "thick", repeatChar: "=", closePrefix: "==")
        }
        if scalars[offset] == "-", peekAt(1) == "." {
            return try readDottedEdge(edgeStart: edgeStart)
        }
        if scalars[offset] == "-" {
            return try readRepeatedLineEdge(edgeStart: edgeStart, stroke: "normal", repeatChar: "-", closePrefix: "--")
        }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "unexpected edge operator",
            span: index.span(startOffset: edgeStart, endOffset: offset + 1),
            token: String(scalars[offset])
        )
    }

    private mutating func readRepeatedLineEdge(
        edgeStart: Int,
        stroke: String,
        repeatChar: Unicode.Scalar,
        closePrefix: String
    ) throws -> FlowchartEdgeLineParts {
        let runStart = offset
        while offset < scalars.count, scalars[offset] == repeatChar { offset += 1 }
        let count = offset - runStart
        if let ch = peek(), Self.isEndHead(ch) {
            offset += 1
            return FlowchartEdgeLineParts(stroke: stroke, length: max(count - 1, 1), endHead: ch, inlineLabel: nil)
        }
        if count == 2, let ch = peek(), isSpaceOrTab(ch) {
            if let inline = try tryReadInlineEdgeLabel(closePrefix: closePrefix, repeatChar: repeatChar) {
                return FlowchartEdgeLineParts(
                    stroke: stroke,
                    length: inline.length,
                    endHead: inline.endHead,
                    inlineLabel: inline.label
                )
            }
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "incomplete edge operator",
                span: index.span(startOffset: edgeStart, endOffset: offset),
                token: closePrefix
            )
        }
        if count >= 3 {
            return FlowchartEdgeLineParts(stroke: stroke, length: max(count - 2, 1), endHead: nil, inlineLabel: nil)
        }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "invalid edge operator",
            span: index.span(startOffset: edgeStart, endOffset: offset),
            token: sliceScalars(scalars, edgeStart, offset)
        )
    }

    private mutating func readDottedEdge(edgeStart: Int) throws -> FlowchartEdgeLineParts {
        offset += 2
        var dotCount = 1
        if let ch = peek(), ch != ".", ch != "-" {
            if let inline = try tryReadDottedInlineEdgeLabel() {
                return FlowchartEdgeLineParts(
                    stroke: "dotted",
                    length: inline.length,
                    endHead: inline.endHead,
                    inlineLabel: inline.label
                )
            }
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "incomplete dotted edge operator",
                span: index.span(startOffset: edgeStart, endOffset: offset),
                token: "-."
            )
        }
        while offset < scalars.count, scalars[offset] == "." {
            dotCount += 1
            offset += 1
        }
        guard peek() == "-" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "invalid dotted edge operator",
                span: index.span(startOffset: edgeStart, endOffset: offset),
                token: sliceScalars(scalars, edgeStart, offset)
            )
        }
        while offset < scalars.count, scalars[offset] == "-" { offset += 1 }
        var endHead: Unicode.Scalar?
        if let ch = peek(), Self.isEndHead(ch) {
            endHead = ch
            offset += 1
        }
        return FlowchartEdgeLineParts(stroke: "dotted", length: max(dotCount, 1), endHead: endHead, inlineLabel: nil)
    }

    static func isEndHead(_ scalar: Unicode.Scalar) -> Bool {
        scalar == ">" || scalar == "o" || scalar == "x"
    }

    static func resolveArrowType(
        startHead: Unicode.Scalar?,
        endHead: Unicode.Scalar?,
        span: DashboardMermaidSpan
    ) throws -> String {
        if startHead == nil, endHead == nil { return "arrow_open" }
        if let start = startHead, let end = endHead {
            if start == "<", end == ">" { return "double_arrow_point" }
            if start == "x", end == "x" { return "double_arrow_cross" }
            if start == "o", end == "o" { return "double_arrow_circle" }
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "mismatched bidirectional arrowhead characters",
                span: span,
                token: String(start) + String(end)
            )
        }
        switch endHead ?? startHead {
        case ">", "<": return "arrow_point"
        case "x": return "arrow_cross"
        case "o": return "arrow_circle"
        default: return "arrow_open"
        }
    }
}
