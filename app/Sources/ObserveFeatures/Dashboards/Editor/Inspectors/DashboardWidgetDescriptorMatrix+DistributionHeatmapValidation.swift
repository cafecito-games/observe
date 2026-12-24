// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func formulaUnsupportedLabel(
        for widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor
    ) -> String {
        (descriptor.widgetType == .heatmap && widget.effectiveHeatmapMode == .distribution)
            ? "Distribution heatmap"
            : descriptor.displayName
    }

    internal static func validateHeatmapModeRules(
        _ widget: DashboardWidgetDraft,
        widgetType: DashboardWidgetType,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.heatmapMode != nil && widgetType != .heatmap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "heatmap_mode",
                    message: "Heatmap mode only applies to heatmap widgets."
                )
            )
            return
        }
        guard widgetType == .heatmap && widget.effectiveHeatmapMode == .distribution else {
            return
        }

        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        validateDistributionHeatmapStep(widget, referencedQuery: referencedQuery, into: &diagnostics)
        if referencedQuery?.aggregation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "Distribution heatmap cannot use a named query with agg."
                )
            )
        }
        validateDistributionHeatmapDisallowedFields(widget, into: &diagnostics)
    }

    private static func validateDistributionHeatmapStep(
        _ widget: DashboardWidgetDraft,
        referencedQuery: DashboardNamedQueryDraft?,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let widgetStep = widget.step?.trimmingCharacters(in: .whitespacesAndNewlines)
        let queryStep = referencedQuery?.step?.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasWidgetStep = widgetStep?.isEmpty == false
        let hasQueryStep = queryStep?.isEmpty == false

        if !hasWidgetStep && !hasQueryStep {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "step",
                    message: "Distribution heatmap requires a step on the widget or named query."
                )
            )
            return
        }

        let effectiveStep = hasWidgetStep ? (widgetStep ?? "") : (queryStep ?? "")
        let isPositive = DashboardDurationParser.parsePositiveDurationNanoseconds(effectiveStep) != nil
        if isPositive && !DashboardDurationParser.isDivisibleByTenSeconds(effectiveStep) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "step",
                    message: "Distribution heatmap step must be divisible by 10s."
                )
            )
        }
    }

    private static func validateDistributionHeatmapDisallowedFields(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let disallowed: [(String, Bool)] = [
            ("agg", widget.aggregation != nil),
            ("compare", widget.compare != nil),
            ("sparkline", widget.sparkline),
            ("colour_by", widget.colourBy != nil),
            ("threshold", widget.threshold != nil),
            ("of", widget.of != nil),
            ("ruleset", !(widget.ruleset?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("states", !widget.states.isEmpty),
            ("levels", !widget.levels.isEmpty),
            ("q", !(widget.search?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("status", widget.status != nil),
            ("level", widget.level != nil),
            ("order_by", widget.orderBy != nil),
            ("service", !(widget.service?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("op", !(widget.operation?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("name", !(widget.name?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("min_ms", widget.minimumDurationMilliseconds != nil),
            ("release", !(widget.release?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("env", !(widget.environment?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)),
            ("limit", (widget.limit ?? 0) != 0),
            ("markdown", !(widget.markdown?.isEmpty ?? true)),
        ]
        for (field, isSet) in disallowed where isSet {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "Distribution heatmap does not support \(field)."
                )
            )
        }
    }
}
