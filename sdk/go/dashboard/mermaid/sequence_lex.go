// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "strings"

type sequenceArrowSpec struct {
	literal string
	kind    SequenceArrowKind
}

// All 26 official mermaid-js sequence arrow operators ordered so longer/more specific
// operators match before shorter prefixes.
var sequenceArrowSpecs = []sequenceArrowSpec{
	{literal: "<<-->>", kind: SequenceArrowBidirectionalDotted},
	{literal: "<<->>", kind: SequenceArrowBidirectionalSolid},
	{literal: "-->>", kind: SequenceArrowDotted},
	{literal: "--|\\", kind: SequenceArrowSolidTopDotted},
	{literal: "--|/", kind: SequenceArrowSolidBottomDotted},
	{literal: "--\\\\", kind: SequenceArrowStickTopDotted},
	{literal: "--//", kind: SequenceArrowStickBottomDotted},
	{literal: "/|--", kind: SequenceArrowSolidTopReverseDotted},
	{literal: "\\|--", kind: SequenceArrowSolidBottomReverseDotted},
	{literal: "//--", kind: SequenceArrowStickTopReverseDotted},
	{literal: "\\\\--", kind: SequenceArrowStickBottomReverseDotted},
	{literal: "-->", kind: SequenceArrowDottedOpen},
	{literal: "--x", kind: SequenceArrowDottedCross},
	{literal: "--)", kind: SequenceArrowDottedPoint},
	{literal: "->>", kind: SequenceArrowSolid},
	{literal: "-|\\", kind: SequenceArrowSolidTop},
	{literal: "-|/", kind: SequenceArrowSolidBottom},
	{literal: "-\\\\", kind: SequenceArrowStickTop},
	{literal: "-//", kind: SequenceArrowStickBottom},
	{literal: "/|-", kind: SequenceArrowSolidTopReverse},
	{literal: "\\|-", kind: SequenceArrowSolidBottomReverse},
	{literal: "//-", kind: SequenceArrowStickTopReverse},
	{literal: "\\\\-", kind: SequenceArrowStickBottomReverse},
	{literal: "->", kind: SequenceArrowSolidOpen},
	{literal: "-x", kind: SequenceArrowSolidCross},
	{literal: "-)", kind: SequenceArrowSolidPoint},
}

type sequenceArrowMatch struct {
	arrowStart int
	arrowEnd   int
	kind       SequenceArrowKind
}

// findSequenceArrow finds the first official sequence arrow operator in runes[start:end]
// before any ':'. Returns ok=false if none is found.
func findSequenceArrow(runes []rune, start, end int) (sequenceArrowMatch, bool) {
	colonLimit := end
	for scan := start; scan < end; scan++ {
		if runes[scan] == ':' {
			colonLimit = scan
			break
		}
	}

	for cursor := start; cursor < colonLimit; cursor++ {
		ch := runes[cursor]
		if ch != '-' && ch != '<' && ch != '/' && ch != '\\' {
			continue
		}
		// Must have at least one non-space sender character before the arrow.
		if cursor == start {
			continue
		}
		for _, spec := range sequenceArrowSpecs {
			if matchSequenceArrowLiteral(runes, cursor, colonLimit, spec.literal) {
				litLen := len([]rune(spec.literal))
				return sequenceArrowMatch{
					arrowStart: cursor,
					arrowEnd:   cursor + litLen,
					kind:       spec.kind,
				}, true
			}
		}
	}
	return sequenceArrowMatch{}, false
}

func matchSequenceArrowLiteral(runes []rune, offset, limit int, literal string) bool {
	litRunes := []rune(literal)
	if offset+len(litRunes) > limit {
		return false
	}
	for index, expected := range litRunes {
		actual := runes[offset+index]
		if expected == 'x' {
			if actual != 'x' && actual != 'X' {
				return false
			}
			continue
		}
		if actual != expected {
			return false
		}
	}
	return true
}

func parseSequenceParticipantKind(word string) (SequenceParticipantKind, bool) {
	switch strings.ToLower(word) {
	case "participant":
		return SequenceParticipantDefault, true
	case "actor":
		return SequenceParticipantActor, true
	case "boundary":
		return SequenceParticipantBoundary, true
	case "control":
		return SequenceParticipantControl, true
	case "entity":
		return SequenceParticipantEntity, true
	case "database":
		return SequenceParticipantDatabase, true
	case "collections":
		return SequenceParticipantCollections, true
	case "queue":
		return SequenceParticipantQueue, true
	default:
		return "", false
	}
}

func isSequenceMenuKeyword(wordLower string) bool {
	switch wordLower {
	case "link", "links", "properties", "details":
		return true
	default:
		return false
	}
}

// splitSequenceStatementsOnLine splits runes[start:end] by unquoted, unbraced ';' separators.
type sequenceSlice struct {
	start int
	end   int
}

func splitSequenceStatementsOnLine(runes []rune, start, end int) []sequenceSlice {
	var slices []sequenceSlice
	segStart := start
	inDouble := false
	braceDepth := 0
	for cursor := start; cursor < end; cursor++ {
		ch := runes[cursor]
		if inDouble {
			if ch == '\\' && cursor+1 < end {
				cursor++
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if ch == '"' {
			inDouble = true
			continue
		}
		if ch == '{' {
			braceDepth++
			continue
		}
		if ch == '}' && braceDepth > 0 {
			braceDepth--
			continue
		}
		if ch == ';' && braceDepth == 0 {
			s, e := trimRuneBounds(runes, segStart, cursor)
			if s < e {
				slices = append(slices, sequenceSlice{start: s, end: e})
			}
			segStart = cursor + 1
		}
	}
	s, e := trimRuneBounds(runes, segStart, end)
	if s < e {
		slices = append(slices, sequenceSlice{start: s, end: e})
	}
	return slices
}

func trimRuneBounds(runes []rune, start, end int) (int, int) {
	for start < end && isSpaceOrTab(runes[start]) {
		start++
	}
	for end > start && isSpaceOrTab(runes[end-1]) {
		end--
	}
	return start, end
}
