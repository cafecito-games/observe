// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "strings"

type archDeclaredKind int

const (
	archKindGroup archDeclaredKind = iota + 1
	archKindService
	archKindJunction
)

type archDeclaredNode struct {
	kind     archDeclaredKind
	parentID string
	depth    int
}

type architectureParser struct {
	prep     preprocessedSource
	limits   Limits
	model    *ArchitectureModel
	targets  *targetInventoryBuilder
	declared map[string]archDeclaredNode
}

func parseArchitecture(prep preprocessedSource, headerEnd int, limits Limits) (*ArchitectureModel, TargetInventory, *Error) {
	parser := &architectureParser{
		prep:     prep,
		limits:   limits,
		model:    &ArchitectureModel{},
		targets:  newTargetInventoryBuilder(),
		declared: make(map[string]archDeclaredNode),
	}

	// Verify no invalid trailing tokens on header line.
	headerLine := prep.lines[prep.headerLine]
	runes := prep.index.runes
	codeEnd := stripInlineComment(runes, headerEnd, headerLine.trimEnd)
	restStart := headerEnd
	for restStart < codeEnd && isSpaceOrTab(runes[restStart]) {
		restStart++
	}
	if restStart < codeEnd {
		return nil, TargetInventory{}, newError(
			DiagnosticSyntaxError,
			prep.index.span(restStart, codeEnd),
			string(runes[restStart:codeEnd]),
			"unexpected tokens on architecture header line",
		)
	}

	lineIndex := prep.headerLine + 1
	for lineIndex < len(prep.lines) {
		line := prep.lines[lineIndex]
		if line.trimStart >= line.trimEnd || line.isComment {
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

		// Handle multiline accDescr { ... }.
		if hasRunePrefix(runes, line.trimStart, "accDescr") && isAccKeywordFollow(runes, line.trimStart+len("accDescr")) {
			nextLine, err := parser.parseAccDescr(lineIndex, line.trimStart, codeEnd)
			if err != nil {
				return nil, TargetInventory{}, err
			}
			lineIndex = nextLine
			continue
		}

		if err := parser.parseStatementLine(line.trimStart, codeEnd); err != nil {
			return nil, TargetInventory{}, err
		}
		lineIndex++
	}

	return parser.model, parser.targets.build(), nil
}

func (parser *architectureParser) parseAccDescr(lineIndex, start, codeEnd int) (int, *Error) {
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
		// Check closing '}' on same or subsequent lines.
		for scan := contentStart; scan < len(runes); scan++ {
			if runes[scan] == '}' {
				raw := strings.TrimSpace(string(runes[contentStart:scan]))
				normalized, err := validateAndNormalizeText(raw, contentStart, parser.prep.index, parser.limits)
				if err != nil {
					return 0, err
				}
				parser.model.AccDescr = normalized
				// Advance past the line containing '}'.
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
	return 0, newError(
		DiagnosticSyntaxError,
		parser.prep.index.span(start, codeEnd),
		"accDescr",
		"expected ':' or '{' after accDescr",
	)
}

func (parser *architectureParser) parseStatementLine(start, end int) *Error {
	runes := parser.prep.index.runes
	if err := scanLineForRawHTMLOrExternal(runes, start, end, parser.prep.index); err != nil {
		return err
	}

	c := archLineCursor{
		runes:  runes,
		index:  parser.prep.index,
		limits: parser.limits,
		offset: start,
		end:    end,
	}

	// accTitle: <text>
	if hasRunePrefix(runes, start, "accTitle") && isAccKeywordFollow(runes, start+len("accTitle")) {
		c.offset += len("accTitle")
		c.skipSpace()
		if c.eof() || c.peek() != ':' {
			return newError(DiagnosticSyntaxError, c.index.span(start, end), "accTitle", "expected ':' after accTitle")
		}
		c.offset++
		c.skipSpace()
		raw := strings.TrimSpace(string(runes[c.offset:end]))
		normalized, err := validateAndNormalizeText(raw, c.offset, c.index, parser.limits)
		if err != nil {
			return err
		}
		parser.model.AccTitle = normalized
		return nil
	}

	// title <text>
	if hasRunePrefix(runes, start, "title") && (start+5 == end || isSpaceOrTab(runes[start+5]) || runes[start+5] == ':') {
		c.offset += len("title")
		c.skipSpace()
		if !c.eof() && c.peek() == ':' {
			c.offset++
			c.skipSpace()
		}
		raw := strings.TrimSpace(string(runes[c.offset:end]))
		normalized, err := validateAndNormalizeText(raw, c.offset, c.index, parser.limits)
		if err != nil {
			return err
		}
		parser.model.Title = normalized
		return nil
	}

	word, wordStart, wordEnd := c.readWord()
	if word == "" {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(start, end),
			string(runes[start:end]),
			"unexpected syntax in architecture diagram",
		)
	}

	// Only treat as keyword when followed by whitespace (otherwise e.g. `group:R -- L:b` is an edge!).
	c.skipSpace()
	isKeywordForm := wordEnd < end && isSpaceOrTab(runes[wordEnd])

	if isKeywordForm {
		switch word {
		case "group":
			return parser.parseGroup(start, &c)
		case "service":
			return parser.parseService(start, &c)
		case "junction":
			return parser.parseJunction(start, &c)
		case "align":
			return parser.parseAlignment(start, &c)
		}
	}

	// Otherwise, this line must be an edge statement.
	c.offset = wordStart
	return parser.parseEdge(start, &c)
}

func (parser *architectureParser) totalNodeCount() int {
	return len(parser.model.Groups) + len(parser.model.Services) + len(parser.model.Junctions)
}

func (parser *architectureParser) parseOptionalParent(c *archLineCursor) (string, int, *Error) {
	c.skipSpace()
	if c.eof() {
		return "", 0, nil
	}
	saved := c.offset
	word, _, wordEnd := c.readWord()
	if word != "in" || (wordEnd < c.end && !isSpaceOrTab(c.runes[wordEnd])) {
		c.offset = saved
		return "", 0, nil
	}
	c.skipSpace()
	parentID, parentStart, parentEnd, err := c.readID()
	if err != nil {
		return "", 0, err
	}
	if parentID == "" {
		return "", 0, newError(
			DiagnosticSyntaxError,
			c.index.span(saved, c.end),
			"in",
			"expected group ID after 'in'",
		)
	}
	parentInfo, exists := parser.declared[parentID]
	if !exists || parentInfo.kind != archKindGroup {
		return "", 0, newError(
			DiagnosticUnknownReference,
			c.index.span(parentStart, parentEnd),
			parentID,
			"undeclared architecture parent group "+quoteToken(parentID),
		)
	}
	return parentID, parentInfo.depth, nil
}

func (parser *architectureParser) parseGroup(stmtStart int, c *archLineCursor) *Error {
	id, idStart, idEnd, err := c.readID()
	if err != nil {
		return err
	}
	if id == "" {
		return newError(DiagnosticSyntaxError, c.index.span(stmtStart, c.end), "group", "expected group identifier")
	}

	c.skipSpace()
	icon, _, _, iconErr := c.tryReadIcon()
	if iconErr != nil {
		return iconErr
	}

	c.skipSpace()
	label, labelMarkdown, _, _, labelErr := c.tryReadBracketLabel()
	if labelErr != nil {
		return labelErr
	}

	parentID, parentDepth, parentErr := parser.parseOptionalParent(c)
	if parentErr != nil {
		return parentErr
	}

	c.skipSpace()
	if !c.eof() {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(c.offset, c.end),
			string(c.runes[c.offset:c.end]),
			"unexpected trailing tokens on group declaration",
		)
	}

	stmtSpan := c.index.span(stmtStart, c.end)
	depth := parentDepth + 1
	if depth > parser.limits.MaxNestingDepth {
		return newError(
			DiagnosticMaxDepthExceeded,
			stmtSpan,
			id,
			"architecture group nesting exceeds maximum depth",
		)
	}

	if _, exists := parser.declared[id]; exists {
		return newError(
			DiagnosticDuplicateTargetID,
			c.index.span(idStart, idEnd),
			id,
			"duplicate architecture identifier "+quoteToken(id),
		)
	}
	if parser.totalNodeCount()+1 > parser.limits.MaxNodes {
		return newError(
			DiagnosticTooManyNodes,
			stmtSpan,
			id,
			"architecture diagram exceeds maximum node count",
		)
	}
	if err := parser.targets.addUnique(id, TargetArchitectureGroup, stmtSpan); err != nil {
		return err
	}

	parser.declared[id] = archDeclaredNode{
		kind:     archKindGroup,
		parentID: parentID,
		depth:    depth,
	}
	parser.model.Groups = append(parser.model.Groups, ArchitectureGroup{
		ID:            id,
		Icon:          icon,
		Label:         label,
		LabelMarkdown: labelMarkdown,
		ParentID:      parentID,
		Span:          stmtSpan,
	})
	return nil
}

func (parser *architectureParser) parseService(stmtStart int, c *archLineCursor) *Error {
	id, idStart, idEnd, err := c.readID()
	if err != nil {
		return err
	}
	if id == "" {
		return newError(DiagnosticSyntaxError, c.index.span(stmtStart, c.end), "service", "expected service identifier")
	}

	c.skipSpace()
	var icon, iconText string
	if !c.eof() && (c.peek() == '"' || c.peek() == '\'') {
		text, _, _, _, strErr := c.tryReadQuotedString()
		if strErr != nil {
			return strErr
		}
		iconText = text
	} else {
		parsedIcon, _, _, iconErr := c.tryReadIcon()
		if iconErr != nil {
			return iconErr
		}
		icon = parsedIcon
	}

	c.skipSpace()
	label, labelMarkdown, _, _, labelErr := c.tryReadBracketLabel()
	if labelErr != nil {
		return labelErr
	}

	parentID, _, parentErr := parser.parseOptionalParent(c)
	if parentErr != nil {
		return parentErr
	}

	c.skipSpace()
	if !c.eof() {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(c.offset, c.end),
			string(c.runes[c.offset:c.end]),
			"unexpected trailing tokens on service declaration",
		)
	}

	stmtSpan := c.index.span(stmtStart, c.end)
	if _, exists := parser.declared[id]; exists {
		return newError(
			DiagnosticDuplicateTargetID,
			c.index.span(idStart, idEnd),
			id,
			"duplicate architecture identifier "+quoteToken(id),
		)
	}
	if parser.totalNodeCount()+1 > parser.limits.MaxNodes {
		return newError(
			DiagnosticTooManyNodes,
			stmtSpan,
			id,
			"architecture diagram exceeds maximum node count",
		)
	}
	if err := parser.targets.addUnique(id, TargetArchitectureService, stmtSpan); err != nil {
		return err
	}

	parser.declared[id] = archDeclaredNode{
		kind:     archKindService,
		parentID: parentID,
	}
	parser.model.Services = append(parser.model.Services, ArchitectureService{
		ID:            id,
		Icon:          icon,
		IconText:      iconText,
		Label:         label,
		LabelMarkdown: labelMarkdown,
		ParentID:      parentID,
		Span:          stmtSpan,
	})
	return nil
}

