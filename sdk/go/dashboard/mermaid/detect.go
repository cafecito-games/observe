// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

// Detect identifies the Mermaid diagram syntax and matched header keyword from source.
// It enforces the same fail-closed pre-validation as Parse (byte cap, UTF-8, control
// characters, line cap, frontmatter, and directives).
func Detect(source string) (Syntax, string, error) {
	return detectWithLimits(source, DefaultLimits)
}

func detectWithLimits(source string, limits Limits) (Syntax, string, error) {
	prep, err := preprocess(source, limits)
	if err != nil {
		return "", "", err
	}
	syntax, keyword, _, detectErr := detectFromPreprocessed(prep)
	if detectErr != nil {
		return "", "", detectErr
	}
	return syntax, keyword, nil
}

func detectFromPreprocessed(prep preprocessedSource) (Syntax, string, int, *Error) {
	if prep.headerLine < 0 {
		return "", "", 0, newError(
			DiagnosticEmpty,
			NoSpan,
			"",
			"mermaid diagram source is empty",
		)
	}

	line := prep.lines[prep.headerLine]
	runes := prep.index.runes
	codeEnd := stripInlineComment(runes, line.trimStart, line.trimEnd)
	for codeEnd > line.trimStart && isSpaceOrTab(runes[codeEnd-1]) {
		codeEnd--
	}

	// Check for raw HTML at start of document (e.g. "<script>alert(1)</script>").
	if err := scanLineForRawHTMLOrExternal(runes, line.trimStart, codeEnd, prep.index); err != nil {
		return "", "", 0, err
	}

	// Read header keyword token: letters, digits, hyphens, underscores.
	tokenStart := line.trimStart
	tokenEnd := tokenStart
	for tokenEnd < codeEnd && isHeaderKeywordChar(runes[tokenEnd]) {
		tokenEnd++
	}
	if tokenEnd == tokenStart {
		// Non-keyword character at header start (e.g. punctuation).
		badEnd := tokenStart + 1
		for badEnd < codeEnd && !isSpaceOrTab(runes[badEnd]) && runes[badEnd] != ';' {
			badEnd++
		}
		token := string(runes[tokenStart:badEnd])
		return "", "", 0, newError(
			DiagnosticUnsupportedSyntax,
			prep.index.span(tokenStart, badEnd),
			token,
			"unsupported or missing mermaid diagram header "+quoteToken(token),
		)
	}

	keyword := string(runes[tokenStart:tokenEnd])
	switch keyword {
	case "flowchart", "graph":
		return SyntaxFlowchart, keyword, tokenEnd, nil
	case "architecture-beta", "architecture":
		return SyntaxArchitecture, keyword, tokenEnd, nil
	case "sequenceDiagram":
		return SyntaxSequence, keyword, tokenEnd, nil
	case "stateDiagram", "stateDiagram-v2":
		return SyntaxState, keyword, tokenEnd, nil
	default:
		return "", "", 0, newError(
			DiagnosticUnsupportedSyntax,
			prep.index.span(tokenStart, tokenEnd),
			keyword,
			"unsupported mermaid diagram syntax "+quoteToken(keyword),
		)
	}
}

func isHeaderKeywordChar(character rune) bool {
	return isASCIIAlphaNum(character) || character == '-' || character == '_'
}
