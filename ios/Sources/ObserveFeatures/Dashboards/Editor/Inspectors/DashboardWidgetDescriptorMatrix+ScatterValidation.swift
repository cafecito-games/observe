// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func makeScatterDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .scatter,
            displayName: "Scatter Plot",
            systemImage: "chart.dots.scatter",
            requiresDataSource: true,
            supportedInputModes: [.pairedQueries],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [],
            visualizationFields: [.xLabel, .yLabel, .xUnit, .yUnit, .maxPoints],
            requiredFields: [.xQuery, .yQuery],
            supportsLogBucketStep: false
        )
    }

    internal static func validateScatterOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if descriptor.widgetType != .scatter {
            let disallowed: [(String, Bool)] = [
                ("x_query", !(widget.xQuery?.isEmpty ?? true)),
                ("y_query", !(widget.yQuery?.isEmpty ?? true)),
                ("x_label", !(widget.xLabel?.isEmpty ?? true)),
                ("y_label", !(widget.yLabel?.isEmpty ?? true)),
                ("x_unit", !(widget.xUnit?.isEmpty ?? true)),
                ("y_unit", !(widget.yUnit?.isEmpty ?? true)),
                ("max_points", widget.maxPoints != nil),
            ]
            for (field, isSet) in disallowed where isSet {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: field,
                        message: "\(field) is only supported on scatter widgets."
                    )
                )
            }
            return
        }

        if let maxPoints = widget.maxPoints, !(1...DashboardWidget.maxScatterPoints).contains(maxPoints) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "max_points",
                    message: "max_points must be between 1 and \(DashboardWidget.maxScatterPoints)."
                )
            )
        }
    }

    internal static func validateScatterWidgetRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        rejectScatterDisallowedFields(widget, into: &diagnostics)

        let xQuery = validateScatterAxisQuery(
            field: "x_query",
            rawName: widget.xQuery,
            draft: draft,
            into: &diagnostics
        )
        let yQuery = validateScatterAxisQuery(
            field: "y_query",
            rawName: widget.yQuery,
            draft: draft,
            into: &diagnostics
        )
        guard let xQuery, let yQuery else {
            return
        }

        validateScatterCrossQueryAgreement(
            widget: widget,
            xQuery: xQuery,
            yQuery: yQuery,
            draft: draft,
            into: &diagnostics
        )
    }

    private struct DisallowedFieldCheck {
        let field: String
        let isSet: Bool
        let message: String
    }

    private static func rejectScatterDisallowedFields(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let checks = scatterDisallowedSourceChecks(widget) + scatterDisallowedOptionChecks(widget)
        for check in checks where check.isSet {
            diagnostics.append(DashboardInspectorDiagnostic(field: check.field, message: check.message))
        }
    }

    private static func scatterDisallowedSourceChecks(
        _ widget: DashboardWidgetDraft
    ) -> [DisallowedFieldCheck] {
        [
            DisallowedFieldCheck(
                field: "query",
                isSet: !(widget.query?.isEmpty ?? true),
                message: "Scatter widget uses x_query and y_query rather than query."
            ),
            DisallowedFieldCheck(
                field: "formula",
                isSet: !(widget.formula?.isEmpty ?? true),
                message: "Scatter widget does not support formula; use x_query and y_query."
            ),
            DisallowedFieldCheck(
                field: "metric",
                isSet: !(widget.metric?.isEmpty ?? true),
                message: "Scatter widget uses x_query and y_query rather than inline metric."
            ),
            DisallowedFieldCheck(
                field: "source",
                isSet: widget.source != nil,
                message: "Scatter widget uses x_query and y_query rather than inline source."
            ),
            DisallowedFieldCheck(
                field: "agg",
                isSet: widget.aggregation != nil,
                message: "Scatter widget uses each named query's agg rather than a single widget agg."
            ),
            DisallowedFieldCheck(
                field: "group_by",
                isSet: !widget.groupBy.isEmpty,
                message: "group_by is not valid on a scatter widget; group x_query and y_query instead."
            ),
            DisallowedFieldCheck(
                field: "top",
                isSet: (widget.top ?? 0) != 0,
                message: "Scatter widget does not support top; use max_points to cap plotted points."
            ),
            DisallowedFieldCheck(
                field: "unit",
                isSet: !(widget.unit?.isEmpty ?? true),
                message: "Scatter widget uses x_unit and y_unit rather than a single unit."
            ),
        ]
    }

    private static func scatterDisallowedOptionChecks(
        _ widget: DashboardWidgetDraft
    ) -> [DisallowedFieldCheck] {
        [
            DisallowedFieldCheck(
                field: "compare",
                isSet: widget.compare != nil,
                message: "Scatter widget does not support compare."
            ),
            DisallowedFieldCheck(
                field: "sparkline",
                isSet: widget.sparkline,
                message: "Scatter widget does not support sparkline."
            ),
            DisallowedFieldCheck(
                field: "colour_by",
                isSet: widget.colourBy != nil,
                message: "Scatter widget does not support colour_by."
            ),
            DisallowedFieldCheck(
                field: "threshold",
                isSet: widget.threshold != nil,
                message: "Scatter widget does not support threshold."
            ),
            DisallowedFieldCheck(
                field: "of",
                isSet: widget.of != nil,
                message: "Scatter widget does not support of."
            ),
            DisallowedFieldCheck(
                field: "q",
                isSet: !(widget.search?.isEmpty ?? true),
                message: "Scatter widget does not support log search."
            ),
            DisallowedFieldCheck(
                field: "levels",
                isSet: !widget.levels.isEmpty,
                message: "Scatter widget does not support log levels."
            ),
            DisallowedFieldCheck(
                field: "limit",
                isSet: (widget.limit ?? 0) != 0,
                message: "Scatter widget does not support limit; use max_points."
            ),
        ]
    }

    private static func validateScatterAxisQuery(
        field: String,
        rawName: String?,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> DashboardNamedQueryDraft? {
        guard let trimmed = rawName?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: field, message: "Scatter widget requires \(field).")
            )
            return nil
        }
        if draft.formulas.contains(where: { $0.name == trimmed }) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "'\(trimmed)' is a formula, not a query; scatter widget requires named metric queries."
                )
            )
            return nil
        }
        guard let namedQuery = draft.queries.first(where: { $0.name == trimmed }) else {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: field, message: "References undeclared query '\(trimmed)'.")
            )
            return nil
        }
        if namedQuery.source == .logs {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message: "Scatter widget requires a metric query, but '\(trimmed)' has source logs."
                )
            )
            return nil
        }
        if let top = namedQuery.top, top != 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: field,
                    message:
                        "Query '\(trimmed)' sets top, which truncates series before pairing; "
                        + "remove top from the query and use max_points instead."
                )
            )
        }
        return namedQuery
    }

    private static func validateScatterCrossQueryAgreement(
        widget: DashboardWidgetDraft,
        xQuery: DashboardNamedQueryDraft,
        yQuery: DashboardNamedQueryDraft,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let xStepRaw = nonEmptyTrimmed(xQuery.step) ?? nonEmptyTrimmed(widget.step)
        let yStepRaw = nonEmptyTrimmed(yQuery.step) ?? nonEmptyTrimmed(widget.step)
        let xStepDur = xStepRaw.flatMap(DashboardDurationParser.parsePositiveDuration)
        let yStepDur = yStepRaw.flatMap(DashboardDurationParser.parsePositiveDuration)

        let stepsValid = (xStepRaw == nil || xStepDur != nil) && (yStepRaw == nil || yStepDur != nil)
        if stepsValid {
            let stepsDiffer: Bool
            switch (xStepDur, yStepDur) {
            case (nil, nil):
                stepsDiffer = false
            case (.some(let xDur), .some(let yDur)):
                stepsDiffer = abs(xDur - yDur) > 1e-6
            default:
                stepsDiffer = true
            }
            if stepsDiffer {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "y_query",
                        message: "x_query (\(xQuery.name)) and y_query (\(yQuery.name)) resolve to different steps."
                    )
                )
            }
        }

        let boardRangeRaw = nonEmptyTrimmed(draft.range) ?? DashboardDocument.defaultRange
        let widgetRangeRaw = nonEmptyTrimmed(widget.range) ?? boardRangeRaw
        let xRangeRaw = nonEmptyTrimmed(xQuery.range) ?? widgetRangeRaw
        let yRangeRaw = nonEmptyTrimmed(yQuery.range) ?? widgetRangeRaw
        let parsedXRange = DashboardDurationParser.parsePositiveDuration(xRangeRaw)
        let parsedYRange = DashboardDurationParser.parsePositiveDuration(yRangeRaw)
        if let xRange = parsedXRange, let yRange = parsedYRange, abs(xRange - yRange) > 1e-6 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "y_query",
                    message: "x_query (\(xQuery.name)) and y_query (\(yQuery.name)) resolve to different windows."
                )
            )
        }

        if Set(xQuery.groupBy) != Set(yQuery.groupBy) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "y_query",
                    message:
                        "x_query (\(xQuery.name)) and y_query (\(yQuery.name)) "
                        + "must group by the same dimensions."
                )
            )
        }
    }

    private static func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