func (parser *architectureParser) parseJunction(stmtStart int, c *archLineCursor) *Error {
	id, idStart, idEnd, err := c.readID()
	if err != nil {
		return err
	}
	if id == "" {
		return newError(DiagnosticSyntaxError, c.index.span(stmtStart, c.end), "junction", "expected junction identifier")
	}

	parentID, _, parentErr := parser.parseOptionalParent(c)
	if parentErr != nil {
		return parentErr
	}

	c.skipSpace()
	if !c.eof() {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(c.offset, c.end),
			string(c.runes[c.offset:c.end]),
			"unexpected trailing tokens on junction declaration",
		)
	}

	stmtSpan := c.index.span(stmtStart, c.end)
	if _, exists := parser.declared[id]; exists {
		return newError(
			DiagnosticDuplicateTargetID,
			c.index.span(idStart, idEnd),
			id,
			"duplicate architecture identifier "+quoteToken(id),
		)
	}
	if parser.totalNodeCount()+1 > parser.limits.MaxNodes {
		return newError(
			DiagnosticTooManyNodes,
			stmtSpan,
			id,
			"architecture diagram exceeds maximum node count",
		)
	}

	parser.declared[id] = archDeclaredNode{
		kind:     archKindJunction,
		parentID: parentID,
	}
	parser.model.Junctions = append(parser.model.Junctions, ArchitectureJunction{
		ID:       id,
		ParentID: parentID,
		Span:     stmtSpan,
	})
	return nil
}

