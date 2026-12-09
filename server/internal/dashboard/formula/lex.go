// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import "unicode/utf8"

type tokenKind int

const (
	tokenEOF tokenKind = iota
	tokenNumber
	tokenIdent
	tokenPlus
	tokenMinus
	tokenStar
	tokenSlash
	tokenLeftParen
	tokenRightParen
	tokenComma
)

type token struct {
	kind     tokenKind
	text     string
	position int
}

// confusableRunes maps non-ASCII runes that are commonly produced by
// autocorrect, word processors, and mobile keyboards onto a diagnostic naming
// the ASCII character the author almost certainly meant. iPad smart
// punctuation turns a typed hyphen into an en dash, so a formula written on a
// mounted board otherwise fails for a reason that is invisible in the YAML.
var confusableRunes = map[rune]string{
	'\u2010': "hyphen '\u2010' is not an operator (use '-')",
	'\u2011': "non-breaking hyphen '\u2011' is not an operator (use '-')",
	'\u2012': "figure dash '\u2012' is not an operator (use '-')",
	'\u2013': "en dash '\u2013' is not an operator (use '-')",
	'\u2014': "em dash '\u2014' is not an operator (use '-')",
	'\u2015': "horizontal bar '\u2015' is not an operator (use '-')",
	'\u2212': "minus sign '\u2212' is not an operator (use '-')",
	'\u00d7': "multiplication sign '\u00d7' is not an operator (use '*')",
	'\u00f7': "division sign '\u00f7' is not an operator (use '/')",
	'\u2044': "fraction slash '\u2044' is not an operator (use '/')",
	'\u00a0': "non-breaking space is not valid whitespace (use a plain space)",
	'\u2007': "figure space is not valid whitespace (use a plain space)",
	'\u202f': "narrow no-break space is not valid whitespace (use a plain space)",
	'\u3000': "ideographic space is not valid whitespace (use a plain space)",
	'\u2018': "curly quote '\u2018' is not valid in a formula",
	'\u2019': "curly quote '\u2019' is not valid in a formula",
	'\u201c': "curly quote '\u201c' is not valid in a formula",
	'\u201d': "curly quote '\u201d' is not valid in a formula",
	'\uff08': "fullwidth parenthesis '\uff08' is not valid in a formula (use '(')",
	'\uff09': "fullwidth parenthesis '\uff09' is not valid in a formula (use ')')",
}

func tokenize(input string) ([]token, error) {
	var tokens []token
	index := 0
	for index < len(input) {
		character := input[index]
		switch {
		case isASCIIWhitespace(character):
			index++
		case character == '+':
			tokens = append(tokens, token{kind: tokenPlus, text: "+", position: index})
			index++
		case character == '-':
			tokens = append(tokens, token{kind: tokenMinus, text: "-", position: index})
			index++
		case character == '*':
			tokens = append(tokens, token{kind: tokenStar, text: "*", position: index})
			index++
		case character == '/':
			tokens = append(tokens, token{kind: tokenSlash, text: "/", position: index})
			index++
		case character == '(':
			tokens = append(tokens, token{kind: tokenLeftParen, text: "(", position: index})
			index++
		case character == ')':
			tokens = append(tokens, token{kind: tokenRightParen, text: ")", position: index})
			index++
		// A comma is never valid on its own, but lexing it lets the parser reach
		// the "functions are not supported" diagnostic for max(a, b) rather than
		// failing on the separator first.
		case character == ',':
			tokens = append(tokens, token{kind: tokenComma, text: ",", position: index})
			index++
		case isASCIIDigit(character) || (character == '.' && index+1 < len(input) && isASCIIDigit(input[index+1])):
			start := index
			if input[index] == '.' {
				index++
				for index < len(input) && isASCIIDigit(input[index]) {
					index++
				}
			} else {
				for index < len(input) && isASCIIDigit(input[index]) {
					index++
				}
				if index < len(input) && input[index] == '.' {
					index++
					if index >= len(input) || !isASCIIDigit(input[index]) {
						return nil, positionalError(start, index-start, "malformed decimal literal %q", input[start:index])
					}
					for index < len(input) && isASCIIDigit(input[index]) {
						index++
					}
				}
			}
			if index < len(input) && (input[index] == 'e' || input[index] == 'E') {
				index++
				if index < len(input) && (input[index] == '+' || input[index] == '-') {
					index++
				}
				if index >= len(input) || !isASCIIDigit(input[index]) {
					return nil, positionalError(start, numericLiteralEnd(input, index)-start, "malformed numeric literal %q", input[start:numericLiteralEnd(input, index)])
				}
				for index < len(input) && isASCIIDigit(input[index]) {
					index++
				}
			}
			if index < len(input) && (input[index] == '.' || isIdentStart(input[index])) {
				end := numericLiteralEnd(input, index)
				return nil, positionalError(start, end-start, "malformed numeric literal %q", input[start:end])
			}
			tokens = append(tokens, token{kind: tokenNumber, text: input[start:index], position: start})
		case isIdentStart(character):
			start := index
			index++
			for index < len(input) && isIdentContinue(input[index]) {
				index++
			}
			tokens = append(tokens, token{kind: tokenIdent, text: input[start:index], position: start})
		default:
			return nil, unexpectedCharacterError(input, index)
		}
	}
	tokens = append(tokens, token{kind: tokenEOF, position: len(input)})
	return tokens, nil
}

// numericLiteralEnd returns the byte offset just past the run of characters
// that could plausibly belong to the malformed literal being reported, so the
// diagnostic spans the whole bad token rather than stopping at its first
// surprising byte.
func numericLiteralEnd(input string, index int) int {
	end := index
	for end < len(input) && (input[end] == '.' || input[end] == '+' || input[end] == '-' || isIdentContinue(input[end])) {
		end++
	}
	return end
}

// unexpectedCharacterError decodes the rune at byteIndex and reports it. Every rune the
// grammar accepts is ASCII, so no token can follow a non-ASCII rune and the
// byte offset of the failure is also its rune offset; the rune count is
// computed anyway so the offset stays correct if that ever changes.
func unexpectedCharacterError(input string, byteIndex int) *Error {
	runeIndex := utf8.RuneCountInString(input[:byteIndex])
	decoded, size := utf8.DecodeRuneInString(input[byteIndex:])
	if decoded == utf8.RuneError && size <= 1 {
		return positionalError(runeIndex, 1, "invalid UTF-8 byte 0x%02x", input[byteIndex])
	}
	if message, confusable := confusableRunes[decoded]; confusable {
		return &Error{Message: message, Position: runeIndex, Length: 1}
	}
	return positionalError(runeIndex, 1, "unexpected character %q", decoded)
}

func isASCIIWhitespace(character byte) bool {
	return character == ' ' || character == '\t' || character == '\n' || character == '\r'
}

func isASCIIDigit(character byte) bool {
	return character >= '0' && character <= '9'
}

func isIdentStart(character byte) bool {
	return (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || character == '_'
}

func isIdentContinue(character byte) bool {
	return isIdentStart(character) || isASCIIDigit(character)
}
