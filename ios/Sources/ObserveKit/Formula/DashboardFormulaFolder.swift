// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Constant folder for parsed dashboard formulas matching `sdk/go/dashboard/formula/fold.go`.
///
/// Uses an explicit stack so deeply chained expressions never overflow worker thread stacks.
/// Rejects division by constant zero (even when the dividend references a query) and constant
/// subexpressions that overflow to non-finite floating-point values. Does not evaluate telemetry.
public enum DashboardFormulaFolder: Sendable {
    private struct FoldResult {
        let expression: DashboardFormulaExpression
        let constantValue: Double?
    }

    private enum WorkItem {
        case visit(DashboardFormulaExpression)
        case finishUnary(op: DashboardFormulaOperator, operatorPosition: Int)
        case finishBinary(op: DashboardFormulaOperator, operatorPosition: Int)
    }

    /// Folds constant subexpressions in `expression`, throwing a ``DashboardFormulaDiagnostic``
    /// on constant division by zero or non-finite constant overflow.
    public static func fold(_ expression: DashboardFormulaExpression) throws -> DashboardFormulaExpression {
        var workStack: [WorkItem] = [.visit(expression)]
        var valueStack: [FoldResult] = []

        while let work = workStack.popLast() {
            switch work {
            case .visit(let node):
                enqueueVisit(node, workStack: &workStack, valueStack: &valueStack)
            case .finishUnary(let op, let operatorPosition):
                let operandResult = valueStack.removeLast()
                valueStack.append(try foldUnary(op: op, operand: operandResult, operatorPosition: operatorPosition))
            case .finishBinary(let op, let operatorPosition):
                let rightResult = valueStack.removeLast()
                let leftResult = valueStack.removeLast()
                valueStack.append(
                    try foldBinary(
                        op: op,
                        left: leftResult,
                        right: rightResult,
                        operatorPosition: operatorPosition
                    )
                )
            }
        }

        return valueStack.removeLast().expression
    }

    private static func enqueueVisit(
        _ node: DashboardFormulaExpression,
        workStack: inout [WorkItem],
        valueStack: inout [FoldResult]
    ) {
        switch node {
        case .number(let value, _, _):
            valueStack.append(FoldResult(expression: node, constantValue: value))
        case .queryReference:
            valueStack.append(FoldResult(expression: node, constantValue: nil))
        case .unary(let op, let operand, let operatorPosition):
            workStack.append(.finishUnary(op: op, operatorPosition: operatorPosition))
            workStack.append(.visit(operand))
        case .binary(let op, let left, let right, let operatorPosition):
            workStack.append(.finishBinary(op: op, operatorPosition: operatorPosition))
            workStack.append(.visit(right))
            workStack.append(.visit(left))
        }
    }

    private static func foldUnary(
        op: DashboardFormulaOperator,
        operand: FoldResult,
        operatorPosition: Int
    ) throws -> FoldResult {
        let rewritten = DashboardFormulaExpression.unary(
            operator: op,
            operand: operand.expression,
            operatorPosition: operatorPosition
        )
        guard let operandValue = operand.constantValue else {
            return FoldResult(expression: rewritten, constantValue: nil)
        }
        return try makeConstantNode(value: -operandValue, replacing: rewritten)
    }

    private static func foldBinary(
        op: DashboardFormulaOperator,
        left: FoldResult,
        right: FoldResult,
        operatorPosition: Int
    ) throws -> FoldResult {
        let rewritten = DashboardFormulaExpression.binary(
            operator: op,
            left: left.expression,
            right: right.expression,
            operatorPosition: operatorPosition
        )
        if op == .divide, let rightValue = right.constantValue, rightValue == 0 {
            throw DashboardFormulaDiagnostic(
                kind: .divisionByZero,
                message: "division by zero",
                span: DashboardFormulaSpan(runeOffset: operatorPosition, runeLength: op.rawValue.count)
            )
        }
        guard let leftValue = left.constantValue, let rightValue = right.constantValue else {
            return FoldResult(expression: rewritten, constantValue: nil)
        }

        let computed = applyOperator(op, left: leftValue, right: rightValue)
        return try makeConstantNode(value: computed, replacing: rewritten)
    }

    private static func applyOperator(
        _ op: DashboardFormulaOperator,
        left: Double,
        right: Double
    ) -> Double {
        switch op {
        case .add: return left + right
        case .subtract: return left - right
        case .multiply: return left * right
        case .divide: return left / right
        }
    }

    private static func makeConstantNode(
        value: Double,
        replacing original: DashboardFormulaExpression
    ) throws -> FoldResult {
        let originalSpan = original.span
        guard value.isFinite else {
            throw DashboardFormulaDiagnostic(
                kind: .constantOverflow,
                message: "constant subexpression overflows to a non-finite value",
                span: originalSpan
            )
        }
        let raw = DashboardFormulaNumberFormatter.formatCanonical(value)
        return FoldResult(
            expression: .number(value: value, raw: raw, span: originalSpan),
            constantValue: value
        )
    }
}
