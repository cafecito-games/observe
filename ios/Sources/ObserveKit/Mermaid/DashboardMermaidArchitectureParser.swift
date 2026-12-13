// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct MermaidArchitectureParser {
    internal enum DeclaredKind {
        case group
        case service
        case junction
    }

    internal struct DeclaredNode {
        let kind: DeclaredKind
        let parentID: String
        let depth: Int
    }

    let prep: MermaidPreprocessedSource
    let limits: DashboardMermaidLimits
    var groups: [DashboardMermaidArchitectureGroup] = []
    var services: [DashboardMermaidArchitectureService] = []
    var junctions: [DashboardMermaidArchitectureJunction] = []
    var edges: [DashboardMermaidArchitectureEdge] = []
    var alignments: [DashboardMermaidArchitectureAlignment] = []
    var title = ""
    var accTitle = ""
    var accDescr = ""
    var targets = MermaidTargetBuilder()
    var declared: [String: DeclaredNode] = [:]

    static func parse(
        prep: MermaidPreprocessedSource,
        headerEnd: Int,
        limits: DashboardMermaidLimits
    ) throws -> (DashboardMermaidArchitectureModel, DashboardMermaidTargetInventory) {
        try validateHeaderTrailingTokens(prep: prep, headerEnd: headerEnd)
        var parser = MermaidArchitectureParser(prep: prep, limits: limits)
        try parser.parseAllLines()
        return (parser.buildModel(), parser.targets.build())
    }

    private static func validateHeaderTrailingTokens(prep: MermaidPreprocessedSource, headerEnd: Int) throws {
        let scalars = prep.index.scalars
        let headerLine = prep.lines[prep.headerLine]
        let headerCodeEnd = MermaidPreprocessor.stripInlineComment(
            scalars: scalars,
            start: headerEnd,
            end: headerLine.trimEnd
        )
        let (restStart, restEnd) = trimScalarBounds(scalars, start: headerEnd, end: headerCodeEnd)
        if restStart < restEnd {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected tokens on architecture header line",
                span: prep.index.span(startOffset: restStart, endOffset: restEnd),
                token: sliceScalars(scalars, restStart, restEnd)
            )
        }
    }

    private mutating func parseAllLines() throws {
        let scalars = prep.index.scalars
        var lineIndex = prep.headerLine + 1
        while lineIndex < prep.lines.count {
            let line = prep.lines[lineIndex]
            if line.trimStart >= line.trimEnd || line.isComment {
                lineIndex += 1
                continue
            }
            let codeEnd = MermaidPreprocessor.stripInlineComment(
                scalars: scalars,
                start: line.trimStart,
                end: line.trimEnd
            )
            let (start, end) = trimScalarBounds(scalars, start: line.trimStart, end: codeEnd)
            if start >= end {
                lineIndex += 1
                continue
            }
            let isAccDescr =
                hasScalarPrefix(scalars, at: start, prefix: "accDescr")
                && isAccKeywordFollow(scalars, at: start + 8)
            if isAccDescr {
                lineIndex = try parseAccDescr(lineIndex: lineIndex, start: start, codeEnd: end)
                continue
            }
            try parseStatementLine(start: start, end: end)
            lineIndex += 1
        }
    }

    private func buildModel() -> DashboardMermaidArchitectureModel {
        DashboardMermaidArchitectureModel(
            groups: groups,
            services: services,
            junctions: junctions,
            edges: edges,
            alignments: alignments,
            title: title,
            accTitle: accTitle,
            accDescr: accDescr
        )
    }

    var totalNodeCount: Int {
        groups.count + services.count + junctions.count
    }

    private mutating func parseStatementLine(start: Int, end: Int) throws {
        let scalars = prep.index.scalars
        try MermaidPreprocessor.scanLineForRawHTMLOrExternal(
            scalars: scalars,
            start: start,
            end: end,
            index: prep.index
        )
        var cursor = ArchLineCursor(scalars: scalars, index: prep.index, limits: limits, offset: start, end: end)

        if hasScalarPrefix(scalars, at: start, prefix: "accTitle"), isAccKeywordFollow(scalars, at: start + 8) {
            try parseAccTitle(start: start, end: end, cursor: &cursor)
            return
        }
        let isTitle =
            hasScalarPrefix(scalars, at: start, prefix: "title")
            && (start + 5 == end || isSpaceOrTab(scalars[start + 5]) || scalars[start + 5] == ":")
        if isTitle {
            try parseTitle(end: end, cursor: &cursor)
            return
        }

        let wordSlice = cursor.readWord()
        guard !wordSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected syntax in architecture diagram",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: sliceScalars(scalars, start, end)
            )
        }
        cursor.skipSpace()
        if wordSlice.end < end, isSpaceOrTab(scalars[wordSlice.end]) {
            switch wordSlice.text {
            case "group":
                try parseGroup(stmtStart: start, cursor: &cursor)
                return
            case "service":
                try parseService(stmtStart: start, cursor: &cursor)
                return
            case "junction":
                try parseJunction(stmtStart: start, cursor: &cursor)
                return
            case "align":
                try parseAlignment(stmtStart: start, cursor: &cursor)
                return
            default:
                break
            }
        }
        cursor.offset = wordSlice.start
        try parseEdge(stmtStart: start, cursor: &cursor)
    }
}
