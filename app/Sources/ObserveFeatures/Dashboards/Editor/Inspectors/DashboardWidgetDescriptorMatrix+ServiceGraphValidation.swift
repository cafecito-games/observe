// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    private struct ServiceGraphFieldCheck {
        let widgetField: DashboardWidgetField
        let wireField: String
        let isPopulated: Bool
    }

    internal static func validateServiceGraphWidget(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasWidgetProject = !(widget.project?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasBoardProject = !(draft.project?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        if !hasWidgetProject && !hasBoardProject {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "project",
                    message: "Service graph requires a widget or dashboard project."
                )
            )
        }

        if let limit = widget.limit, limit > ServiceGraphQuery.maxLimit {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "limit",
                    message: "Service graph returns at most \(ServiceGraphQuery.maxLimit) edges."
                )
            )
        }

        validateServiceGraphUnsupportedFields(
            widget,
            supportedFields: descriptor.allSupportedFields,
            into: &diagnostics
        )
    }

    private static func validateServiceGraphUnsupportedFields(
        _ widget: DashboardWidgetDraft,
        supportedFields: Set<DashboardWidgetField>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let checks = serviceGraphFieldChecks(for: widget)
        for check in checks where check.isPopulated && !supportedFields.contains(check.widgetField) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: check.wireField,
                    message: "Service graph does not accept \(check.wireField)."
                )
            )
        }
    }

    private static func serviceGraphFieldChecks(for widget: DashboardWidgetDraft) -> [ServiceGraphFieldCheck] {
        metricAndQueryFieldChecks(for: widget) + operationalFieldChecks(for: widget)
    }

    private static func metricAndQueryFieldChecks(for widget: DashboardWidgetDraft) -> [ServiceGraphFieldCheck] {
        let hasQuery = !(widget.query?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        return [
            ServiceGraphFieldCheck(widgetField: .query, wireField: "query", isPopulated: hasQuery),
            ServiceGraphFieldCheck(widgetField: .formula, wireField: "formula", isPopulated: hasFormula),
            ServiceGraphFieldCheck(widgetField: .metric, wireField: "metric", isPopulated: hasMetric),
            ServiceGraphFieldCheck(widgetField: .source, wireField: "source", isPopulated: widget.source != nil),
            ServiceGraphFieldCheck(
                widgetField: .whereFilters,
                wireField: "where",
                isPopulated: !widget.whereFilters.isEmpty
            ),
            ServiceGraphFieldCheck(widgetField: .groupBy, wireField: "group_by", isPopulated: !widget.groupBy.isEmpty),
            ServiceGraphFieldCheck(widgetField: .top, wireField: "top", isPopulated: (widget.top ?? 0) != 0),
            ServiceGraphFieldCheck(widgetField: .aggregation, wireField: "agg", isPopulated: widget.aggregation != nil),
            ServiceGraphFieldCheck(
                widgetField: .aggregationOrder,
                wireField: "agg_order",
                isPopulated: widget.aggregationOrder != nil
            ),
            ServiceGraphFieldCheck(
                widgetField: .aggregations,
                wireField: "aggs",
                isPopulated: !widget.aggregations.isEmpty
            ),
            ServiceGraphFieldCheck(widgetField: .step, wireField: "step", isPopulated: !(widget.step?.isEmpty ?? true)),
            ServiceGraphFieldCheck(widgetField: .unit, wireField: "unit", isPopulated: !(widget.unit?.isEmpty ?? true)),
            ServiceGraphFieldCheck(widgetField: .compare, wireField: "compare", isPopulated: widget.compare != nil),
            ServiceGraphFieldCheck(widgetField: .sparkline, wireField: "sparkline", isPopulated: widget.sparkline),
            ServiceGraphFieldCheck(widgetField: .colourBy, wireField: "colour_by", isPopulated: widget.colourBy != nil),
            ServiceGraphFieldCheck(
                widgetField: .threshold,
                wireField: "threshold",
                isPopulated: widget.threshold != nil
            ),
            ServiceGraphFieldCheck(widgetField: .of, wireField: "of", isPopulated: widget.of != nil),
        ]
    }

    private static func operationalFieldChecks(for widget: DashboardWidgetDraft) -> [ServiceGraphFieldCheck] {
        [
            ServiceGraphFieldCheck(
                widgetField: .ruleset,
                wireField: "ruleset",
                isPopulated: !(widget.ruleset?.isEmpty ?? true)
            ),
            ServiceGraphFieldCheck(widgetField: .states, wireField: "states", isPopulated: !widget.states.isEmpty),
            ServiceGraphFieldCheck(widgetField: .levels, wireField: "levels", isPopulated: !widget.levels.isEmpty),
            ServiceGraphFieldCheck(
                widgetField: .search,
                wireField: "q",
                isPopulated: !(widget.search?.isEmpty ?? true)
            ),
            ServiceGraphFieldCheck(widgetField: .status, wireField: "status", isPopulated: widget.status != nil),
            ServiceGraphFieldCheck(widgetField: .level, wireField: "level", isPopulated: widget.level != nil),
            ServiceGraphFieldCheck(widgetField: .orderBy, wireField: "order_by", isPopulated: widget.orderBy != nil),
            ServiceGraphFieldCheck(
                widgetField: .service,
                wireField: "service",
                isPopulated: !(widget.service?.isEmpty ?? true)
            ),
            ServiceGraphFieldCheck(
                widgetField: .operation,
                wireField: "op",
                isPopulated: !(widget.operation?.isEmpty ?? true)
            ),
            ServiceGraphFieldCheck(widgetField: .name, wireField: "name", isPopulated: !(widget.name?.isEmpty ?? true)),
            ServiceGraphFieldCheck(
                widgetField: .minimumDurationMilliseconds,
                wireField: "min_ms",
                isPopulated: widget.minimumDurationMilliseconds != nil
            ),
            ServiceGraphFieldCheck(
                widgetField: .release,
                wireField: "release",
                isPopulated: !(widget.release?.isEmpty ?? true)
            ),
            ServiceGraphFieldCheck(
                widgetField: .environment,
                wireField: "env",
                isPopulated: !(widget.environment?.isEmpty ?? true)
            ),
            ServiceGraphFieldCheck(
                widgetField: .markdown,
                wireField: "markdown",
                isPopulated: !(widget.markdown?.isEmpty ?? true)
            ),
        ]
    }
}
