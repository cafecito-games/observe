// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func validateRawSource(source string, limits Limits) (sourceIndex, *Error) {
	// Enforce byte limit before scanning runes.
	if len(source) > limits.MaxSourceBytes {
		return sourceIndex{}, newError(
			DiagnosticSourceTooLarge,
			NoSpan,
			"",
			"mermaid source exceeds maximum byte length",
		)
	}

	if !utf8.ValidString(source) {
		runeOffset := 0
		line := 1
		column := 1
		byteOffset := 0
		for byteOffset < len(source) {
			decoded, size := utf8.DecodeRuneInString(source[byteOffset:])
			if decoded == utf8.RuneError && size == 1 {
				span := Span{
					StartOffset: runeOffset,
					EndOffset:   runeOffset + 1,
					StartLine:   line,
					StartColumn: column,
					EndLine:     line,
					EndColumn:   column + 1,
				}
				return sourceIndex{}, newError(
					DiagnosticInvalidUTF8,
					span,
					"",
					"mermaid source contains invalid UTF-8 bytes",
				)
			}
			switch decoded {
			case '\r':
				if byteOffset+1 < len(source) && source[byteOffset+1] == '\n' {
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
			runeOffset++
			byteOffset += size
		}
	}

	runes := []rune(source)
	index := buildSourceIndex(runes)

	lineNumber := 1
	for offset := 0; offset < len(runes); offset++ {
		current := runes[offset]
		if isForbiddenControlChar(current) {
			return sourceIndex{}, newError(
				DiagnosticForbiddenControlChar,
				index.span(offset, offset+1),
				string(current),
				"mermaid source contains a forbidden control character",
			)
		}
		switch current {
		case '\r':
			nextOffset := offset + 1
			if nextOffset < len(runes) && runes[nextOffset] == '\n' {
				nextOffset++
				offset++
			}
			if nextOffset < len(runes) {
				lineNumber++
				if lineNumber > limits.MaxLines {
					return sourceIndex{}, newError(
						DiagnosticTooManyLines,
						index.span(nextOffset, min(nextOffset+1, len(runes))),
						"",
						"mermaid source exceeds maximum line count",
					)
				}
			}
		case '\n':
			nextOffset := offset + 1
			if nextOffset < len(runes) {
				lineNumber++
				if lineNumber > limits.MaxLines {
					return sourceIndex{}, newError(
						DiagnosticTooManyLines,
						index.span(nextOffset, min(nextOffset+1, len(runes))),
						"",
						"mermaid source exceeds maximum line count",
					)
				}
			}
		}
	}

	return index, nil
}

func isForbiddenControlChar(character rune) bool {
	if character < 0x20 {
		return character != '\t' && character != '\n' && character != '\r'
	}
	if character == 0x7F {
		return true
	}
	return character >= 0x80 && character <= 0x9F
}

func validateIdentifier(identifier string, span Span, limits Limits, index sourceIndex) *Error {
	if len(identifier) > limits.MaxIdentifierBytes {
		return newError(
			DiagnosticIdentifierTooLong,
			span,
			identifier,
			"identifier exceeds maximum byte length",
		)
	}
	return scanIdentifierSecurity(identifier, span.StartOffset, index)
}

func scanIdentifierSecurity(identifier string, baseOffset int, index sourceIndex) *Error {
	runes := []rune(identifier)
	for cursor := range len(runes) {
		if runes[cursor] == '<' {
			if hasRunePrefix(runes, cursor, "<!--") {
				end := findTagEnd(runes, cursor)
				return newError(
					DiagnosticForbiddenHTML,
					index.span(baseOffset+cursor, baseOffset+end),
					string(runes[cursor:end]),
					"HTML comments are not allowed",
				)
			}
			tagStart := cursor + 1
			if tagStart < len(runes) && runes[tagStart] == '/' {
				tagStart++
			}
			if tagStart < len(runes) && isASCIILetter(runes[tagStart]) {
				end := findTagEnd(runes, cursor)
				token := string(runes[cursor:end])
				return newError(
					DiagnosticForbiddenHTML,
					index.span(baseOffset+cursor, baseOffset+end),
					token,
					"HTML tag "+quoteToken(token)+" is not allowed",
				)
			}
		}
		if externalEnd, matched := matchExternalURL(runes, cursor); matched {
			token := string(runes[cursor:externalEnd])
			return newError(
				DiagnosticForbiddenExternalResource,
				index.span(baseOffset+cursor, baseOffset+externalEnd),
				token,
				"external URL "+quoteToken(token)+" is not allowed",
			)
		}
		if dangerEnd, matched := matchIdentifierDangerousURI(runes, cursor); matched {
			token := string(runes[cursor:dangerEnd])
			return newError(
				DiagnosticForbiddenHTML,
				index.span(baseOffset+cursor, baseOffset+dangerEnd),
				token,
				"dangerous URI scheme "+quoteToken(token)+" is not allowed",
			)
		}
		if handlerEnd, matched := matchEventHandler(runes, cursor); matched {
			token := string(runes[cursor:handlerEnd])
			return newError(
				DiagnosticForbiddenHTML,
				index.span(baseOffset+cursor, baseOffset+handlerEnd),
				token,
				"HTML event handler "+quoteToken(token)+" is not allowed",
			)
		}
	}
	return nil
}

type runeSpanToken struct {
	text  string
	start int
	end   int
}

func trimUnicodeSpaceBounds(runes []rune, start, end int) (int, int) {
	for start < end && unicode.IsSpace(runes[start]) {
		start++
	}
	for end > start && unicode.IsSpace(runes[end-1]) {
		end--
	}
	return start, end
}

func indexSpaceOrTab(runes []rune, start, end int) int {
	for cursor := start; cursor < end; cursor++ {
		if isSpaceOrTab(runes[cursor]) {
			return cursor
		}
	}
	return -1
}

func splitSpaceTab(raw string) []string {
	return strings.FieldsFunc(raw, isSpaceOrTab)
}

func splitSpaceTabSpans(runes []rune, start, end int) []runeSpanToken {
	var tokens []runeSpanToken
	cursor := start
	for cursor < end {
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		if cursor >= end {
			break
		}
		tokenStart := cursor
		for cursor < end && !isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		tokens = append(tokens, runeSpanToken{
			text:  string(runes[tokenStart:cursor]),
			start: tokenStart,
			end:   cursor,
		})
	}
	return tokens
}

// validateAndNormalizeText scans label/title/note/message text for forbidden HTML,
// event handlers, dangerous URIs, and external URLs, normalizes <br>/<br/>/<br />
// to '\n', and enforces MaxLabelBytes.
func validateAndNormalizeText(text string, baseOffset int, index sourceIndex, limits Limits) (string, *Error) {
	runes := []rune(text)
	var normalized strings.Builder
	normalized.Grow(len(text))

	cursor := 0
	for cursor < len(runes) {
		current := runes[cursor]

		if current == '<' {
			// HTML comment <!-- ... -->
			if hasRunePrefix(runes, cursor, "<!--") {
				end := cursor + 4
				for end+2 < len(runes) {
					if runes[end] == '-' && runes[end+1] == '-' && runes[end+2] == '>' {
						end += 3
						break
					}
					end++
				}
				if end > len(runes) {
					end = len(runes)
				}
				return "", newError(
					DiagnosticForbiddenHTML,
					index.span(baseOffset+cursor, baseOffset+end),
					string(runes[cursor:end]),
					"HTML comments are not allowed",
				)
			}
			// <!DOCTYPE ...>
			if cursor+2 < len(runes) && runes[cursor+1] == '!' && isASCIILetter(runes[cursor+2]) {
				end := findTagEnd(runes, cursor)
				return "", newError(
					DiagnosticForbiddenHTML,
					index.span(baseOffset+cursor, baseOffset+end),
					string(runes[cursor:end]),
					"HTML declarations are not allowed",
				)
			}
			// <tag...> or </tag>
			tagStart := cursor + 1
			isClosing := false
			if tagStart < len(runes) && runes[tagStart] == '/' {
				isClosing = true
				tagStart++
			}
			if tagStart < len(runes) && isASCIILetter(runes[tagStart]) {
				nameEnd := tagStart
				for nameEnd < len(runes) && isHTMLTagNameChar(runes[nameEnd]) {
					nameEnd++
				}
				tagNameLower := strings.ToLower(string(runes[tagStart:nameEnd]))
				closeIndex := -1
				for scan := nameEnd; scan < len(runes); scan++ {
					if runes[scan] == '>' {
						closeIndex = scan
						break
					}
					if runes[scan] == '<' {
						break
					}
				}
				if closeIndex >= 0 {
					if !isClosing && tagNameLower == "br" && isAllowedBRSuffix(runes[nameEnd:closeIndex]) {
						normalized.WriteByte('\n')
						cursor = closeIndex + 1
						continue
					}
					token := string(runes[cursor : closeIndex+1])
					return "", newError(
						DiagnosticForbiddenHTML,
						index.span(baseOffset+cursor, baseOffset+closeIndex+1),
						token,
						"HTML tag "+quoteToken(token)+" is not allowed",
					)
				}
				if isUnclosedDangerousHTMLTag(tagNameLower) && (nameEnd == len(runes) || isSpaceOrTab(runes[nameEnd]) || runes[nameEnd] == '/' || runes[nameEnd] == '=') {
					token := string(runes[cursor:nameEnd])
					return "", newError(
						DiagnosticForbiddenHTML,
						index.span(baseOffset+cursor, baseOffset+nameEnd),
						token,
						"HTML tag "+quoteToken(token)+" is not allowed",
					)
				}
			}
		}

		// External URLs: http://, https://, file://
		if externalEnd, matched := matchExternalURL(runes, cursor); matched {
			token := string(runes[cursor:externalEnd])
			return "", newError(
				DiagnosticForbiddenExternalResource,
				index.span(baseOffset+cursor, baseOffset+externalEnd),
				token,
				"external URL "+quoteToken(token)+" is not allowed",
			)
		}

		// Dangerous URI schemes: javascript:, vbscript:, data:...
		if dangerEnd, matched := matchDangerousURI(runes, cursor); matched {
			token := string(runes[cursor:dangerEnd])
			return "", newError(
				DiagnosticForbiddenHTML,
				index.span(baseOffset+cursor, baseOffset+dangerEnd),
				token,
				"dangerous URI scheme "+quoteToken(token)+" is not allowed",
			)
		}

		// Inline HTML event handler attributes like onclick=, onerror=.
		if handlerEnd, matched := matchEventHandler(runes, cursor); matched {
			token := string(runes[cursor:handlerEnd])
			return "", newError(
				DiagnosticForbiddenHTML,
				index.span(baseOffset+cursor, baseOffset+handlerEnd),
				token,
				"HTML event handler "+quoteToken(token)+" is not allowed",
			)
		}

		normalized.WriteRune(current)
		cursor++
	}

	result := normalized.String()
	if len(result) > limits.MaxLabelBytes {
		return "", newError(
			DiagnosticLabelTooLong,
			index.span(baseOffset, baseOffset+len(runes)),
			"",
			"label exceeds maximum byte length",
		)
	}
	return result, nil
}

// validateStylePayload validates CSS style/classDef/linkStyle payloads.
func validateStylePayload(text string, baseOffset int, index sourceIndex, limits Limits) *Error {
	runes := []rune(text)
	for cursor := range len(runes) {
		if urlEnd, matched := matchCSSURL(runes, cursor); matched {
			token := string(runes[cursor:urlEnd])
			return newError(
				DiagnosticForbiddenExternalResource,
				index.span(baseOffset+cursor, baseOffset+urlEnd),
				token,
				"CSS url() is not allowed in diagram styles",
			)
		}
	}
	_, err := validateAndNormalizeText(text, baseOffset, index, limits)
	return err
}

func validateArchitectureIcon(icon string, span Span, limits Limits, index sourceIndex) *Error {
	if err := validateIdentifier(icon, span, limits, index); err != nil {
		return err
	}
	if strings.Contains(icon, "://") ||
		strings.Contains(icon, "/") ||
		strings.Contains(icon, `\`) ||
		strings.Contains(icon, "..") {
		return newError(
			DiagnosticForbiddenExternalResource,
			span,
			icon,
			"external URL or path icon "+quoteToken(icon)+" is not allowed",
		)
	}
	if icon == "" {
		return newError(DiagnosticSyntaxError, span, icon, "architecture icon name cannot be empty")
	}
	for segment := range strings.SplitSeq(icon, ":") {
		if segment == "" {
			return newError(DiagnosticSyntaxError, span, icon, "invalid architecture icon name "+quoteToken(icon))
		}
		for _, ch := range segment {
			if !isASCIIAlphaNum(ch) && ch != '_' && ch != '-' {
				return newError(DiagnosticSyntaxError, span, icon, "invalid architecture icon name "+quoteToken(icon))
			}
		}
	}
	return nil
}

func isAllowedBRSuffix(suffix []rune) bool {
	index := 0
	for index < len(suffix) && isSpaceOrTab(suffix[index]) {
		index++
	}
	if index < len(suffix) && suffix[index] == '/' {
		index++
	}
	for index < len(suffix) && isSpaceOrTab(suffix[index]) {
		index++
	}
	return index == len(suffix)
}

func findTagEnd(runes []rune, start int) int {
	for scan := start + 1; scan < len(runes); scan++ {
		if runes[scan] == '>' {
			return scan + 1
		}
		if runes[scan] == '<' {
			return scan
		}
	}
	return len(runes)
}

func isUnclosedDangerousHTMLTag(nameLower string) bool {
	switch nameLower {
	case "script", "iframe", "img", "svg", "style", "object", "embed",
		"form", "input", "link", "meta", "base", "a", "div", "span":
		return true
	default:
		return false
	}
}

func matchExternalURL(runes []rune, cursor int) (int, bool) {
	if cursor > 0 && isASCIIWordChar(runes[cursor-1]) {
		return 0, false
	}
	for _, prefix := range []string{"http://", "https://", "file://"} {
		if hasASCIIFoldPrefix(runes, cursor, prefix) {
			end := cursor + len(prefix)
			for end < len(runes) && !isURLTerminator(runes[end]) {
				end++
			}
			return end, true
		}
	}
	return 0, false
}

func matchIdentifierDangerousURI(runes []rune, cursor int) (int, bool) {
	if cursor > 0 && isASCIIWordChar(runes[cursor-1]) {
		return 0, false
	}
	for _, prefix := range []string{"javascript:", "vbscript:", "data:"} {
		if hasASCIIFoldPrefix(runes, cursor, prefix) {
			end := cursor + len(prefix)
			for end < len(runes) && !isURLTerminator(runes[end]) {
				end++
			}
			return end, true
		}
	}
	return 0, false
}

func matchDangerousURI(runes []rune, cursor int) (int, bool) {
	if cursor > 0 && isASCIIWordChar(runes[cursor-1]) {
		return 0, false
	}
	for _, prefix := range []string{"javascript:", "vbscript:"} {
		if hasASCIIFoldPrefix(runes, cursor, prefix) {
			end := cursor + len(prefix)
			for end < len(runes) && !isURLTerminator(runes[end]) {
				end++
			}
			return end, true
		}
	}
	if hasASCIIFoldPrefix(runes, cursor, "data:") {
		afterColon := cursor + 5
		if looksLikeDataURI(runes, afterColon) {
			end := afterColon
			for end < len(runes) && !isURLTerminator(runes[end]) {
				end++
			}
			return end, true
		}
	}
	return 0, false
}

func looksLikeDataURI(runes []rune, start int) bool {
	if start >= len(runes) {
		return false
	}
	if runes[start] == ',' || runes[start] == ';' {
		return true
	}
	for _, mimePrefix := range []string{"text/", "image/", "application/", "audio/", "video/"} {
		if hasASCIIFoldPrefix(runes, start, mimePrefix) {
			return true
		}
	}
	return false
}

func matchEventHandler(runes []rune, cursor int) (int, bool) {
	if cursor > 0 && isASCIIWordChar(runes[cursor-1]) {
		return 0, false
	}
	if !hasASCIIFoldPrefix(runes, cursor, "on") {
		return 0, false
	}
	scan := cursor + 2
	for scan < len(runes) && isASCIILetter(runes[scan]) {
		scan++
	}
	// Require at least 4 letters total (e.g., "onload", "onclick", "onerror") to avoid false positives like "on=".
	if scan-cursor < 4 {
		return 0, false
	}
	afterName := scan
	for afterName < len(runes) && isSpaceOrTab(runes[afterName]) {
		afterName++
	}
	if afterName < len(runes) && runes[afterName] == '=' {
		return afterName + 1, true
	}
	return 0, false
}

func matchCSSURL(runes []rune, cursor int) (int, bool) {
	if cursor > 0 && (isASCIIWordChar(runes[cursor-1]) || runes[cursor-1] == '-') {
		return 0, false
	}
	if !hasASCIIFoldPrefix(runes, cursor, "url") {
		return 0, false
	}
	scan := cursor + 3
	for scan < len(runes) && isSpaceOrTab(runes[scan]) {
		scan++
	}
	if scan >= len(runes) || runes[scan] != '(' {
		return 0, false
	}
	end := scan + 1
	for end < len(runes) && runes[end] != ')' {
		end++
	}
	if end < len(runes) && runes[end] == ')' {
		end++
	}
	return end, true
}

func isURLTerminator(character rune) bool {
	switch character {
	case ' ', '\t', '\n', '\r', '"', '\'', ')', ']', '>', ';', ',':
		return true
	default:
		return false
	}
}

func hasRunePrefix(runes []rune, offset int, prefix string) bool {
	prefixRunes := []rune(prefix)
	if offset+len(prefixRunes) > len(runes) {
		return false
	}
	for index, expected := range prefixRunes {
		if runes[offset+index] != expected {
			return false
		}
	}
	return true
}

func hasASCIIFoldPrefix(runes []rune, offset int, lowerPrefix string) bool {
	if offset+len(lowerPrefix) > len(runes) {
		return false
	}
	for index := 0; index < len(lowerPrefix); index++ {
		if asciiLower(runes[offset+index]) != rune(lowerPrefix[index]) {
			return false
		}
	}
	return true
}

func asciiLower(character rune) rune {
	if character >= 'A' && character <= 'Z' {
		return character + ('a' - 'A')
	}
	return character
}

func isASCIILetter(character rune) bool {
	return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z')
}

func isASCIIDigit(character rune) bool {
	return character >= '0' && character <= '9'
}

func isASCIIAlphaNum(character rune) bool {
	return isASCIILetter(character) || isASCIIDigit(character)
}

func isASCIIWordChar(character rune) bool {
	return isASCIIAlphaNum(character) || character == '_'
}

func isHTMLTagNameChar(character rune) bool {
	return isASCIIAlphaNum(character) || character == '-' || character == ':'
}

func isSpaceOrTab(character rune) bool {
	return character == ' ' || character == '\t'
}
