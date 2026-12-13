// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidFlowchartParser {
    mutating func parseKeywordStatementIfMatched() throws -> Bool {
        if cursor.peekKeyword("direction"), isKeywordStatement(keywordLength: 9) {
            try parseDirectionStatement()
            return true
        }
        if cursor.peekKeyword("subgraph"), isKeywordStatement(keywordLength: 8) {
            try parseSubgraphOpen()
            return true
        }
        if cursor.peekKeyword("end"), isStandaloneKeyword(keywordLength: 3) {
            try parseSubgraphEnd()
            return true
        }
        if cursor.peekKeyword("classDef"), isKeywordStatement(keywordLength: 8) {
            try parseClassDef()
            return true
        }
        if cursor.peekKeyword("class"), isKeywordStatement(keywordLength: 5) {
            try parseClassApply()
            return true
        }
        if cursor.peekKeyword("style"), isKeywordStatement(keywordLength: 5) {
            try parseStyle()
            return true
        }
        if cursor.peekKeyword("linkStyle"), isKeywordStatement(keywordLength: 9) {
            try parseLinkStyle()
            return true
        }
        return false
    }

    func isKeywordStatement(keywordLength: Int) -> Bool {
        let after = cursor.offset + keywordLength
        return after < cursor.scalars.count && isSpaceOrTab(cursor.scalars[after])
    }

    func isStandaloneKeyword(keywordLength: Int) -> Bool {
        var after = cursor.offset + keywordLength
        while after < cursor.scalars.count, isSpaceOrTab(cursor.scalars[after]) { after += 1 }
        guard after < cursor.scalars.count else { return true }
        let ch = cursor.scalars[after]
        return ch == "\n" || ch == "\r" || ch == ";"
            || (ch == "%" && after + 1 < cursor.scalars.count && cursor.scalars[after + 1] == "%")
    }

    func looksLikeEmbeddedBlock() -> Bool {
        var scan = cursor.offset + 7
        guard scan < cursor.scalars.count, isSpaceOrTab(cursor.scalars[scan]) else { return false }
        while scan < cursor.scalars.count, cursor.scalars[scan] != "\n", cursor.scalars[scan] != "\r" {
            if cursor.scalars[scan] == "{" { return true }
            scan += 1
        }
        return false
    }

    mutating func parseAccTitle() throws {
        cursor.offset += 8
        cursor.skipHorizontalSpace()
        guard cursor.peek() == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' after accTitle",
                span: cursor.index.span(
                    startOffset: cursor.offset,
                    endOffset: min(cursor.offset + 1, cursor.scalars.count)
                )
            )
        }
        cursor.offset += 1
        let raw = cursor.readRestOfStatementRaw()
        accTitle = try MermaidSecurity.validateAndNormalizeText(
            raw.text,
            baseOffset: raw.start,
            index: cursor.index,
            limits: cursor.limits
        )
    }

    mutating func parseAccDescr() throws {
        let start = cursor.offset
        cursor.offset += 8
        cursor.skipHorizontalSpace()
        if cursor.peek() == ":" {
            cursor.offset += 1
            let raw = cursor.readRestOfStatementRaw()
            accDescr = try MermaidSecurity.validateAndNormalizeText(
                raw.text,
                baseOffset: raw.start,
                index: cursor.index,
                limits: cursor.limits
            )
            return
        }
        if cursor.peek() == "{" {
            cursor.offset += 1
            let contentStart = cursor.offset
            for scan in contentStart..<cursor.scalars.count where cursor.scalars[scan] == "}" {
                let raw = sliceScalars(cursor.scalars, contentStart, scan)
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                accDescr = try MermaidSecurity.validateAndNormalizeText(
                    raw,
                    baseOffset: contentStart,
                    index: cursor.index,
                    limits: cursor.limits
                )
                cursor.offset = scan + 1
                return
            }
            throw DashboardMermaidDiagnostic(
                kind: .unclosedBlock,
                message: "unclosed accDescr block",
                span: cursor.index.span(startOffset: start, endOffset: start + 8),
                token: "accDescr"
            )
        }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "expected ':' or '{' after accDescr",
            span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
            token: "accDescr"
        )
    }

    mutating func parseDirectionStatement() throws {
        cursor.offset += 9
        cursor.skipHorizontalSpace()
        let raw = cursor.readRestOfStatementRaw()
        guard let normalized = Self.normalizeDirection(raw.text) else {
            throw DashboardMermaidDiagnostic(
                kind: .invalidDirection,
                message: "invalid flowchart direction \"\(raw.text)\"",
                span: cursor.index.span(startOffset: raw.start, endOffset: raw.end),
                token: raw.text
            )
        }
        if let activeIndex = subgraphStack.last {
            subgraphs[activeIndex].direction = normalized
        } else {
            direction = normalized
        }
    }

    mutating func parseSubgraphOpen() throws {
        let start = cursor.offset
        cursor.offset += 8
        cursor.skipHorizontalSpace()

        if subgraphStack.count + 1 > cursor.limits.maxNestingDepth {
            throw DashboardMermaidDiagnostic(
                kind: .maxDepthExceeded,
                message: "subgraph nesting exceeds maximum depth",
                span: cursor.index.span(startOffset: start, endOffset: start + 8),
                token: "subgraph"
            )
        }

        let (subgraphID, title) = try parseSubgraphHeaderTitle()
        cursor.skipHorizontalSpace()
        if !cursor.atStatementEnd() {
            let badStart = cursor.offset
            let raw = cursor.readRestOfStatementRaw()
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected trailing tokens on subgraph declaration",
                span: cursor.index.span(startOffset: badStart, endOffset: cursor.offset),
                token: raw.text
            )
        }

        let parentID = subgraphStack.last.map { subgraphs[$0].id } ?? ""
        subgraphs.append(
            MutableSubgraph(
                id: subgraphID,
                title: title,
                direction: "",
                parentID: parentID,
                nodeIDs: [],
                classes: [],
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset)
            )
        )
        let subgraphIndex = subgraphs.count - 1
        subgraphByID[subgraphID] = subgraphIndex
        subgraphStack.append(subgraphIndex)
    }

    private mutating func parseSubgraphHeaderTitle() throws -> (String, DashboardMermaidLabel) {
        if cursor.peek() == "\"" {
            let label = try cursor.readQuotedOrMarkdownString()
            return (nextAutoSubgraphID(), label)
        }
        if cursor.atStatementEnd() {
            return (nextAutoSubgraphID(), DashboardMermaidLabel(text: "", kind: .text))
        }
        let idStart = cursor.offset
        let idSlice = try cursor.readIdentifier()
        if idSlice.text.isEmpty {
            let raw = cursor.readRestOfStatementRaw()
            let normalized = try MermaidSecurity.validateAndNormalizeText(
                raw.text,
                baseOffset: raw.start,
                index: cursor.index,
                limits: cursor.limits
            )
            return (nextAutoSubgraphID(), DashboardMermaidLabel(text: normalized, kind: .text))
        }
        cursor.skipHorizontalSpace()
        if cursor.peek() == "[", let (_, parsedLabel) = try cursor.tryReadBracketShape() {
            return (idSlice.text, parsedLabel)
        }
        if !cursor.atStatementEnd() {
            cursor.offset = idStart
            let raw = cursor.readRestOfStatementRaw()
            let normalized = try MermaidSecurity.validateAndNormalizeText(
                raw.text,
                baseOffset: raw.start,
                index: cursor.index,
                limits: cursor.limits
            )
            return (nextAutoSubgraphID(), DashboardMermaidLabel(text: normalized, kind: .text))
        }
        return (idSlice.text, DashboardMermaidLabel(text: idSlice.text, kind: .text))
    }

    private mutating func nextAutoSubgraphID() -> String {
        let generated = "subGraph\(autoSubgraph)"
        autoSubgraph += 1
        return generated
    }

    mutating func parseSubgraphEnd() throws {
        let start = cursor.offset
        cursor.offset += 3
        guard !subgraphStack.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected 'end' without matching subgraph",
                span: cursor.index.span(startOffset: start, endOffset: start + 3),
                token: "end"
            )
        }
        subgraphStack.removeLast()
    }

    mutating func parseClassDef() throws {
        let start = cursor.offset
        cursor.offset += 8
        cursor.skipHorizontalSpace()
        let idSlice = try cursor.readIdentifier()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected class name after classDef",
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
                token: "classDef"
            )
        }
        cursor.skipHorizontalSpace()
        let rawStyles = cursor.readRestOfStatementRaw()
        guard !rawStyles.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected CSS styles in classDef",
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
                token: idSlice.text
            )
        }
        try MermaidSecurity.validateStylePayload(
            rawStyles.text,
            baseOffset: rawStyles.start,
            index: cursor.index,
            limits: cursor.limits
        )
        classes.append(
            DashboardMermaidFlowchartClassDef(
                id: idSlice.text,
                styles: splitStyleList(rawStyles.text),
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset)
            )
        )
    }

    mutating func parseClassApply() throws {
        let start = cursor.offset
        cursor.offset += 5
        cursor.skipHorizontalSpace()
        let raw = cursor.readRestOfStatementRaw()
        let fields = splitSpaceTabSpans(cursor.scalars, start: raw.start, end: raw.end)
        guard fields.count >= 2 else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected node list and class name in class statement",
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
                token: raw.text
            )
        }
        let classField = fields[1]
        let className = classField.text
        let classSpan = cursor.index.span(startOffset: classField.start, endOffset: classField.end)
        try MermaidSecurity.validateIdentifier(className, span: classSpan, limits: cursor.limits, index: cursor.index)
        for nodePart in fields[0].text.split(separator: ",") {
            let trimmed = nodePart.trimmingCharacters(in: .whitespaces)
            if let nodeIndex = nodeByID[trimmed] {
                if !nodes[nodeIndex].classes.contains(className) { nodes[nodeIndex].classes.append(className) }
            } else if let sgIndex = subgraphByID[trimmed] {
                if !subgraphs[sgIndex].classes.contains(className) { subgraphs[sgIndex].classes.append(className) }
            }
        }
    }

    mutating func parseStyle() throws {
        let start = cursor.offset
        cursor.offset += 5
        cursor.skipHorizontalSpace()
        let idSlice = try cursor.readIdentifier()
        guard !idSlice.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected node ID after style",
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
                token: "style"
            )
        }
        cursor.skipHorizontalSpace()
        let rawStyles = cursor.readRestOfStatementRaw()
        guard !rawStyles.text.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected CSS styles in style statement",
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
                token: idSlice.text
            )
        }
        try MermaidSecurity.validateStylePayload(
            rawStyles.text,
            baseOffset: rawStyles.start,
            index: cursor.index,
            limits: cursor.limits
        )
        if let nodeIndex = nodeByID[idSlice.text] {
            nodes[nodeIndex].styles.append(contentsOf: splitStyleList(rawStyles.text))
        }
    }

    mutating func parseLinkStyle() throws {
        let start = cursor.offset
        cursor.offset += 9
        cursor.skipHorizontalSpace()
        let raw = cursor.readRestOfStatementRaw()
        guard let spaceOffset = indexSpaceOrTab(cursor.scalars, start: raw.start, end: raw.end) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected link index and CSS styles in linkStyle statement",
                span: cursor.index.span(startOffset: start, endOffset: cursor.offset),
                token: raw.text.isEmpty ? "linkStyle" : raw.text
            )
        }
        let (targetStart, targetEnd) = trimUnicodeSpaceBounds(cursor.scalars, start: raw.start, end: spaceOffset)
        let targetSpec = cursor.index.slice(targetStart, targetEnd)
        let (stylesStart, stylesEnd) = trimUnicodeSpaceBounds(cursor.scalars, start: spaceOffset + 1, end: raw.end)
        let stylesPart = cursor.index.slice(stylesStart, stylesEnd)
        try MermaidSecurity.validateStylePayload(
            stylesPart,
            baseOffset: stylesStart,
            index: cursor.index,
            limits: cursor.limits
        )
        try applyLinkStyles(targetSpec: targetSpec, styles: splitStyleList(stylesPart), rawStart: targetStart)
    }

    private mutating func applyLinkStyles(targetSpec: String, styles: [String], rawStart: Int) throws {
        if targetSpec == "default" {
            for edgeIndex in 0..<edges.count { edges[edgeIndex].styles.append(contentsOf: styles) }
            return
        }
        for part in targetSpec.split(separator: ",") {
            let trimmed = part.trimmingCharacters(in: .whitespaces)
            guard let edgeIndex = Int(trimmed), edgeIndex >= 0 else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "invalid linkStyle index \"\(targetSpec)\"",
                    span: cursor.index.span(
                        startOffset: rawStart, endOffset: rawStart + targetSpec.unicodeScalars.count),
                    token: targetSpec
                )
            }
            if edgeIndex < edges.count { edges[edgeIndex].styles.append(contentsOf: styles) }
        }
    }
}
