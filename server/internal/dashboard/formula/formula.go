// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxExpressionLength = 4096
	maxNestingDepth     = 64
)

// Error describes a formula that could not be parsed or folded. Position and
// Length locate the offending span as rune offsets into the source expression
// so an editor can underline exactly the text at fault. Position is NoPosition
// when the failure concerns the expression as a whole rather than one span.
type Error struct {
	Message  string
	Position int
	Length   int
}

// NoPosition marks a Error that does not refer to a span of the input.
const NoPosition = -1

// Error returns the message suffixed with the rune offset of the offending
// span, or the bare message for a non-positional failure.
func (e *Error) Error() string {
	if e.Position == NoPosition {
		return e.Message
	}
	return fmt.Sprintf("%s at position %d", e.Message, e.Position)
}

func positionalError(position, length int, format string, args ...any) *Error {
	return &Error{
		Message:  fmt.Sprintf(format, args...),
		Position: position,
		Length:   length,
	}
}

func generalError(format string, args ...any) *Error {
	return &Error{
		Message:  fmt.Sprintf(format, args...),
		Position: NoPosition,
	}
}

// Operator represents an arithmetic operator in a formula expression.
type Operator string

const (
	OpAdd Operator = "+"
	OpSub Operator = "-"
	OpMul Operator = "*"
	OpDiv Operator = "/"
)

// Expr is a node in a parsed formula abstract syntax tree.
type Expr interface {
	exprNode()
	String() string
}

// NumberExpr represents a decimal numeric literal. Value is the parsed
// magnitude and Raw is the literal exactly as written, retained so an editor
// can echo the author's own text; String reports the canonical form instead, so
// that equivalent literals such as 1e6 and 1000000 render identically.
type NumberExpr struct {
	Value    float64
	Raw      string
	Position int
	Length   int
}

func (*NumberExpr) exprNode() {}

// String returns the canonical decimal text of the numeric literal.
func (n *NumberExpr) String() string {
	return strconv.FormatFloat(n.Value, 'f', -1, 64)
}

// QueryRefExpr represents a reference to a declared named query.
type QueryRefExpr struct {
	Name     string
	Position int
	Length   int
}

func (*QueryRefExpr) exprNode() {}

// String returns the referenced query name.
func (q *QueryRefExpr) String() string {
	return q.Name
}

// UnaryExpr represents a unary negation expression. Position is the rune
// offset of the operator itself.
type UnaryExpr struct {
	Op       Operator
	Operand  Expr
	Position int
}

func (*UnaryExpr) exprNode() {}

// String returns a parenthesized representation of the unary expression.
func (u *UnaryExpr) String() string {
	return fmt.Sprintf("(%s%s)", u.Op, u.Operand.String())
}

// BinaryExpr represents a binary arithmetic expression. Position is the rune
// offset of the operator itself, which is the span a diagnostic about the
// operation should underline.
type BinaryExpr struct {
	Op       Operator
	Left     Expr
	Right    Expr
	Position int
}

func (*BinaryExpr) exprNode() {}

// String returns a fully parenthesized representation of the binary expression.
func (b *BinaryExpr) String() string {
	return fmt.Sprintf("(%s %s %s)", b.Left.String(), b.Op, b.Right.String())
}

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

// Parse parses an arithmetic formula over +, -, *, /, parentheses, decimal
// literals, and query identifiers. It never panics on malformed input.
func Parse(input string) (Expr, error) {
	if len(input) > maxExpressionLength {
		return nil, generalError("formula exceeds maximum length of %d bytes", maxExpressionLength)
	}
	if strings.TrimSpace(input) == "" {
		return nil, generalError("formula expression is empty")
	}

	tokens, err := tokenize(input)
	if err != nil {
		return nil, err
	}

	state := &parser{tokens: tokens}
	expression, err := state.parseExpression(0)
	if err != nil {
		return nil, err
	}
	if trailing := state.peek(); trailing.kind != tokenEOF {
		if trailing.kind == tokenLeftParen {
			return nil, positionalError(trailing.position, len(trailing.text), "unexpected %q (functions are not supported)", trailing.text)
		}
		return nil, positionalError(trailing.position, len(trailing.text), "unexpected token %q", trailing.text)
	}
	return expression, nil
}

// QueryRefs returns the distinct query names referenced by expression in
// deterministic left-to-right first-appearance order. The walk is iterative so
// that the deepest tree maxExpressionLength permits cannot grow the stack.
func QueryRefs(expression Expr) []string {
	if expression == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var references []string
	stack := []Expr{expression}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch typed := node.(type) {
		case *QueryRefExpr:
			if _, exists := seen[typed.Name]; !exists {
				seen[typed.Name] = struct{}{}
				references = append(references, typed.Name)
			}
		case *UnaryExpr:
			if typed.Operand != nil {
				stack = append(stack, typed.Operand)
			}
		case *BinaryExpr:
			// Push right before left so the left operand is visited first and
			// first-appearance order matches the source text.
			if typed.Right != nil {
				stack = append(stack, typed.Right)
			}
			if typed.Left != nil {
				stack = append(stack, typed.Left)
			}
		}
	}
	return references
}

