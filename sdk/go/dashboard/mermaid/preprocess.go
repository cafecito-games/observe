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

	// Scan for forbidden %%{...}%% directives across the entire source (outside double-quoted strings).
	if err := scanForbiddenDirectives(runes, contentStart, index); err != nil {
		return preprocessedSource{}, err
	}

	// Split into physical lines with exact offsets.
	lines := splitSourceLines(runes, contentStart, index)

	// Scan for forbidden YAML frontmatter fences (--- on its own line) outside multiline strings.
	if err := scanForbiddenFrontmatter(runes, lines, index); err != nil {
		return preprocessedSource{}, err
	}

	headerLine := -1
	for lineIndex := range lines {
		line := &lines[lineIndex]
		if line.trimStart >= line.trimEnd {
			continue
		}
		if line.isComment {
			continue
		}
		headerLine = lineIndex
		break
	}

	return preprocessedSource{
		index:        index,
		lines:        lines,
		headerLine:   headerLine,
		contentStart: contentStart,
	}, nil
}

func scanForbiddenDirectives(runes []rune, start int, index sourceIndex) *Error {
	inDoubleQuote := false
	for cursor := start; cursor < len(runes); cursor++ {
		current := runes[cursor]
		if inDoubleQuote {
			if current == '\\' && cursor+1 < len(runes) {
				cursor++
				continue
			}
			if current == '"' {
				inDoubleQuote = false
			}
			continue
		}
		if current == '"' {
			inDoubleQuote = true
			continue
		}
		if current == '%' && cursor+1 < len(runes) && runes[cursor+1] == '%' {
			if cursor+2 < len(runes) && runes[cursor+2] == '{' {
				directiveEnd := cursor + 3
				for scan := cursor + 3; scan+2 < len(runes); scan++ {
					if runes[scan] == '}' && runes[scan+1] == '%' && runes[scan+2] == '%' {
						directiveEnd = scan + 3
						break
					}
				}
				return newError(
					DiagnosticForbiddenDirective,
					index.span(cursor, directiveEnd),
					string(runes[cursor:directiveEnd]),
					"mermaid %%{...}%% directives are not allowed",
				)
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

func scanForbiddenFrontmatter(runes []rune, lines []sourceLine, index sourceIndex) *Error {
	inMultilineQuote := false
	for lineIndex := range lines {
		line := lines[lineIndex]
		if !inMultilineQuote && line.trimEnd-line.trimStart == 3 &&
			runes[line.trimStart] == '-' && runes[line.trimStart+1] == '-' && runes[line.trimStart+2] == '-' {
			return newError(
				DiagnosticForbiddenFrontmatter,
				index.span(line.trimStart, line.trimEnd),
				"---",
				"YAML frontmatter blocks are not allowed",
			)
		}
		// Track unescaped quotes so a literal "---" inside a multiline quoted string is not treated as frontmatter.
		for cursor := line.start; cursor < line.end; cursor++ {
			if !inMultilineQuote && runes[cursor] == '%' && cursor+1 < line.end && runes[cursor+1] == '%' {
				break
			}
			if runes[cursor] == '\\' && inMultilineQuote && cursor+1 < line.end {
				cursor++
				continue
			}
			if runes[cursor] == '"' {
				inMultilineQuote = !inMultilineQuote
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
