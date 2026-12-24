// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct SequenceArrowMatch {
    let start: Int
    let end: Int
    let kind: DashboardMermaidSequenceArrowKind
}

internal struct SequenceParticipantRequest {
    let id: String
    let idSpan: DashboardMermaidSpan
    let span: DashboardMermaidSpan
    var kind: DashboardMermaidSequenceParticipantKind = .participant
    var explicitKind = false
    var label: String?
    var created = false
    var destroyed = false

    init(
        id: String,
        idSpan: DashboardMermaidSpan? = nil,
        span: DashboardMermaidSpan,
        kind: DashboardMermaidSequenceParticipantKind = .participant,
        explicitKind: Bool = false,
        label: String? = nil,
        created: Bool = false,
        destroyed: Bool = false
    ) {
        self.id = id
        self.idSpan = idSpan ?? span
        self.span = span
        self.kind = kind
        self.explicitKind = explicitKind
        self.label = label
        self.created = created
        self.destroyed = destroyed
    }
}

internal struct SequenceStatementHead {
    let word: String
    let lower: String
    let followedBySpace: Bool
    let start: Int
    let wordEnd: Int
    let end: Int
}

internal struct MermaidSequenceParser {
    internal struct MutableParticipant {
        let id: String
        var label: String
        var kind: DashboardMermaidSequenceParticipantKind
        var boxIndex: Int?
        var created: Bool
        var destroyed: Bool
        let span: DashboardMermaidSpan
    }

    internal struct MutableBox {
        let label: String
        let color: String
        var participantIDs: [String]
        let span: DashboardMermaidSpan
    }

    internal struct MutableFragmentSection {
        let label: String
        var statements: [DashboardMermaidSequenceStatement]
    }

    internal enum BlockFrame {
        case box(openSpan: DashboardMermaidSpan, boxIndex: Int)
        case rect(openSpan: DashboardMermaidSpan, color: String, statements: [DashboardMermaidSequenceStatement])
        case fragment(
            openSpan: DashboardMermaidSpan,
            kind: String,
            label: String,
            sections: [MutableFragmentSection]
        )

        var openSpan: DashboardMermaidSpan {
            switch self {
            case .box(let span, _), .rect(let span, _, _), .fragment(let span, _, _, _):
                return span
            }
        }
    }

    internal struct PendingObserve {
        let id: String
        let span: DashboardMermaidSpan
        let raw: String
    }

    let prep: MermaidPreprocessedSource
    let limits: DashboardMermaidLimits
    var participants: [MutableParticipant] = []
    var participantIndexByID: [String: Int] = [:]
    var boxes: [MutableBox] = []
    var statements: [DashboardMermaidSequenceStatement] = []
    var blockStack: [BlockFrame] = []
    var pendingObserve: PendingObserve?
    var messageCount = 0
    var title = ""
    var accTitle = ""
    var accDescr = ""
    var targets = MermaidTargetBuilder()

    static func parse(
        prep: MermaidPreprocessedSource,
        headerEnd: Int,
        limits: DashboardMermaidLimits
    ) throws -> (DashboardMermaidSequenceModel, DashboardMermaidTargetInventory) {
        try rejectLeadingObserveIDs(prep: prep)
        var parser = MermaidSequenceParser(prep: prep, limits: limits)
        try parser.parseHeaderStatements(headerEnd: headerEnd)
        try parser.parseBodyLines()
        try parser.validateClosedState()
        return (parser.buildModel(), parser.targets.build())
    }

    private static func rejectLeadingObserveIDs(prep: MermaidPreprocessedSource) throws {
        for lineIndex in 0..<prep.headerLine where prep.lines[lineIndex].isObserveID {
            let line = prep.lines[lineIndex]
            throw DashboardMermaidDiagnostic(
                kind: .misplacedObserveID,
                message: "%% observe-id: cannot appear before sequenceDiagram header",
                span: line.observeSpan,
                token: prep.index.slice(line.trimStart, line.trimEnd)
            )
        }
    }

    private mutating func parseHeaderStatements(headerEnd: Int) throws {
        let scalars = prep.index.scalars
        let headerLine = prep.lines[prep.headerLine]
        let headerCodeEnd = MermaidPreprocessor.stripInlineComment(
            scalars: scalars,
            start: headerEnd,
            end: headerLine.trimEnd
        )
        for part in Self.splitStatementsOnLine(scalars: scalars, start: headerEnd, end: headerCodeEnd) {
            try parseStatement(start: part.start, end: part.end)
        }
    }

