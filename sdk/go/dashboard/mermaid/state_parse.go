// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"slices"
	"strconv"
	"strings"
)

type stateCompositeFrame struct {
	stateID      string
	openSpan     Span
	regionCount  int
	regionIndex  int // index into model.Regions for active region, or -1 if no `--` seen yet
	childIndices []int
}

type stateParser struct {
	prep           preprocessedSource
	limits         Limits
	model          *StateModel
	stateByID      map[string]int
	compositeStack []*stateCompositeFrame
}

func parseState(prep preprocessedSource, headerEnd int, limits Limits) (*StateModel, TargetInventory, *Error) {
	runes := prep.index.runes
	headerLine := prep.lines[prep.headerLine]
	headerCodeEnd := stripInlineComment(runes, headerEnd, headerLine.trimEnd)
	restStart, restEnd := trimRuneBounds(runes, headerEnd, headerCodeEnd)
	if restStart < restEnd {
		return nil, TargetInventory{}, newError(
			DiagnosticSyntaxError,
			prep.index.span(restStart, restEnd),
			string(runes[restStart:restEnd]),
			"unexpected tokens on stateDiagram header line",
		)
	}

	parser := &stateParser{
		prep:      prep,
		limits:    limits,
		model:     &StateModel{Direction: "TB"},
		stateByID: make(map[string]int),
	}

	lineIndex := prep.headerLine + 1
	for lineIndex < len(prep.lines) {
		line := prep.lines[lineIndex]
		if line.trimStart >= line.trimEnd || line.isComment {
			lineIndex++
			continue
		}
		codeEnd := stripInlineComment(runes, line.trimStart, line.trimEnd)
		start, end := trimRuneBounds(runes, line.trimStart, codeEnd)
		if start >= end {
			lineIndex++
			continue
		}

		// Multiline accDescr { ... }.
		if hasRunePrefix(runes, start, "accDescr") && isAccKeywordFollow(runes, start+len("accDescr")) {
			nextLine, err := parser.parseAccDescr(lineIndex, start, end)
			if err != nil {
				return nil, TargetInventory{}, err
			}
			lineIndex = nextLine
			continue
		}

		// Multi-line note: `note left of S` / `note right of S` without ':' -> reads until `end note`.
		if nextLine, handled, err := parser.tryParseNote(lineIndex, start, end); handled {
			if err != nil {
				return nil, TargetInventory{}, err
			}
			lineIndex = nextLine
			continue
		}

		if err := parser.parseStatementLine(start, end); err != nil {
			return nil, TargetInventory{}, err
		}
		lineIndex++
	}

	if len(parser.compositeStack) > 0 {
		openFrame := parser.compositeStack[len(parser.compositeStack)-1]
		return nil, TargetInventory{}, newError(
			DiagnosticUnclosedBlock,
			openFrame.openSpan,
			"{",
			"unclosed composite state "+quoteToken(openFrame.stateID),
		)
	}

	return parser.model, parser.buildTargets(), nil
}

func (parser *stateParser) buildTargets() TargetInventory {
	builder := newTargetInventoryBuilder()
	for _, state := range parser.model.States {
		if state.Kind == StateKindPlain || state.Kind == StateKindComposite {
			_ = builder.addUnique(state.ID, TargetState, state.Span)
		}
	}
	for _, transition := range parser.model.Transitions {
		_ = builder.addSelectable(transition.Selector, TargetStateTransition, transition.Span)
	}
	return builder.build()
}

func (parser *stateParser) currentScope() string {
	if len(parser.compositeStack) == 0 {
		return "root"
	}
	top := parser.compositeStack[len(parser.compositeStack)-1]
	if top.regionIndex >= 0 {
		return parser.model.Regions[top.regionIndex].ID
	}
	return top.stateID
}

