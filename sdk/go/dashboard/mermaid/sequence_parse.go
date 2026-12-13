// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"strconv"
	"strings"
)

type sequenceBlockKind int

const (
	seqBlockBox sequenceBlockKind = iota + 1
	seqBlockRect
	seqBlockFragment
)

type sequenceBlockFrame struct {
	kind     sequenceBlockKind
	openSpan Span
	boxIndex int
	rect     *SequenceRect
	fragment *SequenceFragment
}

type pendingObserveAnnotation struct {
	id   string
	span Span
	raw  string
}

type sequenceParser struct {
	prep           preprocessedSource
	limits         Limits
	model          *SequenceModel
	targets        *targetInventoryBuilder
	participantIdx map[string]int
	blockStack     []*sequenceBlockFrame
	pendingObserve *pendingObserveAnnotation
	messageCount   int
}

func parseSequence(prep preprocessedSource, headerEnd int, limits Limits) (*SequenceModel, TargetInventory, *Error) {
	// Reject any %% observe-id: appearing before the sequenceDiagram header.
	for lineIndex := 0; lineIndex < prep.headerLine; lineIndex++ {
		if prep.lines[lineIndex].isObserveID {
			line := prep.lines[lineIndex]
			return nil, TargetInventory{}, newError(
				DiagnosticMisplacedObserveID,
				line.observeSpan,
				string(prep.index.runes[line.trimStart:line.trimEnd]),
				"%% observe-id: cannot appear before sequenceDiagram header",
			)
		}
	}

	parser := &sequenceParser{
		prep:           prep,
		limits:         limits,
		model:          &SequenceModel{},
		targets:        newTargetInventoryBuilder(),
		participantIdx: make(map[string]int),
	}

	runes := prep.index.runes
	headerLine := prep.lines[prep.headerLine]
	headerCodeEnd := stripInlineComment(runes, headerEnd, headerLine.trimEnd)
	headerParts := splitSequenceStatementsOnLine(runes, headerEnd, headerCodeEnd)
	for _, part := range headerParts {
		if err := parser.parseStatement(part.start, part.end); err != nil {
			return nil, TargetInventory{}, err
		}
	}

	lineIndex := prep.headerLine + 1
	for lineIndex < len(prep.lines) {
		line := prep.lines[lineIndex]
		if line.trimStart >= line.trimEnd {
			lineIndex++
			continue
		}
		if line.isComment {
			if line.isObserveID {
				if err := parser.handleObserveIDComment(line); err != nil {
					return nil, TargetInventory{}, err
				}
			}
			lineIndex++
			continue
		}

		codeEnd := stripInlineComment(runes, line.trimStart, line.trimEnd)
		for codeEnd > line.trimStart && isSpaceOrTab(runes[codeEnd-1]) {
			codeEnd--
		}
		if codeEnd <= line.trimStart {
			lineIndex++
			continue
		}

		// Check multiline accDescr { ... }.
		if hasRunePrefix(runes, line.trimStart, "accDescr") && isAccKeywordFollow(runes, line.trimStart+len("accDescr")) {
			if err := parser.rejectPendingObserveID("accDescr"); err != nil {
				return nil, TargetInventory{}, err
			}
			nextLine, err := parser.parseAccDescr(lineIndex, line.trimStart, codeEnd)
			if err != nil {
				return nil, TargetInventory{}, err
			}
			lineIndex = nextLine
			continue
		}

		parts := splitSequenceStatementsOnLine(runes, line.trimStart, codeEnd)
		for _, part := range parts {
			if err := parser.parseStatement(part.start, part.end); err != nil {
				return nil, TargetInventory{}, err
			}
		}
		lineIndex++
	}

	if parser.pendingObserve != nil {
		return nil, TargetInventory{}, newError(
			DiagnosticDanglingObserveID,
			parser.pendingObserve.span,
			parser.pendingObserve.raw,
			"dangling %% observe-id: annotation at end of diagram",
		)
	}

	if len(parser.blockStack) > 0 {
		openFrame := parser.blockStack[len(parser.blockStack)-1]
		return nil, TargetInventory{}, newError(
			DiagnosticUnclosedBlock,
			openFrame.openSpan,
			"",
			"unclosed block in sequence diagram",
		)
	}

	return parser.model, parser.targets.build(), nil
}

