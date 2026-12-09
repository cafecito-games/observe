// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package formula parses, compiles, and evaluates the arithmetic expressions a
// dashboard widget may carry over named queries, such as "errors / total * 100".
//
// The grammar is deliberately small: the four arithmetic operators,
// parentheses, decimal literals with optional exponent, and query names. It
// has no functions and no time-shift, and the names a function might later
// claim are reserved so that adding one does not break a stored board.
//
// The package is organised as:
//
//   - lex.go: the byte-oriented scanner and its diagnostics for characters
//     that look like operators but are not, such as an en dash.
//   - parse.go: Parse, the recursive-descent parser, and the input limits.
//   - ast.go: the expression nodes, their canonical text, and their source
//     spans.
//   - error.go: Error, which locates a failure by rune offset so an editor can
//     underline it.
//   - fold.go: Fold, which collapses constant subexpressions and rejects the
//     ones that can never produce a value.
//   - walk.go: the iterative traversals, QueryRefs and HasDivision.
//   - reserved.go: the identifiers reserved for future functions.
//   - graph.go: ClassifyRefs and ResolveGraph, the shared reference-graph,
//     cycle-detection, topological-ordering, and leaf-expansion primitives.
//   - compile.go: Compile and Program, compiling named formulas over declared
//     leaf symbols.
//   - eval.go: Scalar, Point, Series, and pure deterministic evaluation over
//     scalars or aligned grouped and ungrouped series.
package formula