func (parser *stateParser) currentParentID() string {
	if len(parser.compositeStack) == 0 {
		return ""
	}
	top := parser.compositeStack[len(parser.compositeStack)-1]
	if top.regionIndex >= 0 {
		return parser.model.Regions[top.regionIndex].ID
	}
	return top.stateID
}

func (parser *stateParser) ensureState(id string, kind StateKind, span Span, classes []string) (int, *Error) {
	if existingIdx, exists := parser.stateByID[id]; exists {
		node := &parser.model.States[existingIdx]
		// Upgrade plain state to composite/fork/join/choice if explicitly declared.
		if kind != StateKindPlain && node.Kind == StateKindPlain {
			node.Kind = kind
		}
		for _, cls := range classes {
			if !slices.Contains(node.Classes, cls) {
				node.Classes = append(node.Classes, cls)
			}
		}
		return existingIdx, nil
	}

	if len(parser.model.States)+1 > parser.limits.MaxNodes {
		return -1, newError(
			DiagnosticTooManyNodes,
			span,
			id,
			"state diagram exceeds maximum state count",
		)
	}

	parentID := parser.currentParentID()
	node := StateNode{
		ID:       id,
		Kind:     kind,
		ParentID: parentID,
		Classes:  classes,
		Span:     span,
	}
	parser.model.States = append(parser.model.States, node)
	stateIdx := len(parser.model.States) - 1
	parser.stateByID[id] = stateIdx
	if len(parser.compositeStack) > 0 {
		top := parser.compositeStack[len(parser.compositeStack)-1]
		if top.regionCount == 0 {
			top.childIndices = append(top.childIndices, stateIdx)
		}
	}
	return stateIdx, nil
}

func (parser *stateParser) parseAccDescr(lineIndex, start, codeEnd int) (int, *Error) {
	runes := parser.prep.index.runes
	cursor := start + len("accDescr")
	for cursor < codeEnd && isSpaceOrTab(runes[cursor]) {
		cursor++
	}
	if cursor < codeEnd && runes[cursor] == ':' {
		cursor++
		for cursor < codeEnd && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		normalized, err := validateAndNormalizeText(string(runes[cursor:codeEnd]), cursor, parser.prep.index, parser.limits)
		if err != nil {
			return 0, err
		}
		parser.model.AccDescr = normalized
		return lineIndex + 1, nil
	}
	if cursor < codeEnd && runes[cursor] == '{' {
		contentStart := cursor + 1
		for scan := contentStart; scan < len(runes); scan++ {
			if runes[scan] == '}' {
				raw := strings.TrimSpace(string(runes[contentStart:scan]))
				normalized, err := validateAndNormalizeText(raw, contentStart, parser.prep.index, parser.limits)
				if err != nil {
					return 0, err
				}
				parser.model.AccDescr = normalized
				nextLine := lineIndex
				for nextLine < len(parser.prep.lines) && parser.prep.lines[nextLine].end < scan {
					nextLine++
				}
				return nextLine + 1, nil
			}
		}
		return 0, newError(
			DiagnosticUnclosedBlock,
			parser.prep.index.span(start, start+len("accDescr")),
			"accDescr",
			"unclosed accDescr block",
		)
	}
	return 0, newError(DiagnosticSyntaxError, parser.prep.index.span(start, codeEnd), "accDescr", "expected ':' or '{' after accDescr")
}

