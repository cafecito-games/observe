// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    private struct BarValidationContext {
        let widget: DashboardWidgetDraft
        let mode: DashboardBarMode
        let categoryKey: String?
        let seriesKey: String?
        let draft: DashboardDocumentDraft
        let referenceIndex: DashboardInspectorReferenceIndex
    }

    internal static func validateBarFieldsDisallowed(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.orientation != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "orientation", message: "Orientation is only supported on bar widgets.")
            )
        }
        if widget.barMode != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "bar_mode", message: "Bar mode is only supported on bar widgets.")
            )
        }
        if widget.categoryBy != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "category_by", message: "Category key is only supported on bar widgets.")
            )
        }
        if widget.seriesBy != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "series_by", message: "Series key is only supported on bar widgets.")
            )
        }
    }

    internal static func validateBarWidgetRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let mode = widget.effectiveBarMode
        validateBarKeyNonBlank(widget, into: &diagnostics)
        guard mode.isMultiSeries else {
            validateRankedBarDisallowedKeys(widget, into: &diagnostics)
            return
        }
        if widget.colourBy != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "colour_by",
                    message: "Colour thresholds are only supported for ranked bar widgets; "
                        + "grouped and stacked bars colour by series."
                )
            )
        }
        let context = BarValidationContext(
            widget: widget,
            mode: mode,
            categoryKey: nonBlankString(widget.categoryBy),
            seriesKey: nonBlankString(widget.seriesBy),
            draft: draft,
            referenceIndex: referenceIndex
        )
        validateBarKeyPairingAndDimensions(context, into: &diagnostics)
        if mode.isStacked {
            validateStackedBarAggregations(context, into: &diagnostics)
        }
    }

    private static func validateBarKeyNonBlank(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if let categoryBy = widget.categoryBy, isBlankString(categoryBy) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "category_by", message: "Category key must not be empty.")
            )
        }
        if let seriesBy = widget.seriesBy, isBlankString(seriesBy) {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "series_by", message: "Series key must not be empty.")
            )
        }
    }

    private static func validateRankedBarDisallowedKeys(
        _ widget: DashboardWidgetDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.categoryBy != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "category_by",
                    message: "Category key is only supported when bar mode is grouped, stacked, or stacked_percent."
                )
            )
        }
        if widget.seriesBy != nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "series_by",
                    message: "Series key is only supported when bar mode is grouped, stacked, or stacked_percent."
                )
            )
        }
    }

    private static func validateBarKeyPairingAndDimensions(
        _ context: BarValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let widget = context.widget
        let hasFormula = !(widget.formula?.isEmpty ?? true)
        if !hasFormula {
            if context.categoryKey != nil && context.seriesKey == nil && widget.seriesBy == nil {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "series_by",
                        message: "Series key is required when category key is set."
                    )
                )
            }
            if context.categoryKey == nil && widget.categoryBy == nil && context.seriesKey != nil {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "category_by",
                        message: "Category key is required when series key is set."
                    )
                )
            }
        }
        if let categoryKey = context.categoryKey, let seriesKey = context.seriesKey, categoryKey == seriesKey {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "series_by", message: "Series key must differ from category key.")
            )
        }
        if hasFormula {
            validateFormulaBarDimensions(context, into: &diagnostics)
        } else {
            validateNonFormulaBarDimensions(context, into: &diagnostics)
        }
    }

    private static func validateFormulaBarDimensions(
        _ context: BarValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if context.categoryKey == nil && context.widget.categoryBy == nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "category_by",
                    message: "Formula-backed \(context.mode.rawValue) bar requires explicit category_by and series_by."
                )
            )
        }
        if context.seriesKey == nil && context.widget.seriesBy == nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "series_by",
                    message: "Formula-backed \(context.mode.rawValue) bar requires explicit category_by and series_by."
                )
            )
        }
        guard let formulaGroupBy = resolvedFormulaGroupBy(context) else {
            return
        }
        guard formulaGroupBy.count == 2 else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "formula",
                    message: "\(context.mode.rawValue) bar requires exactly two group_by dimensions on "
                        + "referenced queries; got \(formulaGroupBy.count)."
                )
            )
            return
        }
        validateBarKeyMembership(
            categoryKey: context.categoryKey,
            seriesKey: context.seriesKey,
            dimensions: formulaGroupBy,
            into: &diagnostics
        )
    }

    private static func resolvedFormulaGroupBy(_ context: BarValidationContext) -> [String]? {
        guard let formulaText = context.widget.formula, !formulaText.isEmpty else {
            return nil
        }
        let analysis = DashboardFormulaLinter.analyze(
            formulaText,
            symbols: context.referenceIndex.formulaSymbols
        )
        guard !analysis.resolvedLeafQueries.isEmpty else {
            return nil
        }
        var firstGroupBy: [String] = []
        var firstKey: String?
        for leafName in analysis.resolvedLeafQueries {
            let leafQuery = context.draft.queries.first { $0.name == leafName }
            guard let groupBy = leafQuery?.groupBy, !groupBy.isEmpty else { continue }
            let key = Array(Set(groupBy)).sorted().joined(separator: "\u{0}")
            if firstKey == nil {
                firstKey = key
                firstGroupBy = groupBy
            } else if key != firstKey {
                return nil
            }
        }
        return firstGroupBy
    }

    private static func validateNonFormulaBarDimensions(
        _ context: BarValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let widget = context.widget
        let referencedQuery = widget.query.flatMap { name in context.draft.queries.first { $0.name == name } }
        let hasQuery = !(widget.query?.isEmpty ?? true)
        if hasQuery && referencedQuery == nil { return }
        let hasInlineMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        guard hasQuery || hasInlineMetric || widget.source != nil else { return }

        let effectiveGroupBy = widget.groupBy.isEmpty ? (referencedQuery?.groupBy ?? []) : widget.groupBy
        guard effectiveGroupBy.count == 2 else {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "group_by",
                    message: "\(context.mode.rawValue) bar requires exactly two group_by dimensions "
                        + "(category and series); got \(effectiveGroupBy.count)."
                )
            )
            return
        }
        validateBarKeyMembership(
            categoryKey: context.categoryKey,
            seriesKey: context.seriesKey,
            dimensions: effectiveGroupBy,
            into: &diagnostics
        )
    }

    private static func validateBarKeyMembership(
        categoryKey: String?,
        seriesKey: String?,
        dimensions: [String],
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let joined = dimensions.joined(separator: ", ")
        if let categoryKey, !dimensions.contains(categoryKey) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "category_by",
                    message: "Category key '\(categoryKey)' must be one of group_by (\(joined))."
                )
            )
        }
        if let seriesKey, !dimensions.contains(seriesKey) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "series_by",
                    message: "Series key '\(seriesKey)' must be one of group_by (\(joined))."
                )
            )
        }
    }

    private static func validateStackedBarAggregations(
        _ context: BarValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let widget = context.widget
        let additive = Set(DashboardInspectorValidation.additiveAggregations)
        let referencedQuery = widget.query.flatMap { name in context.draft.queries.first { $0.name == name } }
        let effectiveAgg = widget.aggregation ?? referencedQuery?.aggregation
        let hasFormula = !(widget.formula?.isEmpty ?? true)

        if let effectiveAgg {
            if !additive.contains(effectiveAgg) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "agg",
                        message: "\(context.mode.rawValue) bar only allows additive aggregations (sum, count, or rate)."
                    )
                )
            }
        } else {
            let isMetricBacked =
                !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
                || (referencedQuery != nil && (referencedQuery?.source ?? .metrics) == .metrics)
            if isMetricBacked && !hasFormula {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "agg",
                        message: "\(context.mode.rawValue) bar requires an additive aggregation (sum, count, or rate)."
                    )
                )
            }
        }

        if hasFormula, let formulaText = widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: context.referenceIndex.formulaSymbols
            )
            for leafName in analysis.resolvedLeafQueries {
                let leafQuery = context.draft.queries.first { $0.name == leafName }
                if let leafAgg = leafQuery?.aggregation, !additive.contains(leafAgg) {
                    let message =
                        "Formula references query '\(leafName)' with non-additive aggregation '\(leafAgg.rawValue)'."
                    diagnostics.append(DashboardInspectorDiagnostic(field: "formula", message: message))
                }
            }
        }
    }

    private static func isBlankString(_ value: String) -> Bool {
        value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private static func nonBlankString(_ value: String?) -> String? {
        guard let value, !isBlankString(value) else { return nil }
        return value
    }
}
