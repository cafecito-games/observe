// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

// NoPosition marks a document-wide diagnostic that does not point at a single source token.
const NoPosition = -1

// Span locates a source slice in 0-based Unicode rune offsets and 1-based line/column coordinates.
// StartOffset == NoPosition indicates a document-wide diagnostic without a single token span.
type Span struct {
	StartOffset int `json:"start_offset"`
	EndOffset   int `json:"end_offset"`
	StartLine   int `json:"start_line"`
	StartColumn int `json:"start_column"`
	EndLine     int `json:"end_line"`
	EndColumn   int `json:"end_column"`
}

// NoSpan is the sentinel Span used for document-wide diagnostics.
var NoSpan = Span{
	StartOffset: NoPosition,
	EndOffset:   NoPosition,
}

// linePosition records the 1-based line and column of a rune offset.
type linePosition struct {
	line   int
	column int
}

// sourceIndex maps 0-based rune offsets in the original source to 1-based line/column coordinates.
type sourceIndex struct {
	runes     []rune
	positions []linePosition // length len(runes)+1 so EndOffset == len(runes) resolves cleanly.
}

func buildSourceIndex(runes []rune) sourceIndex {
	positions := make([]linePosition, len(runes)+1)
	line := 1
	column := 1
	for index := range len(runes) {
		positions[index] = linePosition{line: line, column: column}
		current := runes[index]
		switch current {
		case '\r':
			if index+1 < len(runes) && runes[index+1] == '\n' {
				// \r\n is a single line break; keep \n on the same line coordinate and advance after \n.
				column++
			} else {
				line++
				column = 1
			}
		case '\n':
			line++
			column = 1
		default:
			column++
		}
	}
	positions[len(runes)] = linePosition{line: line, column: column}
	return sourceIndex{
		runes:     runes,
		positions: positions,
	}
}

func (index sourceIndex) span(startOffset, endOffset int) Span {
	runeCount := len(index.runes)
	if startOffset < 0 {
		startOffset = 0
	}
	if startOffset > runeCount {
		startOffset = runeCount
	}
	if endOffset < startOffset {
		endOffset = startOffset
	}
	if endOffset > runeCount {
		endOffset = runeCount
	}
	startPosition := index.positions[startOffset]
	endPosition := index.positions[endOffset]
	return Span{
		StartOffset: startOffset,
		EndOffset:   endOffset,
		StartLine:   startPosition.line,
		StartColumn: startPosition.column,
		EndLine:     endPosition.line,
		EndColumn:   endPosition.column,
	}
}