func (parser *stateParser) tryParseNote(lineIndex, start, end int) (int, bool, *Error) {
	runes := parser.prep.index.runes
	if !hasASCIIFoldPrefix(runes, start, "note") {
		return 0, false, nil
	}
	afterNote := start + 4
	if afterNote >= end || !isSpaceOrTab(runes[afterNote]) {
		return 0, false, nil
	}

	if err := scanLineForRawHTMLOrExternal(runes, start, end, parser.prep.index); err != nil {
		return 0, true, err
	}

	cursor := afterNote
	for cursor < end && isSpaceOrTab(runes[cursor]) {
		cursor++
	}

	// Floating note: `note "text" as N`
	if cursor < end && runes[cursor] == '"' {
		text, afterQuote, err := parseStateQuotedString(runes, cursor, end, parser.prep.index, parser.limits)
		if err != nil {
			return 0, true, err
		}
		asStart, asEnd := trimRuneBounds(runes, afterQuote, end)
		rest := string(runes[asStart:asEnd])
		if !strings.HasPrefix(strings.ToLower(rest), "as ") && !strings.HasPrefix(strings.ToLower(rest), "as\t") {
			return 0, true, newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), rest, "expected 'as <id>' in floating note")
		}
		targetStart, targetEnd := trimRuneBounds(runes, asStart+2, asEnd)
		targetID := string(runes[targetStart:targetEnd])
		if !isValidStateID(targetID) {
			return 0, true, newError(DiagnosticSyntaxError, parser.prep.index.span(asStart, asEnd), targetID, "invalid floating note identifier")
		}
		if err := validateIdentifier(targetID, parser.prep.index.span(targetStart, targetEnd), parser.limits, parser.prep.index); err != nil {
			return 0, true, err
		}
		parser.model.Notes = append(parser.model.Notes, StateNote{
			Target:   targetID,
			Text:     text,
			Floating: true,
			Span:     parser.prep.index.span(start, end),
		})
		return lineIndex + 1, true, nil
	}

	// Attached note: `note left of|right of <state> [: <text>]`
	var side string
	switch {
	case hasASCIIFoldPrefix(runes, cursor, "left of") && cursor+7 < end && isSpaceOrTab(runes[cursor+7]):
		side = "left"
		cursor += 7
	case hasASCIIFoldPrefix(runes, cursor, "right of") && cursor+8 < end && isSpaceOrTab(runes[cursor+8]):
		side = "right"
		cursor += 8
	default:
		return 0, true, newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "note", "expected 'left of', 'right of', or quoted floating note after 'note'")
	}

	for cursor < end && isSpaceOrTab(runes[cursor]) {
		cursor++
	}

	colonPos := -1
	for scan := cursor; scan < end; scan++ {
		if runes[scan] == ':' {
			colonPos = scan
			break
		}
	}

	if colonPos >= 0 {
		targetStart, targetEnd := trimRuneBounds(runes, cursor, colonPos)
		targetID := string(runes[targetStart:targetEnd])
		if !isValidStateID(targetID) {
			return 0, true, newError(DiagnosticSyntaxError, parser.prep.index.span(targetStart, targetEnd), targetID, "invalid note target state")
		}
		textStart, textEnd := trimRuneBounds(runes, colonPos+1, end)
		normalized, err := validateAndNormalizeText(string(runes[textStart:textEnd]), textStart, parser.prep.index, parser.limits)
		if err != nil {
			return 0, true, err
		}
		parser.model.Notes = append(parser.model.Notes, StateNote{
			Target: targetID,
			Side:   side,
			Text:   normalized,
			Span:   parser.prep.index.span(start, end),
		})
		return lineIndex + 1, true, nil
	}

	// Multiline note until `end note`.
	targetStart, targetEnd := trimRuneBounds(runes, cursor, end)
	targetID := string(runes[targetStart:targetEnd])
	if !isValidStateID(targetID) {
		return 0, true, newError(DiagnosticSyntaxError, parser.prep.index.span(targetStart, targetEnd), targetID, "invalid note target state")
	}

	var noteLines []string
	bodyStartOffset := end
	scanLine := lineIndex + 1
	foundEnd := false
	for scanLine < len(parser.prep.lines) {
		currentLine := parser.prep.lines[scanLine]
		trimmed := strings.TrimSpace(string(runes[currentLine.trimStart:currentLine.trimEnd]))
		if strings.EqualFold(trimmed, "end note") {
			foundEnd = true
			break
		}
		if len(noteLines) == 0 {
			bodyStartOffset = currentLine.trimStart
		}
		noteLines = append(noteLines, trimmed)
		scanLine++
	}
	if !foundEnd {
		return 0, true, newError(
			DiagnosticUnclosedBlock,
			parser.prep.index.span(start, start+4),
			"note",
			"unclosed multi-line note block (missing 'end note')",
		)
	}
	joined := strings.Join(noteLines, "\n")
	normalized, err := validateAndNormalizeText(joined, bodyStartOffset, parser.prep.index, parser.limits)
	if err != nil {
		return 0, true, err
	}
	endSpan := parser.prep.lines[scanLine].trimEnd
	parser.model.Notes = append(parser.model.Notes, StateNote{
		Target: targetID,
		Side:   side,
		Text:   normalized,
		Span:   parser.prep.index.span(start, endSpan),
	})
	return scanLine + 1, true, nil
}

