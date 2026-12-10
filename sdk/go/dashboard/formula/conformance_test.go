// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type conformanceCorpus struct {
	Version       int                    `json:"version"`
	Limits        conformanceLimits      `json:"limits"`
	ReservedNames []string               `json:"reserved_names"`
	Accepted      []conformanceAccepted  `json:"accepted"`
	Rejected      []conformanceRejected  `json:"rejected"`
	ClassifyRefs  []conformanceClassify  `json:"classify_refs"`
	Graphs        []conformanceGraphCase `json:"graphs"`
}

type conformanceLimits struct {
	MaxExpressionBytes int `json:"max_expression_bytes"`
	MaxNestingDepth    int `json:"max_nesting_depth"`
}

type conformanceAccepted struct {
	Name        string   `json:"name"`
	Input       string   `json:"input"`
	Canonical   string   `json:"canonical"`
	Folded      string   `json:"folded"`
	Refs        []string `json:"refs"`
	HasDivision bool     `json:"has_division"`
}

type conformanceRejected struct {
	Name     string `json:"name"`
	Input    string `json:"input"`
	Stage    string `json:"stage"`
	Kind     string `json:"kind"`
	Position int    `json:"position"`
	Length   int    `json:"length"`
}

type conformanceRefIssue struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type conformanceClassify struct {
	Name             string                `json:"name"`
	Input            string                `json:"input"`
	Leaves           []string              `json:"leaves"`
	Formulas         []string              `json:"formulas"`
	ExpectedLeaves   []string              `json:"expected_leaves"`
	ExpectedFormulas []string              `json:"expected_formulas"`
	ExpectedIssues   []conformanceRefIssue `json:"expected_issues"`
}

type conformanceGraphCase struct {
	Name           string                           `json:"name"`
	Leaves         []string                         `json:"leaves"`
	Formulas       map[string]string                `json:"formulas"`
	ExpectedOrder  []string                         `json:"expected_order"`
	ExpectedCycles [][]string                       `json:"expected_cycles"`
	ExpectedCyclic []string                         `json:"expected_cyclic"`
	ExpectedLeaves map[string][]string              `json:"expected_leaves"`
	ExpectedIssues map[string][]conformanceRefIssue `json:"expected_issues"`
}

func loadConformanceCorpus(t testing.TB) conformanceCorpus {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "conformance_v1.json"))
	require.NoError(t, err)

	var corpus conformanceCorpus
	require.NoError(t, json.Unmarshal(raw, &corpus))
	require.Equal(t, 1, corpus.Version)
	return corpus
}

func classifyGoErrorKind(err *Error) string {
	msg := err.Message
	switch {
	case msg == "formula expression is empty":
		return "empty"
	case strings.HasPrefix(msg, "formula exceeds maximum length"):
		return "too_long"
	case strings.HasPrefix(msg, "formula exceeds maximum nesting depth"):
		return "max_depth_exceeded"
	case strings.Contains(msg, "is not an operator") ||
		strings.Contains(msg, "is not valid whitespace") ||
		strings.Contains(msg, "is not valid in a formula"):
		return "confusable_character"
	case strings.HasPrefix(msg, "unexpected character ") || strings.HasPrefix(msg, "invalid UTF-8 byte "):
		return "unexpected_character"
	case strings.HasPrefix(msg, "malformed decimal literal ") || strings.HasPrefix(msg, "malformed numeric literal "):
		return "malformed_number"
	case strings.HasSuffix(msg, " out of range"):
		return "number_out_of_range"
	case strings.Contains(msg, "functions are not supported"):
		return "unsupported_function_call"
	case msg == "empty parentheses":
		return "empty_parentheses"
	case strings.HasPrefix(msg, "expected closing ')'"):
		return "unclosed_parenthesis"
	case msg == "unexpected end of formula":
		return "unexpected_end_of_input"
	case strings.HasPrefix(msg, "unexpected token "):
		return "unexpected_token"
	case msg == "division by zero":
		return "division_by_zero"
	case msg == "constant subexpression overflows to a non-finite value":
		return "constant_overflow"
	default:
		return "unknown:" + msg
	}
}

