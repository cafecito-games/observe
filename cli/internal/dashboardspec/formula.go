// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package dashboardspec

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	maxFormulaExpressionLength = 4096
	maxFormulaNestingDepth     = 64
)

// FormulaOperator represents an arithmetic operator in a formula expression.
type FormulaOperator string

const (
	FormulaOpAdd FormulaOperator = "+"
	FormulaOpSub FormulaOperator = "-"
	FormulaOpMul FormulaOperator = "*"
	FormulaOpDiv FormulaOperator = "/"
)

// FormulaExpr is a node in a parsed formula abstract syntax tree.
type FormulaExpr interface {
	formulaExprNode()
	String() string
}

// NumberExpr represents a decimal numeric literal in a formula.
type NumberExpr struct {
	Value float64
	Raw   string
}

func (*NumberExpr) formulaExprNode() {}

// String returns the canonical text of the numeric literal.
func (n *NumberExpr) String() string {
	if n.Raw != "" {
		return n.Raw
	}
	return strconv.FormatFloat(n.Value, 'f', -1, 64)
}

// QueryRefExpr represents a reference to a declared named query in a formula.
type QueryRefExpr struct {
	Name string
}

func (*QueryRefExpr) formulaExprNode() {}

// String returns the referenced query name.
func (q *QueryRefExpr) String() string {
	return q.Name
}

// UnaryExpr represents a unary negation expression in a formula.
type UnaryExpr struct {
	Op      FormulaOperator
	Operand FormulaExpr
}

func (*UnaryExpr) formulaExprNode() {}

// String returns a parenthesized representation of the unary expression.
func (u *UnaryExpr) String() string {
	return fmt.Sprintf("(%s%s)", u.Op, u.Operand.String())
}

// BinaryExpr represents a binary arithmetic expression in a formula.
type BinaryExpr struct {
	Op    FormulaOperator
	Left  FormulaExpr
	Right FormulaExpr
}

func (*BinaryExpr) formulaExprNode() {}

// String returns a fully parenthesized representation of the binary expression.
func (b *BinaryExpr) String() string {
	return fmt.Sprintf("(%s %s %s)", b.Left.String(), b.Op, b.Right.String())
}

type formulaTokenKind int

const (
	formulaTokenEOF formulaTokenKind = iota
	formulaTokenNumber
	formulaTokenIdent
	formulaTokenPlus
	formulaTokenMinus
	formulaTokenStar
	formulaTokenSlash
	formulaTokenLeftParen
	formulaTokenRightParen
)

type formulaToken struct {
	kind     formulaTokenKind
	text     string
	position int
}

// ParseFormula parses an arithmetic formula over +, -, *, /, parentheses,
// decimal literals, and query identifiers. It mirrors
// server/internal/dashboard/formula.Parse and never panics on malformed input.
func ParseFormula(input string) (FormulaExpr, error) {
	if len(input) > maxFormulaExpressionLength {
		return nil, fmt.Errorf("formula exceeds maximum length of %d bytes", maxFormulaExpressionLength)
	}
	if strings.TrimSpace(input) == "" {
		return nil, errors.New("formula expression is empty")
	}

	tokens, err := tokenizeFormula(input)
	if err != nil {
		return nil, err
	}

	state := &formulaParser{tokens: tokens}
	expression, err := state.parseExpression(0)
	if err != nil {
		return nil, err
	}
	if trailing := state.peek(); trailing.kind != formulaTokenEOF {
		if trailing.kind == formulaTokenLeftParen {
			return nil, fmt.Errorf("unexpected %q at position %d (functions are not supported)", trailing.text, trailing.position)
		}
		return nil, fmt.Errorf("unexpected token %q at position %d", trailing.text, trailing.position)
	}
	return expression, nil
}