func (parser *stateParser) parseStatementLine(start, end int) *Error {
	runes := parser.prep.index.runes

	// Leading keyword check for click before URL scan so click statements report forbidden_interaction.
	clickWordEnd := start
	for clickWordEnd < end && !isSpaceOrTab(runes[clickWordEnd]) && runes[clickWordEnd] != ':' && runes[clickWordEnd] != '{' {
		clickWordEnd++
	}
	if string(runes[start:clickWordEnd]) == "click" && clickWordEnd < end && isSpaceOrTab(runes[clickWordEnd]) {
		return newError(
			DiagnosticForbiddenInteraction,
			parser.prep.index.span(start, end),
			"click",
			"interactive click statements are not allowed",
		)
	}

	if err := scanLineForRawHTMLOrExternal(runes, start, end, parser.prep.index); err != nil {
		return err
	}

	// Standalone closing brace `}` of composite state.
	if end-start == 1 && runes[start] == '}' {
		return parser.closeComposite(start, end)
	}

	// Concurrency divider `--`.
	if end-start == 2 && runes[start] == '-' && runes[start+1] == '-' {
		return parser.handleConcurrencyDivider(start, end)
	}

	// accTitle: <text>
	if hasRunePrefix(runes, start, "accTitle") && isAccKeywordFollow(runes, start+len("accTitle")) {
		cursor := start + len("accTitle")
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		if cursor >= end || runes[cursor] != ':' {
			return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "accTitle", "expected ':' after accTitle")
		}
		cursor++
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		normalized, err := validateAndNormalizeText(string(runes[cursor:end]), cursor, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		parser.model.AccTitle = normalized
		return nil
	}

	// Leading keyword check.
	wordEnd := start
	for wordEnd < end && !isSpaceOrTab(runes[wordEnd]) && runes[wordEnd] != ':' && runes[wordEnd] != '{' {
		wordEnd++
	}
	firstWord := string(runes[start:wordEnd])
	hasSpaceAfter := wordEnd < end && isSpaceOrTab(runes[wordEnd])

	// `hide empty description`
	if firstWord == "hide" && hasSpaceAfter {
		rest := strings.Join(splitSpaceTab(string(runes[wordEnd:end])), " ")
		if strings.EqualFold(rest, "empty description") {
			parser.model.HideEmptyDescription = true
			return nil
		}
	}

	// Forbidden `click` statement.
	if firstWord == "click" && hasSpaceAfter {
		return newError(
			DiagnosticForbiddenInteraction,
			parser.prep.index.span(start, end),
			"click",
			"interactive click statements are not allowed",
		)
	}

	// ADR-15 embedded diagram block: `mermaid ... {`
	if firstWord == "mermaid" && hasSpaceAfter {
		for scan := wordEnd; scan < end; scan++ {
			if runes[scan] == '{' {
				return newError(
					DiagnosticUnsupportedFeature,
					parser.prep.index.span(start, wordEnd),
					"mermaid",
					"embedded mermaid diagram blocks are not supported",
				)
			}
		}
	}

	// `direction TB|BT|LR|RL`
	if firstWord == "direction" && hasSpaceAfter {
		dirStart, dirEnd := trimRuneBounds(runes, wordEnd, end)
		dirToken := string(runes[dirStart:dirEnd])
		direction, ok := normalizeStateDirection(dirToken)
		if !ok {
			return newError(
				DiagnosticInvalidDirection,
				parser.prep.index.span(dirStart, dirEnd),
				dirToken,
				"invalid state diagram direction "+quoteToken(dirToken),
			)
		}
		if len(parser.compositeStack) > 0 {
			top := parser.compositeStack[len(parser.compositeStack)-1]
			if top.regionIndex >= 0 {
				parser.model.Regions[top.regionIndex].Direction = direction
			} else if stateIdx, ok := parser.stateByID[top.stateID]; ok {
				parser.model.States[stateIdx].Direction = direction
			}
		} else {
			parser.model.Direction = direction
		}
		return nil
	}

	// `classDef`, `class`, `style`
	if firstWord == "classDef" && hasSpaceAfter {
		return parser.parseClassDef(start, wordEnd, end)
	}
	if firstWord == "class" && hasSpaceAfter {
		return parser.parseClassApply(start, wordEnd, end)
	}
	if firstWord == "style" && hasSpaceAfter {
		return parser.parseStyle(start, wordEnd, end)
	}

	// `state ...` declarations (composite, alias, fork/join/choice, bare state).
	if firstWord == "state" && hasSpaceAfter {
		return parser.parseStateDeclaration(start, wordEnd, end)
	}

	// Transition: `<from> --> <to> [: <label>]`
	if arrowPos, hasArrow := findStateTransitionArrow(runes, start, end); hasArrow {
		return parser.parseTransition(start, end, arrowPos)
	}

	// State description: `<id> : <desc>` (careful not to confuse with `<id>:::<class>`!).
	if colonPos := findSingleColon(runes, start, end); colonPos >= 0 {
		id, isStar, classes, idSpan, err := parseStateEndpoint(runes, start, colonPos, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		if isStar {
			return newError(DiagnosticSyntaxError, idSpan, "[*]", "cannot attach description to '[*]'")
		}
		descStart, descEnd := trimRuneBounds(runes, colonPos+1, end)
		normalized, textErr := validateAndNormalizeText(string(runes[descStart:descEnd]), descStart, parser.prep.index, parser.limits)
		if textErr != nil {
			return textErr
		}
		stateIdx, stateErr := parser.ensureState(id, StateKindPlain, idSpan, classes)
		if stateErr != nil {
			return stateErr
		}
		if normalized != "" {
			parser.model.States[stateIdx].Descriptions = append(parser.model.States[stateIdx].Descriptions, normalized)
		}
		return nil
	}

	// Standalone state declaration (with optional `:::class`).
	id, isStar, classes, idSpan, err := parseStateEndpoint(runes, start, end, parser.prep.index, parser.limits)
	if err != nil {
		return err
	}
	if isStar {
		return newError(DiagnosticSyntaxError, idSpan, "[*]", "standalone '[*]' is not a valid state statement")
	}
	_, stateErr := parser.ensureState(id, StateKindPlain, idSpan, classes)
	return stateErr
}

func findSingleColon(runes []rune, start, end int) int {
	for cursor := start; cursor < end; cursor++ {
		if runes[cursor] == ':' {
			if cursor+2 < end && runes[cursor+1] == ':' && runes[cursor+2] == ':' {
				cursor += 2
				continue
			}
			return cursor
		}
	}
	return -1
}

func (parser *stateParser) handleConcurrencyDivider(start, end int) *Error {
	if len(parser.compositeStack) == 0 {
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(start, end),
			"--",
			"concurrency divider '--' is only allowed inside a composite state",
		)
	}
	top := parser.compositeStack[len(parser.compositeStack)-1]
	span := parser.prep.index.span(start, end)
	if top.regionCount == 0 {
		// Create region1 for prior children and region2 for subsequent statements.
		region1ID := top.stateID + ":region1"
		parser.model.Regions = append(parser.model.Regions, StateRegion{
			ID:       region1ID,
			ParentID: top.stateID,
			Span:     top.openSpan,
		})
		for _, childIdx := range top.childIndices {
			if parser.model.States[childIdx].ParentID == top.stateID {
				parser.model.States[childIdx].ParentID = region1ID
			}
		}
		top.regionCount = 2
		region2ID := top.stateID + ":region2"
		parser.model.Regions = append(parser.model.Regions, StateRegion{
			ID:       region2ID,
			ParentID: top.stateID,
			Span:     span,
		})
		top.regionIndex = len(parser.model.Regions) - 1
		return nil
	}
	top.regionCount++
	regionID := top.stateID + ":region" + strconv.Itoa(top.regionCount)
	parser.model.Regions = append(parser.model.Regions, StateRegion{
		ID:       regionID,
		ParentID: top.stateID,
		Span:     span,
	})
	top.regionIndex = len(parser.model.Regions) - 1
	return nil
}