func TestSharedConformanceCorpus(t *testing.T) {
	corpus := loadConformanceCorpus(t)

	assert.Equal(t, maxExpressionLength, corpus.Limits.MaxExpressionBytes)
	assert.Equal(t, maxNestingDepth, corpus.Limits.MaxNestingDepth)
	assert.Equal(t, ReservedNames(), corpus.ReservedNames)

	t.Run("accepted", func(t *testing.T) {
		for _, testCase := range corpus.Accepted {
			t.Run(testCase.Name, func(t *testing.T) {
				expr, err := Parse(testCase.Input)
				require.NoError(t, err)
				require.NotNil(t, expr)
				assert.Equal(t, testCase.Canonical, expr.String())

				refs := QueryRefs(expr)
				if refs == nil {
					refs = []string{}
				}
				assert.Equal(t, testCase.Refs, refs)
				assert.Equal(t, testCase.HasDivision, HasDivision(expr))

				folded, err := Fold(expr)
				require.NoError(t, err)
				require.NotNil(t, folded)
				assert.Equal(t, testCase.Folded, folded.String())
			})
		}
	})

	t.Run("rejected", func(t *testing.T) {
		for _, testCase := range corpus.Rejected {
			t.Run(testCase.Name, func(t *testing.T) {
				switch testCase.Stage {
				case "parse":
					expr, err := Parse(testCase.Input)
					require.Error(t, err)
					assert.Nil(t, expr)
					var formulaErr *Error
					require.ErrorAs(t, err, &formulaErr)
					assert.Equal(t, testCase.Kind, classifyGoErrorKind(formulaErr))
					assert.Equal(t, testCase.Position, formulaErr.Position)
					assert.Equal(t, testCase.Length, formulaErr.Length)
				case "fold":
					expr, err := Parse(testCase.Input)
					require.NoError(t, err)
					folded, err := Fold(expr)
					require.Error(t, err)
					assert.Nil(t, folded)
					var formulaErr *Error
					require.ErrorAs(t, err, &formulaErr)
					assert.Equal(t, testCase.Kind, classifyGoErrorKind(formulaErr))
					assert.Equal(t, testCase.Position, formulaErr.Position)
					assert.Equal(t, testCase.Length, formulaErr.Length)
				default:
					t.Fatalf("unexpected stage %q", testCase.Stage)
				}
			})
		}
	})

	t.Run("classify_refs", func(t *testing.T) {
		for _, testCase := range corpus.ClassifyRefs {
			t.Run(testCase.Name, func(t *testing.T) {
				expr, err := Parse(testCase.Input)
				require.NoError(t, err)
				classified := ClassifyRefs(expr, makeNameSet(testCase.Leaves...), makeNameSet(testCase.Formulas...))
				assert.Equal(t, nonNilSlice(testCase.ExpectedLeaves), nonNilSlice(classified.Leaves))
				assert.Equal(t, nonNilSlice(testCase.ExpectedFormulas), nonNilSlice(classified.Formulas))
				assert.Equal(t, testCase.ExpectedIssues, toConformanceRefIssues(classified.Issues))
			})
		}
	})

	t.Run("graphs", func(t *testing.T) {
		for _, testCase := range corpus.Graphs {
			t.Run(testCase.Name, func(t *testing.T) {
				expressions := make(map[string]Expr, len(testCase.Formulas))
				for name, raw := range testCase.Formulas {
					expr, err := Parse(raw)
					require.NoError(t, err)
					expressions[name] = expr
				}
				graph := ResolveGraph(expressions, makeNameSet(testCase.Leaves...))
				assert.Equal(t, nonNilSlice(testCase.ExpectedOrder), nonNilSlice(graph.Order))
				if len(testCase.ExpectedCycles) == 0 {
					assert.Empty(t, graph.Cycles)
				} else {
					assert.Equal(t, testCase.ExpectedCycles, graph.Cycles)
				}
				var actualCyclic []string
				for name, isCyclic := range graph.Cyclic {
					if isCyclic {
						actualCyclic = append(actualCyclic, name)
					}
				}
				slices.Sort(actualCyclic)
				assert.Equal(t, nonNilSlice(testCase.ExpectedCyclic), nonNilSlice(actualCyclic))

				for name, expectedLeaves := range testCase.ExpectedLeaves {
					assert.Equal(t, expectedLeaves, graph.Leaves[name], "leaves for %s", name)
				}
				if len(testCase.ExpectedIssues) == 0 {
					assert.Empty(t, graph.Issues)
				} else {
					for name, expected := range testCase.ExpectedIssues {
						assert.Equal(t, expected, toConformanceRefIssues(graph.Issues[name]), "issues for %s", name)
					}
				}
			})
		}
	})
}

