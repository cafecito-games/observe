// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"slices"
	"strconv"
	"strings"
)

type flowchartParser struct {
	cursor         flowchartCursor
	model          *FlowchartModel
	targets        *targetInventoryBuilder
	nodeByID       map[string]int
	subgraphByID   map[string]int
	subgraphStack  []int
	edgePairCounts map[string]int
	autoSubgraph   int
}

func parseFlowchart(prep preprocessedSource, headerEnd int, limits Limits) (*FlowchartModel, TargetInventory, *Error) {
	parser := &flowchartParser{
		cursor: flowchartCursor{
			runes:  prep.index.runes,
			index:  prep.index,
			limits: limits,
			offset: headerEnd,
		},
		model: &FlowchartModel{
			Direction: "TB",
		},
		targets:        newTargetInventoryBuilder(),
		nodeByID:       make(map[string]int),
		subgraphByID:   make(map[string]int),
		edgePairCounts: make(map[string]int),
	}

	if err := parser.parseHeaderDirection(); err != nil {
		return nil, TargetInventory{}, err
	}
	if err := parser.parseStatements(); err != nil {
		return nil, TargetInventory{}, err
	}
	if len(parser.subgraphStack) > 0 {
		openIndex := parser.subgraphStack[len(parser.subgraphStack)-1]
		return nil, TargetInventory{}, newError(
			DiagnosticUnclosedBlock,
			parser.model.Subgraphs[openIndex].Span,
			"subgraph",
			"unclosed subgraph block",
		)
	}

	return parser.model, parser.targets.build(), nil
}

func (parser *flowchartParser) parseHeaderDirection() *Error {
	parser.cursor.skipHorizontalSpace()
	if parser.cursor.atStatementEnd() {
		return nil
	}
	start := parser.cursor.offset
	end := start
	for end < len(parser.cursor.runes) && !isSpaceOrTab(parser.cursor.runes[end]) &&
		parser.cursor.runes[end] != ';' && parser.cursor.runes[end] != '\n' && parser.cursor.runes[end] != '\r' {
		if parser.cursor.runes[end] == '%' && end+1 < len(parser.cursor.runes) && parser.cursor.runes[end+1] == '%' {
			break
		}
		end++
	}
	token := string(parser.cursor.runes[start:end])
	direction, ok := normalizeFlowchartDirection(token)
	if !ok {
		return newError(
			DiagnosticInvalidDirection,
			parser.cursor.index.span(start, end),
			token,
			"invalid flowchart direction "+quoteToken(token),
		)
	}
	parser.model.Direction = direction
	parser.cursor.offset = end
	parser.cursor.skipHorizontalSpace()
	if !parser.cursor.atStatementEnd() {
		badStart := parser.cursor.offset
		parser.cursor.skipToEndOfLine()
		badToken := strings.TrimSpace(string(parser.cursor.runes[badStart:parser.cursor.offset]))
		return newError(
			DiagnosticSyntaxError,
			parser.cursor.index.span(badStart, parser.cursor.offset),
			badToken,
			"unexpected trailing tokens on flowchart header line",
		)
	}
	return nil
}

func normalizeFlowchartDirection(raw string) (string, bool) {
	switch raw {
	case "TB", "TD":
		return "TB", true
	case "BT":
		return "BT", true
	case "LR":
		return "LR", true
	case "RL":
		return "RL", true
	default:
		return "", false
	}
}

func (parser *flowchartParser) parseStatements() *Error {
	for {
		parser.cursor.skipBlankAndComments()
		if parser.cursor.eof() {
			return nil
		}

		if err := parser.parseOneStatement(); err != nil {
			return err
		}
	}
}