func (parser *sequenceParser) handleObserveIDComment(line sourceLine) *Error {
	raw := string(parser.prep.index.runes[line.trimStart:line.trimEnd])
	if parser.pendingObserve != nil {
		return newError(
			DiagnosticMisplacedObserveID,
			parser.pendingObserve.span,
			parser.pendingObserve.raw,
			"consecutive %% observe-id: annotations without an intervening message",
		)
	}
	if !isValidObserveID(line.observeValue) {
		return newError(
			DiagnosticInvalidObserveID,
			line.observeSpan,
			raw,
			"invalid %% observe-id: value "+quoteToken(line.observeValue),
		)
	}
	if err := validateIdentifier(line.observeValue, line.observeSpan, parser.limits, parser.prep.index); err != nil {
		return err
	}
	parser.pendingObserve = &pendingObserveAnnotation{
		id:   line.observeValue,
		span: line.observeSpan,
		raw:  raw,
	}
	return nil
}

func (parser *sequenceParser) rejectPendingObserveID(statementName string) *Error {
	if parser.pendingObserve == nil {
		return nil
	}
	pending := parser.pendingObserve
	parser.pendingObserve = nil
	return newError(
		DiagnosticMisplacedObserveID,
		pending.span,
		pending.raw,
		"%% observe-id: must immediately precede a message, not "+statementName,
	)
}

func (parser *sequenceParser) appendStatement(stmt SequenceStatement) {
	if len(parser.blockStack) == 0 {
		parser.model.Statements = append(parser.model.Statements, stmt)
		return
	}
	top := parser.blockStack[len(parser.blockStack)-1]
	switch top.kind {
	case seqBlockRect:
		top.rect.Statements = append(top.rect.Statements, stmt)
	case seqBlockFragment:
		sectionIdx := len(top.fragment.Sections) - 1
		top.fragment.Sections[sectionIdx].Statements = append(top.fragment.Sections[sectionIdx].Statements, stmt)
	default:
		// Inside box: statements still append to enclosing non-box scope.
		for index := len(parser.blockStack) - 2; index >= 0; index-- {
			frame := parser.blockStack[index]
			if frame.kind == seqBlockRect {
				frame.rect.Statements = append(frame.rect.Statements, stmt)
				return
			}
			if frame.kind == seqBlockFragment {
				sectionIdx := len(frame.fragment.Sections) - 1
				frame.fragment.Sections[sectionIdx].Statements = append(frame.fragment.Sections[sectionIdx].Statements, stmt)
				return
			}
		}
		parser.model.Statements = append(parser.model.Statements, stmt)
	}
}

func (parser *sequenceParser) activeBoxIndex() *int {
	for index := len(parser.blockStack) - 1; index >= 0; index-- {
		if parser.blockStack[index].kind == seqBlockBox {
			boxIndex := parser.blockStack[index].boxIndex
			return &boxIndex
		}
	}
	return nil
}

