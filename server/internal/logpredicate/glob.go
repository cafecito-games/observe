// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package logpredicate

import (
	"strings"
	"unicode/utf8"
)

const (
	// MaxKeyLength bounds the byte length of an attribute key (the <key> part of attr.<key>).
	MaxKeyLength = 128

	// MaxValueLength bounds the byte length of a raw predicate value or glob pattern.
	MaxValueLength = 256

	// MaxWildcardCount bounds the number of unescaped wildcard tokens (* and ?) in a single pattern.
	MaxWildcardCount = 16

	// MaxPredicateCount bounds the total number of canonical predicates in a single log query.
	MaxPredicateCount = 32
)

type globTokenKind uint8

const (
	globTokenLiteral globTokenKind = iota
	globTokenQuestion
	globTokenStar
)

type globToken struct {
	kind    globTokenKind
	literal rune
}

// Glob is an immutable, compiled full-value case-sensitive escaped glob pattern.
// It supports '*' (zero or more Unicode code points), '?' (exactly one Unicode
// code point), and explicit escapes '\*', '\?', and '\\'.
type Glob struct {
	raw           string
	tokens        []globToken
	hasWildcard   bool
	wildcardCount int
	exact         string
	literalPrefix string
}

// CompileGlob parses and validates raw into an immutable Glob.
// It fails closed on empty patterns, invalid UTF-8, overlong patterns, trailing
// or unknown escapes, and wildcard-count overflow.
func CompileGlob(raw string) (*Glob, error) {
	if raw == "" {
		return nil, newValidationError("", "pattern must not be empty")
	}
	if len(raw) > MaxValueLength {
		return nil, newValidationError("", "pattern exceeds maximum length of %d bytes", MaxValueLength)
	}
	if !utf8.ValidString(raw) {
		return nil, newValidationError("", "pattern must be valid UTF-8")
	}

	tokens := make([]globToken, 0, len(raw))
	var exactBuilder strings.Builder
	var prefixBuilder strings.Builder
	inPrefix := true
	hasWildcard := false
	wildcardCount := 0

	for index := 0; index < len(raw); {
		r, width := utf8.DecodeRuneInString(raw[index:])
		index += width

		switch r {
		case '\\':
			if index >= len(raw) {
				return nil, newValidationError("", "pattern has trailing escape '\\'")
			}
			escaped, escWidth := utf8.DecodeRuneInString(raw[index:])
			index += escWidth
			switch escaped {
			case '*', '?', '\\':
				tokens = append(tokens, globToken{kind: globTokenLiteral, literal: escaped})
				if !hasWildcard {
					exactBuilder.WriteRune(escaped)
				}
				if inPrefix {
					prefixBuilder.WriteRune(escaped)
				}
			default:
				return nil, newValidationError("", "unsupported escape sequence '\\%c'; only \\*, \\?, and \\\\ are allowed", escaped)
			}
		case '*':
			wildcardCount++
			if wildcardCount > MaxWildcardCount {
				return nil, newValidationError("", "pattern exceeds maximum wildcard count of %d", MaxWildcardCount)
			}
			hasWildcard = true
			inPrefix = false
			// Collapse consecutive stars in the compiled representation while
			// still counting every raw star toward MaxWildcardCount above.
			if len(tokens) == 0 || tokens[len(tokens)-1].kind != globTokenStar {
				tokens = append(tokens, globToken{kind: globTokenStar})
			}
		case '?':
			wildcardCount++
			if wildcardCount > MaxWildcardCount {
				return nil, newValidationError("", "pattern exceeds maximum wildcard count of %d", MaxWildcardCount)
			}
			hasWildcard = true
			inPrefix = false
			tokens = append(tokens, globToken{kind: globTokenQuestion})
		default:
			tokens = append(tokens, globToken{kind: globTokenLiteral, literal: r})
			if !hasWildcard {
				exactBuilder.WriteRune(r)
			}
			if inPrefix {
				prefixBuilder.WriteRune(r)
			}
		}
	}

	exact := ""
	if !hasWildcard {
		exact = exactBuilder.String()
	}

	return &Glob{
		raw:           raw,
		tokens:        tokens,
		hasWildcard:   hasWildcard,
		wildcardCount: wildcardCount,
		exact:         exact,
		literalPrefix: prefixBuilder.String(),
	}, nil
}

