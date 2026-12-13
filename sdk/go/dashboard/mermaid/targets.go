// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import "slices"

// TargetKind classifies a bindable diagram element.
type TargetKind string

// Bindable diagram target categories across all four Mermaid syntaxes.
const (
	TargetFlowchartNode          TargetKind = "node"
	TargetFlowchartEdge          TargetKind = "edge"
	TargetArchitectureService    TargetKind = "service"
	TargetArchitectureGroup      TargetKind = "group"
	TargetArchitectureConnection TargetKind = "connection"
	TargetSequenceParticipant    TargetKind = "participant"
	TargetSequenceMessage        TargetKind = "message"
	TargetState                  TargetKind = "state"
	TargetStateTransition        TargetKind = "transition"
)

// Target represents a uniquely addressable, bindable diagram target.
type Target struct {
	ID   string     `json:"id"`
	Kind TargetKind `json:"kind"`
	Span Span       `json:"span"`
}

// AmbiguousTarget records a selector produced by two or more edges or transitions.
type AmbiguousTarget struct {
	ID    string     `json:"id"`
	Kind  TargetKind `json:"kind"`
	Spans []Span     `json:"spans"`
}

// TargetInventory holds the deterministic bindable and ambiguous targets of a parsed diagram.
type TargetInventory struct {
	Bindable  []Target          `json:"bindable"`
	Ambiguous []AmbiguousTarget `json:"ambiguous"`
}

// Lookup finds a uniquely bindable target by ID.
func (inventory TargetInventory) Lookup(id string) (Target, bool) {
	for _, target := range inventory.Bindable {
		if target.ID == id {
			return target, true
		}
	}
	return Target{}, false
}

// IsAmbiguous reports whether id refers to an ambiguous selector.
func (inventory TargetInventory) IsAmbiguous(id string) (AmbiguousTarget, bool) {
	for _, target := range inventory.Ambiguous {
		if target.ID == id {
			return target, true
		}
	}
	return AmbiguousTarget{}, false
}

// architectureConnectionSelector builds the canonical architecture edge selector.
func architectureConnectionSelector(leftID string, leftSide ArchitectureSide, rightSide ArchitectureSide, rightID string) string {
	return leftID + ":" + string(leftSide) + "--" + string(rightSide) + ":" + rightID
}

// stateTransitionSelector builds the canonical state transition selector.
func stateTransitionSelector(fromDisplay, toDisplay, trimmedLabel string) string {
	if trimmedLabel == "" {
		return fromDisplay + "->" + toDisplay
	}
	return fromDisplay + "->" + toDisplay + ":" + trimmedLabel
}

type targetRecord struct {
	id       string
	kind     TargetKind
	spans    []Span
	sequence int
}

// targetInventoryBuilder collects targets in deterministic source order and splits
// unique targets into Bindable and repeated selectors into Ambiguous.
type targetInventoryBuilder struct {
	entries  []*targetRecord
	byID     map[string]*targetRecord
	sequence int
}

func newTargetInventoryBuilder() *targetInventoryBuilder {
	return &targetInventoryBuilder{
		byID: make(map[string]*targetRecord),
	}
}

// addUnique records a target whose ID must be globally unique.
// If the ID already exists, it returns a duplicate_target_id error at span.
func (builder *targetInventoryBuilder) addUnique(id string, kind TargetKind, span Span) *Error {
	if existing, exists := builder.byID[id]; exists {
		return newError(
			DiagnosticDuplicateTargetID,
			span,
			id,
			"duplicate target ID "+quoteToken(id)+" (already declared as "+string(existing.kind)+")",
		)
	}
	record := &targetRecord{
		id:       id,
		kind:     kind,
		spans:    []Span{span},
		sequence: builder.sequence,
	}
	builder.sequence++
	builder.entries = append(builder.entries, record)
	builder.byID[id] = record
	return nil
}

// addSelectable records a selector (architecture connection or state transition)
// where duplicate occurrences become ambiguous rather than a static parse error.
// If the selector collides with a non-selectable target ID of another kind, it fails closed.
func (builder *targetInventoryBuilder) addSelectable(id string, kind TargetKind, span Span) *Error {
	if existing, exists := builder.byID[id]; exists {
		if existing.kind != kind {
			return newError(
				DiagnosticDuplicateTargetID,
				span,
				id,
				"target ID "+quoteToken(id)+" collides with existing "+string(existing.kind),
			)
		}
		existing.spans = append(existing.spans, span)
		return nil
	}
	record := &targetRecord{
		id:       id,
		kind:     kind,
		spans:    []Span{span},
		sequence: builder.sequence,
	}
	builder.sequence++
	builder.entries = append(builder.entries, record)
	builder.byID[id] = record
	return nil
}

func (builder *targetInventoryBuilder) build() TargetInventory {
	ordered := make([]*targetRecord, len(builder.entries))
	copy(ordered, builder.entries)
	slices.SortFunc(ordered, func(left, right *targetRecord) int {
		if left.spans[0].StartOffset != right.spans[0].StartOffset {
			if left.spans[0].StartOffset < right.spans[0].StartOffset {
				return -1
			}
			return 1
		}
		if left.sequence < right.sequence {
			return -1
		}
		if left.sequence > right.sequence {
			return 1
		}
		return 0
	})

	bindable := make([]Target, 0, len(ordered))
	ambiguous := make([]AmbiguousTarget, 0)
	for _, record := range ordered {
		if len(record.spans) == 1 {
			bindable = append(bindable, Target{
				ID:   record.id,
				Kind: record.kind,
				Span: record.spans[0],
			})
			continue
		}
		spansCopy := make([]Span, len(record.spans))
		copy(spansCopy, record.spans)
		ambiguous = append(ambiguous, AmbiguousTarget{
			ID:    record.id,
			Kind:  record.kind,
			Spans: spansCopy,
		})
	}
	return TargetInventory{
		Bindable:  bindable,
		Ambiguous: ambiguous,
	}
}

func quoteToken(token string) string {
	return `"` + token + `"`
}
