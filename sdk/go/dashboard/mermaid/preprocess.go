// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "strings"

// sourceLine represents one physical line in the original Mermaid source with
// exact 0-based rune offsets.
type sourceLine struct {
	start        int // offset of first rune on the line (excluding leading BOM on line 1)
	end          int // exclusive offset before line break (\r or \n)
	trimStart    int // offset of first non-space/tab rune
	trimEnd      int // exclusive offset after last non-space/tab rune
	isComment    bool
	isObserveID  bool
	observeValue string
	observeSpan  Span
}

type preprocessedSource struct {
	index        sourceIndex
	lines        []sourceLine
	headerLine   int // index into lines of the first non-blank, non-comment line (-1 if empty)
	contentStart int // 1 if UTF-8 BOM present, else 0
}

func preprocess(source string, limits Limits) (preprocessedSource, *Error) {
	index, err := validateRawSource(source, limits)
	if err != nil {
		return preprocessedSource{}, err
	}

	runes := index.runes
	contentStart := 0
	if len(runes) > 0 && runes[0] == '\uFEFF' {
		contentStart = 1
	}

	// Split into physical lines with exact offsets and locate the header line so
	// balanced multiline quote scanning only runs for syntaxes that support them.
	lines := splitSourceLines(runes, contentStart, index)
	headerLine := findHeaderLine(lines)
	allowMultilineQuotes := !isSequenceHeaderLine(runes, lines, headerLine)

	// Scan for forbidden %%{...}%% directives across the entire source.
	if err := scanForbiddenDirectives(runes, contentStart, allowMultilineQuotes, index); err != nil {
		return preprocessedSource{}, err
	}

	// Scan for forbidden YAML frontmatter fences (--- on its own line) outside balanced multiline strings.
	if err := scanForbiddenFrontmatter(runes, lines, allowMultilineQuotes, index); err != nil {
		return preprocessedSource{}, err
	}

	return preprocessedSource{
		index:        index,
		lines:        lines,
		headerLine:   headerLine,
		contentStart: contentStart,
	}, nil
}

func findHeaderLine(lines []sourceLine) int {
	for lineIndex := range lines {
		line := &lines[lineIndex]
		if line.trimStart >= line.trimEnd || line.isComment {
			continue
		}
		return lineIndex
	}
	return -1
}

func isSequenceHeaderLine(runes []rune, lines []sourceLine, headerLine int) bool {
	if headerLine < 0 || headerLine >= len(lines) {
		return false
	}
	line := lines[headerLine]
	codeEnd := stripInlineComment(runes, line.trimStart, line.trimEnd)
	tokenEnd := line.trimStart
	for tokenEnd < codeEnd && isHeaderKeywordChar(runes[tokenEnd]) {
		tokenEnd++
	}
	return string(runes[line.trimStart:tokenEnd]) == "sequenceDiagram"
}

// findBalancedDoubleQuoteEnd searches for the matching closing quote for a double-quoted
// string or markdown string ("`...`") starting at openQuote.
func findBalancedDoubleQuoteEnd(runes []rune, openQuote int, allowMultiline bool) (int, bool) {
	if openQuote >= len(runes) || runes[openQuote] != '"' {
		return 0, false
	}
	if openQuote+1 < len(runes) && runes[openQuote+1] == '`' {
		for scan := openQuote + 2; scan+1 < len(runes); scan++ {
			if !allowMultiline && (runes[scan] == '\n' || runes[scan] == '\r') {
				return 0, false
			}
			if runes[scan] == '`' && runes[scan+1] == '"' {
				return scan + 1, true
			}
		}
		return 0, false
	}
	for scan := openQuote + 1; scan < len(runes); scan++ {
		current := runes[scan]
		if !allowMultiline && (current == '\n' || current == '\r') {
			return 0, false
		}
		if current == '\\' && scan+1 < len(runes) {
			next := runes[scan+1]
			if !allowMultiline && (next == '\n' || next == '\r') {
				return 0, false
			}
			scan++
			continue
		}
		if current == '"' {
			return scan, true
		}
	}
	return 0, false
}

func directiveErrorAt(runes []rune, start int, index sourceIndex) *Error {
	directiveEnd := start + 3
	for scan := start + 3; scan+2 < len(runes); scan++ {
		if runes[scan] == '}' && runes[scan+1] == '%' && runes[scan+2] == '%' {
			directiveEnd = scan + 3
			break
		}
	}
	return newError(
		DiagnosticForbiddenDirective,
		index.span(start, directiveEnd),
		string(runes[start:directiveEnd]),
		"mermaid %%{...}%% directives are not allowed",
	)
}