func (parser *flowchartParser) parseOneStatement() *Error {
	c := &parser.cursor

	// Accessibility metadata.
	if hasRunePrefix(c.runes, c.offset, "accTitle") && isAccKeywordFollow(c.runes, c.offset+len("accTitle")) {
		return parser.parseAccTitle()
	}
	if hasRunePrefix(c.runes, c.offset, "accDescr") && isAccKeywordFollow(c.runes, c.offset+len("accDescr")) {
		return parser.parseAccDescr()
	}

	// Forbidden click interaction.
	if c.peekKeyword("click") && parser.isKeywordStatement(len("click")) {
		stmtStart := c.offset
		c.readRestOfStatementRaw()
		return newError(
			DiagnosticForbiddenInteraction,
			c.index.span(stmtStart, c.offset),
			"click",
			"interactive click statements are not allowed",
		)
	}

	// ADR-15 embedded diagram block: `mermaid ... {`
	if c.peekKeyword("mermaid") && parser.looksLikeEmbeddedBlock() {
		start := c.offset
		return newError(
			DiagnosticUnsupportedFeature,
			c.index.span(start, start+len("mermaid")),
			"mermaid",
			"embedded mermaid diagram blocks are not supported",
		)
	}

	if c.peekKeyword("direction") && parser.isKeywordStatement(len("direction")) {
		return parser.parseDirectionStatement()
	}
	if c.peekKeyword("subgraph") && parser.isKeywordStatement(len("subgraph")) {
		return parser.parseSubgraphOpen()
	}
	if c.peekKeyword("end") && parser.isStandaloneKeyword(len("end")) {
		return parser.parseSubgraphEnd()
	}
	if c.peekKeyword("classDef") && parser.isKeywordStatement(len("classDef")) {
		return parser.parseClassDef()
	}
	if c.peekKeyword("class") && parser.isKeywordStatement(len("class")) {
		return parser.parseClassApply()
	}
	if c.peekKeyword("style") && parser.isKeywordStatement(len("style")) {
		return parser.parseStyle()
	}
	if c.peekKeyword("linkStyle") && parser.isKeywordStatement(len("linkStyle")) {
		return parser.parseLinkStyle()
	}

	return parser.parseVertexEdgeStatement()
}

func isAccKeywordFollow(runes []rune, offset int) bool {
	scan := offset
	for scan < len(runes) && isSpaceOrTab(runes[scan]) {
		scan++
	}
	if scan >= len(runes) {
		return false
	}
	return runes[scan] == ':' || runes[scan] == '{'
}

func (parser *flowchartParser) isKeywordStatement(keywordLen int) bool {
	after := parser.cursor.offset + keywordLen
	if after >= len(parser.cursor.runes) {
		return false
	}
	return isSpaceOrTab(parser.cursor.runes[after])
}

func (parser *flowchartParser) isStandaloneKeyword(keywordLen int) bool {
	after := parser.cursor.offset + keywordLen
	for after < len(parser.cursor.runes) && isSpaceOrTab(parser.cursor.runes[after]) {
		after++
	}
	if after >= len(parser.cursor.runes) {
		return true
	}
	ch := parser.cursor.runes[after]
	return ch == '\n' || ch == '\r' || ch == ';' || (ch == '%' && after+1 < len(parser.cursor.runes) && parser.cursor.runes[after+1] == '%')
}

func (parser *flowchartParser) looksLikeEmbeddedBlock() bool {
	scan := parser.cursor.offset + len("mermaid")
	if scan >= len(parser.cursor.runes) || !isSpaceOrTab(parser.cursor.runes[scan]) {
		return false
	}
	for scan < len(parser.cursor.runes) && parser.cursor.runes[scan] != '\n' && parser.cursor.runes[scan] != '\r' {
		if parser.cursor.runes[scan] == '{' {
			return true
		}
		scan++
	}
	return false
}

func (parser *flowchartParser) parseAccTitle() *Error {
	c := &parser.cursor
	c.offset += len("accTitle")
	c.skipHorizontalSpace()
	if c.eof() || c.peek() != ':' {
		return newError(DiagnosticSyntaxError, c.index.span(c.offset, min(c.offset+1, len(c.runes))), "", "expected ':' after accTitle")
	}
	c.offset++
	raw, rawStart, _ := c.readRestOfStatementRaw()
	normalized, err := validateAndNormalizeText(raw, rawStart, c.index, c.limits)
	if err != nil {
		return err
	}
	parser.model.AccTitle = normalized
	return nil
}