func (parser *sequenceParser) parseAccDescr(lineIndex, start, codeEnd int) (int, *Error) {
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
		raw := string(runes[cursor:codeEnd])
		normalized, err := validateAndNormalizeText(raw, cursor, parser.prep.index, parser.limits)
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

func (parser *sequenceParser) parseStatement(start, end int) *Error {
	runes := parser.prep.index.runes

	// Extract leading keyword (before whitespace or ':').
	wordEnd := start
	for wordEnd < end && !isSpaceOrTab(runes[wordEnd]) && runes[wordEnd] != ':' {
		wordEnd++
	}
	firstWord := string(runes[start:wordEnd])
	firstLower := strings.ToLower(firstWord)

	// Forbidden interactive actor menus: link, links, properties, details (check before URL scan).
	if isSequenceMenuKeyword(firstLower) && wordEnd < end && isSpaceOrTab(runes[wordEnd]) {
		if _, hasArrow := findSequenceArrow(runes, start, end); !hasArrow {
			return newError(
				DiagnosticForbiddenInteraction,
				parser.prep.index.span(start, end),
				firstWord,
				"sequence actor menu statement "+quoteToken(firstWord)+" is not allowed",
			)
		}
	}

	if err := scanLineForRawHTMLOrExternal(runes, start, end, parser.prep.index); err != nil {
		return err
	}

	// accTitle: <text>
	if hasRunePrefix(runes, start, "accTitle") && isAccKeywordFollow(runes, start+len("accTitle")) {
		if err := parser.rejectPendingObserveID("accTitle"); err != nil {
			return err
		}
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

	// title <text> or title: <text>
	if firstLower == "title" && (wordEnd == end || isSpaceOrTab(runes[wordEnd]) || runes[wordEnd] == ':') {
		if err := parser.rejectPendingObserveID("title"); err != nil {
			return err
		}
		cursor := wordEnd
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
		if cursor < end && runes[cursor] == ':' {
			cursor++
			for cursor < end && isSpaceOrTab(runes[cursor]) {
				cursor++
			}
		}
		normalized, err := validateAndNormalizeText(string(runes[cursor:end]), cursor, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		parser.model.Title = normalized
		return nil
	}

	// Check if this statement is a message (contains an official sequence arrow before ':').
	if arrowMatch, hasArrow := findSequenceArrow(runes, start, end); hasArrow {
		// Ensure it's not a participant/note/fragment keyword that happens to have an arrow inside its label!
		if !isSequenceNonMessagePrefix(firstLower, wordEnd < end && isSpaceOrTab(runes[wordEnd])) {
			return parser.parseMessage(start, end, arrowMatch)
		}
	}

	// Any remaining statement is non-message -> reject any pending %% observe-id:.
	if err := parser.rejectPendingObserveID(firstWord); err != nil {
		return err
	}

	// Standalone `end`.
	if firstLower == "end" && wordEnd == end {
		return parser.parseBlockEnd(start, end)
	}

	// Fragment branch keywords: else, and, option.
	switch firstLower {
	case "else", "and", "option":
		return parser.parseFragmentBranch(firstLower, start, wordEnd, end)
	}

	// Fragment openers: loop, alt, opt, par, par_over, critical, break.
	switch firstLower {
	case "loop", "alt", "opt", "par", "par_over", "critical", "break":
		return parser.parseFragmentOpen(firstLower, start, wordEnd, end)
	}

	// rect <color>
	if firstLower == "rect" {
		return parser.parseRectOpen(start, wordEnd, end)
	}

	// box [color] [label]
	if firstLower == "box" {
		return parser.parseBoxOpen(start, wordEnd, end)
	}

	// autonumber [off | start [step]]
	if firstLower == "autonumber" {
		return parser.parseAutonumber(start, wordEnd, end)
	}

	// activate / deactivate
	if (firstLower == "activate" || firstLower == "deactivate") && wordEnd < end && isSpaceOrTab(runes[wordEnd]) {
		return parser.parseActivation(firstLower == "activate", start, wordEnd, end)
	}

	// Note left of|right of|over ...
	if firstLower == "note" && wordEnd < end && isSpaceOrTab(runes[wordEnd]) {
		return parser.parseNote(start, wordEnd, end)
	}

	// create participant/actor/...
	if firstLower == "create" && wordEnd < end && isSpaceOrTab(runes[wordEnd]) {
		restStart := wordEnd
		for restStart < end && isSpaceOrTab(runes[restStart]) {
			restStart++
		}
		kindEnd := restStart
		for kindEnd < end && !isSpaceOrTab(runes[kindEnd]) {
			kindEnd++
		}
		kindWord := string(runes[restStart:kindEnd])
		kind, ok := parseSequenceParticipantKind(kindWord)
		if !ok {
			return newError(
				DiagnosticSyntaxError,
				parser.prep.index.span(restStart, kindEnd),
				kindWord,
				"expected participant kind after 'create'",
			)
		}
		return parser.parseParticipantDeclaration(kind, true, start, kindEnd, end)
	}

	// destroy <id>
	if firstLower == "destroy" && wordEnd < end && isSpaceOrTab(runes[wordEnd]) {
		return parser.parseDestroy(start, wordEnd, end)
	}

	// All 8 participant declaration kinds.
	if kind, ok := parseSequenceParticipantKind(firstWord); ok && wordEnd < end && isSpaceOrTab(runes[wordEnd]) {
		return parser.parseParticipantDeclaration(kind, false, start, wordEnd, end)
	}

	return newError(
		DiagnosticSyntaxError,
		parser.prep.index.span(start, end),
		string(runes[start:end]),
		"invalid sequence diagram statement",
	)
}

func isSequenceNonMessagePrefix(wordLower string, followedBySpace bool) bool {
	if !followedBySpace {
		return false
	}
	switch wordLower {
	case "participant", "actor", "boundary", "control", "entity", "database", "collections", "queue",
		"create", "destroy", "box", "rect", "note", "loop", "alt", "else", "opt", "par", "par_over",
		"and", "critical", "option", "break", "activate", "deactivate", "autonumber",
		"link", "links", "properties", "details":
		return true
	default:
		return false
	}
}

func (parser *sequenceParser) ensureParticipant(id string, idSpan Span, stmtSpan Span, kind SequenceParticipantKind, explicitKind bool, label string, explicitLabel bool, created bool, destroyed bool) *Error {
	if err := validateIdentifier(id, idSpan, parser.limits, parser.prep.index); err != nil {
		return err
	}
	if existingIdx, exists := parser.participantIdx[id]; exists {
		existing := &parser.model.Participants[existingIdx]
		if explicitKind {
			existing.Kind = kind
		}
		if explicitLabel {
			existing.Label = label
		}
		if created {
			existing.Created = true
		}
		if destroyed {
			existing.Destroyed = true
		}
		if existing.BoxIndex == nil {
			if boxIdx := parser.activeBoxIndex(); boxIdx != nil {
				existing.BoxIndex = boxIdx
				parser.model.Boxes[*boxIdx].ParticipantIDs = append(parser.model.Boxes[*boxIdx].ParticipantIDs, id)
			}
		}
		return nil
	}

	if len(parser.model.Participants)+1 > parser.limits.MaxNodes {
		return newError(
			DiagnosticTooManyNodes,
			stmtSpan,
			id,
			"sequence diagram exceeds maximum participant count",
		)
	}

	if err := parser.targets.addUnique(id, TargetSequenceParticipant, stmtSpan); err != nil {
		return err
	}

	resolvedLabel := id
	if explicitLabel {
		resolvedLabel = label
	}
	boxIdx := parser.activeBoxIndex()
	participant := SequenceParticipant{
		ID:        id,
		Label:     resolvedLabel,
		Kind:      kind,
		BoxIndex:  boxIdx,
		Created:   created,
		Destroyed: destroyed,
		Span:      stmtSpan,
	}
	parser.model.Participants = append(parser.model.Participants, participant)
	parser.participantIdx[id] = len(parser.model.Participants) - 1
	if boxIdx != nil {
		parser.model.Boxes[*boxIdx].ParticipantIDs = append(parser.model.Boxes[*boxIdx].ParticipantIDs, id)
	}
	return nil
}

func (parser *sequenceParser) parseParticipantDeclaration(kind SequenceParticipantKind, created bool, stmtStart, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	cursor := afterKeyword
	for cursor < end && isSpaceOrTab(runes[cursor]) {
		cursor++
	}
	if cursor >= end {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "", "expected participant identifier")
	}

	// Find ` as ` alias separator (outside `@{...}`).
	aliasPos := findSequenceAliasKeyword(runes, cursor, end)
	idSectionEnd := end
	if aliasPos >= 0 {
		idSectionEnd = aliasPos
	}

	// Check for optional `@{ ... }` metadata on participant ID.
	metaPos := -1
	for scan := cursor; scan+1 < idSectionEnd; scan++ {
		if runes[scan] == '@' && runes[scan+1] == '{' {
			metaPos = scan
			break
		}
	}

	idEnd := idSectionEnd
	if metaPos >= 0 {
		idEnd = metaPos
	}
	idStart, idTrimEnd := trimRuneBounds(runes, cursor, idEnd)
	if idStart >= idTrimEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "", "expected participant identifier")
	}
	id := string(runes[idStart:idTrimEnd])

	if metaPos >= 0 {
		overrideKind, err := parser.parseParticipantMetadata(metaPos, idSectionEnd)
		if err != nil {
			return err
		}
		if overrideKind != "" {
			kind = overrideKind
		}
	}

	label := id
	explicitLabel := false
	if aliasPos >= 0 {
		labelStart, labelEnd := trimRuneBounds(runes, aliasPos+4, end)
		rawLabel := string(runes[labelStart:labelEnd])
		if rawLabel == "" {
			return newError(DiagnosticSyntaxError, parser.prep.index.span(aliasPos, end), "as", "expected participant label after 'as'")
		}
		normalized, err := validateAndNormalizeText(rawLabel, labelStart, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		label = normalized
		explicitLabel = true
	}

	idSpan := parser.prep.index.span(idStart, idTrimEnd)
	stmtSpan := parser.prep.index.span(stmtStart, end)
	return parser.ensureParticipant(id, idSpan, stmtSpan, kind, true, label, explicitLabel, created, false)
}

func (parser *sequenceParser) parseParticipantMetadata(metaStart, limit int) (SequenceParticipantKind, *Error) {
	runes := parser.prep.index.runes
	closePos := -1
	inQuote := false
	for scan := metaStart + 2; scan < limit; scan++ {
		ch := runes[scan]
		if inQuote {
			if ch == '\\' && scan+1 < limit {
				scan++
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
		if ch == '}' {
			closePos = scan
			break
		}
	}
	if closePos < 0 {
		return "", newError(
			DiagnosticUnclosedString,
			parser.prep.index.span(metaStart, metaStart+2),
			"@{",
			"unclosed participant metadata block '@{'",
		)
	}

	inner := string(runes[metaStart+2 : closePos])
	// Validate text inside metadata for security (HTML/URLs/length).
	if _, err := validateAndNormalizeText(inner, metaStart+2, parser.prep.index, parser.limits); err != nil {
		return "", err
	}

	// Parse comma-separated key: value pairs inside @{ ... }.
	var overrideKind SequenceParticipantKind
	for entry := range strings.SplitSeq(inner, ",") {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		rawKey, rawVal, found := strings.Cut(trimmed, ":")
		if !found {
			return "", newError(
				DiagnosticSyntaxError,
				parser.prep.index.span(metaStart, closePos+1),
				trimmed,
				"invalid participant metadata entry",
			)
		}
		key := strings.Trim(strings.TrimSpace(rawKey), `"'`)
		val := strings.Trim(strings.TrimSpace(rawVal), `"'`)
		if strings.EqualFold(key, "img") {
			return "", newError(
				DiagnosticForbiddenExternalResource,
				parser.prep.index.span(metaStart, closePos+1),
				"img",
				"external image metadata 'img' is not allowed",
			)
		}
		if strings.EqualFold(key, "type") {
			parsedKind, ok := parseSequenceParticipantKind(val)
			if !ok {
				return "", newError(
					DiagnosticSyntaxError,
					parser.prep.index.span(metaStart, closePos+1),
					val,
					"unknown sequence participant type "+quoteToken(val),
				)
			}
			overrideKind = parsedKind
		}
	}
	return overrideKind, nil
}

func findSequenceAliasKeyword(runes []rune, start, end int) int {
	braceDepth := 0
	for scan := start; scan+4 <= end; scan++ {
		if runes[scan] == '{' {
			braceDepth++
			continue
		}
		if runes[scan] == '}' && braceDepth > 0 {
			braceDepth--
			continue
		}
		if braceDepth == 0 &&
			isSpaceOrTab(runes[scan]) &&
			(runes[scan+1] == 'a' || runes[scan+1] == 'A') &&
			(runes[scan+2] == 's' || runes[scan+2] == 'S') &&
			isSpaceOrTab(runes[scan+3]) {
			return scan
		}
	}
	return -1
}

func (parser *sequenceParser) parseDestroy(stmtStart, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	idStart, idEnd := trimRuneBounds(runes, afterKeyword, end)
	if idStart >= idEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "destroy", "expected participant identifier after 'destroy'")
	}
	id := string(runes[idStart:idEnd])
	return parser.ensureParticipant(id, parser.prep.index.span(idStart, idEnd), parser.prep.index.span(stmtStart, end), SequenceParticipantDefault, false, "", false, false, true)
}

func (parser *sequenceParser) parseMessage(start, end int, arrow sequenceArrowMatch) *Error {
	runes := parser.prep.index.runes

	// Parse sender before arrow, handling optional trailing `()` central connection.
	senderStart, senderEnd := trimRuneBounds(runes, start, arrow.arrowStart)
	centralConnection := false
	if senderEnd-senderStart >= 2 && runes[senderEnd-2] == '(' && runes[senderEnd-1] == ')' {
		centralConnection = true
		senderStart, senderEnd = trimRuneBounds(runes, senderStart, senderEnd-2)
	}
	if senderStart >= senderEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(start, end), "", "missing sender participant in sequence message")
	}
	fromID := string(runes[senderStart:senderEnd])

	// Parse optional `+`/`-` activation shorthand and optional `()` right after arrow.
	cursor := arrow.arrowEnd
	activateTarget := false
	deactivateSource := false
	if cursor < end {
		switch runes[cursor] {
		case '+':
			activateTarget = true
			cursor++
		case '-':
			deactivateSource = true
			cursor++
		}
	}
	for cursor < end && isSpaceOrTab(runes[cursor]) {
		cursor++
	}
	if cursor+1 < end && runes[cursor] == '(' && runes[cursor+1] == ')' {
		centralConnection = true
		cursor += 2
		for cursor < end && isSpaceOrTab(runes[cursor]) {
			cursor++
		}
	}

	// Find ':' separating receiver from message text.
	colonPos := -1
	for scan := cursor; scan < end; scan++ {
		if runes[scan] == ':' {
			colonPos = scan
			break
		}
	}
	if colonPos < 0 {
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(start, end),
			string(runes[start:end]),
			"expected ':' in sequence message",
		)
	}

	receiverStart, receiverEnd := trimRuneBounds(runes, cursor, colonPos)
	if receiverStart >= receiverEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(cursor, colonPos), "", "missing receiver participant in sequence message")
	}
	toID := string(runes[receiverStart:receiverEnd])

	textStart, textEnd := trimRuneBounds(runes, colonPos+1, end)
	normalizedText, err := validateAndNormalizeText(string(runes[textStart:textEnd]), textStart, parser.prep.index, parser.limits)
	if err != nil {
		return err
	}

	// Register implicit participants in source order.
	fromSpan := parser.prep.index.span(senderStart, senderEnd)
	if err := parser.ensureParticipant(fromID, fromSpan, fromSpan, SequenceParticipantDefault, false, "", false, false, false); err != nil {
		return err
	}
	toSpan := parser.prep.index.span(receiverStart, receiverEnd)
	if err := parser.ensureParticipant(toID, toSpan, toSpan, SequenceParticipantDefault, false, "", false, false, false); err != nil {
		return err
	}

	stmtSpan := parser.prep.index.span(start, end)
	if parser.messageCount+1 > parser.limits.MaxEdges {
		return newError(
			DiagnosticTooManyEdges,
			stmtSpan,
			"",
			"sequence diagram exceeds maximum message count",
		)
	}
	parser.messageCount++

	observeID := ""
	if parser.pendingObserve != nil {
		pending := parser.pendingObserve
		parser.pendingObserve = nil
		observeID = pending.id
		if err := parser.targets.addUnique(observeID, TargetSequenceMessage, stmtSpan); err != nil {
			return newError(
				DiagnosticDuplicateTargetID,
				pending.span,
				observeID,
				err.Message,
			)
		}
	}

	parser.appendStatement(SequenceStatement{
		Message: &SequenceMessage{
			ObserveID:         observeID,
			From:              fromID,
			To:                toID,
			Arrow:             arrow.kind,
			Text:              normalizedText,
			ActivateTarget:    activateTarget,
			DeactivateSource:  deactivateSource,
			CentralConnection: centralConnection,
			Span:              stmtSpan,
		},
	})
	return nil
}

