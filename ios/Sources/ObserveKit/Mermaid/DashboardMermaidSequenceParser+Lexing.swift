// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension MermaidSequenceParser {
    private static let arrowSpecs: [(literal: String, kind: DashboardMermaidSequenceArrowKind)] = [
        ("<<-->>", .bidirectionalDotted),
        ("<<->>", .bidirectionalSolid),
        ("-->>", .dotted),
        ("--|\\", .solidTopDotted),
        ("--|/", .solidBottomDotted),
        ("--\\\\", .stickTopDotted),
        ("--//", .stickBottomDotted),
        ("/|--", .solidTopReverseDotted),
        ("\\|--", .solidBottomReverseDotted),
        ("//--", .stickTopReverseDotted),
        ("\\\\--", .stickBottomReverseDotted),
        ("-->", .dottedOpen),
        ("--x", .dottedCross),
        ("--)", .dottedPoint),
        ("->>", .solid),
        ("-|\\", .solidTop),
        ("-|/", .solidBottom),
        ("-\\\\", .stickTop),
        ("-//", .stickBottom),
        ("/|-", .solidTopReverse),
        ("\\|-", .solidBottomReverse),
        ("//-", .stickTopReverse),
        ("\\\\-", .stickBottomReverse),
        ("->", .solidOpen),
        ("-x", .solidCross),
        ("-)", .solidPoint),
    ]

    static func findArrow(scalars: [Unicode.Scalar], start: Int, end: Int) -> SequenceArrowMatch? {
        let colonLimit = (start..<end).first(where: { scalars[$0] == ":" }) ?? end
        for cursor in start..<colonLimit {
            let ch = scalars[cursor]
            if ch != "-", ch != "<", ch != "/", ch != "\\" { continue }
            if cursor == start { continue }
            for spec in arrowSpecs
            where matchArrowLiteral(scalars: scalars, offset: cursor, limit: colonLimit, literal: spec.literal) {
                return SequenceArrowMatch(
                    start: cursor,
                    end: cursor + spec.literal.unicodeScalars.count,
                    kind: spec.kind
                )
            }
        }
        return nil
    }

    private static func matchArrowLiteral(
        scalars: [Unicode.Scalar],
        offset: Int,
        limit: Int,
        literal: String
    ) -> Bool {
        let litScalars = Array(literal.unicodeScalars)
        guard offset + litScalars.count <= limit else { return false }
        for idx in 0..<litScalars.count {
            let expected = litScalars[idx]
            let actual = scalars[offset + idx]
            if expected == "x" {
                if actual != "x" && actual != "X" { return false }
            } else if actual != expected {
                return false
            }
        }
        return true
    }

    static func splitStatementsOnLine(
        scalars: [Unicode.Scalar],
        start: Int,
        end: Int
    ) -> [(start: Int, end: Int)] {
        var slices: [(Int, Int)] = []
        var segStart = start
        var inDouble = false
        var braceDepth = 0
        var cursor = start
        while cursor < end {
            let ch = scalars[cursor]
            if inDouble {
                if ch == "\\", cursor + 1 < end {
                    cursor += 2
                    continue
                }
                if ch == "\"" { inDouble = false }
            } else if ch == "\"" {
                inDouble = true
            } else if ch == "{" {
                braceDepth += 1
            } else if ch == "}", braceDepth > 0 {
                braceDepth -= 1
            } else if ch == ";", braceDepth == 0 {
                let (segTrimStart, segTrimEnd) = trimScalarBounds(scalars, start: segStart, end: cursor)
                if segTrimStart < segTrimEnd { slices.append((segTrimStart, segTrimEnd)) }
                segStart = cursor + 1
            }
            cursor += 1
        }
        let (tailStart, tailEnd) = trimScalarBounds(scalars, start: segStart, end: end)
        if tailStart < tailEnd { slices.append((tailStart, tailEnd)) }
        return slices
    }

    static func findAliasKeyword(scalars: [Unicode.Scalar], start: Int, end: Int) -> Int? {
        var braceDepth = 0
        var scan = start
        while scan + 4 <= end {
            let isAsWord =
                braceDepth == 0 && isSpaceOrTab(scalars[scan])
                && (scalars[scan + 1] == "a" || scalars[scan + 1] == "A")
                && (scalars[scan + 2] == "s" || scalars[scan + 2] == "S")
                && isSpaceOrTab(scalars[scan + 3])
            if scalars[scan] == "{" {
                braceDepth += 1
            } else if scalars[scan] == "}", braceDepth > 0 {
                braceDepth -= 1
            } else if isAsWord {
                return scan
            }
            scan += 1
        }
        return nil
    }

    static func isMenuKeyword(_ wordLower: String) -> Bool {
        wordLower == "link" || wordLower == "links" || wordLower == "properties" || wordLower == "details"
    }

    static func isNonMessagePrefix(_ wordLower: String, followedBySpace: Bool) -> Bool {
        guard followedBySpace else { return false }
        switch wordLower {
        case "participant", "actor", "boundary", "control", "entity", "database", "collections", "queue",
            "create", "destroy", "box", "rect", "note", "loop", "alt", "else", "opt", "par", "par_over",
            "and", "critical", "option", "break", "activate", "deactivate", "autonumber",
            "link", "links", "properties", "details":
            return true
        default:
            return false
        }
    }

    static func splitBoxColorAndLabel(_ raw: String) -> (String, String) {
        let trimmed = raw.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return ("", "") }
        let lower = trimmed.lowercased()
        for prefix in ["rgb(", "rgba(", "hsl(", "hsla("] where lower.hasPrefix(prefix) {
            if let closeIdx = trimmed.firstIndex(of: ")") {
                let after = trimmed.index(after: closeIdx)
                return (
                    String(trimmed[..<after]).trimmingCharacters(in: .whitespaces),
                    String(trimmed[after...]).trimmingCharacters(in: .whitespaces)
                )
            }
        }
        let fields = trimmed.split(whereSeparator: { $0 == " " || $0 == "\t" })
        guard let firstSub = fields.first else { return ("", "") }
        let first = String(firstSub)
        let firstLower = first.lowercased()
        if first.hasPrefix("#") || firstLower == "transparent" || commonCSSColors.contains(firstLower) {
            let rest = String(trimmed.dropFirst(first.count)).trimmingCharacters(in: .whitespaces)
            return (first, rest)
        }
        return ("", trimmed)
    }

    private static let commonCSSColors: Set<String> = [
        "aqua", "black", "blue", "coral", "crimson", "cyan", "gold", "gray", "green", "grey",
        "indigo", "ivory", "khaki", "lavender", "lightblue", "lightgray", "lightgreen", "lightgrey",
        "lightpink", "lightyellow", "lime", "magenta", "maroon", "navy", "olive", "orange", "orchid",
        "pink", "plum", "purple", "red", "salmon", "silver", "skyblue", "tan", "teal", "tomato",
        "turquoise", "violet", "wheat", "white", "yellow",
    ]
}