func scanForbiddenDirectives(runes []rune, start int, allowMultiline bool, index sourceIndex) *Error {
	for cursor := start; cursor < len(runes); cursor++ {
		if runes[cursor] == '"' && (cursor == 0 || !isASCIIWordChar(runes[cursor-1])) {
			if closeQuote, ok := findBalancedDoubleQuoteEnd(runes, cursor, allowMultiline); ok {
				for inner := cursor + 1; inner+2 < closeQuote; inner++ {
					if runes[inner] == '%' && runes[inner+1] == '%' && runes[inner+2] == '{' {
						return directiveErrorAt(runes, inner, index)
					}
				}
				cursor = closeQuote
				continue
			}
		}
		if runes[cursor] == '%' && cursor+1 < len(runes) && runes[cursor+1] == '%' {
			if cursor+2 < len(runes) && runes[cursor+2] == '{' {
				return directiveErrorAt(runes, cursor, index)
			}
			// Regular %% comment extends to end of line.
			for cursor < len(runes) && runes[cursor] != '\n' && runes[cursor] != '\r' {
				cursor++
			}
		}
	}
	return nil
}

func splitSourceLines(runes []rune, contentStart int, index sourceIndex) []sourceLine {
	var lines []sourceLine
	cursor := contentStart
	for cursor <= len(runes) {
		lineStart := cursor
		for cursor < len(runes) && runes[cursor] != '\n' && runes[cursor] != '\r' {
			cursor++
		}
		lineEnd := cursor

		trimStart := lineStart
		for trimStart < lineEnd && isSpaceOrTab(runes[trimStart]) {
			trimStart++
		}
		trimEnd := lineEnd
		for trimEnd > trimStart && isSpaceOrTab(runes[trimEnd-1]) {
			trimEnd--
		}

		line := sourceLine{
			start:     lineStart,
			end:       lineEnd,
			trimStart: trimStart,
			trimEnd:   trimEnd,
		}
		if trimEnd-trimStart >= 2 && runes[trimStart] == '%' && runes[trimStart+1] == '%' {
			line.isComment = true
			body := strings.TrimSpace(string(runes[trimStart+2 : trimEnd]))
			if afterPrefix, found := strings.CutPrefix(body, "observe-id:"); found {
				line.isObserveID = true
				line.observeValue = strings.TrimSpace(afterPrefix)
				line.observeSpan = index.span(trimStart, trimEnd)
			}
		}
		lines = append(lines, line)

		if cursor >= len(runes) {
			break
		}
		if runes[cursor] == '\r' && cursor+1 < len(runes) && runes[cursor+1] == '\n' {
			cursor += 2
		} else {
			cursor++
		}
	}
	return lines
}

func scanForbiddenFrontmatter(runes []rune, lines []sourceLine, allowMultiline bool, index sourceIndex) *Error {
	quoteEnd := -1
	for lineIndex := range lines {
		line := lines[lineIndex]
		if quoteEnd < line.start &&
			line.trimEnd-line.trimStart == 3 &&
			runes[line.trimStart] == '-' && runes[line.trimStart+1] == '-' && runes[line.trimStart+2] == '-' {
			return newError(
				DiagnosticForbiddenFrontmatter,
				index.span(line.trimStart, line.trimEnd),
				"---",
				"YAML frontmatter blocks are not allowed",
			)
		}
		if !allowMultiline {
			continue
		}
		scanStart := line.start
		if quoteEnd >= scanStart {
			if quoteEnd >= line.end {
				continue
			}
			scanStart = quoteEnd + 1
		}
		for cursor := scanStart; cursor < line.end; cursor++ {
			if runes[cursor] == '%' && cursor+1 < line.end && runes[cursor+1] == '%' {
				break
			}
			if runes[cursor] == '"' && (cursor == 0 || !isASCIIWordChar(runes[cursor-1])) {
				if closeQuote, ok := findBalancedDoubleQuoteEnd(runes, cursor, true); ok {
					if closeQuote >= line.end {
						quoteEnd = closeQuote
						break
					}
					cursor = closeQuote
				}
			}
		}
	}
	return nil
}