func TestByteLimitEnforcedBeforeRuneCount(t *testing.T) {
	// 1366 copies of 3-byte en-dash = 4098 UTF-8 bytes (< 4096 runes) must fail too_long.
	multibyteOverLimit := strings.Repeat("\u2013", 1366)
	require.Greater(t, len(multibyteOverLimit), maxExpressionLength)
	require.Less(t, utf8.RuneCountInString(multibyteOverLimit), maxExpressionLength)

	_, err := Parse(multibyteOverLimit)
	var formulaErr *Error
	require.ErrorAs(t, err, &formulaErr)
	assert.Equal(t, "too_long", classifyGoErrorKind(formulaErr))
	assert.Equal(t, NoPosition, formulaErr.Position)
	assert.Equal(t, 0, formulaErr.Length)

	// Exact 4096-byte valid expression succeeds; 4097 bytes fails too_long.
	exact := strings.Repeat("a", maxExpressionLength)
	expr, err := Parse(exact)
	require.NoError(t, err)
	assert.Equal(t, exact, expr.String())

	_, err = Parse(exact + "a")
	require.ErrorAs(t, err, &formulaErr)
	assert.Equal(t, "too_long", classifyGoErrorKind(formulaErr))
	assert.Equal(t, NoPosition, formulaErr.Position)
}

func FuzzParseAndFold(f *testing.F) {
	corpus := loadConformanceCorpus(f)
	for _, item := range corpus.Accepted {
		f.Add(item.Input)
	}
	for _, item := range corpus.Rejected {
		f.Add(item.Input)
	}
	f.Add("1e308 * 1e308")
	f.Add("a + \u00e9\u0301")
	f.Add(strings.Repeat("(", 65) + "1" + strings.Repeat(")", 65))
	f.Add("1.2.3e+-4")

	f.Fuzz(func(t *testing.T, input string) {
		expr, err := Parse(input)
		if err != nil {
			var formulaErr *Error
			require.ErrorAs(t, err, &formulaErr)
			runeCount := utf8.RuneCountInString(input)
			if formulaErr.Position != NoPosition {
				assert.GreaterOrEqual(t, formulaErr.Position, 0)
				assert.LessOrEqual(t, formulaErr.Position, runeCount)
				assert.GreaterOrEqual(t, formulaErr.Length, 0)
				assert.LessOrEqual(t, formulaErr.Position+formulaErr.Length, runeCount)
			}
			return
		}
		require.NotNil(t, expr)
		_ = expr.String()
		_ = QueryRefs(expr)
		_ = HasDivision(expr)

		folded, foldErr := Fold(expr)
		if foldErr != nil {
			var formulaErr *Error
			require.ErrorAs(t, foldErr, &formulaErr)
			runeCount := utf8.RuneCountInString(input)
			if formulaErr.Position != NoPosition {
				assert.GreaterOrEqual(t, formulaErr.Position, 0)
				assert.LessOrEqual(t, formulaErr.Position, runeCount)
				assert.GreaterOrEqual(t, formulaErr.Length, 0)
				assert.LessOrEqual(t, formulaErr.Position+formulaErr.Length, runeCount)
			}
			return
		}
		require.NotNil(t, folded)
		_ = folded.String()
	})
}

func nonNilSlice(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func toConformanceRefIssues(issues []RefIssue) []conformanceRefIssue {
	out := make([]conformanceRefIssue, 0, len(issues))
	for _, issue := range issues {
		kind := "unknown"
		if issue.Kind == RefReserved {
			kind = "reserved"
		}
		out = append(out, conformanceRefIssue{
			Name: issue.Name,
			Kind: kind,
		})
	}
	return out
}