func (parser *stateParser) closeComposite(start, end int) *Error {
	if len(parser.compositeStack) == 0 {
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(start, end),
			"}",
			"unexpected '}' without matching composite state",
		)
	}
	parser.compositeStack = parser.compositeStack[:len(parser.compositeStack)-1]
	return nil
}

func (parser *stateParser) parseStateDeclaration(stmtStart, afterState, end int) *Error {
	runes := parser.prep.index.runes
	cursor := afterState
	for cursor < end && isSpaceOrTab(runes[cursor]) {
		cursor++
	}
	if cursor >= end {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "state", "expected state name or description after 'state'")
	}

	var description string
	hasDescription := false
	if runes[cursor] == '"' {
		parsedDesc, afterQuote, err := parseStateQuotedString(runes, cursor, end, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		description = parsedDesc
		hasDescription = true
		cursor = afterQuote
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		if !hasASCIIFoldPrefix(runes, cursor, "as") || cursor+2 >= end || !isSpaceOrTab(runes[cursor+2]) {
			return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "state", "expected 'as <id>' after state description")
		}
		cursor += 2
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
	}

	// Check for composite opening `{` (and optional inline `}` on same line).
	openBrace := -1
	for scan := cursor; scan < end; scan++ {
		if runes[scan] == '{' {
			openBrace = scan
			break
		}
	}

	if openBrace >= 0 {
		id, isStar, classes, idSpan, err := parseStateEndpoint(runes, cursor, openBrace, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		if isStar {
			return newError(DiagnosticSyntaxError, idSpan, "[*]", "composite state cannot be named '[*]'")
		}
		if len(parser.compositeStack)+1 > parser.limits.MaxNestingDepth {
			return newError(
				DiagnosticMaxDepthExceeded,
				parser.prep.index.span(stmtStart, openBrace+1),
				id,
				"composite state nesting exceeds maximum depth",
			)
		}
		stateIdx, stateErr := parser.ensureState(id, StateKindComposite, parser.prep.index.span(stmtStart, openBrace+1), classes)
		if stateErr != nil {
			return stateErr
		}
		if hasDescription {
			parser.model.States[stateIdx].Descriptions = append(parser.model.States[stateIdx].Descriptions, description)
		}
		frame := &stateCompositeFrame{
			stateID:     id,
			openSpan:    parser.prep.index.span(stmtStart, openBrace+1),
			regionIndex: -1,
		}
		parser.compositeStack = append(parser.compositeStack, frame)

		// Handle optional inline content after `{` on the same line (e.g. `state S { A --> B }`).
		afterBraceStart, afterBraceEnd := trimRuneBounds(runes, openBrace+1, end)
		if afterBraceStart < afterBraceEnd {
			closesOnSameLine := runes[afterBraceEnd-1] == '}'
			innerEnd := afterBraceEnd
			if closesOnSameLine {
				innerEnd--
			}
			innerStart, innerTrimEnd := trimRuneBounds(runes, afterBraceStart, innerEnd)
			if innerStart < innerTrimEnd {
				if err := parser.parseStatementLine(innerStart, innerTrimEnd); err != nil {
					return err
				}
			}
			if closesOnSameLine {
				if err := parser.closeComposite(afterBraceEnd-1, afterBraceEnd); err != nil {
					return err
				}
			}
		}
		return nil
	}

	// Check for pseudo-state stereotype `<<fork>>`/`<<join>>`/`<<choice>>` or `[[fork]]`/`[[join]]`/`[[choice]]`.
	rest := strings.TrimSpace(string(runes[cursor:end]))
	kind := StateKindPlain
	idPartEnd := end
	for _, stereo := range []struct {
		suffix string
		kind   StateKind
	}{
		{"<<fork>>", StateKindFork},
		{"<<join>>", StateKindJoin},
		{"<<choice>>", StateKindChoice},
		{"[[fork]]", StateKindFork},
		{"[[join]]", StateKindJoin},
		{"[[choice]]", StateKindChoice},
	} {
		if strings.HasSuffix(strings.ToLower(rest), stereo.suffix) {
			kind = stereo.kind
			idPartEnd = end - len(stereo.suffix)
			break
		}
	}

	id, isStar, classes, idSpan, err := parseStateEndpoint(runes, cursor, idPartEnd, parser.prep.index, parser.limits)
	if err != nil {
		return err
	}
	if isStar {
		return newError(DiagnosticSyntaxError, idSpan, "[*]", "cannot redeclare '[*]' with 'state'")
	}
	stateIdx, stateErr := parser.ensureState(id, kind, parser.prep.index.span(stmtStart, end), classes)
	if stateErr != nil {
		return stateErr
	}
	if hasDescription {
		parser.model.States[stateIdx].Descriptions = append(parser.model.States[stateIdx].Descriptions, description)
	}
	return nil
}