func (parser *flowchartParser) parseAccDescr() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("accDescr")
	c.skipHorizontalSpace()
	if !c.eof() && c.peek() == ':' {
		c.offset++
		raw, rawStart, _ := c.readRestOfStatementRaw()
		normalized, err := validateAndNormalizeText(raw, rawStart, c.index, c.limits)
		if err != nil {
			return err
		}
		parser.model.AccDescr = normalized
		return nil
	}
	if !c.eof() && c.peek() == '{' {
		c.offset++
		contentStart := c.offset
		for scan := contentStart; scan < len(c.runes); scan++ {
			if c.runes[scan] == '}' {
				raw := strings.TrimSpace(string(c.runes[contentStart:scan]))
				normalized, err := validateAndNormalizeText(raw, contentStart, c.index, c.limits)
				if err != nil {
					return err
				}
				parser.model.AccDescr = normalized
				c.offset = scan + 1
				return nil
			}
		}
		return newError(
			DiagnosticUnclosedBlock,
			c.index.span(start, start+len("accDescr")),
			"accDescr",
			"unclosed accDescr block",
		)
	}
	return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), "accDescr", "expected ':' or '{' after accDescr")
}

func (parser *flowchartParser) parseDirectionStatement() *Error {
	c := &parser.cursor
	c.offset += len("direction")
	c.skipHorizontalSpace()
	raw, rawStart, rawEnd := c.readRestOfStatementRaw()
	direction, ok := normalizeFlowchartDirection(raw)
	if !ok {
		return newError(
			DiagnosticInvalidDirection,
			c.index.span(rawStart, rawEnd),
			raw,
			"invalid flowchart direction "+quoteToken(raw),
		)
	}
	if len(parser.subgraphStack) > 0 {
		currentIndex := parser.subgraphStack[len(parser.subgraphStack)-1]
		parser.model.Subgraphs[currentIndex].Direction = direction
	} else {
		parser.model.Direction = direction
	}
	return nil
}

func (parser *flowchartParser) parseSubgraphOpen() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("subgraph")
	c.skipHorizontalSpace()

	newDepth := len(parser.subgraphStack) + 1
	if newDepth > c.limits.MaxNestingDepth {
		return newError(
			DiagnosticMaxDepthExceeded,
			c.index.span(start, start+len("subgraph")),
			"subgraph",
			"subgraph nesting exceeds maximum depth",
		)
	}

	var subgraphID string
	var title Label

	if !c.eof() && c.peek() == '"' {
		parsedLabel, _, _, err := c.readQuotedOrMarkdownString()
		if err != nil {
			return err
		}
		subgraphID = "subGraph" + strconv.Itoa(parser.autoSubgraph)
		parser.autoSubgraph++
		title = parsedLabel
	} else if !c.atStatementEnd() {
		idStart := c.offset
		id, _, idEnd, err := c.readIdentifier()
		if err != nil {
			return err
		}
		if id == "" {
			raw, rawStart, rawEnd := c.readRestOfStatementRaw()
			normalized, textErr := validateAndNormalizeText(raw, rawStart, c.index, c.limits)
			if textErr != nil {
				return textErr
			}
			subgraphID = "subGraph" + strconv.Itoa(parser.autoSubgraph)
			parser.autoSubgraph++
			title = Label{Text: normalized, Kind: LabelKindText}
			_ = rawEnd
		} else {
			c.skipHorizontalSpace()
			if !c.eof() && c.peek() == '[' {
				_, parsedLabel, _, shapeErr := c.tryReadBracketShape()
				if shapeErr != nil {
					return shapeErr
				}
				subgraphID = id
				title = parsedLabel
			} else if !c.atStatementEnd() {
				// Bare multi-word title like `subgraph My Backend Service`.
				c.offset = idStart
				raw, rawStart, _ := c.readRestOfStatementRaw()
				normalized, textErr := validateAndNormalizeText(raw, rawStart, c.index, c.limits)
				if textErr != nil {
					return textErr
				}
				subgraphID = "subGraph" + strconv.Itoa(parser.autoSubgraph)
				parser.autoSubgraph++
				title = Label{Text: normalized, Kind: LabelKindText}
			} else {
				subgraphID = id
				title = Label{Text: id, Kind: LabelKindText}
				_ = idEnd
			}
		}
	} else {
		subgraphID = "subGraph" + strconv.Itoa(parser.autoSubgraph)
		parser.autoSubgraph++
		title = Label{Text: "", Kind: LabelKindText}
	}

	c.skipHorizontalSpace()
	if !c.atStatementEnd() {
		badStart := c.offset
		raw, _, _ := c.readRestOfStatementRaw()
		return newError(
			DiagnosticSyntaxError,
			c.index.span(badStart, c.offset),
			raw,
			"unexpected trailing tokens on subgraph declaration",
		)
	}

	parentID := ""
	if len(parser.subgraphStack) > 0 {
		parentID = parser.model.Subgraphs[parser.subgraphStack[len(parser.subgraphStack)-1]].ID
	}

	subgraph := FlowchartSubgraph{
		ID:       subgraphID,
		Title:    title,
		ParentID: parentID,
		Span:     c.index.span(start, c.offset),
	}
	parser.model.Subgraphs = append(parser.model.Subgraphs, subgraph)
	subgraphIndex := len(parser.model.Subgraphs) - 1
	parser.subgraphByID[subgraphID] = subgraphIndex
	parser.subgraphStack = append(parser.subgraphStack, subgraphIndex)
	return nil
}