    private mutating func parseBodyLines() throws {
        let scalars = prep.index.scalars
        var lineIndex = prep.headerLine + 1
        while lineIndex < prep.lines.count {
            let line = prep.lines[lineIndex]
            if line.trimStart >= line.trimEnd {
                lineIndex += 1
                continue
            }
            if line.isComment {
                if line.isObserveID { try handleObserveIDComment(line) }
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
                try rejectPendingObserveID("accDescr")
                lineIndex = try parseAccDescr(lineIndex: lineIndex, start: start, codeEnd: end)
                continue
            }
            for part in Self.splitStatementsOnLine(scalars: scalars, start: start, end: end) {
                try parseStatement(start: part.start, end: part.end)
            }
            lineIndex += 1
        }
    }

    private func validateClosedState() throws {
        if let dangling = pendingObserve {
            throw DashboardMermaidDiagnostic(
                kind: .danglingObserveID,
                message: "dangling %% observe-id: annotation at end of diagram",
                span: dangling.span,
                token: dangling.raw
            )
        }
        if let openFrame = blockStack.last {
            throw DashboardMermaidDiagnostic(
                kind: .unclosedBlock,
                message: "unclosed block in sequence diagram",
                span: openFrame.openSpan
            )
        }
    }

    private func buildModel() -> DashboardMermaidSequenceModel {
        DashboardMermaidSequenceModel(
            participants: participants.map {
                DashboardMermaidSequenceParticipant(
                    id: $0.id,
                    label: $0.label,
                    kind: $0.kind,
                    boxIndex: $0.boxIndex,
                    created: $0.created,
                    destroyed: $0.destroyed,
                    span: $0.span
                )
            },
            boxes: boxes.map {
                DashboardMermaidSequenceBox(
                    label: $0.label,
                    color: $0.color,
                    participantIDs: $0.participantIDs,
                    span: $0.span
                )
            },
            statements: statements,
            title: title,
            accTitle: accTitle,
            accDescr: accDescr
        )
    }

    mutating func handleObserveIDComment(_ line: MermaidSourceLine) throws {
        let raw = prep.index.slice(line.trimStart, line.trimEnd)
        if let existing = pendingObserve {
            throw DashboardMermaidDiagnostic(
                kind: .misplacedObserveID,
                message: "consecutive %% observe-id: annotations without an intervening message",
                span: existing.span,
                token: existing.raw
            )
        }
        guard MermaidPreprocessor.isValidObserveID(line.observeValue) else {
            throw DashboardMermaidDiagnostic(
                kind: .invalidObserveID,
                message: "invalid %% observe-id: value \"\(line.observeValue)\"",
                span: line.observeSpan,
                token: raw
            )
        }
        try MermaidSecurity.validateIdentifier(
            line.observeValue,
            span: line.observeSpan,
            limits: limits,
            index: prep.index
        )
        pendingObserve = PendingObserve(id: line.observeValue, span: line.observeSpan, raw: raw)
    }

    mutating func rejectPendingObserveID(_ statementName: String) throws {
        guard let pending = pendingObserve else { return }
        pendingObserve = nil
        throw DashboardMermaidDiagnostic(
            kind: .misplacedObserveID,
            message: "%% observe-id: must immediately precede a message, not \(statementName)",
            span: pending.span,
            token: pending.raw
        )
    }

    mutating func appendStatement(_ statement: DashboardMermaidSequenceStatement) {
        for index in stride(from: blockStack.count - 1, through: 0, by: -1) {
            switch blockStack[index] {
            case .rect(let span, let color, var inner):
                inner.append(statement)
                blockStack[index] = .rect(openSpan: span, color: color, statements: inner)
                return
            case .fragment(let span, let kind, let label, var sections):
                sections[sections.count - 1].statements.append(statement)
                blockStack[index] = .fragment(openSpan: span, kind: kind, label: label, sections: sections)
                return
            case .box:
                continue
            }
        }
        statements.append(statement)
    }

    func activeBoxIndex() -> Int? {
        for frame in blockStack.reversed() {
            if case .box(_, let boxIndex) = frame { return boxIndex }
        }
        return nil
    }
}
