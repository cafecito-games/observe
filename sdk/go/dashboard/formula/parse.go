// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"math"
	"strconv"
	"strings"
)

const (
	maxExpressionLength = 4096
	maxNestingDepth     = 64
)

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
