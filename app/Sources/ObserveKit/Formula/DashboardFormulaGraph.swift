// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

extension DashboardFormulaLinter {
    /// Partitions distinct identifiers in `expression` into leaves, formulas, and issues in
    /// left-to-right first-appearance order. Leaves take precedence over formulas on a name clash.
    public static func classifyReferences(
        _ expression: DashboardFormulaExpression,
        leaves: Set<String>,
        formulas: Set<String>
    ) -> DashboardFormulaClassifiedReferences {
        classifyReferences(formulaName: nil, expression: expression, leaves: leaves, formulas: formulas)
    }

    /// Resolves the dependency graph, deterministic cycles, topological order, and transitive leaf
    /// queries across a set of declared named formulas.
    public static func resolveGraph(
        expressions: [String: DashboardFormulaExpression?],
        leaves: Set<String>
    ) -> DashboardFormulaReferenceGraph {
        guard !expressions.isEmpty else {
            return DashboardFormulaReferenceGraph()
        }

        let names = expressions.keys.sorted()
        let formulaSet = Set(names)
        let classified = classifyAllFormulas(
            names: names,
            expressions: expressions,
            leaves: leaves,
            formulaSet: formulaSet
        )

        var traversal = GraphTraversalState(
            expressions: expressions,
            directFormulas: classified.directFormulas
        )
        for name in names where (traversal.visitState[name] ?? 0) == 0 {
            _ = traversal.visit(name)
        }

        let resolvedLeaves = expandTransitiveLeaves(
            order: traversal.order,
            expressions: expressions,
            leaves: leaves,
            formulaSet: formulaSet
        )

        return DashboardFormulaReferenceGraph(
            order: traversal.order,
            cycles: traversal.cycles,
            cyclicFormulas: traversal.cyclicFormulas,
            directLeaves: classified.directLeaves,
            directFormulas: classified.directFormulas,
            resolvedLeaves: resolvedLeaves,
            issues: classified.issues
        )
    }

    internal static func classifyReferences(
        formulaName: String?,
        expression: DashboardFormulaExpression,
        leaves: Set<String>,
        formulas: Set<String>
    ) -> DashboardFormulaClassifiedReferences {
        var firstSpanByName: [String: DashboardFormulaSpan] = [:]
        for occurrence in expression.identifierOccurrences where firstSpanByName[occurrence.name] == nil {
            firstSpanByName[occurrence.name] = occurrence.span
        }

        var directLeaves: [String] = []
        var directFormulas: [String] = []
        var issues: [DashboardFormulaReferenceIssue] = []

        for reference in expression.referencedIdentifiers {
            if leaves.contains(reference) {
                directLeaves.append(reference)
            } else if formulas.contains(reference) {
                directFormulas.append(reference)
            } else if DashboardFormulaReservedNames.isReserved(reference) {
                issues.append(
                    DashboardFormulaReferenceIssue(
                        formula: formulaName,
                        name: reference,
                        kind: .reserved,
                        span: firstSpanByName[reference]
                    )
                )
            } else {
                issues.append(
                    DashboardFormulaReferenceIssue(
                        formula: formulaName,
                        name: reference,
                        kind: .unknown,
                        span: firstSpanByName[reference]
                    )
                )
            }
        }

        return DashboardFormulaClassifiedReferences(
            leaves: directLeaves,
            formulas: directFormulas,
            issues: issues
        )
    }

    internal static func cyclePath(
        for formulaName: String,
        in graph: DashboardFormulaReferenceGraph
    ) -> [String] {
        if let directCycle = graph.cycles.first(where: { $0.contains(formulaName) }) {
            return directCycle
        }
        var visited: Set<String> = []
        var stack: [String] = []

        func findCycle(from current: String) -> [String]? {
            if let existingIndex = stack.firstIndex(of: current) {
                return Array(stack[existingIndex...]) + [current]
            }
            guard visited.insert(current).inserted else {
                return nil
            }
            stack.append(current)
            for next in graph.directFormulas[current] ?? [] {
                if let found = findCycle(from: next) {
                    return found
                }
            }
            stack.removeLast()
            return nil
        }

        return findCycle(from: formulaName) ?? [formulaName, formulaName]
    }

