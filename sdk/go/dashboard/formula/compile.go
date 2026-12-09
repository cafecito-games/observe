// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// CompileError describes why a set of named formulas failed to compile.
// When compilation fails during parsing or constant folding, Err wraps the
// underlying *Error so callers can inspect its source span with errors.As.
type CompileError struct {
	Formula string
	Symbol  string
	Cycle   []string
	Message string
	Err     error
}

// Error returns a human-readable description of the compilation failure.
func (e *CompileError) Error() string {
	if e.Formula != "" {
		return fmt.Sprintf("formula %q: %s", e.Formula, e.Message)
	}
	return e.Message
}

// Unwrap returns the underlying parse or fold error, if any.
func (e *CompileError) Unwrap() error {
	return e.Err
}

// Program is an immutable, compiled set of named formulas over declared leaf
// symbols. Formulas are parsed, constant-folded, validated against unknown
// references and cycles, and ordered topologically for deterministic evaluation.
type Program struct {
	order       []string
	leaves      map[string]struct{}
	usedLeaves  []string
	expressions map[string]Expr
	leafRefs    map[string][]string
}

// Compile parses, folds, and validates expressions against the declared leaf
// symbol names, returning a compiled Program ready for scalar or series
// evaluation. On any failure, Compile returns a nil Program and a non-nil error.
func Compile(expressions map[string]string, leaves []string) (*Program, error) {
	leafSet := make(map[string]struct{}, len(leaves))
	for _, leaf := range leaves {
		if !isValidIdentifier(leaf) {
			return nil, &CompileError{
				Symbol:  leaf,
				Message: fmt.Sprintf("invalid leaf name %q", leaf),
			}
		}
		if IsReservedName(leaf) {
			return nil, &CompileError{
				Symbol:  leaf,
				Message: fmt.Sprintf("leaf name %q is reserved for a future formula function", leaf),
			}
		}
		if _, duplicate := leafSet[leaf]; duplicate {
			return nil, &CompileError{
				Symbol:  leaf,
				Message: fmt.Sprintf("duplicate leaf name %q", leaf),
			}
		}
		leafSet[leaf] = struct{}{}
	}

	names := slices.Sorted(maps.Keys(expressions))
	for _, name := range names {
		if !isValidIdentifier(name) {
			return nil, &CompileError{
				Formula: name,
				Symbol:  name,
				Message: fmt.Sprintf("invalid formula name %q", name),
			}
		}
		if IsReservedName(name) {
			return nil, &CompileError{
				Formula: name,
				Symbol:  name,
				Message: fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a formula name", name),
			}
		}
		if _, clash := leafSet[name]; clash {
			return nil, &CompileError{
				Formula: name,
				Symbol:  name,
				Message: fmt.Sprintf("%q is declared as both a leaf and a formula", name),
			}
		}
	}

	folded := make(map[string]Expr, len(names))
	for _, name := range names {
		parsed, err := Parse(expressions[name])
		if err != nil {
			return nil, &CompileError{
				Formula: name,
				Message: err.Error(),
				Err:     err,
			}
		}
		collapsed, err := Fold(parsed)
		if err != nil {
			return nil, &CompileError{
				Formula: name,
				Message: err.Error(),
				Err:     err,
			}
		}
		folded[name] = collapsed
	}

	graph := ResolveGraph(folded, leafSet)

	for _, name := range names {
		issues := graph.Issues[name]
		if len(issues) == 0 {
			continue
		}
		first := issues[0]
		if first.Kind == RefReserved {
			return nil, &CompileError{
				Formula: name,
				Symbol:  first.Name,
				Message: fmt.Sprintf("%q is reserved for a future formula function and cannot be used as a name", first.Name),
			}
		}
		return nil, &CompileError{
			Formula: name,
			Symbol:  first.Name,
			Message: fmt.Sprintf("references unknown symbol %q", first.Name),
		}
	}

	if len(graph.Cycles) > 0 {
		cycle := slices.Clone(graph.Cycles[0])
		return nil, &CompileError{
			Formula: cycle[0],
			Cycle:   cycle,
			Message: fmt.Sprintf("formula reference cycle: %s", strings.Join(cycle, " -> ")),
		}
	}

	usedLeafSet := make(map[string]struct{})
	for _, name := range graph.Order {
		for _, leaf := range graph.Leaves[name] {
			usedLeafSet[leaf] = struct{}{}
		}
	}
	usedLeaves := slices.Sorted(maps.Keys(usedLeafSet))

	return &Program{
		order:       graph.Order,
		leaves:      leafSet,
		usedLeaves:  usedLeaves,
		expressions: folded,
		leafRefs:    graph.Leaves,
	}, nil
}

// Order returns the compiled formula names in deterministic topological
// evaluation order (dependencies before the formulas that reference them).
func (p *Program) Order() []string {
	if p == nil {
		return nil
	}
	return slices.Clone(p.order)
}

// Expr returns a copy of the folded expression tree for the named formula.
func (p *Program) Expr(name string) (Expr, bool) {
	if p == nil {
		return nil, false
	}
	expression, ok := p.expressions[name]
	if !ok {
		return nil, false
	}
	return cloneExpr(expression), true
}

func cloneExpr(node Expr) Expr {
	switch typed := node.(type) {
	case *NumberExpr:
		cloned := *typed
		return &cloned
	case *QueryRefExpr:
		cloned := *typed
		return &cloned
	case *UnaryExpr:
		return &UnaryExpr{
			Op:       typed.Op,
			Operand:  cloneExpr(typed.Operand),
			Position: typed.Position,
		}
	case *BinaryExpr:
		return &BinaryExpr{
			Op:       typed.Op,
			Left:     cloneExpr(typed.Left),
			Right:    cloneExpr(typed.Right),
			Position: typed.Position,
		}
	default:
		return node
	}
}

// LeafRefs returns the distinct leaf symbols that the named formula reads
// directly or transitively, in deterministic first-appearance order.
func (p *Program) LeafRefs(name string) []string {
	if p == nil {
		return nil
	}
	return slices.Clone(p.leafRefs[name])
}

func isValidIdentifier(name string) bool {
	if len(name) == 0 || !isIdentStart(name[0]) {
		return false
	}
	for index := 1; index < len(name); index++ {
		if !isIdentContinue(name[index]) {
			return false
		}
	}
	return true
}
