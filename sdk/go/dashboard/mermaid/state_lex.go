// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "strings"

func normalizeStateDirection(raw string) (string, bool) {
	switch raw {
	case "TB", "BT", "LR", "RL":
		return raw, true
	default:
		return "", false
	}
}

// findStateTransitionArrow locates an unquoted `-->` transition operator in runes[start:end]
// before any ':'.
func findStateTransitionArrow(runes []rune, start, end int) (int, bool) {
	inQuote := false
	for cursor := start; cursor+2 < end; cursor++ {
		ch := runes[cursor]
		if inQuote {
			if ch == '\\' && cursor+1 < end {
				cursor++
				continue
			}
			if ch == '"' {
				inQuote = false
			}
			continue
		}
		if ch == '"' {
			inQuote = true
			continue
		}
		if ch == ':' {
			return -1, false
		}
		if ch == '-' && runes[cursor+1] == '-' && runes[cursor+2] == '>' {
			return cursor, true
		}
	}
	return -1, false
}

// parseStateEndpoint parses `[*]` or `<id>[:::class1][:::class2]` in runes[start:end].
func parseStateEndpoint(runes []rune, start, end int, index sourceIndex, limits Limits) (string, bool, []string, Span, *Error) {
	s, e := trimRuneBounds(runes, start, end)
	if s >= e {
		return "", false, nil, index.span(start, end), newError(
			DiagnosticSyntaxError,
			index.span(start, end),
			"",
			"missing state identifier",
		)
	}
	if e-s == 3 && runes[s] == '[' && runes[s+1] == '*' && runes[s+2] == ']' {
		return "[*]", true, nil, index.span(s, e), nil
	}

	raw := string(runes[s:e])
	var segments [][2]int
	segStart := s
	for cursor := s; cursor < e; {
		if cursor+2 < e && runes[cursor] == ':' && runes[cursor+1] == ':' && runes[cursor+2] == ':' {
			segments = append(segments, [2]int{segStart, cursor})
			cursor += 3
			segStart = cursor
			continue
		}
		cursor++
	}
	segments = append(segments, [2]int{segStart, e})

	idStart, idEnd := trimRuneBounds(runes, segments[0][0], segments[0][1])
	id := string(runes[idStart:idEnd])
	if id == "" || !isValidStateID(id) {
		return "", false, nil, index.span(s, e), newError(
			DiagnosticSyntaxError,
			index.span(s, e),
			raw,
			"invalid state identifier "+quoteToken(raw),
		)
	}
	idSpan := index.span(idStart, idEnd)
	if err := validateIdentifier(id, idSpan, limits, index); err != nil {
		return "", false, nil, idSpan, err
	}
	var classes []string
	for _, segment := range segments[1:] {
		clsStart, clsEnd := trimRuneBounds(runes, segment[0], segment[1])
		cls := string(runes[clsStart:clsEnd])
		if cls == "" {
			return "", false, nil, index.span(s, e), newError(
				DiagnosticSyntaxError,
				index.span(s, e),
				":::",
				"expected class name after ':::'",
			)
		}
		clsSpan := index.span(clsStart, clsEnd)
		if err := validateIdentifier(cls, clsSpan, limits, index); err != nil {
			return "", false, nil, clsSpan, err
		}
		classes = append(classes, cls)
	}
	return id, false, classes, idSpan, nil
}

func isValidStateID(id string) bool {
	if id == "" {
		return false
	}
	for _, ch := range id {
		if !isASCIIAlphaNum(ch) && ch != '_' && ch != '-' && ch != '.' {
			return false
		}
	}
	return true
}

// parseStateQuotedString reads a double-quoted string starting at openPos in runes[openPos:end].
func parseStateQuotedString(runes []rune, openPos, end int, index sourceIndex, limits Limits) (string, int, *Error) {
	if openPos >= end || runes[openPos] != '"' {
		return "", openPos, newError(DiagnosticSyntaxError, index.span(openPos, min(openPos+1, end)), "", "expected opening quote")
	}
	contentStart := openPos + 1
	var builder strings.Builder
	for cursor := contentStart; cursor < end; cursor++ {
		ch := runes[cursor]
		if ch == '\\' && cursor+1 < end {
			next := runes[cursor+1]
			switch next {
			case '"', '\\':
				builder.WriteRune(next)
			case 'n':
				builder.WriteByte('\n')
			default:
				builder.WriteRune('\\')
				builder.WriteRune(next)
			}
			cursor++
			continue
		}
		if ch == '"' {
			raw := builder.String()
			if strings.HasPrefix(raw, "`") && strings.HasSuffix(raw, "`") && len(raw) >= 2 {
				raw = raw[1 : len(raw)-1]
			}
			normalized, err := validateAndNormalizeText(raw, contentStart, index, limits)
			if err != nil {
				return "", cursor + 1, err
			}
			return normalized, cursor + 1, nil
		}
		builder.WriteRune(ch)
	}
	return "", openPos + 1, newError(
		DiagnosticUnclosedString,
		index.span(openPos, openPos+1),
		`"`,
		"unclosed quoted string in state diagram",
	)
}