func (parser *sequenceParser) parseNote(stmtStart, afterNote, end int) *Error {
	runes := parser.prep.index.runes
	cursor := afterNote
	for cursor < end && isSpaceOrTab(runes[cursor]) {
		cursor++
	}

	var placement string
	switch {
	case hasASCIIFoldPrefix(runes, cursor, "left of") && cursor+7 < end && isSpaceOrTab(runes[cursor+7]):
		placement = "left"
		cursor += 7
	case hasASCIIFoldPrefix(runes, cursor, "right of") && cursor+8 < end && isSpaceOrTab(runes[cursor+8]):
		placement = "right"
		cursor += 8
	case hasASCIIFoldPrefix(runes, cursor, "over") && cursor+4 < end && isSpaceOrTab(runes[cursor+4]):
		placement = "over"
		cursor += 4
	default:
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(stmtStart, end),
			"Note",
			"expected 'left of', 'right of', or 'over' after Note",
		)
	}

	colonPos := -1
	for scan := cursor; scan < end; scan++ {
		if runes[scan] == ':' {
			colonPos = scan
			break
		}
	}
	if colonPos < 0 {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "Note", "expected ':' in Note statement")
	}

	participantsRaw := string(runes[cursor:colonPos])
	participants := make([]string, 0, 2)
	segStart := cursor
	for scan := cursor; scan <= colonPos; scan++ {
		if scan == colonPos || runes[scan] == ',' {
			nameStart, nameEnd := trimRuneBounds(runes, segStart, scan)
			if nameStart < nameEnd {
				name := string(runes[nameStart:nameEnd])
				nameSpan := parser.prep.index.span(nameStart, nameEnd)
				if err := parser.ensureParticipant(name, nameSpan, parser.prep.index.span(cursor, colonPos), SequenceParticipantDefault, false, "", false, false, false); err != nil {
					return err
				}
				participants = append(participants, name)
			}
			segStart = scan + 1
		}
	}
	if len(participants) == 0 || (placement != "over" && len(participants) > 1) || len(participants) > 2 {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(cursor, colonPos), participantsRaw, "invalid participant target list in Note statement")
	}

	textStart, textEnd := trimRuneBounds(runes, colonPos+1, end)
	normalized, err := validateAndNormalizeText(string(runes[textStart:textEnd]), textStart, parser.prep.index, parser.limits)
	if err != nil {
		return err
	}

	parser.appendStatement(SequenceStatement{
		Note: &SequenceNote{
			Placement:    placement,
			Participants: participants,
			Text:         normalized,
			Span:         parser.prep.index.span(stmtStart, end),
		},
	})
	return nil
}