func (parser *flowchartParser) parseSubgraphEnd() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("end")
	if len(parser.subgraphStack) == 0 {
		return newError(
			DiagnosticSyntaxError,
			c.index.span(start, start+len("end")),
			"end",
			"unexpected 'end' without matching subgraph",
		)
	}
	parser.subgraphStack = parser.subgraphStack[:len(parser.subgraphStack)-1]
	return nil
}

func (parser *flowchartParser) parseClassDef() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("classDef")
	c.skipHorizontalSpace()
	id, _, _, err := c.readIdentifier()
	if err != nil {
		return err
	}
	if id == "" {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), "classDef", "expected class name after classDef")
	}
	c.skipHorizontalSpace()
	rawStyles, stylesStart, _ := c.readRestOfStatementRaw()
	if rawStyles == "" {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), id, "expected CSS styles in classDef")
	}
	if err := validateStylePayload(rawStyles, stylesStart, c.index, c.limits); err != nil {
		return err
	}
	parser.model.Classes = append(parser.model.Classes, FlowchartClassDef{
		ID:     id,
		Styles: splitStyleList(rawStyles),
		Span:   c.index.span(start, c.offset),
	})
	return nil
}

func (parser *flowchartParser) parseClassApply() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("class")
	c.skipHorizontalSpace()
	raw, rawStart, rawEnd := c.readRestOfStatementRaw()
	fields := splitSpaceTabSpans(c.runes, rawStart, rawEnd)
	if len(fields) < 2 {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), raw, "expected node list and class name in class statement")
	}
	nodeList := strings.Split(fields[0].text, ",")
	classField := fields[1]
	className := classField.text
	if err := validateIdentifier(className, c.index.span(classField.start, classField.end), c.limits, c.index); err != nil {
		return err
	}
	for _, nodeID := range nodeList {
		trimmed := strings.TrimSpace(nodeID)
		if trimmed == "" {
			continue
		}
		if nodeIndex, ok := parser.nodeByID[trimmed]; ok {
			if !slices.Contains(parser.model.Nodes[nodeIndex].Classes, className) {
				parser.model.Nodes[nodeIndex].Classes = append(parser.model.Nodes[nodeIndex].Classes, className)
			}
		} else if sgIndex, ok := parser.subgraphByID[trimmed]; ok {
			if !slices.Contains(parser.model.Subgraphs[sgIndex].Classes, className) {
				parser.model.Subgraphs[sgIndex].Classes = append(parser.model.Subgraphs[sgIndex].Classes, className)
			}
		}
	}
	return nil
}