func (parser *architectureParser) parseAlignment(stmtStart int, c *archLineCursor) *Error {
	direction, dirStart, dirEnd := c.readWord()
	if direction != "row" && direction != "column" {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(dirStart, max(dirEnd, dirStart+1)),
			direction,
			"align direction must be 'row' or 'column'",
		)
	}

	var members []string
	for {
		c.skipSpace()
		if c.eof() {
			break
		}
		memberID, memberStart, memberEnd, err := c.readID()
		if err != nil {
			return err
		}
		if memberID == "" {
			return newError(
				DiagnosticSyntaxError,
				c.index.span(c.offset, c.end),
				string(c.runes[c.offset:c.end]),
				"expected member identifier in align statement",
			)
		}
		info, exists := parser.declared[memberID]
		if !exists || (info.kind != archKindService && info.kind != archKindJunction) {
			return newError(
				DiagnosticUnknownReference,
				c.index.span(memberStart, memberEnd),
				memberID,
				"undeclared architecture alignment member "+quoteToken(memberID),
			)
		}
		members = append(members, memberID)
	}

	if len(members) < 2 {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(stmtStart, c.end),
			"align",
			"align statement requires at least two members",
		)
	}

	parser.model.Alignments = append(parser.model.Alignments, ArchitectureAlignment{
		Direction: direction,
		Members:   members,
		Span:      c.index.span(stmtStart, c.end),
	})
	return nil
}