func (parser *sequenceParser) parseActivation(active bool, stmtStart, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	idStart, idEnd := trimRuneBounds(runes, afterKeyword, end)
	if idStart >= idEnd {
		return newError(DiagnosticSyntaxError, parser.prep.index.span(stmtStart, end), "", "expected participant identifier")
	}
	id := string(runes[idStart:idEnd])
	idSpan := parser.prep.index.span(idStart, idEnd)
	if err := parser.ensureParticipant(id, idSpan, idSpan, SequenceParticipantDefault, false, "", false, false, false); err != nil {
		return err
	}
	parser.appendStatement(SequenceStatement{
		Activation: &SequenceActivation{
			Active:      active,
			Participant: id,
			Span:        parser.prep.index.span(stmtStart, end),
		},
	})
	return nil
}

func (parser *sequenceParser) parseAutonumber(stmtStart, afterKeyword, end int) *Error {
	runes := parser.prep.index.runes
	argStart, argEnd := trimRuneBounds(runes, afterKeyword, end)
	stmtSpan := parser.prep.index.span(stmtStart, end)
	if argStart >= argEnd {
		parser.appendStatement(SequenceStatement{
			Autonumber: &SequenceAutonumber{Visible: true, Span: stmtSpan},
		})
		return nil
	}
	args := splitSpaceTab(string(runes[argStart:argEnd]))
	if len(args) == 0 {
		parser.appendStatement(SequenceStatement{
			Autonumber: &SequenceAutonumber{Visible: true, Span: stmtSpan},
		})
		return nil
	}
	if len(args) == 1 && strings.EqualFold(args[0], "off") {
		parser.appendStatement(SequenceStatement{
			Autonumber: &SequenceAutonumber{Visible: false, Span: stmtSpan},
		})
		return nil
	}
	if len(args) > 2 {
		return newError(DiagnosticSyntaxError, stmtSpan, strings.Join(args, " "), "too many arguments for autonumber")
	}
	startVal, convErr := strconv.Atoi(args[0])
	if convErr != nil {
		return newError(DiagnosticSyntaxError, stmtSpan, args[0], "invalid autonumber start "+quoteToken(args[0]))
	}
	auto := &SequenceAutonumber{
		Visible: true,
		Start:   &startVal,
		Span:    stmtSpan,
	}
	if len(args) == 2 {
		stepVal, stepErr := strconv.Atoi(args[1])
		if stepErr != nil {
			return newError(DiagnosticSyntaxError, stmtSpan, args[1], "invalid autonumber step "+quoteToken(args[1]))
		}
		auto.Step = &stepVal
	}
	parser.appendStatement(SequenceStatement{Autonumber: auto})
	return nil
}

