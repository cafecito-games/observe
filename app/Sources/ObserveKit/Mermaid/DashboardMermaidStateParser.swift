// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

internal struct StateParsedEndpoint {
    let id: String
    let isStar: Bool
    let classes: [String]
    let span: DashboardMermaidSpan
}

internal struct MermaidStateParser {
    internal struct MutableStateNode {
        let id: String
        var kind: DashboardMermaidStateKind
        var descriptions: [String]
        var parentID: String
        var direction: String
        var classes: [String]
        var styles: [String]
        let span: DashboardMermaidSpan
    }

    internal struct MutableStateRegion {
        let id: String
        let parentID: String
        var direction: String
        let span: DashboardMermaidSpan
    }

    internal struct CompositeFrame {
        let stateID: String
        let openSpan: DashboardMermaidSpan
        var regionCount: Int
        var regionIndex: Int
        var childIndices: [Int]
    }

    let prep: MermaidPreprocessedSource
    let limits: DashboardMermaidLimits
    var direction = "TB"
    var states: [MutableStateNode] = []
    var regions: [MutableStateRegion] = []
    var transitions: [DashboardMermaidStateTransition] = []
    var notes: [DashboardMermaidStateNote] = []
    var classes: [DashboardMermaidStateClassDef] = []
    var hideEmptyDescription = false
    var accTitle = ""
    var accDescr = ""
    var stateIndexByID: [String: Int] = [:]
    var compositeStack: [CompositeFrame] = []

    static func parse(
        prep: MermaidPreprocessedSource,
        headerEnd: Int,
        limits: DashboardMermaidLimits
    ) throws -> (DashboardMermaidStateModel, DashboardMermaidTargetInventory) {
        try validateHeaderTrailingTokens(prep: prep, headerEnd: headerEnd)
        var parser = MermaidStateParser(prep: prep, limits: limits)
        try parser.parseAllLines()
        if let openFrame = parser.compositeStack.last {
            throw DashboardMermaidDiagnostic(
                kind: .unclosedBlock,
                message: "unclosed composite state \"\(openFrame.stateID)\"",
                span: openFrame.openSpan,
                token: "{"
            )
        }
        return (parser.buildModel(), parser.buildTargets())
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
                message: "unexpected tokens on stateDiagram header line",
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
            if let nextLine = try tryParseNote(lineIndex: lineIndex, start: start, end: end) {
                lineIndex = nextLine
                continue
            }
            try parseStatementLine(start: start, end: end)
            lineIndex += 1
        }
    }

    private func buildModel() -> DashboardMermaidStateModel {
        DashboardMermaidStateModel(
            direction: direction,
            states: states.map {
                DashboardMermaidStateNode(
                    id: $0.id,
                    kind: $0.kind,
                    descriptions: $0.descriptions,
                    parentID: $0.parentID,
                    direction: $0.direction,
                    classes: $0.classes,
                    styles: $0.styles,
                    span: $0.span
                )
            },
            regions: regions.map {
                DashboardMermaidStateRegion(id: $0.id, parentID: $0.parentID, direction: $0.direction, span: $0.span)
            },
            transitions: transitions,
            notes: notes,
            classes: classes,
            hideEmptyDescription: hideEmptyDescription,
            accTitle: accTitle,
            accDescr: accDescr
        )
    }

    private func buildTargets() -> DashboardMermaidTargetInventory {
        var builder = MermaidTargetBuilder()
        for state in states where state.kind == .plain || state.kind == .composite {
            try? builder.addUnique(id: state.id, kind: .state, span: state.span)
        }
        for transition in transitions {
            try? builder.addSelectable(id: transition.selector, kind: .transition, span: transition.span)
        }
        return builder.build()
    }

    func currentScope() -> String {
        guard let top = compositeStack.last else { return "root" }
        return top.regionIndex >= 0 ? regions[top.regionIndex].id : top.stateID
    }

    func currentParentID() -> String {
        guard let top = compositeStack.last else { return "" }
        return top.regionIndex >= 0 ? regions[top.regionIndex].id : top.stateID
    }

    @discardableResult
    mutating func ensureState(
        id: String,
        kind: DashboardMermaidStateKind,
        span: DashboardMermaidSpan,
        classes: [String]
    ) throws -> Int {
        if let existingIdx = stateIndexByID[id] {
            if kind != .plain, states[existingIdx].kind == .plain { states[existingIdx].kind = kind }
            for cls in classes where !states[existingIdx].classes.contains(cls) {
                states[existingIdx].classes.append(cls)
            }
            return existingIdx
        }
        if states.count + 1 > limits.maxNodes {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyNodes,
                message: "state diagram exceeds maximum state count",
                span: span,
                token: id
            )
        }
        states.append(
            MutableStateNode(
                id: id,
                kind: kind,
                descriptions: [],
                parentID: currentParentID(),
                direction: "",
                classes: classes,
                styles: [],
                span: span
            )
        )
        let stateIdx = states.count - 1
        stateIndexByID[id] = stateIdx
        if !compositeStack.isEmpty, compositeStack[compositeStack.count - 1].regionCount == 0 {
            compositeStack[compositeStack.count - 1].childIndices.append(stateIdx)
        }
        return stateIdx
    }
}
