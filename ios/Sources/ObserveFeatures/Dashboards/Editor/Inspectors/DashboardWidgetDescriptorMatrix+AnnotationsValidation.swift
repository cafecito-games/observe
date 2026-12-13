// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    /// Mirrors `sdk/go/dashboard/validate_widget.go`'s `validateWidgetAnnotations` locally in the
    /// iPad inspector and global local validator.
    internal static func validateWidgetAnnotations(
        _ widget: DashboardWidgetDraft,
        in draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard !widget.annotations.isEmpty else {
            return
        }
        guard widget.kind.knownType == .timeseries else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "annotations",
                    message: "Annotations is only supported on timeseries widgets."
                )
            )
            return
        }
        if widget.annotations.count > DashboardWidgetAnnotation.maxPerWidget {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "annotations",
                    message:
                        "Annotations cannot exceed \(DashboardWidgetAnnotation.maxPerWidget) sources per widget."
                )
            )
        }

        let lookup = AnnotationLookupContext(
            queriesByName: Dictionary(uniqueKeysWithValues: draft.queries.map { ($0.name, $0) }),
            formulaNames: Set(draft.formulas.map(\.name))
        )
        var seenQueries: Set<String> = []

        for (index, annotation) in widget.annotations.enumerated() {
            let prefix = "annotations[\(index)]"
            validateAnnotationQuery(
                annotation.query,
                prefix: prefix,
                lookup: lookup,
                seenQueries: &seenQueries,
                into: &diagnostics
            )
            validateAnnotationOptionalFields(annotation, prefix: prefix, into: &diagnostics)
        }
    }

    private struct AnnotationLookupContext {
        let queriesByName: [String: DashboardNamedQueryDraft]
        let formulaNames: Set<String>
    }

    private static func validateAnnotationQuery(
        _ query: String,
        prefix: String,
        lookup: AnnotationLookupContext,
        seenQueries: inout Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let trimmedQuery = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedQuery.isEmpty else {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "\(prefix).query", message: "Annotation query is required.")
            )
            return
        }
        if let namedQuery = lookup.queriesByName[query] {
            if namedQuery.source != .logs {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).query",
                        message: "Annotation query '\(query)' must have source logs."
                    )
                )
            } else if !seenQueries.insert(query).inserted {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).query",
                        message: "Duplicate annotation query '\(query)'."
                    )
                )
            }
        } else if lookup.formulaNames.contains(query) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "'\(query)' is a formula, not a log query."
                )
            )
        } else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "References undeclared query '\(query)'."
                )
            )
        }
    }

    private static func validateAnnotationOptionalFields(
        _ annotation: DashboardWidgetAnnotationDraft,
        prefix: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let label = annotation.label, !DashboardAnnotationValidation.isValidLabel(label) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).label",
                    message: "Annotation label must not be blank or contain control characters."
                )
            )
        }
        if let labelField = annotation.labelField, !DashboardAnnotationValidation.isValidLabelField(labelField) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).label_field",
                    message:
                        "Invalid label_field '\(labelField)' "
                        + "(must be body, release, service, environment, server_id, or attr.<key>)."
                )
            )
        }
        if let limit = annotation.limit {
            if limit < 0 {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).limit",
                        message: "Limit must be non-negative."
                    )
                )
            } else if limit > DashboardWidgetAnnotation.maxLimit {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).limit",
                        message: "Limit \(limit) exceeds maximum of \(DashboardWidgetAnnotation.maxLimit)."
                    )
                )
            }
        }
    }
}