func (parser *flowchartParser) parseStyle() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("style")
	c.skipHorizontalSpace()
	id, _, _, err := c.readIdentifier()
	if err != nil {
		return err
	}
	if id == "" {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), "style", "expected node ID after style")
	}
	c.skipHorizontalSpace()
	rawStyles, stylesStart, _ := c.readRestOfStatementRaw()
	if rawStyles == "" {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), id, "expected CSS styles in style statement")
	}
	if err := validateStylePayload(rawStyles, stylesStart, c.index, c.limits); err != nil {
		return err
	}
	styles := splitStyleList(rawStyles)
	if nodeIndex, ok := parser.nodeByID[id]; ok {
		parser.model.Nodes[nodeIndex].Styles = append(parser.model.Nodes[nodeIndex].Styles, styles...)
	}
	return nil
}

func (parser *flowchartParser) parseLinkStyle() *Error {
	c := &parser.cursor
	start := c.offset
	c.offset += len("linkStyle")
	c.skipHorizontalSpace()
	raw, rawStart, rawEnd := c.readRestOfStatementRaw()
	if raw == "" {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), "linkStyle", "expected link index or 'default' after linkStyle")
	}
	spaceOffset := indexSpaceOrTab(c.runes, rawStart, rawEnd)
	if spaceOffset < 0 {
		return newError(DiagnosticSyntaxError, c.index.span(start, c.offset), raw, "expected CSS styles in linkStyle statement")
	}
	targetStart, targetEnd := trimUnicodeSpaceBounds(c.runes, rawStart, spaceOffset)
	targetSpec := string(c.runes[targetStart:targetEnd])
	stylesStart, stylesEnd := trimUnicodeSpaceBounds(c.runes, spaceOffset+1, rawEnd)
	stylesPart := string(c.runes[stylesStart:stylesEnd])
	if err := validateStylePayload(stylesPart, stylesStart, c.index, c.limits); err != nil {
		return err
	}
	styles := splitStyleList(stylesPart)
	if targetSpec == "default" {
		for edgeIndex := range parser.model.Edges {
			parser.model.Edges[edgeIndex].Styles = append(parser.model.Edges[edgeIndex].Styles, styles...)
		}
		return nil
	}
	for part := range strings.SplitSeq(targetSpec, ",") {
		edgeIndex, convErr := strconv.Atoi(strings.TrimSpace(part))
		if convErr != nil || edgeIndex < 0 {
			return newError(
				DiagnosticSyntaxError,
				c.index.span(targetStart, targetEnd),
				targetSpec,
				"invalid linkStyle index "+quoteToken(targetSpec),
			)
		}
		if edgeIndex < len(parser.model.Edges) {
			parser.model.Edges[edgeIndex].Styles = append(parser.model.Edges[edgeIndex].Styles, styles...)
		}
	}
	return nil
}

func (parser *flowchartParser) parseVertexEdgeStatement() *Error {
	c := &parser.cursor

	// Check for raw HTML or external URL at statement start so malicious markup reports forbidden_html/external.
	lineEnd := c.offset
	for lineEnd < len(c.runes) && c.runes[lineEnd] != '\n' && c.runes[lineEnd] != '\r' && c.runes[lineEnd] != ';' {
		if c.runes[lineEnd] == '%' && lineEnd+1 < len(c.runes) && c.runes[lineEnd+1] == '%' {
			break
		}
		lineEnd++
	}
	if err := scanLineForRawHTMLOrExternal(c.runes, c.offset, lineEnd, c.index); err != nil {
		return err
	}

	leftGroup, err := parser.parseVertexGroup()
	if err != nil {
		return err
	}

	for {
		c.skipHorizontalSpace()
		if c.atStatementEnd() {
			return nil
		}

		edgeOp, matched, edgeErr := c.tryReadFlowchartEdge()
		if edgeErr != nil {
			return edgeErr
		}
		if !matched {
			badStart := c.offset
			badToken, _, _ := c.readRestOfStatementRaw()
			return newError(
				DiagnosticSyntaxError,
				c.index.span(badStart, c.offset),
				badToken,
				"unexpected token "+quoteToken(badToken)+" in flowchart statement",
			)
		}

		c.skipHorizontalSpace()
		if c.atStatementEnd() {
			return newError(
				DiagnosticSyntaxError,
				edgeOp.span,
				string(c.runes[edgeOp.span.StartOffset:edgeOp.span.EndOffset]),
				"expected target node after edge operator",
			)
		}

		// Register explicit edge ID in source order before parsing the right-hand destination group
		// so collisions with a newly introduced destination report the later conflicting destination span.
		explicitClaimed := false
		if edgeOp.explicitID != "" {
			if err := parser.targets.addUnique(edgeOp.explicitID, TargetFlowchartEdge, edgeOp.span); err != nil {
				return err
			}
			explicitClaimed = true
		}

		rightGroup, rightErr := parser.parseVertexGroup()
		if rightErr != nil {
			return rightErr
		}

		firstExpandedEdge := true
		for _, fromID := range leftGroup {
			for _, toID := range rightGroup {
				if err := parser.addEdge(fromID, toID, edgeOp, explicitClaimed && firstExpandedEdge); err != nil {
					return err
				}
				firstExpandedEdge = false
			}
		}

		leftGroup = rightGroup
	}
}

