// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package mermaid

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mermaidConformanceCorpus struct {
	Version  int                      `json:"version"`
	Limits   mermaidConformanceLimits `json:"limits"`
	Accepted []mermaidAcceptedCase    `json:"accepted"`
	Rejected []mermaidRejectedCase    `json:"rejected"`
}

type mermaidConformanceLimits struct {
	MaxSourceBytes     int `json:"max_source_bytes"`
	MaxLines           int `json:"max_lines"`
	MaxNodes           int `json:"max_nodes"`
	MaxEdges           int `json:"max_edges"`
	MaxNestingDepth    int `json:"max_nesting_depth"`
	MaxLabelBytes      int `json:"max_label_bytes"`
	MaxIdentifierBytes int `json:"max_identifier_bytes"`
}

type mermaidTargetExpectation struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

type mermaidAmbiguousExpectation struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	SpanCount int    `json:"span_count"`
}

type mermaidAcceptedCase struct {
	Name             string                        `json:"name"`
	Input            string                        `json:"input"`
	Syntax           string                        `json:"syntax"`
	HeaderKeyword    string                        `json:"header_keyword"`
	Direction        string                        `json:"direction"`
	NodeCount        int                           `json:"node_count"`
	EdgeCount        int                           `json:"edge_count"`
	BindableTargets  []mermaidTargetExpectation    `json:"bindable_targets"`
	AmbiguousTargets []mermaidAmbiguousExpectation `json:"ambiguous_targets"`
}

type mermaidRejectedCase struct {
	Name        string `json:"name"`
	Input       string `json:"input"`
	Kind        string `json:"kind"`
	StartLine   int    `json:"start_line"`
	StartColumn int    `json:"start_column"`
	StartOffset int    `json:"start_offset"`
	EndOffset   int    `json:"end_offset"`
}

func loadMermaidConformanceCorpus(t testing.TB) mermaidConformanceCorpus {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "conformance_v1.json"))
	require.NoError(t, err)

	var corpus mermaidConformanceCorpus
	require.NoError(t, json.Unmarshal(raw, &corpus))
	require.Equal(t, 1, corpus.Version)
	return corpus
}

func documentMetrics(doc *Document) (direction string, nodeCount int, edgeCount int) {
	switch doc.Syntax {
	case SyntaxFlowchart:
		return doc.Flowchart.Direction, len(doc.Flowchart.Nodes), len(doc.Flowchart.Edges)
	case SyntaxArchitecture:
		nodes := len(doc.Architecture.Groups) + len(doc.Architecture.Services) + len(doc.Architecture.Junctions)
		return "", nodes, len(doc.Architecture.Edges)
	case SyntaxSequence:
		return "", len(doc.Sequence.Participants), countSequenceMessages(doc.Sequence.Statements)
	case SyntaxState:
		return doc.State.Direction, len(doc.State.States), len(doc.State.Transitions)
	default:
		return "", 0, 0
	}
}

func countSequenceMessages(statements []SequenceStatement) int {
	total := 0
	for _, stmt := range statements {
		if stmt.Message != nil {
			total++
		}
		if stmt.Rect != nil {
			total += countSequenceMessages(stmt.Rect.Statements)
		}
		if stmt.Fragment != nil {
			for _, section := range stmt.Fragment.Sections {
				total += countSequenceMessages(section.Statements)
			}
		}
	}
	return total
}