func (parser *stateParser) parseTransition(start, end, arrowPos int) *Error {
	runes := parser.prep.index.runes

	fromID, fromIsStar, fromClasses, fromSpan, fromErr := parseStateEndpoint(runes, start, arrowPos, parser.prep.index, parser.limits)
	if fromErr != nil {
		return fromErr
	}

	afterArrow := arrowPos + 3
	colonPos := findSingleColon(runes, afterArrow, end)
	toLimit := end
	if colonPos >= 0 {
		toLimit = colonPos
	}

	toID, toIsStar, toClasses, toSpan, toErr := parseStateEndpoint(runes, afterArrow, toLimit, parser.prep.index, parser.limits)
	if toErr != nil {
		return toErr
	}

	var label string
	if colonPos >= 0 {
		labelStart, labelEnd := trimRuneBounds(runes, colonPos+1, end)
		normalized, err := validateAndNormalizeText(string(runes[labelStart:labelEnd]), labelStart, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		label = strings.TrimSpace(normalized)
	}

	scope := parser.currentScope()
	resolvedFrom := fromID
	fromDisplay := fromID
	if fromIsStar {
		resolvedFrom = scope + "_start"
		fromDisplay = "[*]"
		if _, err := parser.ensureState(resolvedFrom, StateKindStart, fromSpan, nil); err != nil {
			return err
		}
	} else {
		if _, err := parser.ensureState(resolvedFrom, StateKindPlain, fromSpan, fromClasses); err != nil {
			return err
		}
	}

	resolvedTo := toID
	toDisplay := toID
	if toIsStar {
		resolvedTo = scope + "_end"
		toDisplay = "[*]"
		if _, err := parser.ensureState(resolvedTo, StateKindEnd, toSpan, nil); err != nil {
			return err
		}
	} else {
		if _, err := parser.ensureState(resolvedTo, StateKindPlain, toSpan, toClasses); err != nil {
			return err
		}
	}

	stmtSpan := parser.prep.index.span(start, end)
	if len(parser.model.Transitions)+1 > parser.limits.MaxEdges {
		return newError(
			DiagnosticTooManyEdges,
			stmtSpan,
			"",
			"state diagram exceeds maximum transition count",
		)
	}

	selector := stateTransitionSelector(fromDisplay, toDisplay, label)
	parser.model.Transitions = append(parser.model.Transitions, StateTransition{
		Selector:    selector,
		From:        resolvedFrom,
		To:          resolvedTo,
		FromDisplay: fromDisplay,
		ToDisplay:   toDisplay,
		Label:       label,
		Span:        stmtSpan,
	})
	return nil
}

func (parser *stateParser) parseClassDef(start, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	argStart, argEnd := trimRuneBounds(runes, afterKeyword, end)
	spaceOffset := indexSpaceOrTab(runes, argStart, argEnd)
	if spaceOffset < 0 {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "classDef", "expected class name and CSS styles in classDef")
	}
	idStart, idEnd := trimUnicodeSpaceBounds(runes, argStart, spaceOffset)
	if idStart >= idEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "classDef", "expected class name and CSS styles in classDef")
	}
	id := string(runes[idStart:idEnd])
	if err := validateIdentifier(id, parser.prep.index.span(idStart, idEnd), parser.limits, parser.prep.index); err != nil {
		return err
	}
	stylesStart, stylesEnd := trimUnicodeSpaceBounds(runes, spaceOffset+1, argEnd)
	stylesPart := string(runes[stylesStart:stylesEnd])
	if err := validateStylePayload(stylesPart, stylesStart, parser.prep.index, parser.limits); err != nil {
		return err
	}
	parser.model.Classes = append(parser.model.Classes, StateClassDef{
		ID:     id,
		Styles: splitStyleList(stylesPart),
		Span:   parser.prep.index.span(start, end),
	})
	return nil
}

