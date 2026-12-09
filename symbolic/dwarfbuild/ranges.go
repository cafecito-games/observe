// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dwarfbuild

import (
	"cmp"
	"container/heap"
	"slices"

	"github.com/cafecito-games/observe/symbolic/symcache"
)

type spanRecord struct {
	start       uint32
	end         uint32
	funcID      uint32
	file        uint32
	line        uint32
	inlineDepth uint16
	origWidth   uint32
	order       uint32
}

// spanBetter reports whether candidate has higher priority than other when both
// cover the same address. Higher inline depth wins first; at equal depth the
// narrower original span wins; ties break deterministically.
func spanBetter(candidate spanRecord, other spanRecord) bool {
	if candidate.inlineDepth != other.inlineDepth {
		return candidate.inlineDepth > other.inlineDepth
	}
	if candidate.origWidth != other.origWidth {
		return candidate.origWidth < other.origWidth
	}
	if candidate.start != other.start {
		return candidate.start > other.start
	}
	if candidate.funcID != other.funcID {
		return candidate.funcID < other.funcID
	}
	return candidate.order < other.order
}

type spanHeap []spanRecord

func (h spanHeap) Len() int { return len(h) }

func (h spanHeap) Less(i int, j int) bool {
	return spanBetter(h[i], h[j])
}

func (h spanHeap) Swap(i int, j int) {
	h[i], h[j] = h[j], h[i]
}

func (h *spanHeap) Push(item any) {
	*h = append(*h, item.(spanRecord))
}

func (h *spanHeap) Pop() any {
	old := *h
	last := len(old) - 1
	item := old[last]
	*h = old[:last]
	return item
}

// deoverlapSpans sorts spans by start address and resolves all overlaps using
// spanBetter so the returned slice is strictly ascending and non-overlapping.
func deoverlapSpans(spans []spanRecord) []spanRecord {
	if len(spans) == 0 {
		return nil
	}

	slices.SortFunc(spans, func(a spanRecord, b spanRecord) int {
		if c := cmp.Compare(a.start, b.start); c != 0 {
			return c
		}
		if spanBetter(a, b) {
			return -1
		}
		if spanBetter(b, a) {
			return 1
		}
		return cmp.Compare(a.end, b.end)
	})

	alreadyDisjoint := true
	for index := 1; index < len(spans); index++ {
		if spans[index].start < spans[index-1].end {
			alreadyDisjoint = false
			break
		}
	}
	if alreadyDisjoint {
		return spans
	}

	result := make([]spanRecord, 0, len(spans))
	var active spanHeap
	nextIndex := 0
	position := spans[0].start

	for nextIndex < len(spans) || len(active) > 0 {
		if len(active) == 0 {
			position = spans[nextIndex].start
		}
		for nextIndex < len(spans) && spans[nextIndex].start <= position {
			heap.Push(&active, spans[nextIndex])
			nextIndex++
		}
		for len(active) > 0 && active[0].end <= position {
			heap.Pop(&active)
		}
		if len(active) == 0 {
			continue
		}

		winner := active[0]
		nextPosition := winner.end
		if nextIndex < len(spans) && spans[nextIndex].start < nextPosition {
			nextPosition = spans[nextIndex].start
		}

		if position < nextPosition {
			emitted := winner
			emitted.start = position
			emitted.end = nextPosition
			result = append(result, emitted)
		}
		position = nextPosition
	}

	return result
}

type lineInterval struct {
	start uint32
	end   uint32
	file  string
	line  uint32
}

// normalizeLineIntervals sorts line intervals by start address and resolves any
// overlapping sequences by keeping the narrower (or later-starting) interval.
func normalizeLineIntervals(intervals []lineInterval) []lineInterval {
	if len(intervals) <= 1 {
		return intervals
	}

	slices.SortFunc(intervals, func(a lineInterval, b lineInterval) int {
		if c := cmp.Compare(a.start, b.start); c != 0 {
			return c
		}
		return cmp.Compare(a.end, b.end)
	})

	alreadyDisjoint := true
	for index := 1; index < len(intervals); index++ {
		if intervals[index].start < intervals[index-1].end {
			alreadyDisjoint = false
			break
		}
	}
	if alreadyDisjoint {
		return intervals
	}

	// Flatten overlapping line sequences using the same narrowest-wins sweep.
	spans := make([]spanRecord, len(intervals))
	for index, item := range intervals {
		spans[index] = spanRecord{
			start:     item.start,
			end:       item.end,
			funcID:    uint32(index),
			origWidth: item.end - item.start,
			order:     uint32(index),
		}
	}
	flat := deoverlapSpans(spans)
	out := make([]lineInterval, len(flat))
	for index, item := range flat {
		source := intervals[item.funcID]
		out[index] = lineInterval{
			start: item.start,
			end:   item.end,
			file:  source.file,
			line:  source.line,
		}
	}
	return out
}

// attachLineInfo splits each flattened function/inline span against the unit's
// sorted, non-overlapping line intervals. Spans without matching line entries
// retain symcache.NoFile and line 0.
func attachLineInfo(spans []spanRecord, lines []lineInterval, addFile func(string) uint32) []spanRecord {
	if len(spans) == 0 {
		return nil
	}
	if len(lines) == 0 {
		return spans
	}

	out := make([]spanRecord, 0, len(spans))
	lineIndex := 0

	for _, span := range spans {
		for lineIndex < len(lines) && lines[lineIndex].end <= span.start {
			lineIndex++
		}

		cursor := span.start
		scanIndex := lineIndex
		for scanIndex < len(lines) && lines[scanIndex].start < span.end {
			lineEntry := lines[scanIndex]
			if lineEntry.start > cursor {
				gap := span
				gap.start = cursor
				gap.end = lineEntry.start
				gap.file = symcache.NoFile
				gap.line = 0
				out = append(out, gap)
				cursor = lineEntry.start
			}

			overlapEnd := min(span.end, lineEntry.end)
			if cursor < overlapEnd {
				piece := span
				piece.start = cursor
				piece.end = overlapEnd
				if lineEntry.file != "" {
					piece.file = addFile(lineEntry.file)
				} else {
					piece.file = symcache.NoFile
				}
				piece.line = lineEntry.line
				out = append(out, piece)
				cursor = overlapEnd
			}

			if lineEntry.end <= span.end {
				scanIndex++
			} else {
				break
			}
		}

		if cursor < span.end {
			tail := span
			tail.start = cursor
			tail.end = span.end
			tail.file = symcache.NoFile
			tail.line = 0
			out = append(out, tail)
		}
	}

	return out
}

// coalesceToRangeInputs merges adjacent spans that share identical leaf function,
// file, and line metadata into symcache.RangeInput records.
func coalesceToRangeInputs(spans []spanRecord) []symcache.RangeInput {
	if len(spans) == 0 {
		return nil
	}

	inputs := make([]symcache.RangeInput, 0, len(spans))
	for _, span := range spans {
		if span.start >= span.end {
			continue
		}
		if len(inputs) > 0 {
			last := &inputs[len(inputs)-1]
			if last.EndAddr == span.start &&
				last.LeafFunc == span.funcID &&
				last.File == span.file &&
				last.Line == span.line {
				last.EndAddr = span.end
				continue
			}
		}
		inputs = append(inputs, symcache.RangeInput{
			StartAddr: span.start,
			EndAddr:   span.end,
			LeafFunc:  span.funcID,
			File:      span.file,
			Line:      span.line,
		})
	}
	return inputs
}
