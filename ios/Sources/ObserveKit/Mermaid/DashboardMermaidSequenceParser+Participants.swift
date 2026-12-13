// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidSequenceParser {
    mutating func parseStatement(start: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var wordEnd = start
        while wordEnd < end, !isSpaceOrTab(scalars[wordEnd]), scalars[wordEnd] != ":" { wordEnd += 1 }
        let firstWord = sliceScalars(scalars, start, wordEnd)
        let firstLower = firstWord.lowercased()
        let followedBySpace = wordEnd < end && isSpaceOrTab(scalars[wordEnd])

        let isMenu =
            Self.isMenuKeyword(firstLower) && followedBySpace
            && Self.findArrow(scalars: scalars, start: start, end: end) == nil
        if isMenu {
            throw DashboardMermaidDiagnostic(
                kind: .forbiddenInteraction,
                message: "sequence actor menu statement \"\(firstWord)\" is not allowed",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: firstWord
            )
        }

        try MermaidPreprocessor.scanLineForRawHTMLOrExternal(
            scalars: scalars, start: start, end: end, index: prep.index)

        if hasScalarPrefix(scalars, at: start, prefix: "accTitle"), isAccKeywordFollow(scalars, at: start + 8) {
            try rejectPendingObserveID("accTitle")
            try parseAccTitle(start: start, end: end)
            return
        }
        if firstLower == "title", wordEnd == end || followedBySpace || scalars[wordEnd] == ":" {
            try rejectPendingObserveID("title")
            try parseTitle(wordEnd: wordEnd, end: end)
            return
        }
        let arrowMatch = Self.findArrow(scalars: scalars, start: start, end: end)
        if let arrowMatch, !Self.isNonMessagePrefix(firstLower, followedBySpace: followedBySpace) {
            try parseMessage(start: start, end: end, arrow: arrowMatch)
            return
        }

        try rejectPendingObserveID(firstWord)
        let head = SequenceStatementHead(
            word: firstWord,
            lower: firstLower,
            followedBySpace: followedBySpace,
            start: start,
            wordEnd: wordEnd,
            end: end
        )
        try parseNonMessageStatement(head)
    }

    private mutating func parseNonMessageStatement(_ head: SequenceStatementHead) throws {
        if try parseBlockStatementIfMatched(head) { return }
        if head.lower == "autonumber" {
            try parseAutonumber(stmtStart: head.start, afterKeyword: head.wordEnd, end: head.end)
            return
        }
        if head.followedBySpace, head.lower == "activate" || head.lower == "deactivate" {
            try parseActivation(active: head.lower == "activate", head: head)
            return
        }
        if head.followedBySpace, head.lower == "note" {
            try parseNote(stmtStart: head.start, afterNote: head.wordEnd, end: head.end)
            return
        }
        if head.followedBySpace, head.lower == "create" {
            try parseCreateParticipant(stmtStart: head.start, afterCreate: head.wordEnd, end: head.end)
            return
        }
        if head.followedBySpace, head.lower == "destroy" {
            try parseDestroy(stmtStart: head.start, afterKeyword: head.wordEnd, end: head.end)
            return
        }
        if head.followedBySpace, let kind = DashboardMermaidSequenceParticipantKind(rawValue: head.lower) {
            try parseParticipantDeclaration(
                kind: kind,
                created: false,
                stmtStart: head.start,
                afterKeyword: head.wordEnd,
                end: head.end
            )
            return
        }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "invalid sequence diagram statement",
            span: prep.index.span(startOffset: head.start, endOffset: head.end),
            token: prep.index.slice(head.start, head.end)
        )
    }

    private mutating func parseBlockStatementIfMatched(_ head: SequenceStatementHead) throws -> Bool {
        if head.lower == "end", head.wordEnd == head.end {
            try parseBlockEnd(stmtStart: head.start, end: head.end)
            return true
        }
        if ["else", "and", "option"].contains(head.lower) {
            try parseFragmentBranch(
                branchKind: head.lower, stmtStart: head.start, afterKeyword: head.wordEnd, end: head.end)
            return true
        }
        if ["loop", "alt", "opt", "par", "par_over", "critical", "break"].contains(head.lower) {
            try parseFragmentOpen(kind: head.lower, stmtStart: head.start, afterKeyword: head.wordEnd, end: head.end)
            return true
        }
        if head.lower == "rect" {
            try parseRectOpen(stmtStart: head.start, afterKeyword: head.wordEnd, end: head.end)
            return true
        }
        if head.lower == "box" {
            try parseBoxOpen(stmtStart: head.start, afterKeyword: head.wordEnd, end: head.end)
            return true
        }
        return false
    }

    mutating func ensureParticipant(_ request: SequenceParticipantRequest) throws {
        try MermaidSecurity.validateIdentifier(
            request.id,
            span: request.idSpan,
            limits: limits,
            index: prep.index
        )
        if let existingIdx = participantIndexByID[request.id] {
            if request.explicitKind { participants[existingIdx].kind = request.kind }
            if let label = request.label { participants[existingIdx].label = label }
            if request.created { participants[existingIdx].created = true }
            if request.destroyed { participants[existingIdx].destroyed = true }
            if participants[existingIdx].boxIndex == nil, let boxIdx = activeBoxIndex() {
                participants[existingIdx].boxIndex = boxIdx
                boxes[boxIdx].participantIDs.append(request.id)
            }
            return
        }
        if participants.count + 1 > limits.maxNodes {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyNodes,
                message: "sequence diagram exceeds maximum participant count",
                span: request.span,
                token: request.id
            )
        }
        try targets.addUnique(id: request.id, kind: .participant, span: request.span)
        let boxIdx = activeBoxIndex()
        participants.append(
            MutableParticipant(
                id: request.id,
                label: request.label ?? request.id,
                kind: request.kind,
                boxIndex: boxIdx,
                created: request.created,
                destroyed: request.destroyed,
                span: request.span
            )
        )
        participantIndexByID[request.id] = participants.count - 1
        if let boxIdx { boxes[boxIdx].participantIDs.append(request.id) }
    }

    private mutating func parseCreateParticipant(stmtStart: Int, afterCreate: Int, end: Int) throws {
        let scalars = prep.index.scalars
        var restStart = afterCreate
        while restStart < end, isSpaceOrTab(scalars[restStart]) { restStart += 1 }
        var kindEnd = restStart
        while kindEnd < end, !isSpaceOrTab(scalars[kindEnd]) { kindEnd += 1 }
        let kindWord = sliceScalars(scalars, restStart, kindEnd)
        guard let kind = DashboardMermaidSequenceParticipantKind(rawValue: kindWord.lowercased()) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected participant kind after 'create'",
                span: prep.index.span(startOffset: restStart, endOffset: kindEnd),
                token: kindWord
            )
        }
        try parseParticipantDeclaration(
            kind: kind, created: true, stmtStart: stmtStart, afterKeyword: kindEnd, end: end)
    }

    private mutating func parseParticipantDeclaration(
        kind: DashboardMermaidSequenceParticipantKind,
        created: Bool,
        stmtStart: Int,
        afterKeyword: Int,
        end: Int
    ) throws {
        let scalars = prep.index.scalars
        var cursor = afterKeyword
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        guard cursor < end else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected participant identifier",
                span: prep.index.span(startOffset: stmtStart, endOffset: end)
            )
        }

        let aliasPos = Self.findAliasKeyword(scalars: scalars, start: cursor, end: end)
        let idSectionEnd = aliasPos ?? end
        let metaPos = findMetadataStart(scalars: scalars, start: cursor, end: idSectionEnd)
        let (idStart, idTrimEnd) = trimScalarBounds(scalars, start: cursor, end: metaPos ?? idSectionEnd)
        guard idStart < idTrimEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected participant identifier",
                span: prep.index.span(startOffset: stmtStart, endOffset: end)
            )
        }

        var resolvedKind = kind
        if let metaPos, let overrideKind = try parseParticipantMetadata(metaStart: metaPos, limit: idSectionEnd) {
            resolvedKind = overrideKind
        }
        let label = try parseOptionalParticipantAlias(aliasPos: aliasPos, end: end)
        try ensureParticipant(
            SequenceParticipantRequest(
                id: sliceScalars(scalars, idStart, idTrimEnd),
                idSpan: prep.index.span(startOffset: idStart, endOffset: idTrimEnd),
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                kind: resolvedKind,
                explicitKind: true,
                label: label,
                created: created
            )
        )
    }

    private func findMetadataStart(scalars: [Unicode.Scalar], start: Int, end: Int) -> Int? {
        var scan = start
        while scan + 1 < end {
            if scalars[scan] == "@", scalars[scan + 1] == "{" { return scan }
            scan += 1
        }
        return nil
    }

    private func parseOptionalParticipantAlias(aliasPos: Int?, end: Int) throws -> String? {
        guard let aliasPos else { return nil }
        let scalars = prep.index.scalars
        let (labelStart, labelEnd) = trimScalarBounds(scalars, start: aliasPos + 4, end: end)
        let rawLabel = sliceScalars(scalars, labelStart, labelEnd)
        guard !rawLabel.isEmpty else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected participant label after 'as'",
                span: prep.index.span(startOffset: aliasPos, endOffset: end),
                token: "as"
            )
        }
        return try MermaidSecurity.validateAndNormalizeText(
            rawLabel,
            baseOffset: labelStart,
            index: prep.index,
            limits: limits
        )
    }

    private func parseParticipantMetadata(
        metaStart: Int,
        limit: Int
    ) throws -> DashboardMermaidSequenceParticipantKind? {
        let closePos = try findMetadataClose(metaStart: metaStart, limit: limit)
        let inner = prep.index.slice(metaStart + 2, closePos)
        _ = try MermaidSecurity.validateAndNormalizeText(
            inner,
            baseOffset: metaStart + 2,
            index: prep.index,
            limits: limits
        )
        return try parseParticipantMetadataEntries(
            inner: inner,
            blockSpan: prep.index.span(startOffset: metaStart, endOffset: closePos + 1)
        )
    }

    private func findMetadataClose(metaStart: Int, limit: Int) throws -> Int {
        let scalars = prep.index.scalars
        var inQuote = false
        var scan = metaStart + 2
        while scan < limit {
            let ch = scalars[scan]
            if inQuote {
                if ch == "\\", scan + 1 < limit {
                    scan += 2
                    continue
                }
                if ch == "\"" { inQuote = false }
            } else if ch == "\"" {
                inQuote = true
            } else if ch == "}" {
                return scan
            }
            scan += 1
        }
        throw DashboardMermaidDiagnostic(
            kind: .unclosedString,
            message: "unclosed participant metadata block '@{'",
            span: prep.index.span(startOffset: metaStart, endOffset: metaStart + 2),
            token: "@{"
        )
    }

    private func parseParticipantMetadataEntries(
        inner: String,
        blockSpan: DashboardMermaidSpan
    ) throws -> DashboardMermaidSequenceParticipantKind? {
        var overrideKind: DashboardMermaidSequenceParticipantKind?
        let quoteSet = CharacterSet(charactersIn: "\"'")
        for entry in inner.split(separator: ",") {
            let trimmed = entry.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty { continue }
            guard let colonIdx = trimmed.firstIndex(of: ":") else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "invalid participant metadata entry",
                    span: blockSpan,
                    token: trimmed
                )
            }
            let key = trimmed[..<colonIdx].trimmingCharacters(in: .whitespaces).trimmingCharacters(in: quoteSet)
            let val = trimmed[trimmed.index(after: colonIdx)...]
                .trimmingCharacters(in: .whitespaces)
                .trimmingCharacters(in: quoteSet)
            if key.lowercased() == "img" {
                throw DashboardMermaidDiagnostic(
                    kind: .forbiddenExternalResource,
                    message: "external image metadata 'img' is not allowed",
                    span: blockSpan,
                    token: "img"
                )
            }
            if key.lowercased() == "type" {
                guard let parsed = DashboardMermaidSequenceParticipantKind(rawValue: val.lowercased()) else {
                    throw DashboardMermaidDiagnostic(
                        kind: .syntaxError,
                        message: "unknown sequence participant type \"\(val)\"",
                        span: blockSpan,
                        token: val
                    )
                }
                overrideKind = parsed
            }
        }
        return overrideKind
    }

    private mutating func parseDestroy(stmtStart: Int, afterKeyword: Int, end: Int) throws {
        let (idStart, idEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        guard idStart < idEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected participant identifier after 'destroy'",
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                token: "destroy"
            )
        }
        try ensureParticipant(
            SequenceParticipantRequest(
                id: prep.index.slice(idStart, idEnd),
                idSpan: prep.index.span(startOffset: idStart, endOffset: idEnd),
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                destroyed: true
            )
        )
    }
}