// Raw returns the original pattern string.
func (g *Glob) Raw() string {
	if g == nil {
		return ""
	}
	return g.raw
}

// HasWildcards reports whether the pattern contains any unescaped '*' or '?'.
func (g *Glob) HasWildcards() bool {
	if g == nil {
		return false
	}
	return g.hasWildcard
}

// WildcardCount returns the number of unescaped wildcard tokens in the original pattern.
func (g *Glob) WildcardCount() int {
	if g == nil {
		return 0
	}
	return g.wildcardCount
}

// ExactValue returns the unescaped literal value and true when the pattern
// contains no unescaped wildcards.
func (g *Glob) ExactValue() (string, bool) {
	if g == nil || g.hasWildcard {
		return "", false
	}
	return g.exact, true
}

// LiteralPrefix returns the non-empty unescaped literal prefix before the first
// unescaped wildcard (or the entire unescaped value when there are no wildcards).
func (g *Glob) LiteralPrefix() (string, bool) {
	if g == nil || g.literalPrefix == "" {
		return "", false
	}
	return g.literalPrefix, true
}

// PrefixUpperBound returns a valid UTF-8 exclusive upper bound for LiteralPrefix
// such that every valid UTF-8 string starting with LiteralPrefix satisfies
// prefix <= s < upperBound in binary byte order. Returns ("", false) when there
// is no literal prefix or no finite valid UTF-8 upper bound exists.
func (g *Glob) PrefixUpperBound() (string, bool) {
	if g == nil || g.literalPrefix == "" {
		return "", false
	}
	return computeUTF8PrefixUpperBound(g.literalPrefix)
}

// Match reports whether value matches the full compiled glob pattern.
// Matching is case-sensitive and operates over Unicode code points in
// O(len(tokens) * runeCount(value)) worst-case time without recursion or
// heap allocations.
func (g *Glob) Match(value string) bool {
	if g == nil {
		return false
	}
	if !g.hasWildcard {
		return value == g.exact
	}

	tokens := g.tokens
	tokenIndex := 0
	valueIndex := 0
	starTokenIndex := -1
	starValueIndex := 0

	for valueIndex < len(value) {
		r, width := utf8.DecodeRuneInString(value[valueIndex:])
		if tokenIndex < len(tokens) {
			token := tokens[tokenIndex]
			if token.kind == globTokenQuestion || (token.kind == globTokenLiteral && token.literal == r) {
				tokenIndex++
				valueIndex += width
				continue
			}
			if token.kind == globTokenStar {
				starTokenIndex = tokenIndex
				starValueIndex = valueIndex
				tokenIndex++
				continue
			}
		}
		if starTokenIndex != -1 {
			_, starWidth := utf8.DecodeRuneInString(value[starValueIndex:])
			starValueIndex += starWidth
			valueIndex = starValueIndex
			tokenIndex = starTokenIndex + 1
			continue
		}
		return false
	}

	for tokenIndex < len(tokens) && tokens[tokenIndex].kind == globTokenStar {
		tokenIndex++
	}
	return tokenIndex == len(tokens)
}

func computeUTF8PrefixUpperBound(prefix string) (string, bool) {
	for end := len(prefix); end > 0; {
		r, width := utf8.DecodeLastRuneInString(prefix[:end])
		if r == utf8.RuneError && width == 1 {
			return "", false
		}
		if r < utf8.MaxRune {
			nextRune := r + 1
			if nextRune == 0xD800 {
				nextRune = 0xE000
			}
			return prefix[:end-width] + string(nextRune), true
		}
		end -= width
	}
	return "", false
}
