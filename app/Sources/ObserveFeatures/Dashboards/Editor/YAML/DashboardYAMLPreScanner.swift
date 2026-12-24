// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Bounded O(n) pre-parse lexical safety scanner that runs before libyaml/Yams builds a node tree.
///
/// Rejects oversized payloads, empty inputs, `%TAG` directives, anchors (`&`), aliases (`*`),
/// explicit tags (`!`), and excessive nesting depth before alias expansion or deep parser recursion
/// can allocate unbounded memory or overflow the stack.
internal enum DashboardYAMLPreScanner: Sendable {
    internal static func validate(
        _ yamlText: String,
        limits: DashboardYAMLLimits
    ) throws {
        let byteCount = yamlText.utf8.count
        guard byteCount <= limits.maxBytes else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .payloadTooLarge,
                    location: DashboardYAMLLocation(line: 1, column: 1),
                    message:
                        "YAML payload (\(byteCount) bytes) exceeds maximum allowed size of \(limits.maxBytes) bytes."
                )
            )
        }

        let scalars = Array(yamlText.unicodeScalars)
        guard scalars.contains(where: { !isHorizontalWhitespace($0) && !isLineBreak($0) }) else {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .emptyDocument,
                    location: DashboardYAMLLocation(line: 1, column: 1),
                    message: "Dashboard YAML document is empty."
                )
            )
        }

        var scanner = DashboardYAMLScannerState(scalars: scalars, limits: limits)
        try scanner.scanAll()
    }

    internal static func isHorizontalWhitespace(_ scalar: UnicodeScalar) -> Bool {
        scalar == " " || scalar == "\t"
    }

    internal static func isLineBreak(_ scalar: UnicodeScalar) -> Bool {
        scalar == "\n" || scalar == "\r"
    }
}

internal struct DashboardYAMLScannerState {
    let scalars: [UnicodeScalar]
    let limits: DashboardYAMLLimits

    var index: Int = 0
    var line: Int = 1
    var column: Int = 1

    var flowDepth: Int = 0
    var atNodeStart: Bool = true
    var seenDocumentContent: Bool = false
    var indentStack: [Int] = []
    var activeScalarOwnerIndent: Int?
    var lastClosedQuotedInFlow: Bool = false

    mutating func scanAll() throws {
        while index < scalars.count {
            try scanLine()
        }
    }

    private mutating func scanLine() throws {
        let leadingSpaces = consumeLeadingSpaces()
        guard index < scalars.count else {
            return
        }

        if isLineBreak(scalars[index]) {
            advanceLineBreak()
            if flowDepth == 0 {
                activeScalarOwnerIndent = nil
                atNodeStart = true
            }
            return
        }

        if scalars[index] == "#" {
            skipToLineEnd()
            return
        }

        if flowDepth == 0 && leadingSpaces == 0 {
            handleDocumentMarkerIfPresent()
        }

        updateBlockLineStartState(leadingSpaces: leadingSpaces)
        try scanLineTokens(lineIndent: leadingSpaces)
    }

    private mutating func handleDocumentMarkerIfPresent() {
        let isStart = matchesDocumentMarker(at: index, marker: "-")
        let isEnd = !isStart && matchesDocumentMarker(at: index, marker: ".")
        guard isStart || isEnd else {
            return
        }
        advance(by: 3)
        activeScalarOwnerIndent = nil
        indentStack.removeAll(keepingCapacity: true)
        atNodeStart = isStart
    }

    private mutating func updateBlockLineStartState(leadingSpaces: Int) {
        guard flowDepth == 0 else {
            return
        }
        if let ownerIndent = activeScalarOwnerIndent, leadingSpaces > ownerIndent {
            atNodeStart = false
        } else {
            activeScalarOwnerIndent = nil
            atNodeStart = true
        }
        while let topIndent = indentStack.last, leadingSpaces < topIndent {
            indentStack.removeLast()
        }
        if indentStack.last != leadingSpaces {
            indentStack.append(leadingSpaces)
        }
    }

    private mutating func scanLineTokens(lineIndent: Int) throws {
        if flowDepth == 0 && lineIndent == 0 && !seenDocumentContent && scalars[index] == "%" {
            try handleDirectiveLine()
            return
        }

        var inlineNesting = 0
        while index < scalars.count && !isLineBreak(scalars[index]) {
            let outcome = try processLineToken(lineIndent: lineIndent, inlineNesting: &inlineNesting)
            if outcome == .finishedLine {
                return
            }
        }

        if index < scalars.count && isLineBreak(scalars[index]) {
            advanceLineBreak()
        }
    }

    private enum TokenStepOutcome {
        case continueLine
        case finishedLine
    }

    private mutating func processLineToken(
        lineIndent: Int,
        inlineNesting: inout Int
    ) throws -> TokenStepOutcome {
        let scalar = scalars[index]

        if scalar == " " || scalar == "\t" {
            advanceOne()
            return .continueLine
        }
        if scalar == "#" && isCommentBoundary(at: index) {
            skipToLineEnd()
            return .finishedLine
        }

        seenDocumentContent = true

        if try handleQuotedOrFlowToken(scalar) {
            return .continueLine
        }
        if atNodeStart {
            if try handleNodeStartToken(scalar, inlineNesting: &inlineNesting) {
                return .continueLine
            }
            let blockHeader = parseBlockScalarHeader(at: index)
            if blockHeader.valid {
                skipBlockScalar(parentIndent: lineIndent, explicitIndent: blockHeader.explicitIndent)
                return .finishedLine
            }
        }
        if isMappingValueIndicator(at: index) {
            advanceOne()
            atNodeStart = true
            lastClosedQuotedInFlow = false
            activeScalarOwnerIndent = nil
            return .continueLine
        }

        atNodeStart = false
        lastClosedQuotedInFlow = false
        if flowDepth == 0 && activeScalarOwnerIndent == nil {
            activeScalarOwnerIndent = lineIndent
        }
        advanceOne()
        return .continueLine
    }
}
