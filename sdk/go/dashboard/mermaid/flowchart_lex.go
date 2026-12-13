// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "strings"

type flowchartCursor struct {
	runes  []rune
	index  sourceIndex
	limits Limits
	offset int
}

func (cursor *flowchartCursor) eof() bool {
	return cursor.offset >= len(cursor.runes)
}

func (cursor *flowchartCursor) peek() rune {
	if cursor.offset >= len(cursor.runes) {
		return 0
	}
	return cursor.runes[cursor.offset]
}

func (cursor *flowchartCursor) peekAt(delta int) rune {
	position := cursor.offset + delta
	if position < 0 || position >= len(cursor.runes) {
		return 0
	}
	return cursor.runes[position]
}

func (cursor *flowchartCursor) skipHorizontalSpace() {
	for cursor.offset < len(cursor.runes) && isSpaceOrTab(cursor.runes[cursor.offset]) {
		cursor.offset++
	}
}

func (cursor *flowchartCursor) atStatementEnd() bool {
	if cursor.eof() {
		return true
	}
	ch := cursor.runes[cursor.offset]
	if ch == '\n' || ch == '\r' || ch == ';' {
		return true
	}
	if ch == '%' && cursor.peekAt(1) == '%' {
		return true
	}
	return false
}

func (cursor *flowchartCursor) skipToEndOfLine() {
	for cursor.offset < len(cursor.runes) && cursor.runes[cursor.offset] != '\n' && cursor.runes[cursor.offset] != '\r' {
		cursor.offset++
	}
}

func (cursor *flowchartCursor) skipBlankAndComments() {
	for cursor.offset < len(cursor.runes) {
		ch := cursor.runes[cursor.offset]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ';' {
			cursor.offset++
			continue
		}
		if ch == '%' && cursor.peekAt(1) == '%' {
			cursor.skipToEndOfLine()
			continue
		}
		break
	}
}

