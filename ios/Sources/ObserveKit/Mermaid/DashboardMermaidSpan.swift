// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Source span expressed as 0-based Unicode scalar (Go rune) offsets and 1-based line/column coordinates.
public struct DashboardMermaidSpan: Sendable, Equatable, Hashable, Codable {
    /// Sentinel matching Go `mermaid.NoPosition` for document-wide diagnostics without a single token span.
    public static let noPosition = -1

    /// Sentinel span for document-wide diagnostics.
    public static let noSpan = DashboardMermaidSpan(
        startOffset: noPosition,
        endOffset: noPosition,
        startLine: 0,
        startColumn: 0,
        endLine: 0,
        endColumn: 0
    )

    public let startOffset: Int
    public let endOffset: Int
    public let startLine: Int
    public let startColumn: Int
    public let endLine: Int
    public let endColumn: Int

    enum CodingKeys: String, CodingKey {
        case startOffset = "start_offset"
        case endOffset = "end_offset"
        case startLine = "start_line"
        case startColumn = "start_column"
        case endLine = "end_line"
        case endColumn = "end_column"
    }

    public init(
        startOffset: Int,
        endOffset: Int,
        startLine: Int,
        startColumn: Int,
        endLine: Int,
        endColumn: Int
    ) {
        self.startOffset = startOffset
        self.endOffset = endOffset
        self.startLine = startLine
        self.startColumn = startColumn
        self.endLine = endLine
        self.endColumn = endColumn
    }

    /// Safely resolves this Unicode-scalar span into a `Character`-aligned `Range<String.Index>`
    /// without trapping on composed grapheme clusters or ZWJ emoji sequences.
    public func stringRange(in text: String) -> Range<String.Index>? {
        guard startOffset >= 0, endOffset >= startOffset else {
            return nil
        }
        let scalars = text.unicodeScalars
        var currentIndex = scalars.startIndex
        var remainingStart = startOffset
        while remainingStart > 0, currentIndex < scalars.endIndex {
            currentIndex = scalars.index(after: currentIndex)
            remainingStart -= 1
        }
        let rawStart = currentIndex

        var rawEnd = rawStart
        var remainingLength = endOffset - startOffset
        while remainingLength > 0, rawEnd < scalars.endIndex {
            rawEnd = scalars.index(after: rawEnd)
            remainingLength -= 1
        }

        if rawStart == rawEnd {
            let aligned = Self.alignDownToCharacterBoundary(rawStart, in: text)
            return aligned..<aligned
        }

        let alignedStart = Self.alignDownToCharacterBoundary(rawStart, in: text)
        let alignedEnd = Self.alignUpToCharacterBoundary(rawEnd, in: text)
        return alignedStart..<alignedEnd
    }

    private static func alignDownToCharacterBoundary(
        _ index: String.UnicodeScalarView.Index,
        in text: String
    ) -> String.Index {
        if index == text.endIndex {
            return text.endIndex
        }
        let scalars = text.unicodeScalars
        var cursor = index
        while cursor > scalars.startIndex, String.Index(cursor, within: text) == nil {
            cursor = scalars.index(before: cursor)
        }
        return String.Index(cursor, within: text) ?? text.startIndex
    }

    private static func alignUpToCharacterBoundary(
        _ index: String.UnicodeScalarView.Index,
        in text: String
    ) -> String.Index {
        if index == text.endIndex {
            return text.endIndex
        }
        let scalars = text.unicodeScalars
        var cursor = index
        while cursor < scalars.endIndex, String.Index(cursor, within: text) == nil {
            cursor = scalars.index(after: cursor)
        }
        return String.Index(cursor, within: text) ?? text.endIndex
    }
}

internal struct MermaidLinePosition: Sendable {
    let line: Int
    let column: Int
}

internal struct MermaidSourceIndex: Sendable {
    let scalars: [Unicode.Scalar]
    let positions: [MermaidLinePosition]

    init(scalars: [Unicode.Scalar]) {
        self.scalars = scalars
        var built: [MermaidLinePosition] = []
        built.reserveCapacity(scalars.count + 1)
        var line = 1
        var column = 1
        for offset in 0..<scalars.count {
            built.append(MermaidLinePosition(line: line, column: column))
            let current = scalars[offset]
            if current == "\r" {
                if offset + 1 < scalars.count, scalars[offset + 1] == "\n" {
                    column += 1
                } else {
                    line += 1
                    column = 1
                }
            } else if current == "\n" {
                line += 1
                column = 1
            } else {
                column += 1
            }
        }
        built.append(MermaidLinePosition(line: line, column: column))
        self.positions = built
    }

    func span(startOffset: Int, endOffset: Int) -> DashboardMermaidSpan {
        let count = scalars.count
        let clampedStart = min(max(startOffset, 0), count)
        let clampedEnd = min(max(endOffset, clampedStart), count)
        let startPosition = positions[clampedStart]
        let endPosition = positions[clampedEnd]
        return DashboardMermaidSpan(
            startOffset: clampedStart,
            endOffset: clampedEnd,
            startLine: startPosition.line,
            startColumn: startPosition.column,
            endLine: endPosition.line,
            endColumn: endPosition.column
        )
    }

    func slice(_ start: Int, _ end: Int) -> String {
        guard start < end else { return "" }
        var view = String.UnicodeScalarView()
        view.reserveCapacity(end - start)
        for index in start..<end {
            view.append(scalars[index])
        }
        return String(view)
    }
}
