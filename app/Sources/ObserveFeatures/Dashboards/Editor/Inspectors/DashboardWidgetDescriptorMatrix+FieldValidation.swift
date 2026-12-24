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

    /// Reports whether `widget` is awaiting a query, formula, or inline source before preview.
    internal static func needsDataSource(_ widget: DashboardWidgetDraft) -> Bool {
        guard let widgetType = widget.kind.knownType else { return false }
        if widgetType == .table {
            return widget.columns.isEmpty
        }
        let descriptor = self.descriptor(for: widgetType)
        guard descriptor.requiresDataSource else { return false }
        if widgetType == .scatter {
            let hasXQuery = !(widget.xQuery?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            let hasYQuery = !(widget.yQuery?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            return !(hasXQuery && hasYQuery)
        }
        let modes = supportedInputModes(for: widget)
        let hasQuery = !(widget.query?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasInlineLogs = widget.source == .logs && modes.contains(.inlineLogs)
        return !(hasQuery || hasFormula || hasMetric || hasInlineLogs)
    }

    internal static func validateMeterDenominator(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let denominator = widget.of {
            if !denominator.isFinite || denominator <= 0 {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "of",
                        message: "Budget / target (of) must be a finite positive number."
                    )
                )
            }
        } else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "of",
                    message: "Meter widget requires a positive denominator in of."
                )
            )
        }
    }

    internal static func validateQuantileBandAggs(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.aggregation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg",
                    message: "Quantile band uses aggs (multiple percentiles) rather than a single agg."
                )
            )
        }
        guard !widget.aggregations.isEmpty else { return }
        let percentiles = Set(DashboardInspectorValidation.percentileAggregations)
        var seen: Set<MetricAggregation> = []
        for agg in widget.aggregations {
            if !percentiles.contains(agg) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "aggs",
                        message: "Quantile band aggregation '\(agg.rawValue)' must be p50, p90, p95, or p99."
                    )
                )
            } else if !seen.insert(agg).inserted {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "aggs",
                        message: "Duplicate quantile aggregation '\(agg.rawValue)'."
                    )
                )
            }
        }
        if seen.count < 2 {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "aggs", message: "Select at least two distinct percentiles.")
            )
        }
    }

    internal static func validateAggregationOrder(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if !descriptor.supportsAggregationOrder {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg_order", message: "Aggregation order only applies to stat and meter widgets."
                )
            )
        } else if widget.formula?.isEmpty ?? true {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg_order", message: "Aggregation order only applies when a formula is set."
                )
            )
        }
    }
}
