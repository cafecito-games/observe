// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardYAMLScannerState {
    internal mutating func handleDirectiveLine() throws {
        let startLocation = currentLocation()
        var directiveName = ""
        var cursor = index + 1
        while cursor < scalars.count && !isHorizontalOrBreak(scalars[cursor]) {
            directiveName.unicodeScalars.append(scalars[cursor])
            cursor += 1
        }
        if directiveName == "TAG" {
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .customTagNotAllowed,
                    location: startLocation,
                    message: "YAML %TAG directives and custom tags are not allowed."
                )
            )
        }
        skipToLineEnd()
    }

    internal mutating func handleQuotedOrFlowToken(_ scalar: UnicodeScalar) throws -> Bool {
        switch scalar {
        case "\"":
            skipDoubleQuotedString()
            atNodeStart = false
            activeScalarOwnerIndent = nil
            lastClosedQuotedInFlow = flowDepth > 0
            return true
        case "'":
            skipSingleQuotedString()
            atNodeStart = false
            activeScalarOwnerIndent = nil
            lastClosedQuotedInFlow = flowDepth > 0
            return true
        case "[", "{":
            flowDepth += 1
            if flowDepth + indentStack.count > limits.maxDepth {
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(
                        kind: .maxDepthExceeded,
                        location: currentLocation(),
                        message: "YAML nesting depth exceeds maximum allowed depth of \(limits.maxDepth)."
                    )
                )
            }
            advanceOne()
            atNodeStart = true
            lastClosedQuotedInFlow = false
            activeScalarOwnerIndent = nil
            return true
        case "]", "}":
            flowDepth = max(0, flowDepth - 1)
            advanceOne()
            atNodeStart = false
            lastClosedQuotedInFlow = flowDepth > 0
            return true
        case "," where flowDepth > 0:
            advanceOne()
            atNodeStart = true
            lastClosedQuotedInFlow = false
            return true
        default:
            return false
        }
    }

    internal mutating func handleNodeStartToken(
        _ scalar: UnicodeScalar,
        inlineNesting: inout Int
    ) throws -> Bool {
        switch scalar {
        case "&":
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .anchorOrAliasNotAllowed,
                    location: currentLocation(),
                    message: "YAML anchors (&) are not allowed."
                )
            )
        case "*":
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .anchorOrAliasNotAllowed,
                    location: currentLocation(),
                    message: "YAML aliases (*) are not allowed."
                )
            )
        case "!":
            throw DashboardYAMLParseError(
                DashboardYAMLDiagnostic(
                    kind: .customTagNotAllowed,
                    location: currentLocation(),
                    message: "Explicit YAML tags (!) are not allowed."
                )
            )
        case "-", "?":
            guard flowDepth == 0 && isNextWhitespaceOrEOF(after: index) else {
                return false
            }
            inlineNesting += 1
            if indentStack.count + inlineNesting > limits.maxDepth {
                throw DashboardYAMLParseError(
                    DashboardYAMLDiagnostic(
                        kind: .maxDepthExceeded,
                        location: currentLocation(),
                        message: "YAML nesting depth exceeds maximum allowed depth of \(limits.maxDepth)."
                    )
                )
            }
            advanceOne()
            atNodeStart = true
            activeScalarOwnerIndent = nil
            return true
        default:
            return false
        }
    }

    internal func isBlockScalarHeader(at position: Int) -> Bool {
        guard flowDepth == 0 else {
            return false
        }
        let first = scalars[position]
        guard first == "|" || first == ">" else {
            return false
        }
        var cursor = position + 1
        var seenChomp = false
        var seenIndent = false
        while cursor < scalars.count {
            let current = scalars[cursor]
            if (current == "-" || current == "+") && !seenChomp {
                seenChomp = true
                cursor += 1
            } else if current >= "1" && current <= "9" && !seenIndent {
                seenIndent = true
                cursor += 1
            } else {
                break
            }
        }
        while cursor < scalars.count && (scalars[cursor] == " " || scalars[cursor] == "\t") {
            cursor += 1
        }
        if cursor >= scalars.count || isLineBreak(scalars[cursor]) {
            return true
        }
        return scalars[cursor] == "#" && cursor > position + 1
    }

    internal mutating func skipBlockScalar(parentIndent: Int) {
        var explicitIndent: Int?
        advanceOne()
        while index < scalars.count && !isLineBreak(scalars[index]) {
            let current = scalars[index]
            if current >= "1" && current <= "9" && explicitIndent == nil {
                explicitIndent = Int(current.value - UnicodeScalar("0").value)
            }
            advanceOne()
        }
        if index < scalars.count && isLineBreak(scalars[index]) {
            advanceLineBreak()
        }

        var contentIndent: Int? = explicitIndent.map { parentIndent + $0 }
        activeScalarOwnerIndent = nil
        atNodeStart = true

        while index < scalars.count {
            let lineStart = index
            let startLine = line
            let startColumn = column
            let spaces = countLeadingSpaces(from: lineStart)
            let afterSpaces = lineStart + spaces

            if afterSpaces >= scalars.count || isLineBreak(scalars[afterSpaces]) {
                advance(by: spaces)
                if index < scalars.count && isLineBreak(scalars[index]) {
                    advanceLineBreak()
                }
                continue
            }

            if contentIndent == nil {
                guard spaces > parentIndent else {
                    index = lineStart
                    line = startLine
                    column = startColumn
                    return
                }
                contentIndent = spaces
            }

            if let resolvedIndent = contentIndent, spaces < resolvedIndent {
                index = lineStart
                line = startLine
                column = startColumn
                return
            }

            skipToLineEnd()
        }
    }

    internal mutating func skipDoubleQuotedString() {
        advanceOne()
        while index < scalars.count {
            let scalar = scalars[index]
            if scalar == "\\" {
                advanceOne()
                if index < scalars.count {
                    if isLineBreak(scalars[index]) {
                        advanceLineBreak()
                    } else {
                        advanceOne()
                    }
                }
            } else if scalar == "\"" {
                advanceOne()
                return
            } else if isLineBreak(scalar) {
                advanceLineBreak()
            } else {
                advanceOne()
            }
        }
    }

    internal mutating func skipSingleQuotedString() {
        advanceOne()
        while index < scalars.count {
            let scalar = scalars[index]
            if scalar == "'" {
                if index + 1 < scalars.count && scalars[index + 1] == "'" {
                    advance(by: 2)
                } else {
                    advanceOne()
                    return
                }
            } else if isLineBreak(scalar) {
                advanceLineBreak()
            } else {
                advanceOne()
            }
        }
    }

    internal func isMappingValueIndicator(at position: Int) -> Bool {
        guard scalars[position] == ":" else {
            return false
        }
        if flowDepth > 0 && lastClosedQuotedInFlow {
            return true
        }
        guard position + 1 < scalars.count else {
            return true
        }
        let next = scalars[position + 1]
        if isHorizontalOrBreak(next) {
            return true
        }
        return flowDepth > 0 && (next == "," || next == "]" || next == "}")
    }

    internal func isCommentBoundary(at position: Int) -> Bool {
        position == 0 || isHorizontalOrBreak(scalars[position - 1])
    }

    internal func isNextWhitespaceOrEOF(after position: Int) -> Bool {
        position + 1 >= scalars.count || isHorizontalOrBreak(scalars[position + 1])
    }

    internal func matchesDocumentMarker(at position: Int, marker: UnicodeScalar) -> Bool {
        guard position + 2 < scalars.count,
            scalars[position] == marker,
            scalars[position + 1] == marker,
            scalars[position + 2] == marker
        else {
            return false
        }
        return position + 3 >= scalars.count || isHorizontalOrBreak(scalars[position + 3])
    }

    internal func countLeadingSpaces(from start: Int) -> Int {
        var cursor = start
        while cursor < scalars.count && scalars[cursor] == " " {
            cursor += 1
        }
        return cursor - start
    }

    internal mutating func consumeLeadingSpaces() -> Int {
        var count = 0
        while index < scalars.count && scalars[index] == " " {
            advanceOne()
            count += 1
        }
        return count
    }

    internal mutating func skipToLineEnd() {
        while index < scalars.count && !isLineBreak(scalars[index]) {
            advanceOne()
        }
        if index < scalars.count && isLineBreak(scalars[index]) {
            advanceLineBreak()
        }
    }

    internal mutating func advanceOne() {
        index += 1
        column += 1
    }

    internal mutating func advance(by count: Int) {
        index += count
        column += count
    }

    internal mutating func advanceLineBreak() {
        if scalars[index] == "\r" && index + 1 < scalars.count && scalars[index + 1] == "\n" {
            index += 2
        } else {
            index += 1
        }
        line += 1
        column = 1
    }

    internal func currentLocation() -> DashboardYAMLLocation {
        DashboardYAMLLocation(line: line, column: column)
    }

    internal func isLineBreak(_ scalar: UnicodeScalar) -> Bool {
        scalar == "\n" || scalar == "\r"
    }

    internal func isHorizontalOrBreak(_ scalar: UnicodeScalar) -> Bool {
        scalar == " " || scalar == "\t" || scalar == "\n" || scalar == "\r"
    }
}