// stripInlineComment finds the start of an unquoted %% comment within runes[start:end].
func stripInlineComment(runes []rune, start, end int) int {
	inDouble := false
	inSingle := false
	for cursor := start; cursor < end; cursor++ {
		current := runes[cursor]
		if inDouble {
			if current == '\\' && cursor+1 < end {
				cursor++
				continue
			}
			if current == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if current == '\\' && cursor+1 < end {
				cursor++
				continue
			}
			if current == '\'' {
				inSingle = false
			}
			continue
		}
		if current == '"' {
			inDouble = true
			continue
		}
		if current == '\'' {
			inSingle = true
			continue
		}
		if current == '%' && cursor+1 < end && runes[cursor+1] == '%' {
			return cursor
		}
	}
	return end
}

func isValidObserveID(value string) bool {
	if value == "" {
		return false
	}
	for index, character := range value {
		if index == 0 {
			if !isASCIILetter(character) && character != '_' {
				return false
			}
			continue
		}
		if !isASCIIAlphaNum(character) && character != '_' && character != '.' && character != '-' {
			return false
		}
	}
	return true
}

func checkNoObserveIDComments(prep preprocessedSource) *Error {
	for _, line := range prep.lines {
		if line.isObserveID {
			return newError(
				DiagnosticMisplacedObserveID,
				line.observeSpan,
				string(prep.index.runes[line.trimStart:line.trimEnd]),
				"%% observe-id: annotations are only allowed immediately before sequence diagram messages",
			)
		}
	}
	return nil
}

// checkBodyHTMLAndExternal scans raw non-comment line text for obvious raw HTML tags
// (like <script>...</script>) when not inside a valid Mermaid delimiter context, ensuring
// raw HTML statements fail with forbidden_html rather than generic syntax_error.
func scanLineForRawHTMLOrExternal(runes []rune, start, end int, index sourceIndex) *Error {
	for cursor := start; cursor < end; cursor++ {
		if runes[cursor] == '<' {
			// Skip official state pseudo-state stereotypes <<fork>>, <<join>>, <<choice>>.
			if hasASCIIFoldPrefix(runes, cursor, "<<fork>>") {
				cursor += len("<<fork>>") - 1
				continue
			}
			if hasASCIIFoldPrefix(runes, cursor, "<<join>>") {
				cursor += len("<<join>>") - 1
				continue
			}
			if hasASCIIFoldPrefix(runes, cursor, "<<choice>>") {
				cursor += len("<<choice>>") - 1
				continue
			}
			// Skip arrow prefixes <- and <<-.
			if cursor+1 < end && runes[cursor+1] == '-' {
				continue
			}
			if cursor+2 < end && runes[cursor+1] == '<' && runes[cursor+2] == '-' {
				cursor++
				continue
			}
			if hasRunePrefix(runes, cursor, "<!--") {
				tagEnd := findTagEnd(runes, cursor)
				return newError(
					DiagnosticForbiddenHTML,
					index.span(cursor, tagEnd),
					string(runes[cursor:tagEnd]),
					"HTML comments are not allowed",
				)
			}
			tagStart := cursor + 1
			isClosing := false
			if tagStart < end && runes[tagStart] == '/' {
				isClosing = true
				tagStart++
			}
			if tagStart < end && isASCIILetter(runes[tagStart]) {
				nameEnd := tagStart
				for nameEnd < end && isHTMLTagNameChar(runes[nameEnd]) {
					nameEnd++
				}
				tagNameLower := strings.ToLower(string(runes[tagStart:nameEnd]))
				closeIndex := -1
				for scan := nameEnd; scan < end; scan++ {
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
						cursor = closeIndex
						continue
					}
					token := string(runes[cursor : closeIndex+1])
					return newError(
						DiagnosticForbiddenHTML,
						index.span(cursor, closeIndex+1),
						token,
						"HTML tag "+quoteToken(token)+" is not allowed",
					)
				}
			}
		}
		if externalEnd, matched := matchExternalURL(runes, cursor); matched {
			if externalEnd > end {
				externalEnd = end
			}
			token := string(runes[cursor:externalEnd])
			return newError(
				DiagnosticForbiddenExternalResource,
				index.span(cursor, externalEnd),
				token,
				"external URL "+quoteToken(token)+" is not allowed",
			)
		}
	}
	return nil
}