    internal static func reaches(
        start: String,
        target: String,
        edges: [String: [String]]
    ) -> Bool {
        var visited: Set<String> = []
        var queue: [String] = [start]
        while let current = queue.popLast() {
            guard visited.insert(current).inserted else {
                continue
            }
            for neighbor in edges[current] ?? [] {
                if neighbor == target {
                    return true
                }
                if !visited.contains(neighbor) {
                    queue.append(neighbor)
                }
            }
        }
        return false
    }

    internal static func dedupeInOrder(_ names: [String]) -> [String] {
        guard names.count >= 2 else {
            return names
        }
        var seen: Set<String> = []
        var deduped: [String] = []
        deduped.reserveCapacity(names.count)
        for name in names where seen.insert(name).inserted {
            deduped.append(name)
        }
        return deduped
    }

    private struct FormulaClassificationSummary {
        var directLeaves: [String: [String]] = [:]
        var directFormulas: [String: [String]] = [:]
        var issues: [String: [DashboardFormulaReferenceIssue]] = [:]
    }

    private struct GraphTraversalState {
        let expressions: [String: DashboardFormulaExpression?]
        let directFormulas: [String: [String]]
        var visitState: [String: Int] = [:]
        var reportedCycleMembers: Set<String> = []
        var stack: [String] = []
        var cycles: [[String]] = []
        var cyclicFormulas: Set<String> = []
        var order: [String] = []

        mutating func visit(_ name: String) -> Bool {
            switch visitState[name] ?? 0 {
            case 1:
                recordCycle(startingAt: name)
                return true
            case 2:
                return cyclicFormulas.contains(name)
            default:
                break
            }

            visitState[name] = 1
            stack.append(name)
            var isCyclic = false
            for reference in directFormulas[name] ?? [] where visit(reference) {
                isCyclic = true
            }
            stack.removeLast()
            visitState[name] = 2

            if isCyclic {
                cyclicFormulas.insert(name)
            } else if let expr = expressions[name], expr != nil {
                order.append(name)
            }
            return isCyclic
        }

        private mutating func recordCycle(startingAt name: String) {
            guard let cycleStart = stack.firstIndex(of: name) else {
                return
            }
            let path = Array(stack[cycleStart...]) + [name]
            if let head = path.first, !reportedCycleMembers.contains(head) {
                for member in path {
                    reportedCycleMembers.insert(member)
                }
                cycles.append(path)
            }
        }
    }

    private static func classifyAllFormulas(
        names: [String],
        expressions: [String: DashboardFormulaExpression?],
        leaves: Set<String>,
        formulaSet: Set<String>
    ) -> FormulaClassificationSummary {
        var summary = FormulaClassificationSummary()
        for name in names {
            guard let expression = expressions[name] ?? nil else {
                continue
            }
            let classified = classifyReferences(
                formulaName: name,
                expression: expression,
                leaves: leaves,
                formulas: formulaSet
            )
            summary.directLeaves[name] = classified.leaves
            summary.directFormulas[name] = classified.formulas
            if !classified.issues.isEmpty {
                summary.issues[name] = classified.issues
            }
        }
        return summary
    }

    private static func expandTransitiveLeaves(
        order: [String],
        expressions: [String: DashboardFormulaExpression?],
        leaves: Set<String>,
        formulaSet: Set<String>
    ) -> [String: [String]] {
        var resolvedLeaves: [String: [String]] = [:]
        for name in order {
            guard let expression = expressions[name] ?? nil else {
                continue
            }
            var expanded: [String] = []
            for reference in expression.referencedIdentifiers {
                if leaves.contains(reference) {
                    expanded.append(reference)
                } else if formulaSet.contains(reference) {
                    expanded.append(contentsOf: resolvedLeaves[reference] ?? [])
                }
            }
            resolvedLeaves[name] = dedupeInOrder(expanded)
        }
        return resolvedLeaves
    }
}
