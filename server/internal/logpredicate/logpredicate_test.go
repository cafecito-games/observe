// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package logpredicate

import (
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/server/internal/model"
)

func TestCompileGlobAndMatch(t *testing.T) {
	tests := []struct {
		name      string
		pattern   string
		matches   []string
		noMatches []string
	}{
		{
			name:      "prefix wildcard",
			pattern:   "uzir-*",
			matches:   []string{"uzir-", "uzir-api", "uzir-world", "uzir-αβγ-🚀"},
			noMatches: []string{"", "uzir", "prefix-uzir-api", "UZIR-api", "other"},
		},
		{
			name:      "suffix wildcard",
			pattern:   "*-api",
			matches:   []string{"-api", "uzir-api", "a-b-api"},
			noMatches: []string{"api", "uzir-api-v2", "uzir-API"},
		},
		{
			name:      "infix wildcard",
			pattern:   "uzir-*-prod",
			matches:   []string{"uzir--prod", "uzir-api-prod", "uzir-world-1-prod"},
			noMatches: []string{"uzir-prod", "uzir-api-prod-2", "x-uzir-api-prod"},
		},
		{
			name:      "star matches zero or more unicode code points",
			pattern:   "*",
			matches:   []string{"", "a", "uzir-api", "日本語🚀"},
			noMatches: nil,
		},
		{
			name:      "consecutive stars collapse identically",
			pattern:   "a***b",
			matches:   []string{"ab", "axb", "axxxb"},
			noMatches: []string{"a", "b", "axbc"},
		},
		{
			name:      "question mark matches single unicode code point",
			pattern:   "a?c",
			matches:   []string{"abc", "a1c", "aéc", "a日c", "a🚀c", "a*c", "a?c"},
			noMatches: []string{"ac", "abbc", "aééc", "a🚀🚀c", "A1c"},
		},
		{
			name:      "exact match without wildcards is case sensitive",
			pattern:   "uzir-api",
			matches:   []string{"uzir-api"},
			noMatches: []string{"", "UZIR-API", "uzir-api-2", "x-uzir-api"},
		},
		{
			name:      "escaped star matches literal asterisk only",
			pattern:   `uzir-\*`,
			matches:   []string{"uzir-*"},
			noMatches: []string{"uzir-", "uzir-api", `uzir-\*`},
		},
		{
			name:      "escaped question mark matches literal question mark only",
			pattern:   `a\?c`,
			matches:   []string{"a?c"},
			noMatches: []string{"abc", "a1c", `a\?c`},
		},
		{
			name:      "escaped backslash matches literal backslash only",
			pattern:   `a\\b`,
			matches:   []string{`a\b`},
			noMatches: []string{"ab", `a\\b`},
		},
		{
			name:      "escaped backslash followed by live wildcard",
			pattern:   `a\\*`,
			matches:   []string{`a\`, `a\b`, `a\bc`},
			noMatches: []string{"a", "ab"},
		},
		{
			name:      "regex metacharacters are treated as literals",
			pattern:   "v1.2+(a|b)[0]^$",
			matches:   []string{"v1.2+(a|b)[0]^$"},
			noMatches: []string{"v1X2+(a|b)[0]^$", "v1.2a0"},
		},
		{
			name:      "mixed wildcards and escapes",
			pattern:   `prefix-\*-\?-\?-*-?`,
			matches:   []string{"prefix-*-?-?-mid-z", "prefix-*-?-?--🚀"},
			noMatches: []string{"prefix-a-?-?-mid-z", "prefix-*-?-?-"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			glob, err := CompileGlob(tc.pattern)
			require.NoError(t, err)
			assert.Equal(t, tc.pattern, glob.Raw())

			for _, input := range tc.matches {
				assert.True(t, glob.Match(input), "pattern %q should match %q", tc.pattern, input)
			}
			for _, input := range tc.noMatches {
				assert.False(t, glob.Match(input), "pattern %q should not match %q", tc.pattern, input)
			}
		})
	}
}

func TestCompileGlobRejectsInvalidPatterns(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
	}{
		{name: "empty pattern", pattern: ""},
		{name: "trailing backslash", pattern: `uzir-\`},
		{name: "lone backslash", pattern: `\`},
		{name: "odd trailing backslashes", pattern: `a\\\`},
		{name: "unknown escape letter", pattern: `uzir-\a`},
		{name: "unknown escape n", pattern: `uzir-\n`},
		{name: "unknown escape dot", pattern: `uzir-\.`},
		{name: "invalid utf8", pattern: "uzir-\xff"},
		{name: "overlong pattern", pattern: strings.Repeat("a", MaxValueLength+1)},
		{name: "wildcard count overflow stars", pattern: strings.Repeat("*", MaxWildcardCount+1)},
		{name: "wildcard count overflow questions", pattern: strings.Repeat("?", MaxWildcardCount+1)},
		{name: "wildcard count overflow mixed", pattern: strings.Repeat("*a", MaxWildcardCount) + "?"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			glob, err := CompileGlob(tc.pattern)
			require.Error(t, err)
			assert.Nil(t, glob)
			require.ErrorIs(t, err, ErrInvalidPredicate)
		})
	}

	// Boundary checks: exact limits must succeed.
	t.Run("exact max length succeeds", func(t *testing.T) {
		glob, err := CompileGlob(strings.Repeat("a", MaxValueLength))
		require.NoError(t, err)
		assert.False(t, glob.HasWildcards())
	})

	t.Run("exact max wildcard count succeeds", func(t *testing.T) {
		pattern := strings.Repeat("*a", MaxWildcardCount)
		glob, err := CompileGlob(pattern)
		require.NoError(t, err)
		assert.Equal(t, MaxWildcardCount, glob.WildcardCount())
	})
}

func TestGlobNoExponentialBacktracking(t *testing.T) {
	// Adversarial pattern with max wildcards against a long non-matching string.
	pattern := strings.Repeat("*a", MaxWildcardCount) + "b"
	glob, err := CompileGlob(pattern)
	require.NoError(t, err)

	candidate := strings.Repeat("a", 50000)
	start := time.Now()
	matched := glob.Match(candidate)
	elapsed := time.Since(start)

	assert.False(t, matched)
	assert.Less(t, elapsed, 250*time.Millisecond, "glob match took too long: %v", elapsed)
}

func TestGlobExactAndLiteralPrefix(t *testing.T) {
	exactGlob, err := CompileGlob(`uzir-\*-\?-\\`)
	require.NoError(t, err)
	assert.False(t, exactGlob.HasWildcards())
	exactVal, ok := exactGlob.ExactValue()
	assert.True(t, ok)
	assert.Equal(t, `uzir-*-?-\`, exactVal)
	prefix, ok := exactGlob.LiteralPrefix()
	assert.True(t, ok)
	assert.Equal(t, `uzir-*-?-\`, prefix)

	prefixGlob, err := CompileGlob(`uzir-\*-*`)
	require.NoError(t, err)
	assert.True(t, prefixGlob.HasWildcards())
	_, ok = prefixGlob.ExactValue()
	assert.False(t, ok)
	prefix, ok = prefixGlob.LiteralPrefix()
	assert.True(t, ok)
	assert.Equal(t, `uzir-*-`, prefix)

	leadingWildcardGlob, err := CompileGlob(`*uzir`)
	require.NoError(t, err)
	_, ok = leadingWildcardGlob.ExactValue()
	assert.False(t, ok)
	_, ok = leadingWildcardGlob.LiteralPrefix()
	assert.False(t, ok)
	_, ok = leadingWildcardGlob.PrefixUpperBound()
	assert.False(t, ok)
}

func TestParseFieldValidation(t *testing.T) {
	validPromoted := []string{"service", "server_id", "environment", "release", "trace_id"}
	for _, field := range validPromoted {
		ref, err := ParseField(field)
		require.NoError(t, err, "field %q", field)
		assert.Equal(t, field, ref.Canonical)
		assert.Equal(t, model.LogPredicateFieldPromoted, ref.Kind)
		assert.Equal(t, field, ref.Key)
	}

	validAttrs := []struct {
		raw string
		key string
	}{
		{raw: "attr.region", key: "region"},
		{raw: "attr.http.status_code", key: "http.status_code"},
		{raw: "attr.service", key: "service"},
		{raw: "attr.env", key: "env"},
		{raw: "attr." + strings.Repeat("k", MaxKeyLength), key: strings.Repeat("k", MaxKeyLength)},
	}
	for _, tc := range validAttrs {
		ref, err := ParseField(tc.raw)
		require.NoError(t, err, "field %q", tc.raw)
		assert.Equal(t, tc.raw, ref.Canonical)
		assert.Equal(t, model.LogPredicateFieldAttribute, ref.Kind)
		assert.Equal(t, tc.key, ref.Key)
	}

	invalidFields := []string{
		"",
		"   ",
		"env",
		"unknown",
		"level",
		"body",
		" service",
		"service ",
		"service\n",
		"attr.",
		"attr. ",
		"attr. region",
		"attr.region ",
		"attr.region\t",
		"attr.region\x00",
		"attr.region=us",
		"attr." + strings.Repeat("k", MaxKeyLength+1),
		"attr.\xff",
		"service\xff",
	}
	for _, raw := range invalidFields {
		_, err := ParseField(raw)
		require.Error(t, err, "field %q should fail", raw)
		require.ErrorIs(t, err, ErrInvalidPredicate, "field %q", raw)
	}
}

func TestParseURLValuesNormalizationAndDeterminism(t *testing.T) {
	valuesA := url.Values{
		"trace_id":    {"trace-*"},
		"release":     {"1.4.*"},
		"server_id":   {"node-?"},
		"environment": {"prod"},
		"service":     {"uzir-*"},
		"attr":        {"zeta=1", "alpha=us-*"},
		"not":         {"attr.beta=debug*", "attr.gamma=foo\\*"},
		"exists":      {"attr.request_id"},
	}

	valuesB := url.Values{
		"exists":    {"attr.request_id"},
		"not":       {"attr.gamma=foo\\*", "attr.beta=debug*"},
		"attr":      {"alpha=us-*", "zeta=1"},
		"service":   {"uzir-*"},
		"env":       {"prod"},
		"server_id": {"node-?"},
		"release":   {"1.4.*"},
		"trace_id":  {"trace-*"},
	}

	setA, err := ParseURLValues(valuesA)
	require.NoError(t, err)
	setB, err := ParseURLValues(valuesB)
	require.NoError(t, err)

	expected := []model.LogPredicate{
		{Field: "service", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
		{Field: "environment", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "prod"},
		{Field: "server_id", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "node-?"},
		{Field: "release", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "1.4.*"},
		{Field: "trace_id", Kind: model.LogPredicateFieldPromoted, Operator: model.LogPredicateOperatorMatch, Value: "trace-*"},
		{Field: "attr.alpha", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "us-*"},
		{Field: "attr.beta", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorNotMatch, Value: "debug*"},
		{Field: "attr.gamma", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorNotMatch, Value: `foo\*`},
		{Field: "attr.request_id", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorExists},
		{Field: "attr.zeta", Kind: model.LogPredicateFieldAttribute, Operator: model.LogPredicateOperatorMatch, Value: "1"},
	}

	assert.Equal(t, expected, setA.Predicates())
	assert.Equal(t, expected, setB.Predicates())
}

func TestParseURLValuesEnvAndEnvironmentAgreement(t *testing.T) {
	t.Run("agreeing env and environment accepted", func(t *testing.T) {
		set, err := ParseURLValues(url.Values{
			"env":         {"prod-*"},
			"environment": {"prod-*"},
		})
		require.NoError(t, err)
		require.Equal(t, 1, set.Len())
		assert.Equal(t, model.LogPredicate{
			Field:    "environment",
			Kind:     model.LogPredicateFieldPromoted,
			Operator: model.LogPredicateOperatorMatch,
			Value:    "prod-*",
		}, set.Predicates()[0])
	})

	t.Run("disagreeing env and environment rejected", func(t *testing.T) {
		_, err := ParseURLValues(url.Values{
			"env":         {"prod"},
			"environment": {"staging"},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})

	t.Run("empty env with non-empty environment rejected", func(t *testing.T) {
		_, err := ParseURLValues(url.Values{
			"env":         {""},
			"environment": {"staging"},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})
}

func TestParseURLValuesFailClosed(t *testing.T) {
	tests := []struct {
		name   string
		values url.Values
	}{
		{
			name:   "legacy attr.key query param",
			values: url.Values{"attr.region": {"us-east"}},
		},
		{
			name:   "empty promoted service param",
			values: url.Values{"service": {""}},
		},
		{
			name:   "empty promoted server_id param",
			values: url.Values{"server_id": {""}},
		},
		{
			name:   "empty promoted env param",
			values: url.Values{"env": {""}},
		},
		{
			name:   "empty promoted environment param",
			values: url.Values{"environment": {""}},
		},
		{
			name:   "empty promoted release param",
			values: url.Values{"release": {""}},
		},
		{
			name:   "empty promoted trace_id param",
			values: url.Values{"trace_id": {""}},
		},
		{
			name:   "duplicate scalar service param",
			values: url.Values{"service": {"a", "b"}},
		},
		{
			name:   "duplicate identical scalar service param",
			values: url.Values{"service": {"a", "a"}},
		},
		{
			name:   "duplicate env param",
			values: url.Values{"env": {"prod", "prod"}},
		},
		{
			name:   "conflict between positive and not on promoted field",
			values: url.Values{"service": {"uzir-*"}, "not": {"service=uzir-dev"}},
		},
		{
			name:   "conflict between positive and exists on promoted field",
			values: url.Values{"service": {"uzir-*"}, "exists": {"service"}},
		},
		{
			name:   "conflict between not and exists on promoted field",
			values: url.Values{"not": {"environment=dev"}, "exists": {"environment"}},
		},
		{
			name:   "conflict between env and not environment",
			values: url.Values{"env": {"prod"}, "not": {"environment=staging"}},
		},
		{
			name:   "duplicate attr key",
			values: url.Values{"attr": {"region=us-east", "region=us-west"}},
		},
		{
			name:   "conflict between attr and not attr",
			values: url.Values{"attr": {"region=us-*"}, "not": {"attr.region=us-west"}},
		},
		{
			name:   "conflict between attr and exists attr",
			values: url.Values{"attr": {"region=us-*"}, "exists": {"attr.region"}},
		},
		{
			name:   "duplicate exists",
			values: url.Values{"exists": {"attr.region", "attr.region"}},
		},
		{
			name:   "attr missing equals",
			values: url.Values{"attr": {"region"}},
		},
		{
			name:   "attr missing value",
			values: url.Values{"attr": {"region="}},
		},
		{
			name:   "attr empty key",
			values: url.Values{"attr": {"=us-east"}},
		},
		{
			name:   "attr key leading whitespace",
			values: url.Values{"attr": {" region=us-east"}},
		},
		{
			name:   "not missing equals",
			values: url.Values{"not": {"service"}},
		},
		{
			name:   "not missing value",
			values: url.Values{"not": {"service="}},
		},
		{
			name:   "not unknown promoted field env",
			values: url.Values{"not": {"env=prod"}},
		},
		{
			name:   "exists unknown promoted field env",
			values: url.Values{"exists": {"env"}},
		},
		{
			name:   "exists empty field",
			values: url.Values{"exists": {""}},
		},
		{
			name:   "exists with accidental value",
			values: url.Values{"exists": {"attr.region=us-east"}},
		},
		{
			name:   "malformed escape in positive service",
			values: url.Values{"service": {`uzir-\`}},
		},
		{
			name:   "malformed escape in not",
			values: url.Values{"not": {`attr.region=us-\x`}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set, err := ParseURLValues(tc.values)
			require.Error(t, err)
			assert.Nil(t, set)
			require.ErrorIs(t, err, ErrInvalidPredicate)
		})
	}
}

func TestPromotedAndAttributeSameNameDoNotConflict(t *testing.T) {
	set, err := ParseURLValues(url.Values{
		"service": {"uzir-*"},
		"attr":    {"service=custom-val"},
	})
	require.NoError(t, err)
	require.Equal(t, 2, set.Len())

	matching := model.LogRecord{
		Service:    "uzir-api",
		Attributes: map[string]any{"service": "custom-val"},
	}
	wrongAttr := model.LogRecord{
		Service:    "uzir-api",
		Attributes: map[string]any{"service": "uzir-api"},
	}
	assert.True(t, set.MatchRecord(matching))
	assert.False(t, set.MatchRecord(wrongAttr))
}

func TestCompileAndCompileLogQuery(t *testing.T) {
	t.Run("legacy LogQuery fields normalize and evaluate", func(t *testing.T) {
		query := model.LogQuery{
			Service:     "uzir-*",
			Environment: "prod",
			Attributes: map[string]string{
				"region": "us-?",
			},
		}
		set, err := CompileLogQuery(query)
		require.NoError(t, err)
		require.Equal(t, 3, set.Len())

		assert.True(t, set.MatchRecord(model.LogRecord{
			Service:     "uzir-world",
			Environment: "prod",
			Attributes:  map[string]any{"region": "us-1"},
		}))
		assert.False(t, set.MatchRecord(model.LogRecord{
			Service:     "uzir-world",
			Environment: "prod",
			Attributes:  map[string]any{"region": "us-10"},
		}))
	})

	t.Run("legacy field and Predicates conflict rejected", func(t *testing.T) {
		query := model.LogQuery{
			Service: "uzir-api",
			Predicates: []model.LogPredicate{
				{
					Field:    "service",
					Kind:     model.LogPredicateFieldPromoted,
					Operator: model.LogPredicateOperatorNotMatch,
					Value:    "uzir-dev",
				},
			},
		}
		_, err := CompileLogQuery(query)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})

	t.Run("unsupported operator fails closed", func(t *testing.T) {
		_, err := Compile([]model.LogPredicate{
			{
				Field:    "service",
				Kind:     model.LogPredicateFieldPromoted,
				Operator: model.LogPredicateOperator("regex"),
				Value:    "uzir-.*",
			},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})

	t.Run("mismatched field kind fails closed", func(t *testing.T) {
		_, err := Compile([]model.LogPredicate{
			{
				Field:    "service",
				Kind:     model.LogPredicateFieldAttribute,
				Operator: model.LogPredicateOperatorMatch,
				Value:    "uzir",
			},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)

		_, err = Compile([]model.LogPredicate{
			{
				Field:    "attr.region",
				Kind:     model.LogPredicateFieldPromoted,
				Operator: model.LogPredicateOperatorMatch,
				Value:    "us-east",
			},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})

	t.Run("exists with value fails closed", func(t *testing.T) {
		_, err := Compile([]model.LogPredicate{
			{
				Field:    "service",
				Kind:     model.LogPredicateFieldPromoted,
				Operator: model.LogPredicateOperatorExists,
				Value:    "true",
			},
		})
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})

	t.Run("max predicate count enforced", func(t *testing.T) {
		predicates := make([]model.LogPredicate, 0, MaxPredicateCount+1)
		for i := range MaxPredicateCount + 1 {
			predicates = append(predicates, model.LogPredicate{
				Field:    "attr.k" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + string(rune('0'+i/26)),
				Operator: model.LogPredicateOperatorExists,
			})
		}
		_, err := Compile(predicates)
		require.Error(t, err)
		require.ErrorIs(t, err, ErrInvalidPredicate)
	})

	t.Run("nil and empty CompiledSet match all records", func(t *testing.T) {
		var nilSet *CompiledSet
		assert.True(t, nilSet.IsEmpty())
		assert.Equal(t, 0, nilSet.Len())
		assert.Nil(t, nilSet.Predicates())
		assert.True(t, nilSet.MatchRecord(model.LogRecord{}))

		emptySet, err := Compile(nil)
		require.NoError(t, err)
		assert.True(t, emptySet.IsEmpty())
		assert.True(t, emptySet.MatchRecord(model.LogRecord{Service: "anything"}))
	})
}

func TestAuthoritativeEvaluationAndAttributeStringification(t *testing.T) {
	record := model.LogRecord{
		Service:     "uzir-api",
		ServerID:    "node-1",
		Environment: "production",
		Release:     "1.2.3",
		TraceID:     "abc123",
		Attributes: map[string]any{
			"str":     "hello-world",
			"empty":   "",
			"nilval":  nil,
			"flag":    true,
			"count":   int(42),
			"big":     int64(9007199254740993),
			"latency": float64(53.2),
			"whole":   float64(100.0),
			"num":     json.Number("123.450"),
			"tags":    []string{"a", "b"},
		},
	}

	tests := []struct {
		name   string
		values url.Values
		want   bool
	}{
		{name: "promoted match", values: url.Values{"service": {"uzir-*"}}, want: true},
		{name: "promoted not_match excludes matching", values: url.Values{"not": {"service=uzir-*"}}, want: false},
		{name: "promoted not_match keeps non-matching", values: url.Values{"not": {"service=other-*"}}, want: true},
		{name: "promoted exists true", values: url.Values{"exists": {"trace_id"}}, want: true},
		{name: "attr string match", values: url.Values{"attr": {"str=hello-*"}}, want: true},
		{name: "attr bool stringification", values: url.Values{"attr": {"flag=true"}}, want: true},
		{name: "attr int stringification", values: url.Values{"attr": {"count=4?"}}, want: true},
		{name: "attr int64 stringification", values: url.Values{"attr": {"big=9007199254740993"}}, want: true},
		{name: "attr float stringification", values: url.Values{"attr": {"latency=53.*"}}, want: true},
		{name: "attr whole float stringification", values: url.Values{"attr": {"whole=100"}}, want: true},
		{name: "attr json.Number stringification", values: url.Values{"attr": {"num=123.450"}}, want: true},
		{name: "attr slice json stringification", values: url.Values{"attr": {`tags=["a","b"]`}}, want: true},
		{name: "attr exists true for non-empty", values: url.Values{"exists": {"attr.str"}}, want: true},
		{name: "attr exists false for empty string", values: url.Values{"exists": {"attr.empty"}}, want: false},
		{name: "attr exists false for nil value", values: url.Values{"exists": {"attr.nilval"}}, want: false},
		{name: "attr exists false for missing key", values: url.Values{"exists": {"attr.missing"}}, want: false},
		{name: "attr match star false for missing key", values: url.Values{"attr": {"missing=*"}}, want: false},
		{name: "attr match star false for nil value", values: url.Values{"attr": {"nilval=*"}}, want: false},
		{name: "attr match star true for empty string", values: url.Values{"attr": {"empty=*"}}, want: true},
		{name: "attr not_match true for missing key", values: url.Values{"not": {"attr.missing=foo*"}}, want: true},
		{name: "attr not_match true for nil value", values: url.Values{"not": {"attr.nilval=foo*"}}, want: true},
		{name: "attr not_match false for matching value", values: url.Values{"not": {"attr.str=hello-*"}}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			set, err := ParseURLValues(tc.values)
			require.NoError(t, err)
			assert.Equal(t, tc.want, set.MatchRecord(record))
		})
	}

	// Empty promoted field behavior.
	emptyPromoted := model.LogRecord{}
	existsSet, err := ParseURLValues(url.Values{"exists": {"service"}})
	require.NoError(t, err)
	assert.False(t, existsSet.MatchRecord(emptyPromoted))

	notSet, err := ParseURLValues(url.Values{"not": {"service=uzir-*"}})
	require.NoError(t, err)
	assert.True(t, notSet.MatchRecord(emptyPromoted))
}

func TestSQLPrefilterIsConservativeSupersetOfAuthoritativeMatcher(t *testing.T) {
	predicates := []model.LogPredicate{
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-api"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: `uzir-\*`},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-?"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*-prod"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "*-api"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "*"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "?"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "café-*"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "\u00ff*"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "\ud7ff*"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "a" + string(utf8.MaxRune) + "*"},
		{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: string(utf8.MaxRune) + "*"},
		{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-api"},
		{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-*"},
		{Field: "service", Operator: model.LogPredicateOperatorExists},
	}

	candidates := []string{
		"",
		"a",
		"b",
		"uzir",
		"uzir-",
		"uzir-*",
		"uzir-1",
		"uzir-api",
		"uzir-api-prod",
		"uzir-world",
		"UZIR-api",
		"uzir.",
		"prefix-uzir-api",
		"café-",
		"café-api",
		"cafê-api",
		"\u00ff",
		"\u00ffx",
		"\u0100",
		"\ud7ff",
		"\ud7ffx",
		"\ue000",
		"a" + string(utf8.MaxRune),
		"a" + string(utf8.MaxRune) + "x",
		string(utf8.MaxRune),
		string(utf8.MaxRune) + "x",
		"🚀",
	}

	for _, raw := range predicates {
		set, err := Compile([]model.LogPredicate{raw})
		require.NoError(t, err, "predicate %+v", raw)
		compiled := set.Compiled()[0]
		prefilter := compiled.SQLPrefilter()

		if prefilter.UpperBound != "" {
			assert.True(t, utf8.ValidString(prefilter.UpperBound), "upper bound must be valid UTF-8 for %+v", raw)
		}

		for _, candidate := range candidates {
			goMatch := compiled.MatchPromotedValue(candidate)
			sqlMatch := prefilter.Matches(candidate)
			if goMatch {
				assert.True(
					t,
					sqlMatch,
					"SQL prefilter %+v rejected value %q accepted by Go matcher for predicate %+v",
					prefilter, candidate, raw,
				)
			}
		}
	}

	// Verify specific expected prefilter kinds.
	exactSet, err := Compile([]model.LogPredicate{{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: `uzir-\*`}})
	require.NoError(t, err)
	assert.Equal(t, SQLPrefilter{Kind: SQLPrefilterExact, Value: "uzir-*"}, exactSet.Compiled()[0].SQLPrefilter())

	prefixSet, err := Compile([]model.LogPredicate{{Field: "service", Operator: model.LogPredicateOperatorMatch, Value: "uzir-*"}})
	require.NoError(t, err)
	assert.Equal(t, SQLPrefilter{Kind: SQLPrefilterPrefixRange, Prefix: "uzir-", UpperBound: "uzir."}, prefixSet.Compiled()[0].SQLPrefilter())

	notExactSet, err := Compile([]model.LogPredicate{{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-api"}})
	require.NoError(t, err)
	assert.Equal(t, SQLPrefilter{Kind: SQLPrefilterNotExact, Value: "uzir-api"}, notExactSet.Compiled()[0].SQLPrefilter())

	notWildcardSet, err := Compile([]model.LogPredicate{{Field: "service", Operator: model.LogPredicateOperatorNotMatch, Value: "uzir-*"}})
	require.NoError(t, err)
	assert.Equal(t, SQLPrefilter{Kind: SQLPrefilterNone}, notWildcardSet.Compiled()[0].SQLPrefilter())

	existsSet, err := Compile([]model.LogPredicate{{Field: "service", Operator: model.LogPredicateOperatorExists}})
	require.NoError(t, err)
	assert.Equal(t, SQLPrefilter{Kind: SQLPrefilterNonEmpty}, existsSet.Compiled()[0].SQLPrefilter())

	attrSet, err := Compile([]model.LogPredicate{{Field: "attr.region", Operator: model.LogPredicateOperatorMatch, Value: "us-east"}})
	require.NoError(t, err)
	assert.Equal(t, SQLPrefilter{Kind: SQLPrefilterNone}, attrSet.Compiled()[0].SQLPrefilter())
}

func TestCompiledSetImmutabilityAndConcurrency(t *testing.T) {
	set, err := ParseURLValues(url.Values{
		"service": {"uzir-*"},
		"attr":    {"region=us-?"},
		"not":     {"environment=dev*"},
		"exists":  {"release"},
	})
	require.NoError(t, err)

	// Mutating returned slices must not affect the CompiledSet.
	preds := set.Predicates()
	preds[0].Value = "mutated"
	assert.Equal(t, "uzir-*", set.Predicates()[0].Value)

	compiled := set.Compiled()
	compiled[0] = CompiledPredicate{}
	assert.Equal(t, "service", set.Compiled()[0].Field())

	matching := model.LogRecord{
		Service:     "uzir-api",
		Environment: "prod",
		Release:     "1.0.0",
		Attributes:  map[string]any{"region": "us-1"},
	}
	nonMatching := model.LogRecord{
		Service:     "uzir-api",
		Environment: "dev-1",
		Release:     "1.0.0",
		Attributes:  map[string]any{"region": "us-1"},
	}

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 200 {
				assert.True(t, set.MatchRecord(matching))
				assert.False(t, set.MatchRecord(nonMatching))
			}
		})
	}
	wg.Wait()
}
