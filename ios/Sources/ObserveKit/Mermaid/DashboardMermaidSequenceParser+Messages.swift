// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct SequenceMessageArrowModifiers {
    let cursor: Int
    let activateTarget: Bool
    let deactivateSource: Bool
    let centralConnection: Bool
}

internal struct SequenceMessageSender {
    let id: String
    let span: DashboardMermaidSpan
    let central: Bool
}

internal struct SequenceMessageReceiver {
    let id: String
    let span: DashboardMermaidSpan
    let text: String
}

extension MermaidSequenceParser {
    mutating func parseMessage(start: Int, end: Int, arrow: SequenceArrowMatch) throws {
        let sender = try parseMessageSender(start: start, arrowStart: arrow.start, end: end)
        let mods = parseMessageArrowModifiers(afterArrow: arrow.end, end: end, initialCentral: sender.central)
        let receiver = try parseMessageReceiverAndText(start: start, cursor: mods.cursor, end: end)

        try ensureParticipant(SequenceParticipantRequest(id: sender.id, span: sender.span))
        try ensureParticipant(SequenceParticipantRequest(id: receiver.id, span: receiver.span))

        let stmtSpan = prep.index.span(startOffset: start, endOffset: end)
        let observeID = try claimMessageSlotAndObserveID(stmtSpan: stmtSpan)
        appendStatement(
            .message(
                DashboardMermaidSequenceMessage(
                    observeID: observeID,
                    from: sender.id,
                    to: receiver.id,
                    arrow: arrow.kind,
                    text: receiver.text,
                    activateTarget: mods.activateTarget,
                    deactivateSource: mods.deactivateSource,
                    centralConnection: mods.centralConnection,
                    span: stmtSpan
                )
            )
        )
    }