func (cursor *flowchartCursor) readRestOfStatementRaw() (string, int, int) {
	start := cursor.offset
	end := start
	inDouble := false
	for end < len(cursor.runes) {
		ch := cursor.runes[end]
		if inDouble {
			if ch == '\\' && end+1 < len(cursor.runes) {
				end += 2
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			end++
			continue
		}
		if ch == '"' {
			inDouble = true
			end++
			continue
		}
		if ch == '\n' || ch == '\r' || ch == ';' {
			break
		}
		if ch == '%' && end+1 < len(cursor.runes) && cursor.runes[end+1] == '%' {
			break
		}
		end++
	}
	cursor.offset = end
	trimStart := start
	for trimStart < end && isSpaceOrTab(cursor.runes[trimStart]) {
		trimStart++
	}
	trimEnd := end
	for trimEnd > trimStart && isSpaceOrTab(cursor.runes[trimEnd-1]) {
		trimEnd--
	}
	return string(cursor.runes[trimStart:trimEnd]), trimStart, trimEnd
}

// peekKeyword checks if the current position matches an ASCII keyword followed by a word boundary.
func (cursor *flowchartCursor) peekKeyword(keyword string) bool {
	if !hasRunePrefix(cursor.runes, cursor.offset, keyword) {
		return false
	}
	after := cursor.offset + len([]rune(keyword))
	if after >= len(cursor.runes) {
		return true
	}
	next := cursor.runes[after]
	return !isASCIIAlphaNum(next) && next != '_' && next != '-'
}

func (cursor *flowchartCursor) readIdentifier() (string, int, int, *Error) {
	start := cursor.offset
	if start >= len(cursor.runes) || !isFlowchartIDStart(cursor.runes[start]) {
		return "", start, start, nil
	}
	end := start
	for end < len(cursor.runes) {
		ch := cursor.runes[end]
		if isASCIIAlphaNum(ch) || ch == '_' {
			end++
			continue
		}
		if ch == '-' {
			// Allow a single hyphen inside an identifier (e.g. api-gw) only when NOT starting a link operator.
			if end+1 < len(cursor.runes) && isASCIIAlphaNum(cursor.runes[end+1]) {
				// Look ahead: don't swallow "-x" or "-o" if preceded by "-" (already handled) or standalone "-x" isn't a link in flowcharts;
				// flowchart links start with "--", "-.", "-~".
				end++
				continue
			}
			break
		}
		if ch == '.' {
			if end+1 < len(cursor.runes) && isASCIIAlphaNum(cursor.runes[end+1]) {
				end++
				continue
			}
			break
		}
		break
	}
	identifier := string(cursor.runes[start:end])
	cursor.offset = end
	if err := validateIdentifier(identifier, cursor.index.span(start, end), cursor.limits, cursor.index); err != nil {
		return "", start, end, err
	}
	return identifier, start, end, nil
}

func isFlowchartIDStart(character rune) bool {
	return isASCIIAlphaNum(character) || character == '_'
}

// readQuotedOrMarkdownString reads a double-quoted string `"..."` or markdown string “ "`...`" “.
// Assumes cursor.peek() == '"'.
func (cursor *flowchartCursor) readQuotedOrMarkdownString() (Label, int, int, *Error) {
	openStart := cursor.offset
	if hasRunePrefix(cursor.runes, openStart, "\"`") {
		contentStart := openStart + 2
		scan := contentStart
		for scan+1 < len(cursor.runes) {
			if cursor.runes[scan] == '`' && cursor.runes[scan+1] == '"' {
				raw := string(cursor.runes[contentStart:scan])
				normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
				if err != nil {
					return Label{}, openStart, scan + 2, err
				}
				cursor.offset = scan + 2
				return Label{Text: normalized, Kind: LabelKindMarkdown}, openStart, scan + 2, nil
			}
			scan++
		}
		return Label{}, openStart, openStart + 2, newError(
			DiagnosticUnclosedString,
			cursor.index.span(openStart, openStart+2),
			"\"`",
			"unclosed markdown string label",
		)
	}

	contentStart := openStart + 1
	var builder strings.Builder
	scan := contentStart
	for scan < len(cursor.runes) {
		ch := cursor.runes[scan]
		if ch == '\\' && scan+1 < len(cursor.runes) {
			next := cursor.runes[scan+1]
			switch next {
			case '"', '\\':
				builder.WriteRune(next)
			case 'n':
				builder.WriteByte('\n')
			default:
				builder.WriteRune('\\')
				builder.WriteRune(next)
			}
			scan += 2
			continue
		}
		if ch == '"' {
			normalized, err := validateAndNormalizeText(builder.String(), contentStart, cursor.index, cursor.limits)
			if err != nil {
				return Label{}, openStart, scan + 1, err
			}
			cursor.offset = scan + 1
			return Label{Text: normalized, Kind: LabelKindString}, openStart, scan + 1, nil
		}
		builder.WriteRune(ch)
		scan++
	}
	return Label{}, openStart, openStart + 1, newError(
		DiagnosticUnclosedString,
		cursor.index.span(openStart, openStart+1),
		`"`,
		"unclosed quoted string",
	)
}

type bracketShapeSpec struct {
	open      string
	close     string
	shapeName string
}

// Ordered longest-opener first for unambiguous matching.
var flowchartBracketSpecs = []bracketShapeSpec{
	{open: "(((", close: ")))", shapeName: "doublecircle"},
	{open: "((", close: "))", shapeName: "circle"},
	{open: "([", close: "])", shapeName: "stadium"},
	{open: "(-", close: "-)", shapeName: "ellipse"},
	{open: "[[", close: "]]", shapeName: "subroutine"},
	{open: "[(", close: ")]", shapeName: "cylinder"},
	{open: "{{", close: "}}", shapeName: "hexagon"},
	{open: "[/", close: "/]", shapeName: "lean_right"},
	{open: "[/", close: `\]`, shapeName: "trapezoid"},
	{open: `[\`, close: `\]`, shapeName: "lean_left"},
	{open: `[\`, close: "/]", shapeName: "inv_trapezoid"},
	{open: "[", close: "]", shapeName: "square"},
	{open: "(", close: ")", shapeName: "round"},
	{open: "{", close: "}", shapeName: "diamond"},
	{open: ">", close: "]", shapeName: "odd"},
}

func (cursor *flowchartCursor) tryReadBracketShape() (string, Label, bool, *Error) {
	if cursor.eof() {
		return "", Label{}, false, nil
	}
	ch := cursor.peek()
	if ch != '[' && ch != '(' && ch != '{' && ch != '>' {
		return "", Label{}, false, nil
	}

	// Special disambiguation for `[/` (could close with `/]` or `\]`) and `[\` (could close with `\]` or `/]`).
	if hasRunePrefix(cursor.runes, cursor.offset, "[/") {
		return cursor.readSlashBracketShape("[/", "/]", "lean_right", `\]`, "trapezoid")
	}
	if hasRunePrefix(cursor.runes, cursor.offset, `[\`) {
		return cursor.readSlashBracketShape(`[\`, `\]`, "lean_left", "/]", "inv_trapezoid")
	}

	for _, spec := range flowchartBracketSpecs {
		if spec.open == "[/" || spec.open == `[\` {
			continue
		}
		if hasRunePrefix(cursor.runes, cursor.offset, spec.open) {
			shape, label, err := cursor.readDelimitedBracket(spec.open, spec.close, spec.shapeName)
			return shape, label, true, err
		}
	}
	return "", Label{}, false, nil
}

func (cursor *flowchartCursor) readSlashBracketShape(open, closeA, shapeA, closeB, shapeB string) (string, Label, bool, *Error) {
	openStart := cursor.offset
	openLen := len([]rune(open))
	cursor.offset += openLen

	// Support quoted or markdown string inside slash brackets.
	if !cursor.eof() && cursor.peek() == '"' {
		label, _, _, err := cursor.readQuotedOrMarkdownString()
		if err != nil {
			return "", Label{}, true, err
		}
		if hasRunePrefix(cursor.runes, cursor.offset, closeA) {
			cursor.offset += len([]rune(closeA))
			return shapeA, label, true, nil
		}
		if hasRunePrefix(cursor.runes, cursor.offset, closeB) {
			cursor.offset += len([]rune(closeB))
			return shapeB, label, true, nil
		}
		return "", Label{}, true, newError(
			DiagnosticUnclosedString,
			cursor.index.span(openStart, openStart+openLen),
			open,
			"unclosed flowchart node label delimiter "+quoteToken(open),
		)
	}

	contentStart := cursor.offset
	for scan := contentStart; scan < len(cursor.runes); scan++ {
		if cursor.runes[scan] == '\n' || cursor.runes[scan] == '\r' {
			break
		}
		if hasRunePrefix(cursor.runes, scan, closeA) {
			raw := strings.TrimSpace(string(cursor.runes[contentStart:scan]))
			normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
			if err != nil {
				return "", Label{}, true, err
			}
			cursor.offset = scan + len([]rune(closeA))
			return shapeA, Label{Text: normalized, Kind: LabelKindText}, true, nil
		}
		if hasRunePrefix(cursor.runes, scan, closeB) {
			raw := strings.TrimSpace(string(cursor.runes[contentStart:scan]))
			normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
			if err != nil {
				return "", Label{}, true, err
			}
			cursor.offset = scan + len([]rune(closeB))
			return shapeB, Label{Text: normalized, Kind: LabelKindText}, true, nil
		}
	}
	return "", Label{}, true, newError(
		DiagnosticUnclosedString,
		cursor.index.span(openStart, openStart+openLen),
		open,
		"unclosed flowchart node label delimiter "+quoteToken(open),
	)
}

func (cursor *flowchartCursor) readDelimitedBracket(open, closeDelim, shapeName string) (string, Label, *Error) {
	openStart := cursor.offset
	openLen := len([]rune(open))
	closeLen := len([]rune(closeDelim))
	cursor.offset += openLen

	// Support quoted or markdown string immediately inside brackets.
	if !cursor.eof() && cursor.peek() == '"' {
		label, _, _, err := cursor.readQuotedOrMarkdownString()
		if err != nil {
			return "", Label{}, err
		}
		if !hasRunePrefix(cursor.runes, cursor.offset, closeDelim) {
			return "", Label{}, newError(
				DiagnosticUnclosedString,
				cursor.index.span(openStart, openStart+openLen),
				open,
				"unclosed flowchart node label delimiter "+quoteToken(open),
			)
		}
		cursor.offset += closeLen
		return shapeName, label, nil
	}

	contentStart := cursor.offset
	for scan := contentStart; scan < len(cursor.runes); scan++ {
		if cursor.runes[scan] == '\n' || cursor.runes[scan] == '\r' {
			break
		}
		if hasRunePrefix(cursor.runes, scan, closeDelim) {
			raw := strings.TrimSpace(string(cursor.runes[contentStart:scan]))
			normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
			if err != nil {
				return "", Label{}, err
			}
			cursor.offset = scan + closeLen
			return shapeName, Label{Text: normalized, Kind: LabelKindText}, nil
		}
	}
	return "", Label{}, newError(
		DiagnosticUnclosedString,
		cursor.index.span(openStart, openStart+openLen),
		open,
		"unclosed flowchart node label delimiter "+quoteToken(open),
	)
}

type parsedFlowchartEdgeOp struct {
	explicitID string
	idSpan     Span
	stroke     string
	arrowType  string
	length     int
	label      *Label
	span       Span
}

// tryReadFlowchartEdge attempts to read an optional `<id>@` followed by a flowchart edge operator
// and optional pipe label `|text|`.
func (cursor *flowchartCursor) tryReadFlowchartEdge() (parsedFlowchartEdgeOp, bool, *Error) {
	saved := cursor.offset
	edgeStart := cursor.offset

	var explicitID string
	var idSpan Span

	// Check for explicit edge ID `<id>@<edgeOp>` (must NOT be `@{` and must NOT already be an edge operator like `o--o` or `x--x`).
	if !isEdgeOperatorStart(cursor.runes, cursor.offset) && isFlowchartIDStart(cursor.peek()) {
		scan := cursor.offset
		for scan < len(cursor.runes) && (isASCIIAlphaNum(cursor.runes[scan]) || cursor.runes[scan] == '_' || cursor.runes[scan] == '-') {
			scan++
		}
		if scan > cursor.offset && scan < len(cursor.runes) && cursor.runes[scan] == '@' &&
			(scan+1 >= len(cursor.runes) || cursor.runes[scan+1] != '{') {
			candidateID := string(cursor.runes[cursor.offset:scan])
			candidateSpan := cursor.index.span(cursor.offset, scan)
			cursor.offset = scan + 1
			if isEdgeOperatorStart(cursor.runes, cursor.offset) {
				if err := validateIdentifier(candidateID, candidateSpan, cursor.limits, cursor.index); err != nil {
					return parsedFlowchartEdgeOp{}, true, err
				}
				explicitID = candidateID
				idSpan = candidateSpan
			} else {
				cursor.offset = saved
				return parsedFlowchartEdgeOp{}, false, nil
			}
		} else {
			return parsedFlowchartEdgeOp{}, false, nil
		}
	}

	if !isEdgeOperatorStart(cursor.runes, cursor.offset) {
		cursor.offset = saved
		return parsedFlowchartEdgeOp{}, false, nil
	}

	op, err := cursor.readEdgeOperatorCore(edgeStart, explicitID, idSpan)
	if err != nil {
		return parsedFlowchartEdgeOp{}, true, err
	}
	return op, true, nil
}

func isEdgeOperatorStart(runes []rune, offset int) bool {
	if offset >= len(runes) {
		return false
	}
	ch := runes[offset]
	switch ch {
	case '~':
		return offset+2 < len(runes) && runes[offset+1] == '~' && runes[offset+2] == '~'
	case '-':
		return offset+1 < len(runes) && (runes[offset+1] == '-' || runes[offset+1] == '.')
	case '=':
		return offset+1 < len(runes) && runes[offset+1] == '='
	case '<', 'o', 'x':
		if offset+2 >= len(runes) {
			return false
		}
		next := runes[offset+1]
		after := runes[offset+2]
		return (next == '-' && (after == '-' || after == '.')) || (next == '=' && after == '=')
	default:
		return false
	}
}

func (cursor *flowchartCursor) readEdgeOperatorCore(edgeStart int, explicitID string, idSpan Span) (parsedFlowchartEdgeOp, *Error) {
	runes := cursor.runes

	// Invisible link: ~~~+
	if runes[cursor.offset] == '~' {
		tildeStart := cursor.offset
		for cursor.offset < len(runes) && runes[cursor.offset] == '~' {
			cursor.offset++
		}
		tildeCount := cursor.offset - tildeStart
		length := max(tildeCount-2, 1)
		op := parsedFlowchartEdgeOp{
			explicitID: explicitID,
			idSpan:     idSpan,
			stroke:     "invisible",
			arrowType:  "arrow_open",
			length:     length,
			span:       cursor.index.span(edgeStart, cursor.offset),
		}
		if err := cursor.tryReadPipeLabel(&op); err != nil {
			return parsedFlowchartEdgeOp{}, err
		}
		op.span = cursor.index.span(edgeStart, cursor.offset)
		return op, nil
	}

	// Optional start head: '<', 'o', 'x'
	var startHead rune
	if runes[cursor.offset] == '<' || runes[cursor.offset] == 'o' || runes[cursor.offset] == 'x' {
		startHead = runes[cursor.offset]
		cursor.offset++
	}

	var stroke string
	var length int
	var endHead rune
	var inlineLabel *Label

	switch runes[cursor.offset] {
	case '=':
		stroke = "thick"
		eqStart := cursor.offset
		for cursor.offset < len(runes) && runes[cursor.offset] == '=' {
			cursor.offset++
		}
		eqCount := cursor.offset - eqStart
		if cursor.offset < len(runes) && isFlowchartEndHead(runes[cursor.offset]) {
			endHead = runes[cursor.offset]
			cursor.offset++
			length = max(eqCount-1, 1)
		} else if eqCount == 2 && cursor.offset < len(runes) && isSpaceOrTab(runes[cursor.offset]) {
			// Inline thick text: `== text ==>` or `== text ===`
			label, closeHead, closeLen, ok, err := cursor.tryReadInlineEdgeLabel("==", '=')
			if err != nil {
				return parsedFlowchartEdgeOp{}, err
			}
			if !ok {
				return parsedFlowchartEdgeOp{}, newError(
					DiagnosticSyntaxError,
					cursor.index.span(edgeStart, cursor.offset),
					"==",
					"incomplete thick edge operator",
				)
			}
			inlineLabel = &label
			endHead = closeHead
			length = closeLen
		} else if eqCount >= 3 {
			length = max(eqCount-2, 1)
		} else {
			return parsedFlowchartEdgeOp{}, newError(
				DiagnosticSyntaxError,
				cursor.index.span(edgeStart, cursor.offset),
				string(runes[edgeStart:cursor.offset]),
				"invalid thick edge operator",
			)
		}

	case '-':
		if cursor.peekAt(1) == '.' {
			stroke = "dotted"
			cursor.offset += 2 // consume "-."
			dotCount := 1
			// Check for inline dotted text: `-. text .->` or `-. text .-`
			if !cursor.eof() && runes[cursor.offset] != '.' && runes[cursor.offset] != '-' {
				label, closeHead, closeLen, ok, err := cursor.tryReadDottedInlineEdgeLabel()
				if err != nil {
					return parsedFlowchartEdgeOp{}, err
				}
				if !ok {
					return parsedFlowchartEdgeOp{}, newError(
						DiagnosticSyntaxError,
						cursor.index.span(edgeStart, cursor.offset),
						"-.",
						"incomplete dotted edge operator",
					)
				}
				inlineLabel = &label
				endHead = closeHead
				length = closeLen
			} else {
				for cursor.offset < len(runes) && runes[cursor.offset] == '.' {
					dotCount++
					cursor.offset++
				}
				if cursor.eof() || runes[cursor.offset] != '-' {
					return parsedFlowchartEdgeOp{}, newError(
						DiagnosticSyntaxError,
						cursor.index.span(edgeStart, cursor.offset),
						string(runes[edgeStart:cursor.offset]),
						"invalid dotted edge operator",
					)
				}
				for cursor.offset < len(runes) && runes[cursor.offset] == '-' {
					cursor.offset++
				}
				if cursor.offset < len(runes) && isFlowchartEndHead(runes[cursor.offset]) {
					endHead = runes[cursor.offset]
					cursor.offset++
				}
				length = max(dotCount, 1)
			}
		} else {
			stroke = "normal"
			dashStart := cursor.offset
			for cursor.offset < len(runes) && runes[cursor.offset] == '-' {
				cursor.offset++
			}
			dashCount := cursor.offset - dashStart
			if cursor.offset < len(runes) && isFlowchartEndHead(runes[cursor.offset]) {
				endHead = runes[cursor.offset]
				cursor.offset++
				length = max(dashCount-1, 1)
			} else if dashCount == 2 && cursor.offset < len(runes) && isSpaceOrTab(runes[cursor.offset]) {
				// Inline normal text: `-- text -->` or `-- text ---`
				label, closeHead, closeLen, ok, err := cursor.tryReadInlineEdgeLabel("--", '-')
				if err != nil {
					return parsedFlowchartEdgeOp{}, err
				}
				if !ok {
					return parsedFlowchartEdgeOp{}, newError(
						DiagnosticSyntaxError,
						cursor.index.span(edgeStart, cursor.offset),
						"--",
						"incomplete edge operator",
					)
				}
				inlineLabel = &label
				endHead = closeHead
				length = closeLen
			} else if dashCount >= 3 {
				length = max(dashCount-2, 1)
			} else {
				return parsedFlowchartEdgeOp{}, newError(
					DiagnosticSyntaxError,
					cursor.index.span(edgeStart, cursor.offset),
					string(runes[edgeStart:cursor.offset]),
					"invalid edge operator",
				)
			}
		}

	default:
		return parsedFlowchartEdgeOp{}, newError(
			DiagnosticSyntaxError,
			cursor.index.span(edgeStart, cursor.offset+1),
			string(runes[cursor.offset]),
			"unexpected edge operator",
		)
	}

	arrowType, arrowErr := resolveFlowchartArrowType(startHead, endHead, cursor.index.span(edgeStart, cursor.offset))
	if arrowErr != nil {
		return parsedFlowchartEdgeOp{}, arrowErr
	}

	op := parsedFlowchartEdgeOp{
		explicitID: explicitID,
		idSpan:     idSpan,
		stroke:     stroke,
		arrowType:  arrowType,
		length:     length,
		label:      inlineLabel,
		span:       cursor.index.span(edgeStart, cursor.offset),
	}

	// Optional pipe label `|text|`.
	beforePipe := cursor.offset
	cursor.skipHorizontalSpace()
	if !cursor.eof() && cursor.peek() == '|' {
		if inlineLabel != nil {
			return parsedFlowchartEdgeOp{}, newError(
				DiagnosticSyntaxError,
				cursor.index.span(cursor.offset, cursor.offset+1),
				"|",
				"edge cannot specify both inline text and pipe label",
			)
		}
		if err := cursor.tryReadPipeLabel(&op); err != nil {
			return parsedFlowchartEdgeOp{}, err
		}
	} else {
		cursor.offset = beforePipe
	}

	op.span = cursor.index.span(edgeStart, cursor.offset)
	return op, nil
}

func (cursor *flowchartCursor) tryReadPipeLabel(op *parsedFlowchartEdgeOp) *Error {
	saved := cursor.offset
	cursor.skipHorizontalSpace()
	if cursor.eof() || cursor.peek() != '|' {
		cursor.offset = saved
		return nil
	}
	pipeStart := cursor.offset
	cursor.offset++ // consume '|'
	cursor.skipHorizontalSpace()

	if !cursor.eof() && cursor.peek() == '"' {
		label, _, _, err := cursor.readQuotedOrMarkdownString()
		if err != nil {
			return err
		}
		cursor.skipHorizontalSpace()
		if cursor.eof() || cursor.peek() != '|' {
			return newError(
				DiagnosticUnclosedString,
				cursor.index.span(pipeStart, pipeStart+1),
				"|",
				"unclosed pipe edge label",
			)
		}
		cursor.offset++
		op.label = &label
		return nil
	}

	contentStart := cursor.offset
	for scan := contentStart; scan < len(cursor.runes); scan++ {
		if cursor.runes[scan] == '\n' || cursor.runes[scan] == '\r' {
			break
		}
		if cursor.runes[scan] == '|' {
			raw := strings.TrimSpace(string(cursor.runes[contentStart:scan]))
			normalized, err := validateAndNormalizeText(raw, contentStart, cursor.index, cursor.limits)
			if err != nil {
				return err
			}
			label := Label{Text: normalized, Kind: LabelKindText}
			op.label = &label
			cursor.offset = scan + 1
			return nil
		}
	}
	return newError(
		DiagnosticUnclosedString,
		cursor.index.span(pipeStart, pipeStart+1),
		"|",
		"unclosed pipe edge label",
	)
}

func (cursor *flowchartCursor) tryReadInlineEdgeLabel(closePrefix string, repeatChar rune) (Label, rune, int, bool, *Error) {
	runes := cursor.runes
	textStart := cursor.offset
	for scan := textStart; scan < len(runes); scan++ {
		if runes[scan] == '\n' || runes[scan] == '\r' || runes[scan] == ';' {
			break
		}
		if scan > textStart && isSpaceOrTab(runes[scan-1]) && hasRunePrefix(runes, scan, closePrefix) {
			runEnd := scan
			for runEnd < len(runes) && runes[runEnd] == repeatChar {
				runEnd++
			}
			repeatCount := runEnd - scan
			var endHead rune
			if runEnd < len(runes) && isFlowchartEndHead(runes[runEnd]) {
				endHead = runes[runEnd]
				runEnd++
			} else if repeatCount < 3 {
				// Need at least 3 chars (`---` / `===`) when no arrowhead is present.
				continue
			}
			raw := strings.TrimSpace(string(runes[textStart:scan]))
			if raw == "" {
				return Label{}, 0, 0, false, nil
			}
			var label Label
			if strings.HasPrefix(raw, "\"`") && strings.HasSuffix(raw, "`\"") && len(raw) >= 4 {
				inner := raw[2 : len(raw)-2]
				normalized, err := validateAndNormalizeText(inner, textStart, cursor.index, cursor.limits)
				if err != nil {
					return Label{}, 0, 0, true, err
				}
				label = Label{Text: normalized, Kind: LabelKindMarkdown}
			} else if strings.HasPrefix(raw, `"`) && strings.HasSuffix(raw, `"`) && len(raw) >= 2 {
				inner := raw[1 : len(raw)-1]
				normalized, err := validateAndNormalizeText(inner, textStart, cursor.index, cursor.limits)
				if err != nil {
					return Label{}, 0, 0, true, err
				}
				label = Label{Text: normalized, Kind: LabelKindString}
			} else {
				normalized, err := validateAndNormalizeText(raw, textStart, cursor.index, cursor.limits)
				if err != nil {
					return Label{}, 0, 0, true, err
				}
				label = Label{Text: normalized, Kind: LabelKindText}
			}
			cursor.offset = runEnd
			length := max(repeatCount-1, 1)
			if endHead == 0 {
				length = max(repeatCount-2, 1)
			}
			return label, endHead, length, true, nil
		}
	}
	return Label{}, 0, 0, false, nil
}

func (cursor *flowchartCursor) tryReadDottedInlineEdgeLabel() (Label, rune, int, bool, *Error) {
	runes := cursor.runes
	textStart := cursor.offset
	for scan := textStart; scan < len(runes); scan++ {
		if runes[scan] == '\n' || runes[scan] == '\r' || runes[scan] == ';' {
			break
		}
		if runes[scan] == '.' && scan+1 < len(runes) && runes[scan+1] == '-' {
			dotStart := scan
			dotEnd := dotStart
			for dotEnd < len(runes) && runes[dotEnd] == '.' {
				dotEnd++
			}
			if dotEnd >= len(runes) || runes[dotEnd] != '-' {
				continue
			}
			runEnd := dotEnd
			for runEnd < len(runes) && runes[runEnd] == '-' {
				runEnd++
			}
			var endHead rune
			if runEnd < len(runes) && isFlowchartEndHead(runes[runEnd]) {
				endHead = runes[runEnd]
				runEnd++
			}
			raw := strings.TrimSpace(string(runes[textStart:dotStart]))
			if raw == "" {
				return Label{}, 0, 0, false, nil
			}
			normalized, err := validateAndNormalizeText(raw, textStart, cursor.index, cursor.limits)
			if err != nil {
				return Label{}, 0, 0, true, err
			}
			cursor.offset = runEnd
			return Label{Text: normalized, Kind: LabelKindText}, endHead, max(dotEnd-dotStart, 1), true, nil
		}
	}
	return Label{}, 0, 0, false, nil
}

func isFlowchartEndHead(character rune) bool {
	return character == '>' || character == 'o' || character == 'x'
}

func resolveFlowchartArrowType(startHead, endHead rune, span Span) (string, *Error) {
	if startHead == 0 && endHead == 0 {
		return "arrow_open", nil
	}
	if startHead != 0 && endHead != 0 {
		switch {
		case startHead == '<' && endHead == '>':
			return "double_arrow_point", nil
		case startHead == 'x' && endHead == 'x':
			return "double_arrow_cross", nil
		case startHead == 'o' && endHead == 'o':
			return "double_arrow_circle", nil
		default:
			return "", newError(
				DiagnosticSyntaxError,
				span,
				string([]rune{startHead, endHead}),
				"mismatched bidirectional arrowhead characters",
			)
		}
	}
	head := endHead
	if head == 0 {
		head = startHead
	}
	switch head {
	case '>', '<':
		return "arrow_point", nil
	case 'x':
		return "arrow_cross", nil
	case 'o':
		return "arrow_circle", nil
	default:
		return "arrow_open", nil
	}
}