func (parser *sequenceParser) parseBoxOpen(stmtStart, afterKeyword, end int) *Error {
	if len(parser.blockStack)+1 > parser.limits.MaxNestingDepth {
		return newError(
			DiagnosticMaxDepthExceeded,
			parser.prep.index.span(stmtStart, afterKeyword),
			"box",
			"sequence block nesting exceeds maximum depth",
		)
	}
	runes := parser.prep.index.runes
	argStart, argEnd := trimRuneBounds(runes, afterKeyword, end)
	rawArgs := string(runes[argStart:argEnd])
	color, label := splitBoxColorAndLabel(rawArgs)
	if color != "" {
		if err := validateStylePayload(color, argStart, parser.prep.index, parser.limits); err != nil {
			return err
		}
	}
	if label != "" {
		normalized, err := validateAndNormalizeText(label, argStart, parser.prep.index, parser.limits)
		if err != nil {
			return err
		}
		label = normalized
	}
	boxSpan := parser.prep.index.span(stmtStart, end)
	parser.model.Boxes = append(parser.model.Boxes, SequenceBox{
		Label: label,
		Color: color,
		Span:  boxSpan,
	})
	parser.blockStack = append(parser.blockStack, &sequenceBlockFrame{
		kind:     seqBlockBox,
		openSpan: boxSpan,
		boxIndex: len(parser.model.Boxes) - 1,
	})
	return nil
}

