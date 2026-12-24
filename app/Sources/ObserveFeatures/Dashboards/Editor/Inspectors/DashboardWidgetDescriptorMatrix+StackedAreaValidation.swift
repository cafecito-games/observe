// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func validateStackedAreaAggregations(
        _ widget: DashboardWidgetDraft,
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
                        message: "Stacked area only allows additive aggregations (sum, count, or rate)."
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
                        message: "Stacked area requires an additive aggregation (sum, count, or rate)."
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

    internal static func validateStackMode(
        _ widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if descriptor.widgetType != .stackedArea {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "stack_mode",
                    message: "Stack mode is only supported on stacked area widgets."
                )
            )
            return
        }
        guard widget.stackMode == .percent, let threshold = widget.threshold, threshold.value.isFinite else {
            return
        }
        if threshold.value < 0 || threshold.value > 100 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "threshold.value",
                    message: "Threshold value must be between 0 and 100 when stack mode is percent."
                )
            )
        }
    }
}