// FormulaQueryRefs returns the distinct query names referenced by expression in
// deterministic left-to-right first-appearance order.
func FormulaQueryRefs(expression FormulaExpr) []string {
	if expression == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var references []string
	var walk func(node FormulaExpr)
	walk = func(node FormulaExpr) {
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

func tokenizeFormula(input string) ([]formulaToken, error) {
	var tokens []formulaToken
	index := 0
	for index < len(input) {
		character := input[index]
		switch {
		case isASCIIWhitespace(character):
			index++
		case character == '+':
			tokens = append(tokens, formulaToken{kind: formulaTokenPlus, text: "+", position: index})
			index++
		case character == '-':
			tokens = append(tokens, formulaToken{kind: formulaTokenMinus, text: "-", position: index})
			index++
		case character == '*':
			tokens = append(tokens, formulaToken{kind: formulaTokenStar, text: "*", position: index})
			index++
		case character == '/':
			tokens = append(tokens, formulaToken{kind: formulaTokenSlash, text: "/", position: index})
			index++
		case character == '(':
			tokens = append(tokens, formulaToken{kind: formulaTokenLeftParen, text: "(", position: index})
			index++
		case character == ')':
			tokens = append(tokens, formulaToken{kind: formulaTokenRightParen, text: ")", position: index})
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
			tokens = append(tokens, formulaToken{kind: formulaTokenNumber, text: input[start:index], position: start})
		case isIdentStart(character):
			start := index
			index++
			for index < len(input) && isIdentContinue(input[index]) {
				index++
			}
			tokens = append(tokens, formulaToken{kind: formulaTokenIdent, text: input[start:index], position: start})
		default:
			return nil, fmt.Errorf("unexpected character %q at position %d", character, index)
		}
	}
	tokens = append(tokens, formulaToken{kind: formulaTokenEOF, position: len(input)})
	return tokens, nil
}

type formulaParser struct {
	tokens []formulaToken
	cursor int
}

func (p *formulaParser) peek() formulaToken {
	if p.cursor >= len(p.tokens) {
		return formulaToken{kind: formulaTokenEOF}
	}
	return p.tokens[p.cursor]
}

func (p *formulaParser) advance() formulaToken {
	current := p.peek()
	if p.cursor < len(p.tokens) {
		p.cursor++
	}
	return current
}

func (p *formulaParser) parseExpression(depth int) (FormulaExpr, error) {
	left, err := p.parseTerm(depth)
	if err != nil {
		return nil, err
	}
	for {
		current := p.peek()
		if current.kind != formulaTokenPlus && current.kind != formulaTokenMinus {
			break
		}
		p.advance()
		operator := FormulaOpAdd
		if current.kind == formulaTokenMinus {
			operator = FormulaOpSub
		}
		right, err := p.parseTerm(depth)
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Op: operator, Left: left, Right: right}
	}
	return left, nil
}

func (p *formulaParser) parseTerm(depth int) (FormulaExpr, error) {
	left, err := p.parseFactor(depth)
	if err != nil {
		return nil, err
	}
	for {
		current := p.peek()
		if current.kind != formulaTokenStar && current.kind != formulaTokenSlash {
			break
		}
		p.advance()
		operator := FormulaOpMul
		if current.kind == formulaTokenSlash {
			operator = FormulaOpDiv
		}
		right, err := p.parseFactor(depth)
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Op: operator, Left: left, Right: right}
	}
	return left, nil
}

func (p *formulaParser) parseFactor(depth int) (FormulaExpr, error) {
	if p.peek().kind == formulaTokenMinus {
		p.advance()
		operand, err := p.parsePrimary(depth)
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Op: FormulaOpSub, Operand: operand}, nil
	}
	return p.parsePrimary(depth)
}

func (p *formulaParser) parsePrimary(depth int) (FormulaExpr, error) {
	current := p.peek()
	switch current.kind {
	case formulaTokenNumber:
		p.advance()
		value, err := strconv.ParseFloat(current.text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, fmt.Errorf("numeric literal %q out of range at position %d", current.text, current.position)
		}
		return &NumberExpr{Value: value, Raw: current.text}, nil
	case formulaTokenIdent:
		p.advance()
		if p.peek().kind == formulaTokenLeftParen {
			return nil, fmt.Errorf("unexpected %q after identifier %q at position %d (functions are not supported)", p.peek().text, current.text, p.peek().position)
		}
		return &QueryRefExpr{Name: current.text}, nil
	case formulaTokenLeftParen:
		if depth >= maxFormulaNestingDepth {
			return nil, fmt.Errorf("formula exceeds maximum nesting depth of %d", maxFormulaNestingDepth)
		}
		p.advance()
		if p.peek().kind == formulaTokenRightParen {
			return nil, fmt.Errorf("empty parentheses at position %d", current.position)
		}
		inner, err := p.parseExpression(depth + 1)
		if err != nil {
			return nil, err
		}
		closing := p.peek()
		if closing.kind != formulaTokenRightParen {
			return nil, fmt.Errorf("expected closing ')' for '(' at position %d", current.position)
		}
		p.advance()
		return inner, nil
	case formulaTokenEOF:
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
