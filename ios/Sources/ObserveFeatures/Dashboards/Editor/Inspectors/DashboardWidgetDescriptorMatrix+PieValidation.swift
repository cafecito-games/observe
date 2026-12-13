// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func validateAdditiveAggregations(
        _ widget: DashboardWidgetDraft,
        widgetLabel: String,
        draft: DashboardDocumentDraft,
        referenceIndex: DashboardInspectorReferenceIndex,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        let additive = Set(DashboardInspectorValidation.additiveAggregations)
        let referencedQuery = widget.query.flatMap { name in draft.queries.first { $0.name == name } }
        let effectiveAgg = widget.aggregation ?? referencedQuery?.aggregation
        let hasFormula = !(widget.formula?.isEmpty ?? true)

        if let effectiveAgg {
            if !additive.contains(effectiveAgg) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "agg",
                        message: "\(widgetLabel) only allows additive aggregations (sum, count, or rate)."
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
                        message: "\(widgetLabel) requires an additive aggregation (sum, count, or rate)."
                    )
                )
            }
        }

        if hasFormula, let formulaText = widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: referenceIndex.formulaSymbols
            )
            for leafName in analysis.resolvedLeafQueries {
                let leafQuery = draft.queries.first { $0.name == leafName }
                if let leafAgg = leafQuery?.aggregation, !additive.contains(leafAgg) {
                    let message =
                        "Formula references query '\(leafName)' with non-additive aggregation "
                        + "'\(leafAgg.rawValue)'."
                    diagnostics.append(DashboardInspectorDiagnostic(field: "formula", message: message))
                }
            }
        }
    }

    internal static func validatePieReferencedQueryTop(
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
                    "Pie widget references query '\(queryName)' which sets top; "
                    + "omit top on the query and set top on the pie widget instead so shares use the complete total."
            )
        )
    }

    internal static func validatePieOptionConstraints(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if widget.pieStyle != nil && descriptor.widgetType != .pie {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "pie_style",
                    message: "Pie style is only supported on pie widgets."
                )
            )
        }
        if widget.showTotal {
            if descriptor.widgetType != .pie {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "show_total",
                        message: "Show center total is only supported on pie widgets."
                    )
                )
            } else if widget.effectivePieStyle != .donut {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "show_total",
                        message: "Show center total requires pie_style: donut."
                    )
                )
            }
        }
        if widget.pieLabels != nil && descriptor.widgetType != .pie {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "pie_labels",
                    message: "Slice labels are only supported on pie widgets."
                )
            )
        }
    }
}