func (parser *architectureParser) parseEdge(stmtStart int, c *archLineCursor) *Error {
	lhsID, lhsStart, lhsEnd, err := c.readID()
	if err != nil {
		return err
	}
	if lhsID == "" {
		return newError(DiagnosticSyntaxError, c.index.span(stmtStart, c.end), string(c.runes[stmtStart:c.end]), "expected architecture statement")
	}

	lhsGroup, lhsGroupSpan, groupErr := tryReadArchGroupModifier(c)
	if groupErr != nil {
		return groupErr
	}

	c.skipSpace()
	if c.eof() || c.peek() != ':' {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(stmtStart, c.end),
			string(c.runes[stmtStart:c.end]),
			"expected ':' and port after architecture endpoint "+quoteToken(lhsID),
		)
	}
	c.offset++ // consume ':'
	c.skipSpace()

	lhsSide, sideErr := readArchSide(c)
	if sideErr != nil {
		return sideErr
	}

	c.skipSpace()
	lhsArrow := false
	if !c.eof() && (c.peek() == '<' || c.peek() == '>') {
		lhsArrow = true
		c.offset++
		c.skipSpace()
	}

	// Edge connector: `--`, `-[label]-`, or `--[label]--`.
	var label string
	var labelMarkdown bool
	if hasRunePrefix(c.runes, c.offset, "--") {
		c.offset += 2
		c.skipSpace()
		if !c.eof() && c.peek() == '[' {
			parsedLabel, isMD, _, _, labelErr := c.tryReadBracketLabel()
			if labelErr != nil {
				return labelErr
			}
			label = parsedLabel
			labelMarkdown = isMD
			c.skipSpace()
			if hasRunePrefix(c.runes, c.offset, "--") {
				c.offset += 2
			} else if !c.eof() && c.peek() == '-' {
				c.offset++
			} else {
				return newError(DiagnosticSyntaxError, c.index.span(c.offset, min(c.offset+1, c.end)), "", "expected closing '--' after architecture edge label")
			}
		}
	} else if !c.eof() && c.peek() == '-' {
		c.offset++
		c.skipSpace()
		if c.eof() || c.peek() != '[' {
			return newError(DiagnosticSyntaxError, c.index.span(c.offset-1, c.offset), "-", "expected '--' or '-[label]-' in architecture edge")
		}
		parsedLabel, isMD, _, _, labelErr := c.tryReadBracketLabel()
		if labelErr != nil {
			return labelErr
		}
		label = parsedLabel
		labelMarkdown = isMD
		c.skipSpace()
		if c.eof() || c.peek() != '-' {
			return newError(DiagnosticSyntaxError, c.index.span(c.offset, min(c.offset+1, c.end)), "", "expected closing '-' after architecture edge label")
		}
		c.offset++
	} else {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(c.offset, min(c.offset+1, c.end)),
			string(c.runes[c.offset:min(c.offset+1, c.end)]),
			"expected '--' connector in architecture edge",
		)
	}

	c.skipSpace()
	rhsArrow := false
	if !c.eof() && (c.peek() == '<' || c.peek() == '>') {
		rhsArrow = true
		c.offset++
		c.skipSpace()
	}

	rhsSide, rhsSideErr := readArchSide(c)
	if rhsSideErr != nil {
		return rhsSideErr
	}

	c.skipSpace()
	if c.eof() || c.peek() != ':' {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(c.offset, min(c.offset+1, c.end)),
			"",
			"expected ':' before right-hand architecture endpoint",
		)
	}
	c.offset++ // consume ':'
	c.skipSpace()

	rhsID, rhsStart, rhsEnd, rhsErr := c.readID()
	if rhsErr != nil {
		return rhsErr
	}
	if rhsID == "" {
		return newError(DiagnosticSyntaxError, c.index.span(c.offset, c.end), "", "expected right-hand architecture endpoint identifier")
	}

	rhsGroup, rhsGroupSpan, rhsGroupErr := tryReadArchGroupModifier(c)
	if rhsGroupErr != nil {
		return rhsGroupErr
	}

	c.skipSpace()
	if !c.eof() {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(c.offset, c.end),
			string(c.runes[c.offset:c.end]),
			"unexpected trailing tokens on architecture edge",
		)
	}

	// Validate references and {group} modifier constraints.
	lhsInfo, lhsExists := parser.declared[lhsID]
	if !lhsExists || (lhsInfo.kind != archKindService && lhsInfo.kind != archKindJunction) {
		return newError(
			DiagnosticUnknownReference,
			c.index.span(lhsStart, lhsEnd),
			lhsID,
			"undeclared architecture edge endpoint "+quoteToken(lhsID),
		)
	}
	if lhsGroup && lhsInfo.parentID == "" {
		return newError(
			DiagnosticSyntaxError,
			lhsGroupSpan,
			"{group}",
			"'{group}' modifier requires "+quoteToken(lhsID)+" to belong to a group",
		)
	}

	rhsInfo, rhsExists := parser.declared[rhsID]
	if !rhsExists || (rhsInfo.kind != archKindService && rhsInfo.kind != archKindJunction) {
		return newError(
			DiagnosticUnknownReference,
			c.index.span(rhsStart, rhsEnd),
			rhsID,
			"undeclared architecture edge endpoint "+quoteToken(rhsID),
		)
	}
	if rhsGroup && rhsInfo.parentID == "" {
		return newError(
			DiagnosticSyntaxError,
			rhsGroupSpan,
			"{group}",
			"'{group}' modifier requires "+quoteToken(rhsID)+" to belong to a group",
		)
	}

	stmtSpan := c.index.span(stmtStart, c.end)
	if len(parser.model.Edges)+1 > parser.limits.MaxEdges {
		return newError(
			DiagnosticTooManyEdges,
			stmtSpan,
			"",
			"architecture diagram exceeds maximum edge count",
		)
	}

	selector := architectureConnectionSelector(lhsID, lhsSide, rhsSide, rhsID)
	if err := parser.targets.addSelectable(selector, TargetArchitectureConnection, stmtSpan); err != nil {
		return err
	}

	parser.model.Edges = append(parser.model.Edges, ArchitectureEdge{
		Selector:      selector,
		LeftID:        lhsID,
		LeftSide:      lhsSide,
		LeftArrow:     lhsArrow,
		LeftGroup:     lhsGroup,
		RightID:       rhsID,
		RightSide:     rhsSide,
		RightArrow:    rhsArrow,
		RightGroup:    rhsGroup,
		Label:         label,
		LabelMarkdown: labelMarkdown,
		Span:          stmtSpan,
	})
	return nil
}