// HasDivision reports whether expression contains a division, which tells a
// caller that the result is a ratio: dimensionless unless it is scaled, and
// subject to the gap semantics of a zero denominator.
func HasDivision(expression Expr) bool {
	if expression == nil {
		return false
	}
	stack := []Expr{expression}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch typed := node.(type) {
		case *UnaryExpr:
			if typed.Operand != nil {
				stack = append(stack, typed.Operand)
			}
		case *BinaryExpr:
			if typed.Op == OpDiv {
				return true
			}
			if typed.Left != nil {
				stack = append(stack, typed.Left)
			}
			if typed.Right != nil {
				stack = append(stack, typed.Right)
			}
		}
	}
	return false
}

// IsReservedName reports whether name is reserved for a future formula
// function or keyword and so may not be used as a query or formula name.
// Reservation is case-insensitive: the grammar is case-sensitive today, but
// reserving only the exact spelling would leave a board that declares "Min"
// broken the day min() is added.
func IsReservedName(name string) bool {
	_, reserved := reservedNames[strings.ToLower(name)]
	return reserved
}

// ReservedNames returns the reserved names in sorted order, for diagnostics
// that list them.
func ReservedNames() []string {
	names := make([]string, 0, len(reservedNames))
	for name := range reservedNames {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// reservedNames holds the identifiers the grammar may claim later. The grammar
// already refuses call syntax, which reserves the shape of a function call but
// not the names themselves; without this a board could declare a query called
// "rate" today and stop parsing the day rate() exists.
var reservedNames = map[string]struct{}{
	"abs":        {},
	"and":        {},
	"avg":        {},
	"ceil":       {},
	"clamp":      {},
	"coalesce":   {},
	"count":      {},
	"delta":      {},
	"deriv":      {},
	"exp":        {},
	"false":      {},
	"floor":      {},
	"if":         {},
	"increase":   {},
	"irate":      {},
	"last":       {},
	"ln":         {},
	"log":        {},
	"log10":      {},
	"log2":       {},
	"max":        {},
	"min":        {},
	"not":        {},
	"null":       {},
	"offset":     {},
	"or":         {},
	"pow":        {},
	"quantile":   {},
	"rate":       {},
	"round":      {},
	"sqrt":       {},
	"sum":        {},
	"time_shift": {},
	"true":       {},
}

// Fold replaces every constant subexpression with the single numeric literal it
// evaluates to, leaving subtrees that reference a query untouched. It reports a
// division by a constant zero, and a constant that overflows to a non-finite
// value, at validation time rather than leaving the board to render an empty
// chart forever.
func Fold(expression Expr) (Expr, error) {
	if expression == nil {
		return nil, nil
	}
	folded, _, err := fold(expression)
	return folded, err
}

// fold returns the rewritten node and, when that node is a constant, its value.
func fold(node Expr) (Expr, *float64, error) {
	switch typed := node.(type) {
	case *NumberExpr:
		value := typed.Value
		return typed, &value, nil

	case *QueryRefExpr:
		return typed, nil, nil

	case *UnaryExpr:
		operand, operandValue, err := fold(typed.Operand)
		if err != nil {
			return nil, nil, err
		}
		rewritten := &UnaryExpr{Op: typed.Op, Operand: operand, Position: typed.Position}
		if operandValue == nil {
			return rewritten, nil, nil
		}
		return constantNode(-*operandValue, rewritten)

	case *BinaryExpr:
		left, leftValue, err := fold(typed.Left)
		if err != nil {
			return nil, nil, err
		}
		right, rightValue, err := fold(typed.Right)
		if err != nil {
			return nil, nil, err
		}
		rewritten := &BinaryExpr{Op: typed.Op, Left: left, Right: right, Position: typed.Position}

		// A zero divisor is rejected whether or not the dividend is constant:
		// the expression can never produce a value.
		if typed.Op == OpDiv && rightValue != nil && *rightValue == 0 {
			return nil, nil, &Error{
				Message:  "division by zero",
				Position: typed.Position,
				Length:   len(string(typed.Op)),
			}
		}
		if leftValue == nil || rightValue == nil {
			return rewritten, nil, nil
		}

		var value float64
		switch typed.Op {
		case OpAdd:
			value = *leftValue + *rightValue
		case OpSub:
			value = *leftValue - *rightValue
		case OpMul:
			value = *leftValue * *rightValue
		case OpDiv:
			value = *leftValue / *rightValue
		default:
			return nil, nil, &Error{
				Message:  fmt.Sprintf("unsupported operator %q", typed.Op),
				Position: typed.Position,
				Length:   len(string(typed.Op)),
			}
		}
		return constantNode(value, rewritten)

	default:
		return nil, nil, generalError("unsupported expression node %T", node)
	}
}

// constantNode collapses original into a numeric literal carrying the source
// span of the text it replaces.
func constantNode(value float64, original Expr) (Expr, *float64, error) {
	position, length := exprSpan(original)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, nil, &Error{
			Message:  "constant subexpression overflows to a non-finite value",
			Position: operatorPosition(original, position),
			Length:   length,
		}
	}
	return &NumberExpr{
		Value:    value,
		Raw:      strconv.FormatFloat(value, 'f', -1, 64),
		Position: position,
		Length:   length,
	}, &value, nil
}

// operatorPosition returns the offset of the operator that produced a node, so
// an arithmetic diagnostic points at the operation rather than its operands.
func operatorPosition(node Expr, fallback int) int {
	switch typed := node.(type) {
	case *BinaryExpr:
		return typed.Position
	case *UnaryExpr:
		return typed.Position
	default:
		return fallback
	}
}

// exprSpan returns the rune offset and length of the source text a node covers.
func exprSpan(node Expr) (int, int) {
	switch typed := node.(type) {
	case *NumberExpr:
		return typed.Position, typed.Length
	case *QueryRefExpr:
		return typed.Position, typed.Length
	case *UnaryExpr:
		start := typed.Position
		operandStart, operandLength := exprSpan(typed.Operand)
		end := max(operandStart+operandLength, start)
		return start, end - start
	case *BinaryExpr:
		leftStart, _ := exprSpan(typed.Left)
		rightStart, rightLength := exprSpan(typed.Right)
		return leftStart, rightStart + rightLength - leftStart
	default:
		return 0, 0
	}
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

type parser struct {
	tokens []token
	cursor int
}

func (p *parser) peek() token {
	if p.cursor >= len(p.tokens) {
		return token{kind: tokenEOF}
	}
	return p.tokens[p.cursor]
}

func (p *parser) advance() token {
	current := p.peek()
	if p.cursor < len(p.tokens) {
		p.cursor++
	}
	return current
}

func (p *parser) parseExpression(depth int) (Expr, error) {
	left, err := p.parseTerm(depth)
	if err != nil {
		return nil, err
	}
	for {
		current := p.peek()
		if current.kind != tokenPlus && current.kind != tokenMinus {
			break
		}
		p.advance()
		operator := OpAdd
		if current.kind == tokenMinus {
			operator = OpSub
		}
		right, err := p.parseTerm(depth)
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Op: operator, Left: left, Right: right, Position: current.position}
	}
	return left, nil
}

func (p *parser) parseTerm(depth int) (Expr, error) {
	left, err := p.parseFactor(depth)
	if err != nil {
		return nil, err
	}
	for {
		current := p.peek()
		if current.kind != tokenStar && current.kind != tokenSlash {
			break
		}
		p.advance()
		operator := OpMul
		if current.kind == tokenSlash {
			operator = OpDiv
		}
		right, err := p.parseFactor(depth)
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Op: operator, Left: left, Right: right, Position: current.position}
	}
	return left, nil
}