func (parser *flowchartParser) parseVertexGroup() ([]string, *Error) {
	c := &parser.cursor
	var ids []string
	for {
		c.skipHorizontalSpace()
		id, err := parser.parseVertex()
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		saved := c.offset
		c.skipHorizontalSpace()
		if !c.eof() && c.peek() == '&' {
			c.offset++
			continue
		}
		c.offset = saved
		break
	}
	return ids, nil
}

func (parser *flowchartParser) parseVertex() (string, *Error) {
	c := &parser.cursor
	start := c.offset
	id, idStart, idEnd, err := c.readIdentifier()
	if err != nil {
		return "", err
	}
	if id == "" {
		badEnd := min(start+1, len(c.runes))
		return "", newError(
			DiagnosticSyntaxError,
			c.index.span(start, badEnd),
			string(c.runes[start:badEnd]),
			"expected node identifier",
		)
	}

	var shape string
	var label *Label

	// Check for `@{ ... }` shape/metadata block.
	if hasRunePrefix(c.runes, c.offset, "@{") {
		metaShape, metaLabel, metaErr := parser.parseVertexMetadataBlock()
		if metaErr != nil {
			return "", metaErr
		}
		if metaShape != "" {
			shape = metaShape
		}
		if metaLabel != nil {
			label = metaLabel
		}
	} else {
		bracketShape, bracketLabel, hasBracket, bracketErr := c.tryReadBracketShape()
		if bracketErr != nil {
			return "", bracketErr
		}
		if hasBracket {
			shape = bracketShape
			label = &bracketLabel
		}
	}

	// Optional `:::className` attachments (can repeat).
	var inlineClasses []string
	for hasRunePrefix(c.runes, c.offset, ":::") {
		c.offset += 3
		className, _, _, clsErr := c.readIdentifier()
		if clsErr != nil {
			return "", clsErr
		}
		if className == "" {
			return "", newError(
				DiagnosticSyntaxError,
				c.index.span(c.offset-3, c.offset),
				":::",
				"expected class name after ':::'",
			)
		}
		inlineClasses = append(inlineClasses, className)
	}

	vertexSpan := c.index.span(idStart, c.offset)
	_ = idEnd

	// Bare reference to an already-declared subgraph acts as a structural subgraph endpoint, not a bindable node.
	if shape == "" && label == nil {
		if sgIndex, isSubgraph := parser.subgraphByID[id]; isSubgraph {
			for _, className := range inlineClasses {
				if !slices.Contains(parser.model.Subgraphs[sgIndex].Classes, className) {
					parser.model.Subgraphs[sgIndex].Classes = append(parser.model.Subgraphs[sgIndex].Classes, className)
				}
			}
			return id, nil
		}
	}

	if err := parser.upsertNode(id, shape, label, inlineClasses, vertexSpan); err != nil {
		return "", err
	}
	return id, nil
}

