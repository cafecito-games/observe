// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

import (
	"fmt"
	"math"
	"strconv"
)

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