func splitBoxColorAndLabel(raw string) (string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	lower := strings.ToLower(trimmed)
	for _, fnPrefix := range []string{"rgb(", "rgba(", "hsl(", "hsla("} {
		if strings.HasPrefix(lower, fnPrefix) {
			if closeIdx := strings.IndexByte(trimmed, ')'); closeIdx >= 0 {
				return strings.TrimSpace(trimmed[:closeIdx+1]), strings.TrimSpace(trimmed[closeIdx+1:])
			}
		}
	}
	fields := splitSpaceTab(trimmed)
	if len(fields) == 0 {
		return "", ""
	}
	first := fields[0]
	firstLower := strings.ToLower(first)
	if strings.HasPrefix(first, "#") || firstLower == "transparent" || isCommonCSSColor(firstLower) {
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, first))
		return first, rest
	}
	return "", trimmed
}

func isCommonCSSColor(wordLower string) bool {
	switch wordLower {
	case "aqua", "black", "blue", "coral", "crimson", "cyan", "gold", "gray", "green", "grey",
		"indigo", "ivory", "khaki", "lavender", "lightblue", "lightgray", "lightgreen", "lightgrey",
		"lightpink", "lightyellow", "lime", "magenta", "maroon", "navy", "olive", "orange", "orchid",
		"pink", "plum", "purple", "red", "salmon", "silver", "skyblue", "tan", "teal", "tomato",
		"turquoise", "violet", "wheat", "white", "yellow":
		return true
	default:
		return false
	}
}