func (p *parser) parseFactor(depth int) (Expr, error) {
	if p.peek().kind == tokenMinus {
		operator := p.advance()
		operand, err := p.parsePrimary(depth)
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: OpSub, Operand: operand, Position: operator.position}, nil
	}
	return p.parsePrimary(depth)
}

func (p *parser) parsePrimary(depth int) (Expr, error) {
	current := p.peek()
	switch current.kind {
	case tokenNumber:
		p.advance()
		value, err := strconv.ParseFloat(current.text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, positionalError(current.position, len(current.text), "numeric literal %q out of range", current.text)
		}
		return &NumberExpr{Value: value, Raw: current.text, Position: current.position, Length: len(current.text)}, nil
	case tokenIdent:
		p.advance()
		if p.peek().kind == tokenLeftParen {
			return nil, positionalError(p.peek().position, len(p.peek().text), "unexpected %q after identifier %q (functions are not supported)", p.peek().text, current.text)
		}
		return &QueryRefExpr{Name: current.text, Position: current.position, Length: len(current.text)}, nil
	case tokenLeftParen:
		if depth >= maxNestingDepth {
			return nil, positionalError(current.position, 1, "formula exceeds maximum nesting depth of %d", maxNestingDepth)
		}
		p.advance()
		if p.peek().kind == tokenRightParen {
			return nil, positionalError(current.position, 1, "empty parentheses")
		}
		inner, err := p.parseExpression(depth + 1)
		if err != nil {
			return nil, err
		}
		closing := p.peek()
		if closing.kind != tokenRightParen {
			return nil, positionalError(current.position, 1, "expected closing ')' for '('")
		}
		p.advance()
		return inner, nil
	case tokenEOF:
		return nil, positionalError(current.position, 0, "unexpected end of formula")
	default:
		return nil, positionalError(current.position, len(current.text), "unexpected token %q", current.text)
	}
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
