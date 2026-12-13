// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func validateBoxPlotRules(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.source == .logs {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "source",
                    message: "Box plot requires a metric source, not logs."
                )
            )
        }
        if widget.aggregation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg",
                    message: "Box plot uses the full distribution and does not accept agg."
                )
            )
        }
        if !(widget.step?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "step",
                    message: "Box plot uses the whole window and does not accept step."
                )
            )
        }
        if !widget.aggregations.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "aggs",
                    message: "Box plot does not accept aggs."
                )
            )
        }
        if !(widget.search?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "q",
                    message: "Box plot does not support log search."
                )
            )
        }
        if !widget.levels.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "levels",
                    message: "Box plot does not support log levels."
                )
            )
        }
    }

    internal static func validateWidgetNumericAndDurationFields(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let range = widget.range, !DashboardInspectorValidation.isValidPositiveDuration(range) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "range", message: "Range '\(range)' must be a positive duration.")
            )
        }
        if let step = widget.step, !DashboardInspectorValidation.isValidPositiveDuration(step) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "step", message: "Step '\(step)' must be a positive duration.")
            )
        }
        if let top = widget.top, top < 0 {
            diagnostics.append(DashboardInspectorDiagnostic(field: "top", message: "Top must be non-negative."))
        }
        if let limit = widget.limit, limit < 0 {
            diagnostics.append(DashboardInspectorDiagnostic(field: "limit", message: "Limit must be non-negative."))
        }
        if let minMs = widget.minimumDurationMilliseconds, !minMs.isFinite || minMs < 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "min_ms",
                    message: "Minimum duration must be a finite non-negative number."
                )
            )
        }
        if let colourBy = widget.colourBy {
            diagnostics.append(contentsOf: DashboardInspectorValidation.validateColourThresholds(colourBy))
        }
        if let threshold = widget.threshold, !threshold.value.isFinite {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "threshold.value", message: "Threshold value must be finite.")
            )
        }
    }

    internal static func validateWidgetVariableRefs(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let declaredVariables = Set(draft.variables.map(\.name))
        let varFields: [(String, String?)] = [
            ("project", widget.project), ("service", widget.service),
            ("release", widget.release), ("env", widget.environment),
            ("op", widget.operation), ("name", widget.name),
            ("q", widget.search), ("ruleset", widget.ruleset),
        ]
        for (field, value) in varFields {
            if let value {
                DashboardInspectorValidation.appendUndeclaredVariableDiagnostics(
                    in: value,
                    field: field,
                    declaredVariables: declaredVariables,
                    into: &diagnostics
                )
            }
        }
        for key in widget.whereFilters.keys.sorted() {
            if let value = widget.whereFilters[key] {
                DashboardInspectorValidation.appendUndeclaredVariableDiagnostics(
                    in: value,
                    field: "where.\(key)",
                    declaredVariables: declaredVariables,
                    into: &diagnostics
                )
            }
        }
    }
}
