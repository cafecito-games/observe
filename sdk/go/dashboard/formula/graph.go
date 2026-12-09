// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"maps"
	"slices"
)

// RefKind classifies an identifier referenced by a formula expression.
type RefKind int

const (
	// RefLeaf indicates an identifier that resolves to a declared leaf symbol.
	RefLeaf RefKind = iota
	// RefFormula indicates an identifier that resolves to a declared named formula.
	RefFormula
	// RefReserved indicates an identifier reserved for a future formula function
	// or keyword.
	RefReserved
	// RefUnknown indicates an identifier that matches no declared leaf, declared
	// formula, or reserved name.
	RefUnknown
)

// RefIssue describes an identifier in a formula expression that did not resolve
// to a declared leaf or named formula.
type RefIssue struct {
	Formula string
	Name    string
	Kind    RefKind
}

// ClassifiedRefs partitions the distinct references of one expression into
// declared leaf symbols, declared named formulas, and unresolved or reserved
// references, each in deterministic left-to-right first-appearance order.
type ClassifiedRefs struct {
	Leaves   []string
	Formulas []string
	Issues   []RefIssue
}

// ClassifyRefs resolves each distinct identifier in expression against the
// declared leaf and formula name sets. Leaves take precedence over formulas
// when a name appears in both sets so callers that report name clashes
// separately do not also emit spurious formula cycles.
func ClassifyRefs(expression Expr, leaves, formulas map[string]struct{}) ClassifiedRefs {
	return classifyRefs("", expression, leaves, formulas)
}

func classifyRefs(formulaName string, expression Expr, leaves, formulas map[string]struct{}) ClassifiedRefs {
	var classified ClassifiedRefs
	for _, reference := range QueryRefs(expression) {
		_, isLeaf := leaves[reference]
		_, isFormula := formulas[reference]
		switch {
		case isLeaf:
			classified.Leaves = append(classified.Leaves, reference)
		case isFormula:
			classified.Formulas = append(classified.Formulas, reference)
		case IsReservedName(reference):
			classified.Issues = append(classified.Issues, RefIssue{
				Formula: formulaName,
				Name:    reference,
				Kind:    RefReserved,
			})
		default:
			classified.Issues = append(classified.Issues, RefIssue{
				Formula: formulaName,
				Name:    reference,
				Kind:    RefUnknown,
			})
		}
	}
	return classified
}

// ReferenceGraph holds the resolved dependency structure of a set of named
// formulas over declared leaf symbols.
type ReferenceGraph struct {
	// Order lists every acyclic formula with a non-nil expression in
	// deterministic topological order (dependencies before dependents).
	Order []string

	// Cycles lists each detected reference cycle as a closed path starting and
	// ending at the first-visited member (for example, ["first", "second", "first"]).
	Cycles [][]string

	// Cyclic marks every formula that sits on or transitively depends on a
	// reference cycle.
	Cyclic map[string]bool

	// DirectLeaves maps each parsed formula to the leaf symbols it references
	// directly, in left-to-right first-appearance order.
	DirectLeaves map[string][]string

	// DirectFormulas maps each parsed formula to the named formulas it
	// references directly, in left-to-right first-appearance order.
	DirectFormulas map[string][]string

	// Leaves maps each acyclic parsed formula to all leaf symbols it reads
	// directly or transitively, deduplicated in first-appearance order.
	Leaves map[string][]string

	// Issues maps each parsed formula to any reserved or unknown references it
	// contains, in left-to-right first-appearance order.
	Issues map[string][]RefIssue
}

// ResolveGraph builds the dependency graph for a map of declared formulas over
// declared leaf symbols. A nil Expr entry records a formula name as declared so
// references to it are classified as formula references rather than undeclared
// symbols, while contributing no outgoing edges and remaining excluded from
// Order.
func ResolveGraph(expressions map[string]Expr, leaves map[string]struct{}) ReferenceGraph {
	graph := ReferenceGraph{
		Cyclic:         make(map[string]bool),
		DirectLeaves:   make(map[string][]string, len(expressions)),
		DirectFormulas: make(map[string][]string, len(expressions)),
		Leaves:         make(map[string][]string, len(expressions)),
		Issues:         make(map[string][]RefIssue),
	}
	if len(expressions) == 0 {
		return graph
	}

	names := slices.Sorted(maps.Keys(expressions))
	formulaSet := make(map[string]struct{}, len(names))
	for _, name := range names {
		formulaSet[name] = struct{}{}
	}

	for _, name := range names {
		expression := expressions[name]
		if expression == nil {
			continue
		}
		classified := classifyRefs(name, expression, leaves, formulaSet)
		graph.DirectLeaves[name] = classified.Leaves
		graph.DirectFormulas[name] = classified.Formulas
		if len(classified.Issues) > 0 {
			graph.Issues[name] = classified.Issues
		}
	}

	const (
		unvisited = 0
		onStack   = 1
		done      = 2
	)
	state := make(map[string]int, len(names))
	reported := make(map[string]struct{}, len(names))
	var stack []string

	var visit func(name string) bool
	visit = func(name string) bool {
		switch state[name] {
		case onStack:
			cycleStart := slices.Index(stack, name)
			if cycleStart < 0 {
				return true
			}
			path := append(slices.Clone(stack[cycleStart:]), name)
			if _, already := reported[path[0]]; !already {
				for _, member := range path {
					reported[member] = struct{}{}
				}
				graph.Cycles = append(graph.Cycles, path)
			}
			return true
		case done:
			return graph.Cyclic[name]
		}

		state[name] = onStack
		stack = append(stack, name)
		cyclic := false
		for _, reference := range graph.DirectFormulas[name] {
			if visit(reference) {
				cyclic = true
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = done

		if cyclic {
			graph.Cyclic[name] = true
		} else if expressions[name] != nil {
			graph.Order = append(graph.Order, name)
		}
		return cyclic
	}

	for _, name := range names {
		if state[name] == unvisited {
			visit(name)
		}
	}

	for _, name := range graph.Order {
		expression := expressions[name]
		var expanded []string
		for _, reference := range QueryRefs(expression) {
			if _, isLeaf := leaves[reference]; isLeaf {
				expanded = append(expanded, reference)
				continue
			}
			if _, isFormula := formulaSet[reference]; isFormula {
				expanded = append(expanded, graph.Leaves[reference]...)
			}
		}
		graph.Leaves[name] = dedupeInOrder(expanded)
	}

	return graph
}

// dedupeInOrder removes repeats while keeping first-appearance order.
func dedupeInOrder(names []string) []string {
	if len(names) < 2 {
		return names
	}
	seen := make(map[string]struct{}, len(names))
	deduped := make([]string, 0, len(names))
	for _, name := range names {
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		deduped = append(deduped, name)
	}
	return deduped
}
