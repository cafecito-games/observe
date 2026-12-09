// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"fmt"
	"strconv"
)

// Operator represents an arithmetic operator in a formula expression.
type Operator string

// The four arithmetic operators the grammar supports.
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
