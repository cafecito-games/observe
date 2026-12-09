// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package formula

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
