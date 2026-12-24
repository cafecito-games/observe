// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func makeTreemapDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .treemap,
            displayName: "Treemap",
            systemImage: "square.grid.2x2",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .additiveOnly,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit, .treemapLabels, .treemapColour],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    internal static func validateTreemapWidgetRules(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        validateAdditiveAggregations(
            widget,
            widgetLabel: "Treemap",
            draft: draft,
            referenceIndex: referenceIndex,
            into: &diagnostics
        )
        validateTreemapGroupBy(
            widget,
            draft: draft,
            referenceIndex: referenceIndex,
            into: &diagnostics
        )
        validateTreemapReferencedQueryTop(widget, draft: draft, into: &diagnostics)
    }

    internal static func validateTreemapGroupBy(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        if hasFormula, let formulaText = widget.formula {
            validateTreemapFormulaGroupBy(
                formulaText,
                draft: draft,
                referenceIndex: referenceIndex,
                into: &diagnostics
            )
            return
        }

        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        let hasQuery = !(widget.query?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        if hasQuery && referencedQuery == nil {
            return
        }
        let effectiveGroupBy = widget.groupBy.isEmpty ? (referencedQuery?.groupBy ?? []) : widget.groupBy
        if effectiveGroupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "group_by",
                    message: "Treemap widget requires at least one group_by dimension to define hierarchy levels."
                )
            )
        }
    }

    private static func validateTreemapFormulaGroupBy(
        _ formulaText: String,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let analysis = DashboardFormulaLinter.analyze(
            formulaText,
            symbols: referenceIndex.formulaSymbols
        )
        guard !analysis.resolvedLeafQueries.isEmpty else {
            return
        }

        var firstGroupBy: [String]?
        var firstSet: Set<String>?
        var setMismatch = false
        var orderMismatch = false

        for leafName in analysis.resolvedLeafQueries {
            guard let leafQuery = draft.queries.first(where: { $0.name == leafName }),
                !leafQuery.groupBy.isEmpty
            else {
                continue
            }
            let currentSet = Set(leafQuery.groupBy)
            if let existingGroupBy = firstGroupBy, let existingSet = firstSet {
                if currentSet != existingSet {
                    setMismatch = true
                } else if leafQuery.groupBy != existingGroupBy {
                    orderMismatch = true
                }
            } else {
                firstGroupBy = leafQuery.groupBy
                firstSet = currentSet
            }
        }

        if firstGroupBy == nil {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "formula",
                    message:
                        "Treemap formula requires at least one grouped query with group_by dimensions "
                        + "to define hierarchy levels."
                )
            )
        } else if !setMismatch && orderMismatch {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "formula",
                    message: "Treemap formula queries must declare group_by dimensions in the same hierarchy order."
                )
            )
        }
    }

    internal static func validateTreemapReferencedQueryTop(
        _ widget: DashboardWidgetDraft,
        draft: DashboardDocumentDraft,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        guard let queryName = widget.query, !queryName.isEmpty,
            let namedQuery = draft.queries.first(where: { $0.name == queryName }),
            let queryTop = namedQuery.top,
            queryTop > 0
        else {
            return
        }
        diagnostics.append(
            DashboardInspectorDiagnostic(
                field: "query",
                message:
                    "Treemap widget references query '\(queryName)' which sets top; "
                    + "omit top on the query and set top on the treemap widget instead "
                    + "so parent totals and per-parent Other use the complete hierarchy."
            )
        )
    }

    internal static func validateTreemapOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.treemapLabels != nil && descriptor.widgetType != .treemap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "treemap_labels",
                    message: "Treemap labels are only supported on treemap widgets."
                )
            )
        }
        if widget.treemapColour != nil && descriptor.widgetType != .treemap {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "treemap_colour",
                    message: "Treemap colour mode is only supported on treemap widgets."
                )
            )
        }
    }
}
