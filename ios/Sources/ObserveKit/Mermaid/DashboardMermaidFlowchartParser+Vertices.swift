// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct FlowchartMetadataKey {
    let key: String
    let start: Int
    let span: DashboardMermaidSpan
}

extension MermaidFlowchartParser {
    mutating func parseVertexEdgeStatement() throws {
        var lineEnd = cursor.offset
        while lineEnd < cursor.scalars.count {
            let ch = cursor.scalars[lineEnd]
            if ch == "\n" || ch == "\r" || ch == ";" { break }
            if ch == "%", lineEnd + 1 < cursor.scalars.count, cursor.scalars[lineEnd + 1] == "%" { break }
            lineEnd += 1
        }
        try MermaidPreprocessor.scanLineForRawHTMLOrExternal(
            scalars: cursor.scalars,
            start: cursor.offset,
            end: lineEnd,
            index: cursor.index
        )

        var leftGroup = try parseVertexGroup()
        while true {
            cursor.skipHorizontalSpace()
            if cursor.atStatementEnd() { return }

            guard let edgeOp = try cursor.tryReadFlowchartEdge() else {
                let badStart = cursor.offset
                let bad = cursor.readRestOfStatementRaw()
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "unexpected token \"\(bad.text)\" in flowchart statement",
                    span: cursor.index.span(startOffset: badStart, endOffset: cursor.offset),
                    token: bad.text
                )
            }

            cursor.skipHorizontalSpace()
            if cursor.atStatementEnd() {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected target node after edge operator",
                    span: edgeOp.span,
                    token: cursor.index.slice(edgeOp.span.startOffset, edgeOp.span.endOffset)
                )
            }

