// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "strings"

type archLineCursor struct {
	runes  []rune
	index  sourceIndex
	limits Limits
	offset int
	end    int
}

func (cursor *archLineCursor) eof() bool {
	return cursor.offset >= cursor.end
}

func (cursor *archLineCursor) peek() rune {
	if cursor.offset >= cursor.end {
		return 0
	}
	return cursor.runes[cursor.offset]
}

func (cursor *archLineCursor) skipSpace() {
	for cursor.offset < cursor.end && isSpaceOrTab(cursor.runes[cursor.offset]) {
		cursor.offset++
	}
}

func (cursor *archLineCursor) readWord() (string, int, int) {
	start := cursor.offset
	for cursor.offset < cursor.end && (isASCIIAlphaNum(cursor.runes[cursor.offset]) || cursor.runes[cursor.offset] == '_' || cursor.runes[cursor.offset] == '-') {
		cursor.offset++
	}
	return string(cursor.runes[start:cursor.offset]), start, cursor.offset
}

// readIDBeforeColon reads an architecture identifier stopping before `:`, `{`, `(`, `[`, whitespace, etc.
func (cursor *archLineCursor) readID() (string, int, int, *Error) {
	start := cursor.offset
	for cursor.offset < cursor.end {
		ch := cursor.runes[cursor.offset]
		if isASCIIAlphaNum(ch) || ch == '_' || ch == '-' {
			cursor.offset++
			continue
		}
		break
	}
	if cursor.offset == start {
		return "", start, start, nil
	}
	id := string(cursor.runes[start:cursor.offset])
	if err := validateIdentifier(id, cursor.index.span(start, cursor.offset), cursor.limits, cursor.index); err != nil {
		return "", start, cursor.offset, err
	}
	return id, start, cursor.offset, nil
}

// tryReadIcon reads an optional `(icon)` token.
func (cursor *archLineCursor) tryReadIcon() (string, Span, bool, *Error) {
	if cursor.eof() || cursor.peek() != '(' {
		return "", Span{}, false, nil
	}
	openStart := cursor.offset
	cursor.offset++ // consume '('
	contentStart := cursor.offset
	for cursor.offset < cursor.end && cursor.runes[cursor.offset] != ')' {
		cursor.offset++
	}
	if cursor.eof() || cursor.runes[cursor.offset] != ')' {
		return "", Span{}, true, newError(
			DiagnosticUnclosedString,
			cursor.index.span(openStart, openStart+1),
			"(",
			"unclosed architecture icon delimiter '('",
		)
	}
	contentEnd := cursor.offset
	cursor.offset++ // consume ')'
	iconStart, iconEnd := trimRuneBounds(cursor.runes, contentStart, contentEnd)
	icon := string(cursor.runes[iconStart:iconEnd])
	iconSpan := cursor.index.span(iconStart, iconEnd)
	if err := validateArchitectureIcon(icon, iconSpan, cursor.limits, cursor.index); err != nil {
		return "", Span{}, true, err
	}
	return icon, iconSpan, true, nil
}

// tryReadQuotedString reads `"..."` or `'...'` (supporting markdown “ "`...`" “).
func (cursor *archLineCursor) tryReadQuotedString() (string, bool, Span, bool, *Error) {
	if cursor.eof() || (cursor.peek() != '"' && cursor.peek() != '\'') {
		return "", false, Span{}, false, nil
	}
	quote := cursor.peek()
	openStart := cursor.offset
	cursor.offset++
	contentStart := cursor.offset
	var builder strings.Builder
	for cursor.offset < cursor.end {
		ch := cursor.runes[cursor.offset]
		if ch == '\\' && cursor.offset+1 < cursor.end {
			next := cursor.runes[cursor.offset+1]
			switch next {
			case '"', '\'', '\\':
				builder.WriteRune(next)
			case 'n':
				builder.WriteByte('\n')
			default:
				builder.WriteRune('\\')
				builder.WriteRune(next)
			}
			cursor.offset += 2
			continue
		}
		if ch == quote {
			closePos := cursor.offset
			cursor.offset++
			raw := builder.String()
			isMarkdown := false
			if quote == '"' && strings.HasPrefix(raw, "`") && strings.HasSuffix(raw, "`") && len(raw) >= 2 {
				isMarkdown = true
				raw = raw[1 : len(raw)-1]
			}
			normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
			if err != nil {
				return "", false, Span{}, true, err
			}
			return normalized, isMarkdown, cursor.index.span(openStart, closePos+1), true, nil
		}
		builder.WriteRune(ch)
		cursor.offset++
	}
	return "", false, Span{}, true, newError(
		DiagnosticUnclosedString,
		cursor.index.span(openStart, openStart+1),
		string(quote),
		"unclosed quoted string in architecture diagram",
	)
}

// tryReadBracketLabel reads `[Label]`, `["Label"]`, `['Label']`, or `["`Markdown`"]`.
func (cursor *archLineCursor) tryReadBracketLabel() (string, bool, Span, bool, *Error) {
	if cursor.eof() || cursor.peek() != '[' {
		return "", false, Span{}, false, nil
	}
	openStart := cursor.offset
	cursor.offset++ // consume '['

	if !cursor.eof() && (cursor.peek() == '"' || cursor.peek() == '\'') {
		text, isMarkdown, _, _, err := cursor.tryReadQuotedString()
		if err != nil {
			return "", false, Span{}, true, err
		}
		if cursor.eof() || cursor.peek() != ']' {
			return "", false, Span{}, true, newError(
				DiagnosticUnclosedString,
				cursor.index.span(openStart, openStart+1),
				"[",
				"unclosed architecture bracket label",
			)
		}
		closePos := cursor.offset
		cursor.offset++
		return text, isMarkdown, cursor.index.span(openStart, closePos+1), true, nil
	}

	contentStart := cursor.offset
	for cursor.offset < cursor.end && cursor.runes[cursor.offset] != ']' && cursor.runes[cursor.offset] != '[' {
		cursor.offset++
	}
	if cursor.eof() || cursor.runes[cursor.offset] != ']' {
		return "", false, Span{}, true, newError(
			DiagnosticUnclosedString,
			cursor.index.span(openStart, openStart+1),
			"[",
			"unclosed architecture bracket label",
		)
	}
	contentEnd := cursor.offset
	cursor.offset++ // consume ']'
	raw := strings.TrimSpace(string(cursor.runes[contentStart:contentEnd]))
	if raw == "" {
		return "", false, Span{}, true, newError(
			DiagnosticSyntaxError,
			cursor.index.span(openStart, contentEnd+1),
			"[]",
			"architecture label cannot be empty",
		)
	}
	normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
	if err != nil {
		return "", false, Span{}, true, err
	}
	return normalized, false, cursor.index.span(openStart, contentEnd+1), true, nil
}
