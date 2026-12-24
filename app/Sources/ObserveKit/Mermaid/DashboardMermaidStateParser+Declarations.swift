// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidStateParser {
    mutating func parseStatementLine(start: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var wordEnd = start
        while wordEnd < end, !isSpaceOrTab(scalars[wordEnd]), scalars[wordEnd] != ":", scalars[wordEnd] != "{" {
            wordEnd += 1
        }
        let firstWord = sliceScalars(scalars, start, wordEnd)
        let hasSpaceAfter = wordEnd < end && isSpaceOrTab(scalars[wordEnd])

        if firstWord == "click", hasSpaceAfter {
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenInteraction,
                message: "interactive click statements are not allowed",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "click"
            )
        }
        try MermaidPreprocessor.scanLineForRawHTMLOrExternal(
            scalars: scalars, start: start, end: end, index: prep.index)
        if try parseStructuralOrKeywordStatement(
            firstWord: firstWord,
            hasSpaceAfter: hasSpaceAfter,
            start: start,
            wordEnd: wordEnd,
            end: end
        ) {
            return
        }
        try parseTransitionOrStateStatement(start: start, end: end)
    }

    private mutating func parseStructuralOrKeywordStatement(
        firstWord: String,
        hasSpaceAfter: Bool,
        start: Int,
        wordEnd: Int,
        end: Int
    ) throws -> Bool {
        let scalars = prep.index.scalars
        if end - start == 1, scalars[start] == "}" {
            try closeComposite(start: start, end: end)
            return true
        }
        if end - start == 2, scalars[start] == "-", scalars[start + 1] == "-" {
            try handleConcurrencyDivider(start: start, end: end)
            return true
        }
        if hasScalarPrefix(scalars, at: start, prefix: "accTitle"), isAccKeywordFollow(scalars, at: start + 8) {
            try parseAccTitle(start: start, end: end)
            return true
        }
        guard hasSpaceAfter else { return false }
        return try parseKeywordStatement(firstWord: firstWord, start: start, wordEnd: wordEnd, end: end)
    }

    private mutating func parseKeywordStatement(
        firstWord: String,
        start: Int,
        wordEnd: Int,
        end: Int
    ) throws -> Bool {
        let scalars = prep.index.scalars
        switch firstWord {
        case "hide":
            let rest = sliceScalars(scalars, wordEnd, end)
                .split(whereSeparator: { $0 == " " || $0 == "\t" })
                .joined(separator: " ")
            if rest.lowercased() == "empty description" {
                hideEmptyDescription = true
                return true
            }
            return false
        case "mermaid":
            if (wordEnd..<end).contains(where: { scalars[$0] == "{" }) {
                throw DashboardMermaidDiagnostic(
                    kind: .unsupportedFeature,
                    message: "embedded mermaid diagram blocks are not supported",
                    span: prep.index.span(startOffset: start, endOffset: wordEnd),
                    token: "mermaid"
                )
            }
            return false
        case "direction":
            try parseDirection(afterKeyword: wordEnd, end: end)
            return true
        case "classDef":
            try parseClassDef(start: start, afterKeyword: wordEnd, end: end)
            return true
        case "class":
            try parseClassApply(start: start, afterKeyword: wordEnd, end: end)
            return true
        case "style":
            try parseStyle(start: start, afterKeyword: wordEnd, end: end)
            return true
        case "state":
            try parseStateDeclaration(stmtStart: start, afterState: wordEnd, end: end)
            return true
        default:
            return false
        }
    }

    private mutating func parseTransitionOrStateStatement(start: Int, end: Int) throws {
        let scalars = prep.index.scalars
        if let arrowPos = Self.findTransitionArrow(scalars: scalars, start: start, end: end) {
            try parseTransition(start: start, end: end, arrowPos: arrowPos)
            return
        }
        if let colonPos = Self.findSingleColon(scalars: scalars, start: start, end: end) {
            try parseStateDescription(start: start, colonPos: colonPos, end: end)
            return
        }
        let endpoint = try Self.parseEndpoint(
            scalars: scalars,
            start: start,
            end: end,
            index: prep.index,
            limits: limits
        )
        guard !endpoint.isStar else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "standalone '[*]' is not a valid state statement",
                span: endpoint.span,
                token: "[*]"
            )
        }
        try ensureState(id: endpoint.id, kind: .plain, span: endpoint.span, classes: endpoint.classes)
    }

    private mutating func parseAccTitle(start: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var cursor = start + 8
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        guard cursor < end, scalars[cursor] == ":" else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' after accTitle",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "accTitle"
            )
        }
        cursor += 1
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        accTitle = try MermaidSecurity.validateAndNormalizeText(
            sliceScalars(scalars, cursor, end),
            baseOffset: cursor,
            index: prep.index,
            limits: limits
        )
    }

    private mutating func parseDirection(afterKeyword: Int, end: Int) throws {
        let (dirStart, dirEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let dirToken = prep.index.slice(dirStart, dirEnd)
        guard ["TB", "BT", "LR", "RL"].contains(dirToken) else {
            throw DashboardMermaidDiagnostic(
                kind: .invalidDirection,
                message: "invalid state diagram direction \"\(dirToken)\"",
                span: prep.index.span(startOffset: dirStart, endOffset: dirEnd),
                token: dirToken
            )
        }
        if let top = compositeStack.last {
            if top.regionIndex >= 0 {
                regions[top.regionIndex].direction = dirToken
            } else if let stateIdx = stateIndexByID[top.stateID] {
                states[stateIdx].direction = dirToken
            }
        } else {
            direction = dirToken
        }
    }

    private mutating func handleConcurrencyDivider(start: Int, end: Int) throws {
        guard !compositeStack.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "concurrency divider '--' is only allowed inside a composite state",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "--"
            )
        }
        let topIdx = compositeStack.count - 1
        let span = prep.index.span(startOffset: start, endOffset: end)
        let parentID = compositeStack[topIdx].stateID
        if compositeStack[topIdx].regionCount == 0 {
            let region1ID = "\(parentID):region1"
            regions.append(
                MutableStateRegion(
                    id: region1ID, parentID: parentID, direction: "", span: compositeStack[topIdx].openSpan)
            )
            for childIdx in compositeStack[topIdx].childIndices where states[childIdx].parentID == parentID {
                states[childIdx].parentID = region1ID
            }
            compositeStack[topIdx].regionCount = 2
            let region2ID = "\(parentID):region2"
            regions.append(MutableStateRegion(id: region2ID, parentID: parentID, direction: "", span: span))
            compositeStack[topIdx].regionIndex = regions.count - 1
            return
        }
        compositeStack[topIdx].regionCount += 1
        let regionID = "\(parentID):region\(compositeStack[topIdx].regionCount)"
        regions.append(MutableStateRegion(id: regionID, parentID: parentID, direction: "", span: span))
        compositeStack[topIdx].regionIndex = regions.count - 1
    }

    private mutating func closeComposite(start: Int, end: Int) throws {
        guard !compositeStack.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "unexpected '}' without matching composite state",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "}"
            )
        }
        compositeStack.removeLast()
    }

    private mutating func parseStateDeclaration(stmtStart: Int, afterState: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var cursor = afterState
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        guard cursor < end else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected state name or description after 'state'",
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                token: "state"
            )
        }

        let (description, nextCursor) = try parseOptionalStateAliasDescription(
            stmtStart: stmtStart,
            cursor: cursor,
            end: end
        )
        cursor = nextCursor

        if let openBrace = (cursor..<end).first(where: { scalars[$0] == "{" }) {
            try parseCompositeStateOpen(
                stmtStart: stmtStart,
                cursor: cursor,
                openBrace: openBrace,
                end: end,
                description: description
            )
            return
        }

        let (kind, idPartEnd) = extractStateStereotype(cursor: cursor, end: end)
        let endpoint = try Self.parseEndpoint(
            scalars: scalars,
            start: cursor,
            end: idPartEnd,
            index: prep.index,
            limits: limits
        )
        guard !endpoint.isStar else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "cannot redeclare '[*]' with 'state'",
                span: endpoint.span,
                token: "[*]"
            )
        }
        let stateIdx = try ensureState(
            id: endpoint.id,
            kind: kind,
            span: prep.index.span(startOffset: stmtStart, endOffset: end),
            classes: endpoint.classes
        )
        if let description { states[stateIdx].descriptions.append(description) }
    }

    private func parseOptionalStateAliasDescription(
        stmtStart: Int,
        cursor: Int,
        end: Int
    ) throws -> (String?, Int) {
        let scalars = prep.index.scalars
        guard scalars[cursor] == "\"" else { return (nil, cursor) }
        let (parsedDesc, afterQuote) = try Self.parseQuotedString(
            scalars: scalars,
            openPos: cursor,
            end: end,
            index: prep.index,
            limits: limits
        )
        var scan = afterQuote
        while scan < end, isSpaceOrTab(scalars[scan]) { scan += 1 }
        let hasAsKeyword =
            hasASCIIFoldPrefix(scalars, at: scan, lowerPrefix: "as")
            && scan + 2 < end && isSpaceOrTab(scalars[scan + 2])
        guard hasAsKeyword else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected 'as <id>' after state description",
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                token: "state"
            )
        }
        scan += 2
        while scan < end, isSpaceOrTab(scalars[scan]) { scan += 1 }
        return (parsedDesc, scan)
    }

    private func extractStateStereotype(cursor: Int, end: Int) -> (DashboardMermaidStateKind, Int) {
        let rest = prep.index.slice(cursor, end).trimmingCharacters(in: .whitespaces).lowercased()
        let stereotypes: [(String, DashboardMermaidStateKind)] = [
            ("<<fork>>", .fork), ("<<join>>", .join), ("<<choice>>", .choice),
            ("[[fork]]", .fork), ("[[join]]", .join), ("[[choice]]", .choice),
        ]
        for (suffix, stereoKind) in stereotypes where rest.hasSuffix(suffix) {
            return (stereoKind, end - suffix.count)
        }
        return (.plain, end)
    }

    private mutating func parseCompositeStateOpen(
        stmtStart: Int,
        cursor: Int,
        openBrace: Int,
        end: Int,
        description: String?
    ) throws {
        let scalars = prep.index.scalars
        let endpoint = try Self.parseEndpoint(
            scalars: scalars,
            start: cursor,
            end: openBrace,
            index: prep.index,
            limits: limits
        )
        guard !endpoint.isStar else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "composite state cannot be named '[*]'",
                span: endpoint.span,
                token: "[*]"
            )
        }
        let openSpan = prep.index.span(startOffset: stmtStart, endOffset: openBrace + 1)
        if compositeStack.count + 1 > limits.maxNestingDepth {
            throw DashboardMermaidDiagnostic(
                kind: .maxDepthExceeded,
                message: "composite state nesting exceeds maximum depth",
                span: openSpan,
                token: endpoint.id
            )
        }
        let stateIdx = try ensureState(id: endpoint.id, kind: .composite, span: openSpan, classes: endpoint.classes)
        if let description { states[stateIdx].descriptions.append(description) }
        compositeStack.append(
            CompositeFrame(stateID: endpoint.id, openSpan: openSpan, regionCount: 0, regionIndex: -1, childIndices: [])
        )

        let (afterStart, afterEnd) = trimScalarBounds(scalars, start: openBrace + 1, end: end)
        guard afterStart < afterEnd else { return }
        let closesOnSameLine = scalars[afterEnd - 1] == "}"
        let innerEnd = closesOnSameLine ? afterEnd - 1 : afterEnd
        let (innerStart, innerTrimEnd) = trimScalarBounds(scalars, start: afterStart, end: innerEnd)
        if innerStart < innerTrimEnd { try parseStatementLine(start: innerStart, end: innerTrimEnd) }
        if closesOnSameLine { try closeComposite(start: afterEnd - 1, end: afterEnd) }
    }
}
