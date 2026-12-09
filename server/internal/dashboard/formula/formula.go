// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	maxExpressionLength = 4096
	maxNestingDepth     = 64
)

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

// NumberExpr represents a decimal numeric literal.
type NumberExpr struct {
	Value float64
	Raw   string
}

func (*NumberExpr) exprNode() {}

// String returns the canonical text of the numeric literal.
func (n *NumberExpr) String() string {
	if n.Raw != "" {
		return n.Raw
	}
	return strconv.FormatFloat(n.Value, 'f', -1, 64)
}

// QueryRefExpr represents a reference to a declared named query.
type QueryRefExpr struct {
	Name string
}

func (*QueryRefExpr) exprNode() {}

// String returns the referenced query name.
func (q *QueryRefExpr) String() string {
	return q.Name
}

// UnaryExpr represents a unary negation expression.
type UnaryExpr struct {
	Op      Operator
	Operand Expr
}

func (*UnaryExpr) exprNode() {}

// String returns a parenthesized representation of the unary expression.
func (u *UnaryExpr) String() string {
	return fmt.Sprintf("(%s%s)", u.Op, u.Operand.String())
}

// BinaryExpr represents a binary arithmetic expression.
type BinaryExpr struct {
	Op    Operator
	Left  Expr
	Right Expr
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
		return nil, fmt.Errorf("formula exceeds maximum length of %d bytes", maxExpressionLength)
	}
	if strings.TrimSpace(input) == "" {
		return nil, errors.New("formula expression is empty")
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
			return nil, fmt.Errorf("unexpected %q at position %d (functions are not supported)", trailing.text, trailing.position)
		}
		return nil, fmt.Errorf("unexpected token %q at position %d", trailing.text, trailing.position)
	}
	return expression, nil
}

// QueryRefs returns the distinct query names referenced by expression in
// deterministic left-to-right first-appearance order.
func QueryRefs(expression Expr) []string {
	if expression == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var references []string
	var walk func(node Expr)
	walk = func(node Expr) {
		switch typed := node.(type) {
		case *QueryRefExpr:
			if _, exists := seen[typed.Name]; !exists {
				seen[typed.Name] = struct{}{}
				references = append(references, typed.Name)
			}
		case *UnaryExpr:
			if typed.Operand != nil {
				walk(typed.Operand)
			}
		case *BinaryExpr:
			if typed.Left != nil {
				walk(typed.Left)
			}
			if typed.Right != nil {
				walk(typed.Right)
			}
		}
	}
	walk(expression)
	return references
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
		case isASCIIDigit(character):
			start := index
			for index < len(input) && isASCIIDigit(input[index]) {
				index++
			}
			if index < len(input) && input[index] == '.' {
				index++
				if index >= len(input) || !isASCIIDigit(input[index]) {
					return nil, fmt.Errorf("malformed decimal literal %q at position %d", input[start:index], start)
				}
				for index < len(input) && isASCIIDigit(input[index]) {
					index++
				}
			}
			if index < len(input) && (input[index] == '.' || isIdentStart(input[index])) {
				end := index
				for end < len(input) && (input[end] == '.' || isIdentContinue(input[end])) {
					end++
				}
				return nil, fmt.Errorf("malformed numeric literal %q at position %d", input[start:end], start)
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
			return nil, fmt.Errorf("unexpected character %q at position %d", character, index)
		}
	}
	tokens = append(tokens, token{kind: tokenEOF, position: len(input)})
	return tokens, nil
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
		left = &BinaryExpr{Op: operator, Left: left, Right: right}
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
		left = &BinaryExpr{Op: operator, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseFactor(depth int) (Expr, error) {
	if p.peek().kind == tokenMinus {
		p.advance()
		operand, err := p.parsePrimary(depth)
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: OpSub, Operand: operand}, nil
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
			return nil, fmt.Errorf("numeric literal %q out of range at position %d", current.text, current.position)
		}
		return &NumberExpr{Value: value, Raw: current.text}, nil
	case tokenIdent:
		p.advance()
		if p.peek().kind == tokenLeftParen {
			return nil, fmt.Errorf("unexpected %q after identifier %q at position %d (functions are not supported)", p.peek().text, current.text, p.peek().position)
		}
		return &QueryRefExpr{Name: current.text}, nil
	case tokenLeftParen:
		if depth >= maxNestingDepth {
			return nil, fmt.Errorf("formula exceeds maximum nesting depth of %d", maxNestingDepth)
		}
		p.advance()
		if p.peek().kind == tokenRightParen {
			return nil, fmt.Errorf("empty parentheses at position %d", current.position)
		}
		inner, err := p.parseExpression(depth + 1)
		if err != nil {
			return nil, err
		}
		closing := p.peek()
		if closing.kind != tokenRightParen {
			return nil, fmt.Errorf("expected closing ')' for '(' at position %d", current.position)
		}
		p.advance()
		return inner, nil
	case tokenEOF:
		return nil, fmt.Errorf("unexpected end of formula at position %d", current.position)
	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", current.text, current.position)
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