func (parser *flowchartParser) parseVertexMetadataBlock() (string, *Label, *Error) {
	c := &parser.cursor
	openStart := c.offset
	c.offset += 2 // consume "@{"

	var shapeName string
	var label *Label

	for {
		for !c.eof() && (isSpaceOrTab(c.peek()) || c.peek() == '\n' || c.peek() == '\r' || c.peek() == ',') {
			c.offset++
		}
		if c.eof() {
			return "", nil, newError(
				DiagnosticUnclosedString,
				c.index.span(openStart, openStart+2),
				"@{",
				"unclosed node metadata block '@{'",
			)
		}
		if c.peek() == '}' {
			c.offset++
			return shapeName, label, nil
		}

		// Read key.
		keyStart := c.offset
		for !c.eof() && (isASCIIAlphaNum(c.peek()) || c.peek() == '_' || c.peek() == '-') {
			c.offset++
		}
		key := string(c.runes[keyStart:c.offset])
		keySpan := c.index.span(keyStart, c.offset)
		if key == "" {
			return "", nil, newError(
				DiagnosticSyntaxError,
				c.index.span(keyStart, min(keyStart+1, len(c.runes))),
				string(c.runes[keyStart:min(keyStart+1, len(c.runes))]),
				"expected metadata key inside '@{...}'",
			)
		}

		c.skipHorizontalSpace()
		if c.eof() || c.peek() != ':' {
			return "", nil, newError(
				DiagnosticSyntaxError,
				keySpan,
				key,
				"expected ':' after metadata key "+quoteToken(key),
			)
		}
		c.offset++
		c.skipHorizontalSpace()

		if key == "img" {
			valStart := c.offset
			for !c.eof() && c.peek() != ',' && c.peek() != '}' && c.peek() != '\n' && c.peek() != '\r' {
				c.offset++
			}
			return "", nil, newError(
				DiagnosticForbiddenExternalResource,
				c.index.span(keyStart, max(c.offset, valStart)),
				"img",
				"external image metadata 'img' is not allowed",
			)
		}

		var valueLabel Label
		valueStart := c.offset
		if !c.eof() && c.peek() == '"' {
			parsed, _, _, err := c.readQuotedOrMarkdownString()
			if err != nil {
				return "", nil, err
			}
			valueLabel = parsed
		} else if !c.eof() && c.peek() == '\'' {
			parsed, err := parser.readSingleQuotedMetadataString()
			if err != nil {
				return "", nil, err
			}
			valueLabel = parsed
		} else {
			rawStart := c.offset
			for !c.eof() && c.peek() != ',' && c.peek() != '}' && c.peek() != '\n' && c.peek() != '\r' {
				c.offset++
			}
			raw := strings.TrimSpace(string(c.runes[rawStart:c.offset]))
			if raw == "" {
				return "", nil, newError(
					DiagnosticSyntaxError,
					keySpan,
					key,
					"expected value for metadata key "+quoteToken(key),
				)
			}
			normalized, err := validateAndNormalizeText(raw, rawStart, c.index, c.limits)
			if err != nil {
				return "", nil, err
			}
			valueLabel = Label{Text: normalized, Kind: LabelKindText}
		}
		valueSpan := c.index.span(valueStart, c.offset)

		switch key {
		case "shape":
			canonical, ok := resolveFlowchartShape(valueLabel.Text)
			if !ok {
				return "", nil, newError(
					DiagnosticUnknownShape,
					valueSpan,
					valueLabel.Text,
					"unknown flowchart shape "+quoteToken(valueLabel.Text),
				)
			}
			shapeName = canonical
		case "label":
			copied := valueLabel
			label = &copied
		case "icon":
			if err := validateArchitectureIcon(valueLabel.Text, valueSpan, c.limits, c.index); err != nil {
				return "", nil, err
			}
		}
	}
}

func (parser *flowchartParser) readSingleQuotedMetadataString() (Label, *Error) {
	c := &parser.cursor
	openStart := c.offset
	c.offset++ // consume '\''
	contentStart := c.offset
	var builder strings.Builder
	for c.offset < len(c.runes) {
		ch := c.runes[c.offset]
		if ch == '\\' && c.offset+1 < len(c.runes) {
			builder.WriteRune(c.runes[c.offset+1])
			c.offset += 2
			continue
		}
		if ch == '\'' {
			normalized, err := validateAndNormalizeText(builder.String(), contentStart, c.index, c.limits)
			if err != nil {
				return Label{}, err
			}
			c.offset++
			return Label{Text: normalized, Kind: LabelKindString}, nil
		}
		builder.WriteRune(ch)
		c.offset++
	}
	return Label{}, newError(
		DiagnosticUnclosedString,
		c.index.span(openStart, openStart+1),
		"'",
		"unclosed single-quoted metadata string",
	)
}