func (parser *stateParser) parseClassApply(start, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	argStart, argEnd := trimRuneBounds(runes, afterKeyword, end)
	fields := splitSpaceTabSpans(runes, argStart, argEnd)
	if len(fields) < 2 {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "class", "expected state list and class name in class statement")
	}
	classField := fields[1]
	className := classField.text
	if err := validateIdentifier(className, parser.prep.index.span(classField.start, classField.end), parser.limits, parser.prep.index); err != nil {
		return err
	}
	for stateID := range strings.SplitSeq(fields[0].text, ",") {
		trimmed := strings.TrimSpace(stateID)
		if idx, ok := parser.stateByID[trimmed]; ok {
			if !slices.Contains(parser.model.States[idx].Classes, className) {
				parser.model.States[idx].Classes = append(parser.model.States[idx].Classes, className)
			}
		}
	}
	return nil
}

func (parser *stateParser) parseStyle(start, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	argStart, argEnd := trimRuneBounds(runes, afterKeyword, end)
	spaceOffset := indexSpaceOrTab(runes, argStart, argEnd)
	if spaceOffset < 0 {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "style", "expected state ID and CSS styles in style statement")
	}
	idStart, idEnd := trimUnicodeSpaceBounds(runes, argStart, spaceOffset)
	if idStart >= idEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "style", "expected state ID and CSS styles in style statement")
	}
	id := string(runes[idStart:idEnd])
	if err := validateIdentifier(id, parser.prep.index.span(idStart, idEnd), parser.limits, parser.prep.index); err != nil {
		return err
	}
	stylesStart, stylesEnd := trimUnicodeSpaceBounds(runes, spaceOffset+1, argEnd)
	stylesPart := string(runes[stylesStart:stylesEnd])
	if err := validateStylePayload(stylesPart, stylesStart, parser.prep.index, parser.limits); err != nil {
		return err
	}
	if idx, ok := parser.stateByID[id]; ok {
		parser.model.States[idx].Styles = append(parser.model.States[idx].Styles, splitStyleList(stylesPart)...)
	}
	return nil
}