func TestSharedConformanceCorpus(t *testing.T) {
	corpus := loadMermaidConformanceCorpus(t)
	require.GreaterOrEqual(t, len(corpus.Accepted)+len(corpus.Rejected), 80)

	assert.Equal(t, DefaultLimits.MaxSourceBytes, corpus.Limits.MaxSourceBytes)
	assert.Equal(t, DefaultLimits.MaxLines, corpus.Limits.MaxLines)
	assert.Equal(t, DefaultLimits.MaxNodes, corpus.Limits.MaxNodes)
	assert.Equal(t, DefaultLimits.MaxEdges, corpus.Limits.MaxEdges)
	assert.Equal(t, DefaultLimits.MaxNestingDepth, corpus.Limits.MaxNestingDepth)
	assert.Equal(t, DefaultLimits.MaxLabelBytes, corpus.Limits.MaxLabelBytes)
	assert.Equal(t, DefaultLimits.MaxIdentifierBytes, corpus.Limits.MaxIdentifierBytes)

	t.Run("accepted", func(t *testing.T) {
		for _, testCase := range corpus.Accepted {
			t.Run(testCase.Name, func(t *testing.T) {
				detectedSyntax, detectedKeyword, detectErr := Detect(testCase.Input)
				require.NoError(t, detectErr)
				assert.Equal(t, Syntax(testCase.Syntax), detectedSyntax)
				assert.Equal(t, testCase.HeaderKeyword, detectedKeyword)

				doc, err := Parse(testCase.Input)
				require.NoError(t, err)
				require.NotNil(t, doc)
				assert.Equal(t, Syntax(testCase.Syntax), doc.Syntax)
				assert.Equal(t, testCase.HeaderKeyword, doc.HeaderKeyword)

				direction, nodeCount, edgeCount := documentMetrics(doc)
				assert.Equal(t, testCase.Direction, direction)
				assert.Equal(t, testCase.NodeCount, nodeCount)
				assert.Equal(t, testCase.EdgeCount, edgeCount)

				actualBindable := make([]mermaidTargetExpectation, 0, len(doc.Targets.Bindable))
				for _, target := range doc.Targets.Bindable {
					actualBindable = append(actualBindable, mermaidTargetExpectation{
						ID:   target.ID,
						Kind: string(target.Kind),
					})
				}
				assert.Equal(t, testCase.BindableTargets, actualBindable)

				actualAmbiguous := make([]mermaidAmbiguousExpectation, 0, len(doc.Targets.Ambiguous))
				for _, target := range doc.Targets.Ambiguous {
					actualAmbiguous = append(actualAmbiguous, mermaidAmbiguousExpectation{
						ID:        target.ID,
						Kind:      string(target.Kind),
						SpanCount: len(target.Spans),
					})
				}
				assert.Equal(t, testCase.AmbiguousTargets, actualAmbiguous)

				// Verify span invariants on all targets.
				runeCount := utf8.RuneCountInString(testCase.Input)
				for _, target := range doc.Targets.Bindable {
					assertValidSpan(t, target.Span, runeCount)
				}
				for _, target := range doc.Targets.Ambiguous {
					for _, span := range target.Spans {
						assertValidSpan(t, span, runeCount)
					}
				}
			})
		}
	})

	t.Run("rejected", func(t *testing.T) {
		for _, testCase := range corpus.Rejected {
			t.Run(testCase.Name, func(t *testing.T) {
				doc, err := Parse(testCase.Input)
				require.Error(t, err)
				assert.Nil(t, doc)

				var mermaidErr *Error
				require.ErrorAs(t, err, &mermaidErr)
				assert.Equal(t, DiagnosticKind(testCase.Kind), mermaidErr.Kind)
				assert.Equal(t, testCase.StartLine, mermaidErr.Span.StartLine)
				assert.Equal(t, testCase.StartColumn, mermaidErr.Span.StartColumn)
				assert.Equal(t, testCase.StartOffset, mermaidErr.Span.StartOffset)
				assert.Equal(t, testCase.EndOffset, mermaidErr.Span.EndOffset)

				runeCount := utf8.RuneCountInString(testCase.Input)
				if mermaidErr.Span.StartOffset != NoPosition {
					assertValidSpan(t, mermaidErr.Span, runeCount)
				}
			})
		}
	})
}

func assertValidSpan(t testing.TB, span Span, runeCount int) {
	t.Helper()
	assert.GreaterOrEqual(t, span.StartOffset, 0)
	assert.LessOrEqual(t, span.StartOffset, span.EndOffset)
	assert.LessOrEqual(t, span.EndOffset, runeCount)
	assert.GreaterOrEqual(t, span.StartLine, 1)
	assert.GreaterOrEqual(t, span.StartColumn, 1)
	assert.GreaterOrEqual(t, span.EndLine, span.StartLine)
	assert.GreaterOrEqual(t, span.EndColumn, 1)
}

func FuzzParse(f *testing.F) {
	corpus := loadMermaidConformanceCorpus(f)
	for _, item := range corpus.Accepted {
		f.Add(item.Input)
	}
	for _, item := range corpus.Rejected {
		f.Add(item.Input)
	}
	f.Add("flowchart LR\n  A[e\u0301] --> B[\U0001F468\u200D\U0001F469\u200D\U0001F467\u200D\U0001F466]\n")
	f.Add("sequenceDiagram\n  A<<-->>+B: \u2013\n")
	f.Add("architecture-beta\n  group g(cloud)[G]\n  service a(server)[A] in g\n  a{group}:R <--[x]--> L:a\n")
	f.Add("stateDiagram-v2\n  state S {\n    [*] --> A\n    --\n    [*] --> B\n  }\n")
	f.Add(strings.Repeat("(", 64))

	f.Fuzz(func(t *testing.T, input string) {
		doc, err := Parse(input)
		if err != nil {
			var mermaidErr *Error
			require.ErrorAs(t, err, &mermaidErr)
			if utf8.ValidString(input) && mermaidErr.Span.StartOffset != NoPosition {
				runeCount := utf8.RuneCountInString(input)
				assertValidSpan(t, mermaidErr.Span, runeCount)
			}
			return
		}
		require.NotNil(t, doc)
		runeCount := utf8.RuneCountInString(input)
		for _, target := range doc.Targets.Bindable {
			assertValidSpan(t, target.Span, runeCount)
		}
		for _, target := range doc.Targets.Ambiguous {
			for _, span := range target.Spans {
				assertValidSpan(t, span, runeCount)
			}
		}
	})
}