            let explicitClaimed = try claimExplicitEdgeID(edgeOp)
            let rightGroup = try parseVertexGroup()
            try addExpandedEdges(
                from: leftGroup,
                to: rightGroup,
                edgeOp: edgeOp,
                explicitClaimed: explicitClaimed
            )
            leftGroup = rightGroup
        }
    }

    private mutating func claimExplicitEdgeID(_ edgeOp: ParsedFlowchartEdgeOp) throws -> Bool {
        guard !edgeOp.explicitID.isEmpty else { return false }
        try targets.addUnique(id: edgeOp.explicitID, kind: .edge, span: edgeOp.span)
        return true
    }

    private mutating func addExpandedEdges(
        from leftGroup: [String],
        to rightGroup: [String],
        edgeOp: ParsedFlowchartEdgeOp,
        explicitClaimed: Bool
    ) throws {
        var firstExpandedEdge = true
        for fromID in leftGroup {
            for toID in rightGroup {
                try addEdge(
                    fromID: fromID,
                    toID: toID,
                    edgeOp: edgeOp,
                    explicitAlreadyClaimed: explicitClaimed && firstExpandedEdge
                )
                firstExpandedEdge = false
            }
        }
    }

    private mutating func parseVertexGroup() throws -> [String] {
        var ids: [String] = []
        while true {
            cursor.skipHorizontalSpace()
            ids.append(try parseVertex())
            let saved = cursor.offset
            cursor.skipHorizontalSpace()
            if cursor.peek() == "&" {
                cursor.offset += 1
                continue
            }
            cursor.offset = saved
            break
        }
        return ids
    }

    private mutating func parseVertex() throws -> String {
        let start = cursor.offset
        let idSlice = try cursor.readIdentifier()
        guard !idSlice.text.isEmpty else {
            let badEnd = min(start + 1, cursor.scalars.count)
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected node identifier",
                span: cursor.index.span(startOffset: start, endOffset: badEnd),
                token: sliceScalars(cursor.scalars, start, badEnd)
            )
        }

        var shape = ""
        var label: DashboardMermaidLabel?
        if hasScalarPrefix(cursor.scalars, at: cursor.offset, prefix: "@{") {
            let meta = try parseVertexMetadataBlock()
            shape = meta.shape
            label = meta.label
        } else if let bracket = try cursor.tryReadBracketShape() {
            shape = bracket.shape
            label = bracket.label
        }

        var inlineClasses: [String] = []
        while hasScalarPrefix(cursor.scalars, at: cursor.offset, prefix: ":::") {
            cursor.offset += 3
            let classSlice = try cursor.readIdentifier()
            guard !classSlice.text.isEmpty else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected class name after ':::'",
                    span: cursor.index.span(startOffset: cursor.offset - 3, endOffset: cursor.offset),
                    token: ":::"
                )
            }
            inlineClasses.append(classSlice.text)
        }

        let vertexSpan = cursor.index.span(startOffset: idSlice.start, endOffset: cursor.offset)
        if shape.isEmpty, label == nil, let sgIndex = subgraphByID[idSlice.text] {
            for className in inlineClasses where !subgraphs[sgIndex].classes.contains(className) {
                subgraphs[sgIndex].classes.append(className)
            }
            return idSlice.text
        }
        try upsertNode(id: idSlice.text, shape: shape, label: label, classes: inlineClasses, span: vertexSpan)
        return idSlice.text
    }

    private mutating func parseVertexMetadataBlock() throws -> (shape: String, label: DashboardMermaidLabel?) {
        let openStart = cursor.offset
        cursor.offset += 2
        var shapeName = ""
        var label: DashboardMermaidLabel?

        while true {
            while let ch = cursor.peek(), isSpaceOrTab(ch) || ch == "\n" || ch == "\r" || ch == "," {
                cursor.offset += 1
            }
            guard !cursor.isEOF else {
                throw DashboardMermaidDiagnostic(
                    kind: .unclosedString,
                    message: "unclosed node metadata block '@{'",
                    span: cursor.index.span(startOffset: openStart, endOffset: openStart + 2),
                    token: "@{"
                )
            }
            if cursor.peek() == "}" {
                cursor.offset += 1
                return (shapeName, label)
            }
            let keyInfo = try readMetadataKey()
            if keyInfo.key == "img" {
                let valStart = cursor.offset
                while let ch = cursor.peek(), ch != ",", ch != "}", ch != "\n", ch != "\r" { cursor.offset += 1 }
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenExternalResource,
                    message: "external image metadata 'img' is not allowed",
                    span: cursor.index.span(startOffset: keyInfo.start, endOffset: max(cursor.offset, valStart)),
                    token: "img"
                )
            }
            let (valueLabel, valueSpan) = try readMetadataValue(key: keyInfo.key, keySpan: keyInfo.span)
            if keyInfo.key == "shape" {
                guard let canonical = MermaidFlowchartShapes.resolve(valueLabel.text) else {
                    throw DashboardMermaidDiagnostic(
                        kind: .unknownShape,
                        message: "unknown flowchart shape \"\(valueLabel.text)\"",
                        span: valueSpan,
                        token: valueLabel.text
                    )
                }
                shapeName = canonical
            } else if keyInfo.key == "label" {
                label = valueLabel
            } else if keyInfo.key == "icon" {
                try MermaidSecurity.validateArchitectureIcon(
                    valueLabel.text, span: valueSpan, limits: cursor.limits, index: cursor.index)
            }
        }
    }

    private mutating func readMetadataKey() throws -> FlowchartMetadataKey {
        let keyStart = cursor.offset
        while let ch = cursor.peek(), isASCIIAlphaNum(ch) || ch == "_" || ch == "-" { cursor.offset += 1 }
        let key = sliceScalars(cursor.scalars, keyStart, cursor.offset)
        let keySpan = cursor.index.span(startOffset: keyStart, endOffset: cursor.offset)
        guard !key.isEmpty else {
            let badEnd = min(keyStart + 1, cursor.scalars.count)
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected metadata key inside '@{...}'",
                span: cursor.index.span(startOffset: keyStart, endOffset: badEnd),
                token: sliceScalars(cursor.scalars, keyStart, badEnd)
            )
        }
        cursor.skipHorizontalSpace()
        guard cursor.peek() == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' after metadata key \"\(key)\"",
                span: keySpan,
                token: key
            )
        }
        cursor.offset += 1
        cursor.skipHorizontalSpace()
        return FlowchartMetadataKey(key: key, start: keyStart, span: keySpan)
    }

    private mutating func readMetadataValue(
        key: String,
        keySpan: DashboardMermaidSpan
    ) throws -> (DashboardMermaidLabel, DashboardMermaidSpan) {
        let valueStart = cursor.offset
        let valueLabel: DashboardMermaidLabel
        if cursor.peek() == "\"" {
            valueLabel = try cursor.readQuotedOrMarkdownString()
        } else if cursor.peek() == "'" {
            valueLabel = try readSingleQuotedMetadataString()
        } else {
            let rawStart = cursor.offset
            while let ch = cursor.peek(), ch != ",", ch != "}", ch != "\n", ch != "\r" { cursor.offset += 1 }
            let raw = sliceScalars(cursor.scalars, rawStart, cursor.offset).trimmingCharacters(in: .whitespaces)
            guard !raw.isEmpty else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected value for metadata key \"\(key)\"",
                    span: keySpan,
                    token: key
                )
            }
            let normalized = try MermaidSecurity.validateAndNormalizeText(
                raw,
                baseOffset: rawStart,
                index: cursor.index,
                limits: cursor.limits
            )
            valueLabel = DashboardMermaidLabel(text: normalized, kind: .text)
        }
        return (valueLabel, cursor.index.span(startOffset: valueStart, endOffset: cursor.offset))
    }

    private mutating func readSingleQuotedMetadataString() throws -> DashboardMermaidLabel {
        let openStart = cursor.offset
        cursor.offset += 1
        let contentStart = cursor.offset
        var built = String.UnicodeScalarView()
        while cursor.offset < cursor.scalars.count {
            let ch = cursor.scalars[cursor.offset]
            if ch == "\\", cursor.offset + 1 < cursor.scalars.count {
                built.append(cursor.scalars[cursor.offset + 1])
                cursor.offset += 2
                continue
            }
            if ch == "'" {
                let normalized = try MermaidSecurity.validateAndNormalizeText(
                    String(built),
                    baseOffset: contentStart,
                    index: cursor.index,
                    limits: cursor.limits
                )
                cursor.offset += 1
                return DashboardMermaidLabel(text: normalized, kind: .string)
            }
            built.append(ch)
            cursor.offset += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed single-quoted metadata string",
            span: cursor.index.span(startOffset: openStart, endOffset: openStart + 1),
            token: "'"
        )
    }

    private mutating func upsertNode(
        id: String,
        shape: String,
        label: DashboardMermaidLabel?,
        classes: [String],
        span: DashboardMermaidSpan
    ) throws {
        if let existingIndex = nodeByID[id] {
            if !shape.isEmpty { nodes[existingIndex].shape = shape }
            if let label { nodes[existingIndex].label = label }
            for className in classes where !nodes[existingIndex].classes.contains(className) {
                nodes[existingIndex].classes.append(className)
            }
            if nodes[existingIndex].subgraphID.isEmpty, let sgIndex = subgraphStack.last {
                nodes[existingIndex].subgraphID = subgraphs[sgIndex].id
                subgraphs[sgIndex].nodeIDs.append(id)
            }
            return
        }
        if nodes.count + 1 > cursor.limits.maxNodes {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyNodes,
                message: "flowchart exceeds maximum node count",
                span: span,
                token: id
            )
        }
        try targets.addUnique(id: id, kind: .node, span: span)
        var subgraphID = ""
        if let sgIndex = subgraphStack.last {
            subgraphID = subgraphs[sgIndex].id
            subgraphs[sgIndex].nodeIDs.append(id)
        }
        nodes.append(
            MutableNode(
                id: id,
                label: label ?? DashboardMermaidLabel(text: id, kind: .text),
                shape: shape,
                classes: classes,
                styles: [],
                subgraphID: subgraphID,
                span: span
            )
        )
        nodeByID[id] = nodes.count - 1
    }

    private mutating func addEdge(
        fromID: String,
        toID: String,
        edgeOp: ParsedFlowchartEdgeOp,
        explicitAlreadyClaimed: Bool
    ) throws {
        if edges.count + 1 > cursor.limits.maxEdges {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyEdges,
                message: "flowchart exceeds maximum edge count",
                span: edgeOp.span,
                token: edgeOp.explicitID
            )
        }
        let edgeID: String
        let userDefined: Bool
        if !edgeOp.explicitID.isEmpty {
            edgeID = edgeOp.explicitID
            userDefined = true
            if !explicitAlreadyClaimed {
                try targets.addUnique(id: edgeID, kind: .edge, span: edgeOp.span)
            }
        } else {
            let pairKey = "\(fromID)\u{0}\(toID)"
            let ordinal = edgePairCounts[pairKey, default: 0]
            edgePairCounts[pairKey] = ordinal + 1
            edgeID = "L_\(fromID)_\(toID)_\(ordinal)"
            userDefined = false
        }
        edges.append(
            MutableEdge(
                id: edgeID,
                userDefinedID: userDefined,
                from: fromID,
                to: toID,
                stroke: edgeOp.stroke,
                arrowType: edgeOp.arrowType,
                length: edgeOp.length,
                label: edgeOp.label,
                styles: [],
                span: edgeOp.span
            )
        )
    }
}