func (parser *sequenceParser) parseRectOpen(stmtStart, afterKeyword, end int) *Error {
	if len(parser.blockStack)+1 > parser.limits.MaxNestingDepth {
		return newError(
			DiagnosticMaxDepthExceeded,
			parser.prep.index.span(stmtStart, afterKeyword),
			"rect",
			"sequence block nesting exceeds maximum depth",
		)
	}
	runes := parser.prep.index.runes
	colorStart, colorEnd := trimRuneBounds(runes, afterKeyword, end)
	color := string(runes[colorStart:colorEnd])
	if color != "" {
		if err := validateStylePayload(color, colorStart, parser.prep.index, parser.limits); err != nil {
			return err
		}
	}
	openSpan := parser.prep.index.span(stmtStart, end)
	rect := &SequenceRect{
		Color: color,
		Span:  openSpan,
	}
	parser.blockStack = append(parser.blockStack, &sequenceBlockFrame{
		kind:     seqBlockRect,
		openSpan: openSpan,
		rect:     rect,
	})
	return nil
}

func (parser *sequenceParser) parseFragmentOpen(kind string, stmtStart, afterKeyword, end int) *Error {
	if len(parser.blockStack)+1 > parser.limits.MaxNestingDepth {
		return newError(
			DiagnosticMaxDepthExceeded,
			parser.prep.index.span(stmtStart, afterKeyword),
			kind,
			"sequence fragment nesting exceeds maximum depth",
		)
	}
	runes := parser.prep.index.runes
	labelStart, labelEnd := trimRuneBounds(runes, afterKeyword, end)
	normalized, err := validateAndNormalizeText(string(runes[labelStart:labelEnd]), labelStart, parser.prep.index, parser.limits)
	if err != nil {
		return err
	}
	openSpan := parser.prep.index.span(stmtStart, end)
	fragment := &SequenceFragment{
		Kind:  kind,
		Label: normalized,
		Sections: []SequenceFragmentSection{
			{Label: normalized},
		},
		Span: openSpan,
	}
	parser.blockStack = append(parser.blockStack, &sequenceBlockFrame{
		kind:     seqBlockFragment,
		openSpan: openSpan,
		fragment: fragment,
	})
	return nil
}

func (parser *sequenceParser) parseFragmentBranch(branchKind string, stmtStart, afterKeyword, end int) *Error {
	if len(parser.blockStack) == 0 || parser.blockStack[len(parser.blockStack)-1].kind != seqBlockFragment {
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(stmtStart, afterKeyword),
			branchKind,
			"unexpected "+quoteToken(branchKind)+" outside matching fragment block",
		)
	}
	frame := parser.blockStack[len(parser.blockStack)-1]
	valid := (branchKind == "else" && frame.fragment.Kind == "alt") ||
		(branchKind == "and" && (frame.fragment.Kind == "par" || frame.fragment.Kind == "par_over")) ||
		(branchKind == "option" && frame.fragment.Kind == "critical")
	if !valid {
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(stmtStart, afterKeyword),
			branchKind,
			quoteToken(branchKind)+" is not valid inside "+quoteToken(frame.fragment.Kind)+" fragment",
		)
	}
	runes := parser.prep.index.runes
	labelStart, labelEnd := trimRuneBounds(runes, afterKeyword, end)
	normalized, err := validateAndNormalizeText(string(runes[labelStart:labelEnd]), labelStart, parser.prep.index, parser.limits)
	if err != nil {
		return err
	}
	frame.fragment.Sections = append(frame.fragment.Sections, SequenceFragmentSection{
		Label: normalized,
	})
	return nil
}

func (parser *sequenceParser) parseBlockEnd(stmtStart, end int) *Error {
	if len(parser.blockStack) == 0 {
		return newError(
			DiagnosticSyntaxError,
			parser.prep.index.span(stmtStart, end),
			"end",
			"unexpected 'end' without matching block",
		)
	}
	top := parser.blockStack[len(parser.blockStack)-1]
	parser.blockStack = parser.blockStack[:len(parser.blockStack)-1]
	switch top.kind {
	case seqBlockRect:
		parser.appendStatement(SequenceStatement{Rect: top.rect})
	case seqBlockFragment:
		parser.appendStatement(SequenceStatement{Fragment: top.fragment})
	case seqBlockBox:
		// Box already recorded in parser.model.Boxes.
	}
	return nil
}
