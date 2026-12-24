// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardInspectorValidation {
    // MARK: - Named Query & Formula Name Validation

    /// Validates a candidate name for a named query or named formula against identifier rules,
    /// reserved formula keywords, and the shared query/formula namespace.
    public static func validateSharedQueryOrFormulaName(
        _ candidate: String,
        kind: DashboardFormulaSymbolKind,
        excludingQueryID: UUID? = nil,
        excludingFormulaID: UUID? = nil,
        in draft: DashboardDocumentDraft
    ) -> DashboardInspectorDiagnostic? {
        let label = kind == .query ? "Query" : "Formula"
        if candidate.isEmpty {
            return DashboardInspectorDiagnostic(field: "name", message: "\(label) name is required.")
        }
        if !isValidSymbolName(candidate) {
            return DashboardInspectorDiagnostic(
                field: "name",
                message: "\(label) name '\(candidate)' must match ^[A-Za-z_][A-Za-z0-9_]{0,63}$."
            )
        }
        if DashboardFormulaReservedNames.isReserved(candidate) {
            return DashboardInspectorDiagnostic(
                field: "name",
                message:
                    "'\(candidate)' is reserved for a formula function and cannot be used "
                    + "as a \(label.lowercased()) name."
            )
        }
        if draft.queries.contains(where: { $0.id != excludingQueryID && $0.name == candidate }) {
            let reason =
                kind == .query
                ? "Query '\(candidate)' is already declared."
                : "'\(candidate)' is already declared as a query; a name cannot be both a query and a formula."
            return DashboardInspectorDiagnostic(field: "name", message: reason)
        }
        if draft.formulas.contains(where: { $0.id != excludingFormulaID && $0.name == candidate }) {
            let reason =
                kind == .formula
                ? "Formula '\(candidate)' is already declared."
                : "'\(candidate)' is already declared as a formula; a name cannot be both a query and a formula."
            return DashboardInspectorDiagnostic(field: "name", message: reason)
        }
        return nil
    }

    /// Validates local constraints for a single named query draft.
    public static func validateNamedQuery(
        _ query: DashboardNamedQueryDraft,
        in draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex
    ) -> [DashboardInspectorDiagnostic] {
        var diagnostics: [DashboardInspectorDiagnostic] = []
        let declaredVariables = Set(draft.variables.map(\.name))

        if let nameError = validateSharedQueryOrFormulaName(
            query.name,
            kind: .query,
            excludingQueryID: query.id,
            in: draft
        ) {
            diagnostics.append(nameError)
        }

        let effectiveSource = query.source ?? .metrics
        switch effectiveSource {
        case .metrics:
            validateMetricNamedQuery(query, referenceIndex: referenceIndex, into: &diagnostics)
        case .logs:
            validateLogNamedQuery(query, into: &diagnostics)
        }

        validateNamedQueryCommonFields(query, into: &diagnostics)
        validateNamedQueryVariableRefs(
            query,
            declaredVariables: declaredVariables,
            into: &diagnostics
        )
        return diagnostics
    }

    /// Validates colour threshold pair ordering (`critical_above >= warn_above` and `critical_below <= warn_below`).
    public static func validateColourThresholds(
        _ thresholds: DashboardColourThresholdsDraft
    ) -> [DashboardInspectorDiagnostic] {
        var diagnostics: [DashboardInspectorDiagnostic] = []
        let hasAny =
            thresholds.warnAbove != nil
            || thresholds.criticalAbove != nil
            || thresholds.warnBelow != nil
            || thresholds.criticalBelow != nil
        if !hasAny {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "colour_by",
                    message: "Set at least one threshold value or remove colour thresholds."
                )
            )
            return diagnostics
        }

        checkFiniteThreshold(thresholds.warnAbove, field: "colour_by.warn_above", into: &diagnostics)
        checkFiniteThreshold(thresholds.criticalAbove, field: "colour_by.critical_above", into: &diagnostics)
        checkFiniteThreshold(thresholds.warnBelow, field: "colour_by.warn_below", into: &diagnostics)
        checkFiniteThreshold(thresholds.criticalBelow, field: "colour_by.critical_below", into: &diagnostics)

        if let warnAbove = thresholds.warnAbove, let criticalAbove = thresholds.criticalAbove {
            if warnAbove.isFinite, criticalAbove.isFinite, criticalAbove < warnAbove {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "colour_by.critical_above",
                        message: "Critical above must be greater than or equal to warn above."
                    )
                )
            }
        }
        if let warnBelow = thresholds.warnBelow, let criticalBelow = thresholds.criticalBelow {
            if warnBelow.isFinite, criticalBelow.isFinite, criticalBelow > warnBelow {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "colour_by.critical_below",
                        message: "Critical below must be less than or equal to warn below."
                    )
                )
            }
        }
        return diagnostics
    }

    internal static func appendUndeclaredVariableDiagnostics(
        in raw: String,
        field: String,
        declaredVariables: Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        for name in DashboardInspectorReferenceIndex.extractVariableReferences(from: raw)
        where !declaredVariables.contains(name) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "References undeclared variable '$\(name)'."
                )
            )
        }
    }

    // MARK: - Private Query Helpers

    private static func validateMetricNamedQuery(
        _ query: DashboardNamedQueryDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if query.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "metric", message: "Metric name is required for a metric query.")
            )
        }
        if !query.levels.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "levels", message: "Levels are only valid for log queries.")
            )
        }
        if let search = query.search, !search.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "q", message: "Search query is only valid for log queries.")
            )
        }
        if let top = query.top, top > 0, referenceIndex.isQueryUsedInAnyFormula(query.name) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    severity: .warning,
                    field: "top",
                    message: "This query is referenced by a formula; remove top here and set top on the widget instead."
                )
            )
        }
    }

    private static func validateLogNamedQuery(
        _ query: DashboardNamedQueryDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let metric = query.metric, !metric.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "metric", message: "Metric cannot be set on a log query.")
            )
        }
        if query.aggregation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "agg", message: "Aggregation cannot be set on a log query.")
            )
        }
        if !query.groupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "group_by", message: "Group by cannot be set on a log query.")
            )
        }
        if let top = query.top, top != 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "top", message: "Top cannot be set on a log query.")
            )
        }
    }

    private static func validateNamedQueryCommonFields(
        _ query: DashboardNamedQueryDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let top = query.top, top < 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "top", message: "Top must be non-negative.")
            )
        }
        var seenDimensions: Set<String> = []
        for (index, dimension) in query.groupBy.enumerated() {
            if dimension.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "group_by[\(index)]",
                        message: "Group-by dimension must not be empty."
                    )
                )
            } else if !seenDimensions.insert(dimension).inserted {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "group_by[\(index)]",
                        message: "Duplicate group-by dimension '\(dimension)'."
                    )
                )
            }
        }
        if let step = query.step, !isValidPositiveDuration(step) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "step",
                    message: "Step '\(step)' must be a positive duration (for example, 1m)."
                )
            )
        }
        if let range = query.range, !isValidPositiveDuration(range) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "range",
                    message: "Range '\(range)' must be a positive duration (for example, 1h)."
                )
            )
        }
    }

    private static func validateNamedQueryVariableRefs(
        _ query: DashboardNamedQueryDraft,
        declaredVariables: Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let project = query.project {
            appendUndeclaredVariableDiagnostics(
                in: project,
                field: "project",
                declaredVariables: declaredVariables,
                into: &diagnostics
            )
        }
        if let search = query.search {
            appendUndeclaredVariableDiagnostics(
                in: search,
                field: "q",
                declaredVariables: declaredVariables,
                into: &diagnostics
            )
        }
        for key in query.whereFilters.keys.sorted() {
            if key.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(field: "where", message: "Filter key must not be empty.")
                )
            }
            if let value = query.whereFilters[key] {
                appendUndeclaredVariableDiagnostics(
                    in: value,
                    field: "where.\(key)",
                    declaredVariables: declaredVariables,
                    into: &diagnostics
                )
            }
        }
    }

    private static func checkFiniteThreshold(
        _ value: Double?,
        field: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let value, !value.isFinite {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: field, message: "Threshold must be a finite number.")
            )
        }
    }
}