    private func parseMessageReceiverAndText(start: Int, cursor: Int, end: Int) throws -> SequenceMessageReceiver {
        let scalars = prep.index.scalars
        guard let colonPos = (cursor..<end).first(where: { scalars[$0] == ":" }) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' in sequence message",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: sliceScalars(scalars, start, end)
            )
        }
        let (receiverStart, receiverEnd) = trimScalarBounds(scalars, start: cursor, end: colonPos)
        guard receiverStart < receiverEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "missing receiver participant in sequence message",
                span: prep.index.span(startOffset: cursor, endOffset: colonPos)
            )
        }
        let (textStart, textEnd) = trimScalarBounds(scalars, start: colonPos + 1, end: end)
        let normalizedText = try MermaidSecurity.validateAndNormalizeText(
            sliceScalars(scalars, textStart, textEnd),
            baseOffset: textStart,
            index: prep.index,
            limits: limits
        )
        return SequenceMessageReceiver(
            id: sliceScalars(scalars, receiverStart, receiverEnd),
            span: prep.index.span(startOffset: receiverStart, endOffset: receiverEnd),
            text: normalizedText
        )
    }

    private func parseMessageSender(start: Int, arrowStart: Int, end: Int) throws -> SequenceMessageSender {
        let scalars = prep.index.scalars
        var (senderStart, senderEnd) = trimScalarBounds(scalars, start: start, end: arrowStart)
        var central = false
        if senderEnd - senderStart >= 2, scalars[senderEnd - 2] == "(", scalars[senderEnd - 1] == ")" {
            central = true
            (senderStart, senderEnd) = trimScalarBounds(scalars, start: senderStart, end: senderEnd - 2)
        }
        guard senderStart < senderEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "missing sender participant in sequence message",
                span: prep.index.span(startOffset: start, endOffset: end)
            )
        }
        return SequenceMessageSender(
            id: sliceScalars(scalars, senderStart, senderEnd),
            span: prep.index.span(startOffset: senderStart, endOffset: senderEnd),
            central: central
        )
    }

    private func parseMessageArrowModifiers(
        afterArrow: Int,
        end: Int,
        initialCentral: Bool
    ) -> SequenceMessageArrowModifiers {
        let scalars = prep.index.scalars
        var cursor = afterArrow
        var activateTarget = false
        var deactivateSource = false
        var central = initialCentral
        if cursor < end {
            if scalars[cursor] == "+" {
                activateTarget = true
                cursor += 1
            } else if scalars[cursor] == "-" {
                deactivateSource = true
                cursor += 1
            }
        }
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        if cursor + 1 < end, scalars[cursor] == "(", scalars[cursor + 1] == ")" {
            central = true
            cursor += 2
            while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        }
        return SequenceMessageArrowModifiers(
            cursor: cursor,
            activateTarget: activateTarget,
            deactivateSource: deactivateSource,
            centralConnection: central
        )
    }

    private mutating func claimMessageSlotAndObserveID(stmtSpan: DashboardMermaidSpan) throws -> String {
        if messageCount + 1 > limits.maxEdges {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyEdges,
                message: "sequence diagram exceeds maximum message count",
                span: stmtSpan
            )
        }
        messageCount += 1
        guard let pending = pendingObserve else { return "" }
        pendingObserve = nil
        do {
            try targets.addUnique(id: pending.id, kind: .message, span: stmtSpan)
        } catch let diag as DashboardMermaidDiagnostic {
            throw DashboardMermaidDiagnostic(
                kind: .duplicateTargetID,
                message: diag.message,
                span: pending.span,
                token: pending.id
            )
        }
        return pending.id
    }

    mutating func parseNote(stmtStart: Int, afterNote: Int, end: Int) throws {
        let scalars = prep.index.scalars
        let (placement, cursor) = try parseNotePlacement(stmtStart: stmtStart, afterNote: afterNote, end: end)
        guard let colonPos = (cursor..<end).first(where: { scalars[$0] == ":" }) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected ':' in Note statement",
                span: prep.index.span(startOffset: stmtStart, endOffset: end),
                token: "Note"
            )
        }
        let targetParticipants = try parseNoteParticipants(placement: placement, cursor: cursor, colonPos: colonPos)
        let (textStart, textEnd) = trimScalarBounds(scalars, start: colonPos + 1, end: end)
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            sliceScalars(scalars, textStart, textEnd),
            baseOffset: textStart,
            index: prep.index,
            limits: limits
        )
        appendStatement(
            .note(
                DashboardMermaidSequenceNote(
                    placement: placement,
                    participants: targetParticipants,
                    text: normalized,
                    span: prep.index.span(startOffset: stmtStart, endOffset: end)
                )
            )
        )
    }

    private func parseNotePlacement(stmtStart: Int, afterNote: Int, end: Int) throws -> (String, Int) {
        let scalars = prep.index.scalars
        var cursor = afterNote
        while cursor < end, isSpaceOrTab(scalars[cursor]) { cursor += 1 }
        let isLeft =
            hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "left of")
            && cursor + 7 < end && isSpaceOrTab(scalars[cursor + 7])
        if isLeft { return ("left", cursor + 7) }
        let isRight =
            hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "right of")
            && cursor + 8 < end && isSpaceOrTab(scalars[cursor + 8])
        if isRight { return ("right", cursor + 8) }
        let isOver =
            hasASCIIFoldPrefix(scalars, at: cursor, lowerPrefix: "over")
            && cursor + 4 < end && isSpaceOrTab(scalars[cursor + 4])
        if isOver { return ("over", cursor + 4) }
        throw DashboardMermaidDiagnostic(
            kind: .syntaxError,
            message: "expected 'left of', 'right of', or 'over' after Note",
            span: prep.index.span(startOffset: stmtStart, endOffset: end),
            token: "Note"
        )
    }

    private mutating func parseNoteParticipants(placement: String, cursor: Int, colonPos: Int) throws -> [String] {
        let scalars = prep.index.scalars
        let rawNames = prep.index.slice(cursor, colonPos)
        let span = prep.index.span(startOffset: cursor, endOffset: colonPos)
        var targetParticipants: [String] = []
        var segStart = cursor
        for scan in cursor...colonPos where scan == colonPos || scalars[scan] == "," {
            let (nameStart, nameEnd) = trimScalarBounds(scalars, start: segStart, end: scan)
            if nameStart < nameEnd {
                let name = sliceScalars(scalars, nameStart, nameEnd)
                let nameSpan = prep.index.span(startOffset: nameStart, endOffset: nameEnd)
                try ensureParticipant(SequenceParticipantRequest(id: name, idSpan: nameSpan, span: span))
                targetParticipants.append(name)
            }
            segStart = scan + 1
        }
        let validCount =
            !targetParticipants.isEmpty && (placement == "over" || targetParticipants.count == 1)
            && targetParticipants.count <= 2
        guard validCount else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "invalid participant target list in Note statement",
                span: span,
                token: rawNames
            )
        }
        return targetParticipants
    }

    mutating func parseActivation(active: Bool, head: SequenceStatementHead) throws {
        let (idStart, idEnd) = trimScalarBounds(prep.index.scalars, start: head.wordEnd, end: head.end)
        guard idStart < idEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected participant identifier",
                span: prep.index.span(startOffset: head.start, endOffset: head.end)
            )
        }
        let id = prep.index.slice(idStart, idEnd)
        try ensureParticipant(
            SequenceParticipantRequest(id: id, span: prep.index.span(startOffset: idStart, endOffset: idEnd))
        )
        appendStatement(
            .activation(
                DashboardMermaidSequenceActivation(
                    active: active,
                    participant: id,
                    span: prep.index.span(startOffset: head.start, endOffset: head.end)
                )
            )
        )
    }

    mutating func parseAutonumber(stmtStart: Int, afterKeyword: Int, end: Int) throws {
        let (argStart, argEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let stmtSpan = prep.index.span(startOffset: stmtStart, endOffset: end)
        guard argStart < argEnd else {
            appendAutonumber(visible: true, start: nil, step: nil, span: stmtSpan)
            return
        }
        let args = prep.index.slice(argStart, argEnd).split(whereSeparator: { $0 == " " || $0 == "\t" }).map(
            String.init
        )
        if args.isEmpty {
            appendAutonumber(visible: true, start: nil, step: nil, span: stmtSpan)
            return
        }
        if args.count == 1, args[0].lowercased() == "off" {
            appendAutonumber(visible: false, start: nil, step: nil, span: stmtSpan)
            return
        }
        guard args.count <= 2 else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "too many arguments for autonumber",
                span: stmtSpan,
                token: args.joined(separator: " ")
            )
        }
        guard let startVal = Int(args[0]) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "invalid autonumber start \"\(args[0])\"",
                span: stmtSpan,
                token: args[0]
            )
        }
        var stepVal: Int?
        if args.count == 2 {
            guard let parsed = Int(args[1]) else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "invalid autonumber step \"\(args[1])\"",
                    span: stmtSpan,
                    token: args[1]
                )
            }
            stepVal = parsed
        }
        appendAutonumber(visible: true, start: startVal, step: stepVal, span: stmtSpan)
    }

    private mutating func appendAutonumber(visible: Bool, start: Int?, step: Int?, span: DashboardMermaidSpan) {
        appendStatement(
            .autonumber(DashboardMermaidSequenceAutonumber(visible: visible, start: start, step: step, span: span))
        )
    }
}
