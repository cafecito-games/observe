// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func makeCalendarHeatmapDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .calendarHeatmap,
            displayName: "Calendar Heatmap",
            systemImage: "calendar",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .inlineMetrics, .inlineLogs],
            namedQueryFilter: .any,
            aggregationPolicy: .additiveOnly,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [],
            visualizationFields: [.timeZone, .weekStart, .colourScale, .unit],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    internal static func validateCalendarHeatmapWidgetRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        validateCalendarHeatmapDisallowedFields(widget, into: &diagnostics)
        validateCalendarHeatmapReferencedQuery(widget, referencedQuery: referencedQuery, into: &diagnostics)
        validateCalendarHeatmapSourceRules(widget, referencedQuery: referencedQuery, into: &diagnostics)

        if let timeZone = widget.timeZone, !timeZone.isEmpty, !DashboardTimeZoneResolver.isValid(timeZone) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "time_zone",
                    message: "Invalid time_zone '\(timeZone)' (must be \"UTC\" or a valid IANA Area/Location)."
                )
            )
        }
    }

    private static func validateCalendarHeatmapDisallowedFields(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        if hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "formula", message: "Calendar heatmap does not support formulas.")
            )
        }
        if !widget.groupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "group_by",
                    message: "Calendar heatmap buckets a single series and does not accept group_by."
                )
            )
        }
        if (widget.top ?? 0) != 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "top",
                    message: "Calendar heatmap buckets a single series and does not accept top."
                )
            )
        }
        if !(widget.step?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "step",
                    message: "Calendar heatmap derives bucket step from time_zone and does not accept step."
                )
            )
        }
        if (widget.limit ?? 0) != 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "limit",
                    message: "Calendar heatmap counts all matching telemetry in the window and does not accept limit."
                )
            )
        }
    }

    internal static func validateCalendarHeatmapOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let timeZone = widget.timeZone, !timeZone.isEmpty, descriptor.widgetType != .calendarHeatmap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "time_zone",
                    message: "Time zone is only supported on calendar_heatmap widgets."
                )
            )
        }
        if widget.weekStart != nil && descriptor.widgetType != .calendarHeatmap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "week_start",
                    message: "Week start is only supported on calendar_heatmap widgets."
                )
            )
        }
        if widget.colourScale != nil && descriptor.widgetType != .calendarHeatmap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "colour_scale",
                    message: "Colour scale is only supported on calendar_heatmap widgets."
                )
            )
        }
    }

    private static func validateCalendarHeatmapReferencedQuery(
        _ widget: DashboardWidgetDraft,
        referencedQuery: DashboardNamedQueryDraft?,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let referencedQuery, let queryName = widget.query else {
            return
        }
        if !referencedQuery.groupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "Calendar heatmap requires an ungrouped query, but '\(queryName)' sets group_by."
                )
            )
        }
        if (referencedQuery.top ?? 0) != 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "Calendar heatmap requires a single series, but '\(queryName)' sets top."
                )
            )
        }
        if !(referencedQuery.step?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "query",
                    message: "Calendar heatmap derives bucket step from time_zone; omit step on query '\(queryName)'."
                )
            )
        }
    }

    private static func validateCalendarHeatmapSourceRules(
        _ widget: DashboardWidgetDraft,
        referencedQuery: DashboardNamedQueryDraft?,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let isLogBacked = widget.source == .logs || referencedQuery?.source == .logs
        let hasInlineMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let isMetricBacked =
            hasInlineMetric || widget.source == .metrics
            || (referencedQuery != nil && (referencedQuery?.source ?? .metrics) == .metrics)

        if isMetricBacked {
            let effectiveAgg = widget.aggregation ?? referencedQuery?.aggregation
            let additive = Set(DashboardInspectorValidation.additiveAggregations)
            if let effectiveAgg {
                if !additive.contains(effectiveAgg) {
                    diagnostics.append(
                        DashboardInspectorDiagnostic(
                            field: "agg",
                            message: "Calendar heatmap requires an additive aggregation (sum, count, or rate)."
                        )
                    )
                }
            } else {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "agg",
                        message: "Calendar heatmap requires an additive aggregation (sum, count, or rate)."
                    )
                )
            }
            if !(widget.search?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "q",
                        message: "Calendar heatmap with a metric source does not support log search."
                    )
                )
            }
            if !widget.levels.isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "levels",
                        message: "Calendar heatmap with a metric source does not support log levels."
                    )
                )
            }
        }

        if isLogBacked && widget.aggregation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "agg",
                    message: "Calendar heatmap with source logs counts matching logs per day and does not accept agg."
                )
            )
        }
    }
}