func (parser *flowchartParser) upsertNode(id, shape string, label *Label, classes []string, span Span) *Error {
	if existingIndex, exists := parser.nodeByID[id]; exists {
		node := &parser.model.Nodes[existingIndex]
		if shape != "" {
			node.Shape = shape
		}
		if label != nil {
			node.Label = *label
		}
		for _, className := range classes {
			if !slices.Contains(node.Classes, className) {
				node.Classes = append(node.Classes, className)
			}
		}
		if node.SubgraphID == "" && len(parser.subgraphStack) > 0 {
			sgIndex := parser.subgraphStack[len(parser.subgraphStack)-1]
			node.SubgraphID = parser.model.Subgraphs[sgIndex].ID
			parser.model.Subgraphs[sgIndex].NodeIDs = append(parser.model.Subgraphs[sgIndex].NodeIDs, id)
		}
		return nil
	}

	if len(parser.model.Nodes)+1 > parser.cursor.limits.MaxNodes {
		return newError(
			DiagnosticTooManyNodes,
			span,
			id,
			"flowchart exceeds maximum node count",
		)
	}

	// Register node as bindable target; fails closed if an explicit edge ID already claimed this ID.
	if err := parser.targets.addUnique(id, TargetFlowchartNode, span); err != nil {
		return err
	}

	resolvedLabel := Label{Text: id, Kind: LabelKindText}
	if label != nil {
		resolvedLabel = *label
	}
	subgraphID := ""
	if len(parser.subgraphStack) > 0 {
		sgIndex := parser.subgraphStack[len(parser.subgraphStack)-1]
		subgraphID = parser.model.Subgraphs[sgIndex].ID
		parser.model.Subgraphs[sgIndex].NodeIDs = append(parser.model.Subgraphs[sgIndex].NodeIDs, id)
	}

	node := FlowchartNode{
		ID:         id,
		Label:      resolvedLabel,
		Shape:      shape,
		Classes:    classes,
		SubgraphID: subgraphID,
		Span:       span,
	}
	parser.model.Nodes = append(parser.model.Nodes, node)
	parser.nodeByID[id] = len(parser.model.Nodes) - 1
	return nil
}

func (parser *flowchartParser) addEdge(fromID, toID string, edgeOp parsedFlowchartEdgeOp, explicitAlreadyClaimed bool) *Error {
	if len(parser.model.Edges)+1 > parser.cursor.limits.MaxEdges {
		return newError(
			DiagnosticTooManyEdges,
			edgeOp.span,
			edgeOp.explicitID,
			"flowchart exceeds maximum edge count",
		)
	}

	var edgeID string
	userDefined := false
	if edgeOp.explicitID != "" {
		edgeID = edgeOp.explicitID
		userDefined = true
		if !explicitAlreadyClaimed {
			if err := parser.targets.addUnique(edgeID, TargetFlowchartEdge, edgeOp.span); err != nil {
				return err
			}
		}
	} else {
		pairKey := fromID + "\x00" + toID
		edgeOrdinal := parser.edgePairCounts[pairKey]
		parser.edgePairCounts[pairKey] = edgeOrdinal + 1
		edgeID = "L_" + fromID + "_" + toID + "_" + strconv.Itoa(edgeOrdinal)
	}

	var labelCopy *Label
	if edgeOp.label != nil {
		copied := *edgeOp.label
		labelCopy = &copied
	}

	parser.model.Edges = append(parser.model.Edges, FlowchartEdge{
		ID:            edgeID,
		UserDefinedID: userDefined,
		From:          fromID,
		To:            toID,
		Stroke:        edgeOp.stroke,
		ArrowType:     edgeOp.arrowType,
		Length:        edgeOp.length,
		Label:         labelCopy,
		Span:          edgeOp.span,
	})
	return nil
}

func splitStyleList(raw string) []string {
	parts := strings.Split(raw, ",")
	styles := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			styles = append(styles, trimmed)
		}
	}
	return styles
}