func tryReadArchGroupModifier(c *archLineCursor) (bool, Span, *Error) {
	if c.eof() || c.peek() != '{' {
		return false, Span{}, nil
	}
	start := c.offset
	if hasRunePrefix(c.runes, start, "{group}") {
		c.offset += len("{group}")
		return true, c.index.span(start, c.offset), nil
	}
	end := start + 1
	for end < c.end && c.runes[end] != '}' {
		end++
	}
	if end < c.end && c.runes[end] == '}' {
		end++
	}
	return false, Span{}, newError(
		DiagnosticSyntaxError,
		c.index.span(start, end),
		string(c.runes[start:end]),
		"expected '{group}' modifier in architecture edge",
	)
}

func readArchSide(c *archLineCursor) (ArchitectureSide, *Error) {
	if c.eof() {
		return "", newError(
			DiagnosticInvalidPort,
			c.index.span(c.offset, c.offset),
			"",
			"missing architecture port (expected L, R, T, or B)",
		)
	}
	start := c.offset
	// Read port token (letters/digits up to delimiter).
	for c.offset < c.end && isASCIIAlphaNum(c.runes[c.offset]) {
		c.offset++
	}
	if c.offset == start {
		end := min(start+1, c.end)
		return "", newError(
			DiagnosticInvalidPort,
			c.index.span(start, end),
			string(c.runes[start:end]),
			"invalid architecture port (expected L, R, T, or B)",
		)
	}
	token := string(c.runes[start:c.offset])
	switch token {
	case "L":
		return ArchitectureSideLeft, nil
	case "R":
		return ArchitectureSideRight, nil
	case "T":
		return ArchitectureSideTop, nil
	case "B":
		return ArchitectureSideBottom, nil
	default:
		return "", newError(
			DiagnosticInvalidPort,
			c.index.span(start, c.offset),
			token,
			"invalid architecture port "+quoteToken(token)+" (expected L, R, T, or B)",
		)
	}
}
