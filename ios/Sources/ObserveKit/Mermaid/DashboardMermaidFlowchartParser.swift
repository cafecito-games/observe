// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct MermaidFlowchartParser {
    internal struct MutableNode {
        let id: String
        var label: DashboardMermaidLabel
        var shape: String
        var classes: [String]
        var styles: [String]
        var subgraphID: String
        let span: DashboardMermaidSpan
    }

    internal struct MutableSubgraph {
        let id: String
        let title: DashboardMermaidLabel
        var direction: String
        let parentID: String
        var nodeIDs: [String]
        var classes: [String]
        let span: DashboardMermaidSpan
    }

    internal struct MutableEdge {
        let id: String
        let userDefinedID: Bool
        let from: String
        let to: String
        let stroke: String
        let arrowType: String
        let length: Int
        let label: DashboardMermaidLabel?
        var styles: [String]
        let span: DashboardMermaidSpan
    }

    var cursor: MermaidFlowchartCursor
    var direction = "TB"
    var nodes: [MutableNode] = []
    var edges: [MutableEdge] = []
    var subgraphs: [MutableSubgraph] = []
    var classes: [DashboardMermaidFlowchartClassDef] = []
    var accTitle = ""
    var accDescr = ""
    var targets = MermaidTargetBuilder()
    var nodeByID: [String: Int] = [:]
    var subgraphByID: [String: Int] = [:]
    var subgraphStack: [Int] = []
    var edgePairCounts: [String: Int] = [:]
    var autoSubgraph = 0

    static func parse(
        prep: MermaidPreprocessedSource,
        headerEnd: Int,
        limits: DashboardMermaidLimits
    ) throws -> (DashboardMermaidFlowchartModel, DashboardMermaidTargetInventory) {
        var parser = MermaidFlowchartParser(
            cursor: MermaidFlowchartCursor(
                scalars: prep.index.scalars,
                index: prep.index,
                limits: limits,
                offset: headerEnd
            )
        )
        try parser.parseHeaderDirection()
        try parser.parseStatements()
        if let openIndex = parser.subgraphStack.last {
            throw DashboardMermaidDiagnostic(
                kind: .unclosedBlock,
                message: "unclosed subgraph block",
                span: parser.subgraphs[openIndex].span,
                token: "subgraph"
            )
        }
        return (parser.buildModel(), parser.targets.build())
    }

    private func buildModel() -> DashboardMermaidFlowchartModel {
        DashboardMermaidFlowchartModel(
            direction: direction,
            nodes: nodes.map {
                DashboardMermaidFlowchartNode(
                    id: $0.id,
                    label: $0.label,
                    shape: $0.shape,
                    classes: $0.classes,
                    styles: $0.styles,
                    subgraphID: $0.subgraphID,
                    span: $0.span
                )
            },
            edges: edges.map {
                DashboardMermaidFlowchartEdge(
                    id: $0.id,
                    userDefinedID: $0.userDefinedID,
                    from: $0.from,
                    to: $0.to,
                    stroke: $0.stroke,
                    arrowType: $0.arrowType,
                    length: $0.length,
                    label: $0.label,
                    styles: $0.styles,
                    span: $0.span
                )
            },
            subgraphs: subgraphs.map {
                DashboardMermaidFlowchartSubgraph(
                    id: $0.id,
                    title: $0.title,
                    direction: $0.direction,
                    parentID: $0.parentID,
                    nodeIDs: $0.nodeIDs,
                    classes: $0.classes,
                    span: $0.span
                )
            },
            classes: classes,
            accTitle: accTitle,
            accDescr: accDescr
        )
    }

    private mutating func parseHeaderDirection() throws {
        cursor.skipHorizontalSpace()
        if cursor.atStatementEnd() { return }
        let start = cursor.offset
        var end = start
        while end < cursor.scalars.count {
            let ch = cursor.scalars[end]
            if isSpaceOrTab(ch) || ch == ";" || ch == "\n" || ch == "\r" { break }
            if ch == "%", end + 1 < cursor.scalars.count, cursor.scalars[end + 1] == "%" { break }
            end += 1
        }
        let token = sliceScalars(cursor.scalars, start, end)
        guard let normalized = Self.normalizeDirection(token) else {
            throw DashboardMermaidDiagnostic(
                kind: .invalidDirection,
                message: "invalid flowchart direction \"\(token)\"",
                span: cursor.index.span(startOffset: start, endOffset: end),
                token: token
            )
        }
        direction = normalized
        cursor.offset = end
        cursor.skipHorizontalSpace()
        if !cursor.atStatementEnd() {
            let badStart = cursor.offset
            cursor.skipToEndOfLine()
            let badToken = sliceScalars(cursor.scalars, badStart, cursor.offset)
                .trimmingCharacters(in: .whitespaces)
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected trailing tokens on flowchart header line",
                span: cursor.index.span(startOffset: badStart, endOffset: cursor.offset),
                token: badToken
            )
        }
    }

    static func normalizeDirection(_ raw: String) -> String? {
        switch raw {
        case "TB", "TD": return "TB"
        case "BT": return "BT"
        case "LR": return "LR"
        case "RL": return "RL"
        default: return nil
        }
    }

    private mutating func parseStatements() throws {
        while true {
            cursor.skipBlankAndComments()
            if cursor.isEOF { return }
            try parseOneStatement()
        }
    }

    private mutating func parseOneStatement() throws {
        let isAccTitle =
            hasScalarPrefix(cursor.scalars, at: cursor.offset, prefix: "accTitle")
            && isAccKeywordFollow(cursor.scalars, at: cursor.offset + 8)
        if isAccTitle {
            try parseAccTitle()
            return
        }
        let isAccDescr =
            hasScalarPrefix(cursor.scalars, at: cursor.offset, prefix: "accDescr")
            && isAccKeywordFollow(cursor.scalars, at: cursor.offset + 8)
        if isAccDescr {
            try parseAccDescr()
            return
        }
        if cursor.peekKeyword("click"), isKeywordStatement(keywordLength: 5) {
            let stmtStart = cursor.offset
            _ = cursor.readRestOfStatementRaw()
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenInteraction,
                message: "interactive click statements are not allowed",
                span: cursor.index.span(startOffset: stmtStart, endOffset: cursor.offset),
                token: "click"
            )
        }
        if cursor.peekKeyword("mermaid"), looksLikeEmbeddedBlock() {
            let start = cursor.offset
            throw DashboardMermaidDiagnostic(
                kind: .unsupportedFeature,
                message: "embedded mermaid diagram blocks are not supported",
                span: cursor.index.span(startOffset: start, endOffset: start + 7),
                token: "mermaid"
            )
        }
        if try parseKeywordStatementIfMatched() { return }
        try parseVertexEdgeStatement()
    }
}
