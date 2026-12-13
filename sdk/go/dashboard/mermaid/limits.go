// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

// Limits bounds the size and structural complexity accepted by the Mermaid parser.
type Limits struct {
	// MaxSourceBytes caps raw UTF-8 byte length before rune scanning.
	MaxSourceBytes int
	// MaxLines caps total source lines.
	MaxLines int
	// MaxNodes caps total diagram nodes (vertices, services/groups/junctions, participants, or states).
	MaxNodes int
	// MaxEdges caps total edges, connections, messages, or transitions (counted after fan-out expansion).
	MaxEdges int
	// MaxNestingDepth caps block nesting depth (subgraphs, groups, sequence fragments/boxes/rects, composite states).
	MaxNestingDepth int
	// MaxLabelBytes caps the UTF-8 byte length of any single label, title, description, or message text.
	MaxLabelBytes int
	// MaxIdentifierBytes caps the UTF-8 byte length of any single identifier or observe-id.
	MaxIdentifierBytes int
}

// DefaultLimits defines the hard upper bounds enforced by default.
var DefaultLimits = Limits{
	MaxSourceBytes:     32768,
	MaxLines:           500,
	MaxNodes:           128,
	MaxEdges:           256,
	MaxNestingDepth:    8,
	MaxLabelBytes:      512,
	MaxIdentifierBytes: 128,
}

// Options configures parsing behavior.
type Options struct {
	// Limits optionally tightens parser bounds. Zero fields inherit DefaultLimits;
	// any value greater than DefaultLimits is clamped to DefaultLimits (callers cannot bypass hard caps).
	Limits Limits
}

func resolveLimits(options Options) Limits {
	clamp := func(value, hardMax int) int {
		if value <= 0 || value > hardMax {
			return hardMax
		}
		return value
	}
	return Limits{
		MaxSourceBytes:     clamp(options.Limits.MaxSourceBytes, DefaultLimits.MaxSourceBytes),
		MaxLines:           clamp(options.Limits.MaxLines, DefaultLimits.MaxLines),
		MaxNodes:           clamp(options.Limits.MaxNodes, DefaultLimits.MaxNodes),
		MaxEdges:           clamp(options.Limits.MaxEdges, DefaultLimits.MaxEdges),
		MaxNestingDepth:    clamp(options.Limits.MaxNestingDepth, DefaultLimits.MaxNestingDepth),
		MaxLabelBytes:      clamp(options.Limits.MaxLabelBytes, DefaultLimits.MaxLabelBytes),
		MaxIdentifierBytes: clamp(options.Limits.MaxIdentifierBytes, DefaultLimits.MaxIdentifierBytes),
	}
}
