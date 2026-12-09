// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustParseForTest(t *testing.T, input string) Expr {
	t.Helper()
	parsed, err := Parse(input)
	require.NoError(t, err)
	return parsed
}

func makeNameSet(names ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	return set
}

func TestClassifyRefsPartitionsInAppearanceOrder(t *testing.T) {
	expression := mustParseForTest(t, "errors + error_rate + sum + missing + total + error_rate + unknown")
	classified := ClassifyRefs(expression, makeNameSet("errors", "total"), makeNameSet("error_rate"))

	assert.Equal(t, []string{"errors", "total"}, classified.Leaves)
	assert.Equal(t, []string{"error_rate"}, classified.Formulas)
	assert.Equal(t, []RefIssue{
		{Name: "sum", Kind: RefReserved},
		{Name: "missing", Kind: RefUnknown},
		{Name: "unknown", Kind: RefUnknown},
	}, classified.Issues)
}

func TestClassifyRefsPrefersLeavesOnNameClash(t *testing.T) {
	expression := mustParseForTest(t, "total + other")
	classified := ClassifyRefs(expression, makeNameSet("total"), makeNameSet("total", "other"))

	assert.Equal(t, []string{"total"}, classified.Leaves)
	assert.Equal(t, []string{"other"}, classified.Formulas)
	assert.Empty(t, classified.Issues)
}

func TestResolveGraphTopologicalOrderAndDiamondLeaves(t *testing.T) {
	expressions := map[string]Expr{
		"final":  mustParseForTest(t, "left + right + z"),
		"left":   mustParseForTest(t, "a + shared"),
		"right":  mustParseForTest(t, "shared + b"),
		"shared": mustParseForTest(t, "c + d"),
	}
	graph := ResolveGraph(expressions, makeNameSet("a", "b", "c", "d", "z"))

	assert.Empty(t, graph.Cycles)
	assert.Empty(t, graph.Cyclic)
	assert.Empty(t, graph.Issues)
	assert.Equal(t, []string{"shared", "left", "right", "final"}, graph.Order)
	assert.Equal(t, []string{"c", "d"}, graph.Leaves["shared"])
	assert.Equal(t, []string{"a", "c", "d"}, graph.Leaves["left"])
	assert.Equal(t, []string{"c", "d", "b"}, graph.Leaves["right"])
	assert.Equal(t, []string{"a", "c", "d", "b", "z"}, graph.Leaves["final"])
}

func TestResolveGraphDetectsCyclesAndDependents(t *testing.T) {
	expressions := map[string]Expr{
		"entry":  mustParseForTest(t, "beta + 1"),
		"beta":   mustParseForTest(t, "gamma + 1"),
		"gamma":  mustParseForTest(t, "beta + 1"),
		"self":   mustParseForTest(t, "self + 1"),
		"normal": mustParseForTest(t, "a + 1"),
	}
	graph := ResolveGraph(expressions, makeNameSet("a"))

	assert.Equal(t, [][]string{
		{"beta", "gamma", "beta"},
		{"self", "self"},
	}, graph.Cycles)
	assert.True(t, graph.Cyclic["entry"])
	assert.True(t, graph.Cyclic["beta"])
	assert.True(t, graph.Cyclic["gamma"])
	assert.True(t, graph.Cyclic["self"])
	assert.False(t, graph.Cyclic["normal"])
	assert.Equal(t, []string{"normal"}, graph.Order)
}

func TestResolveGraphTreatsNilExprAsDeclaredWithoutOutgoingEdges(t *testing.T) {
	expressions := map[string]Expr{
		"broken": nil,
		"caller": mustParseForTest(t, "broken + a"),
	}
	graph := ResolveGraph(expressions, makeNameSet("a"))

	assert.Empty(t, graph.Issues)
	assert.Empty(t, graph.Cycles)
	assert.Equal(t, []string{"broken"}, graph.DirectFormulas["caller"])
	assert.Equal(t, []string{"caller"}, graph.Order)
	assert.Equal(t, []string{"a"}, graph.Leaves["caller"])
}
