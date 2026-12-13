// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidStateParser {
    mutating func parseStateDescription(start: Int, colonPos: Int, end: Int) throws {
        let scalars = prep.index.scalars
        let endpoint = try Self.parseEndpoint(
            scalars: scalars,
            start: start,
            end: colonPos,
            index: prep.index,
            limits: limits
        )
        guard !endpoint.isStar else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "cannot attach description to '[*]'",
                span: endpoint.span,
                token: "[*]"
            )
        }
        let (descStart, descEnd) = trimScalarBounds(scalars, start: colonPos + 1, end: end)
        let normalized = try MermaidSecurity.validateAndNormalizeText(
            sliceScalars(scalars, descStart, descEnd),
            baseOffset: descStart,
            index: prep.index,
            limits: limits
        )
        let stateIdx = try ensureState(id: endpoint.id, kind: .plain, span: endpoint.span, classes: endpoint.classes)
        if !normalized.isEmpty { states[stateIdx].descriptions.append(normalized) }
    }

    mutating func parseTransition(start: Int, end: Int, arrowPos: Int) throws {
        let scalars = prep.index.scalars
        let fromEndpoint = try Self.parseEndpoint(
            scalars: scalars,
            start: start,
            end: arrowPos,
            index: prep.index,
            limits: limits
        )
        let afterArrow = arrowPos + 3
        let colonPos = Self.findSingleColon(scalars: scalars, start: afterArrow, end: end)
        let toEndpoint = try Self.parseEndpoint(
            scalars: scalars,
            start: afterArrow,
            end: colonPos ?? end,
            index: prep.index,
            limits: limits
        )

        var label = ""
        if let colonPos {
            let (labelStart, labelEnd) = trimScalarBounds(scalars, start: colonPos + 1, end: end)
            label = try MermaidSecurity.validateAndNormalizeText(
                sliceScalars(scalars, labelStart, labelEnd),
                baseOffset: labelStart,
                index: prep.index,
                limits: limits
            ).trimmingCharacters(in: .whitespacesAndNewlines)
        }

        let (resolvedFrom, fromDisplay) = try registerTransitionEndpoint(fromEndpoint, isStart: true)
        let (resolvedTo, toDisplay) = try registerTransitionEndpoint(toEndpoint, isStart: false)

        let stmtSpan = prep.index.span(startOffset: start, endOffset: end)
        if transitions.count + 1 > limits.maxEdges {
            throw DashboardMermaidDiagnostic(
                kind: .tooManyEdges,
                message: "state diagram exceeds maximum transition count",
                span: stmtSpan
            )
        }
        let selector = label.isEmpty ? "\(fromDisplay)->\(toDisplay)" : "\(fromDisplay)->\(toDisplay):\(label)"
        transitions.append(
            DashboardMermaidStateTransition(
                selector: selector,
                from: resolvedFrom,
                to: resolvedTo,
                fromDisplay: fromDisplay,
                toDisplay: toDisplay,
                label: label,
                span: stmtSpan
            )
        )
    }

    private mutating func registerTransitionEndpoint(
        _ endpoint: StateParsedEndpoint,
        isStart: Bool
    ) throws -> (resolvedID: String, display: String) {
        let scope = currentScope()
        let suffix = isStart ? "_start" : "_end"
        let resolved = endpoint.isStar ? "\(scope)\(suffix)" : endpoint.id
        let display = endpoint.isStar ? "[*]" : endpoint.id
        let kind: DashboardMermaidStateKind = endpoint.isStar ? (isStart ? .start : .end) : .plain
        try ensureState(
            id: resolved,
            kind: kind,
            span: endpoint.span,
            classes: endpoint.isStar ? [] : endpoint.classes
        )
        return (resolved, display)
    }

    mutating func parseClassDef(start: Int, afterKeyword: Int, end: Int) throws {
        let scalars = prep.index.scalars
        let (argStart, argEnd) = trimScalarBounds(scalars, start: afterKeyword, end: end)
        guard let spaceOffset = indexSpaceOrTab(scalars, start: argStart, end: argEnd) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected class name and CSS styles in classDef",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "classDef"
            )
        }
        let (idStart, idEnd) = trimUnicodeSpaceBounds(scalars, start: argStart, end: spaceOffset)
        guard idStart < idEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected class name and CSS styles in classDef",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "classDef"
            )
        }
        let id = prep.index.slice(idStart, idEnd)
        try MermaidSecurity.validateIdentifier(
            id,
            span: prep.index.span(startOffset: idStart, endOffset: idEnd),
            limits: limits,
            index: prep.index
        )
        let (stylesStart, stylesEnd) = trimUnicodeSpaceBounds(scalars, start: spaceOffset + 1, end: argEnd)
        let stylesPart = prep.index.slice(stylesStart, stylesEnd)
        try MermaidSecurity.validateStylePayload(
            stylesPart,
            baseOffset: stylesStart,
            index: prep.index,
            limits: limits
        )
        classes.append(
            DashboardMermaidStateClassDef(
                id: id,
                styles: splitStyleList(stylesPart),
                span: prep.index.span(startOffset: start, endOffset: end)
            )
        )
    }

    mutating func parseClassApply(start: Int, afterKeyword: Int, end: Int) throws {
        let (argStart, argEnd) = trimScalarBounds(prep.index.scalars, start: afterKeyword, end: end)
        let fields = splitSpaceTabSpans(prep.index.scalars, start: argStart, end: argEnd)
        guard fields.count >= 2 else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected state list and class name in class statement",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "class"
            )
        }
        let classField = fields[1]
        let className = classField.text
        try MermaidSecurity.validateIdentifier(
            className,
            span: prep.index.span(startOffset: classField.start, endOffset: classField.end),
            limits: limits,
            index: prep.index
        )
        for statePart in fields[0].text.split(separator: ",") {
            let trimmed = statePart.trimmingCharacters(in: .whitespaces)
            if let idx = stateIndexByID[trimmed], !states[idx].classes.contains(className) {
                states[idx].classes.append(className)
            }
        }
    }

    mutating func parseStyle(start: Int, afterKeyword: Int, end: Int) throws {
        let scalars = prep.index.scalars
        let (argStart, argEnd) = trimScalarBounds(scalars, start: afterKeyword, end: end)
        guard let spaceOffset = indexSpaceOrTab(scalars, start: argStart, end: argEnd) else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected state ID and CSS styles in style statement",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "style"
            )
        }
        let (idStart, idEnd) = trimUnicodeSpaceBounds(scalars, start: argStart, end: spaceOffset)
        guard idStart < idEnd else {
            throw DashboardMermaidDiagnostic(
                kind: .syntaxError,
                message: "expected state ID and CSS styles in style statement",
                span: prep.index.span(startOffset: start, endOffset: end),
                token: "style"
            )
        }
        let id = prep.index.slice(idStart, idEnd)
        try MermaidSecurity.validateIdentifier(
            id,
            span: prep.index.span(startOffset: idStart, endOffset: idEnd),
            limits: limits,
            index: prep.index
        )
        let (stylesStart, stylesEnd) = trimUnicodeSpaceBounds(scalars, start: spaceOffset + 1, end: argEnd)
        let stylesPart = prep.index.slice(stylesStart, stylesEnd)
        try MermaidSecurity.validateStylePayload(
            stylesPart,
            baseOffset: stylesStart,
            index: prep.index,
            limits: limits
        )
        if let idx = stateIndexByID[id] {
            states[idx].styles.append(contentsOf: splitStyleList(stylesPart))
        }
    }

    static func splitTripleColonSegments(
        scalars: [Unicode.Scalar],
        start: Int,
        end: Int
    ) -> [MermaidScalarToken] {
        var segments: [MermaidScalarToken] = []
        var segmentStart = start
        var cursor = start
        while cursor < end {
            if cursor + 2 < end, scalars[cursor] == ":", scalars[cursor + 1] == ":", scalars[cursor + 2] == ":" {
                segments.append(MermaidScalarToken(text: "", start: segmentStart, end: cursor))
                cursor += 3
                segmentStart = cursor
                continue
            }
            cursor += 1
        }
        segments.append(MermaidScalarToken(text: "", start: segmentStart, end: end))
        return segments
    }

    static func parseEndpointClasses(
        scalars: [Unicode.Scalar],
        segments: [MermaidScalarToken],
        fallbackSpan: DashboardMermaidSpan,
        limits: DashboardMermaidLimits,
        index: MermaidSourceIndex
    ) throws -> [String] {
        var parsedClasses: [String] = []
        for segment in segments {
            let (clsStart, clsEnd) = trimScalarBounds(scalars, start: segment.start, end: segment.end)
            let cls = sliceScalars(scalars, clsStart, clsEnd)
            guard !cls.isEmpty else {
                throw DashboardMermaidDiagnostic(
                    kind: .syntaxError,
                    message: "expected class name after ':::'",
                    span: fallbackSpan,
                    token: ":::"
                )
            }
            let clsSpan = index.span(startOffset: clsStart, endOffset: clsEnd)
            try MermaidSecurity.validateIdentifier(cls, span: clsSpan, limits: limits, index: index)
            parsedClasses.append(cls)
        }
        return parsedClasses
    }
}
