// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static func validateSingleFunnelStep(
        _ step: DashboardFunnelStepDraft,
        index: Int,
        context: FunnelValidationContext,
        seenStepIDs: inout Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String] {
        let prefix = "steps[\(index)]"
        if step.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "\(prefix).label", message: "Funnel step label is required.")
            )
        }

        let hasQuery = !(step.query?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasFormula = !(step.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        validateFunnelStepSourcePresence(hasQuery: hasQuery, hasFormula: hasFormula, prefix: prefix, into: &diagnostics)
        validateFunnelStepID(
            step: step,
            prefix: prefix,
            hasQuery: hasQuery,
            hasFormula: hasFormula,
            declaredFormulaNames: context.declaredFormulaNames,
            seenStepIDs: &seenStepIDs,
            into: &diagnostics
        )
        if let stepAgg = step.aggregation, !Self.funnelAdditiveAggs.contains(stepAgg) {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).agg",
                    message: "Funnel step does not allow non-additive aggregation '\(stepAgg.rawValue)'; "
                        + "only sum, count, and rate are additive."
                )
            )
        }

        if hasQuery && !hasFormula, let queryName = step.query {
            return validateFunnelQueryStepDraft(
                step: step, prefix: prefix, queryName: queryName, context: context, into: &diagnostics
            )
        }
        if hasFormula && !hasQuery, let formulaText = step.formula {
            return validateFunnelFormulaStepDraft(
                step: step, prefix: prefix, formulaText: formulaText, context: context, into: &diagnostics
            )
        }
        return []
    }

    private static func validateFunnelStepSourcePresence(
        hasQuery: Bool,
        hasFormula: Bool,
        prefix: String,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        if !hasQuery && !hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Funnel step must specify either query or formula."
                )
            )
        } else if hasQuery && hasFormula {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Funnel step cannot specify both query and formula."
                )
            )
        }
    }

    // swiftlint:disable:next function_parameter_count
    private static func validateFunnelStepID(
        step: DashboardFunnelStepDraft,
        prefix: String,
        hasQuery: Bool,
        hasFormula: Bool,
        declaredFormulaNames: Set<String>,
        seenStepIDs: inout Set<String>,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) {
        var effectiveID: String?
        if let explicitID = step.stepID, !explicitID.isEmpty {
            if !DashboardFunnelStep.isValidStepID(explicitID) {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).id", message: "Invalid funnel step id '\(explicitID)'.")
                )
            } else {
                effectiveID = explicitID
            }
        } else if hasQuery != hasFormula {
            if hasQuery {
                effectiveID = step.query
            } else if let formulaText = step.formula, declaredFormulaNames.contains(formulaText) {
                effectiveID = formulaText
            } else {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).id",
                        message: "Funnel step id is required when using an inline formula."
                    )
                )
            }
        }

        if let effectiveID, !seenStepIDs.insert(effectiveID).inserted {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).id", message: "Duplicate funnel step id '\(effectiveID)'.")
            )
        }
    }

    private static func validateFunnelQueryStepDraft(
        step: DashboardFunnelStepDraft,
        prefix: String,
        queryName: String,
        context: FunnelValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String] {
        guard let namedQuery = context.queriesByName[queryName] else {
            let message =
                context.declaredFormulaNames.contains(queryName)
                ? "'\(queryName)' is a formula, not a query; use formula instead."
                : "References undeclared query '\(queryName)'."
            diagnostics.append(DashboardInspectorDiagnostic(field: "\(prefix).query", message: message))
            return []
        }

        if !namedQuery.groupBy.isEmpty {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Funnel step query '\(queryName)' must not set group_by."
                )
            )
        }
        if let top = namedQuery.top, top != 0 {
            diagnostics.append(
                DashboardInspectorDiagnostic(
                    field: "\(prefix).query",
                    message: "Funnel step query '\(queryName)' must not set top."
                )
            )
        }

        let isMetricBacked = (namedQuery.source ?? .metrics) == .metrics
        if isMetricBacked && step.aggregation == nil && context.widget.aggregation == nil {
            if let queryAgg = namedQuery.aggregation {
                if !Self.funnelAdditiveAggs.contains(queryAgg) {
                    diagnostics.append(
                        DashboardInspectorDiagnostic(
                            field: "\(prefix).query",
                            message:
                                "Funnel step query '\(queryName)' uses non-additive aggregation '\(queryAgg.rawValue)'."
                        )
                    )
                }
            } else {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).agg",
                        message: "Funnel step requires an additive aggregation (sum, count, or rate)."
                    )
                )
            }
        }
        return [queryName]
    }

    private static func validateFunnelFormulaStepDraft(
        step: DashboardFunnelStepDraft,
        prefix: String,
        formulaText: String,
        context: FunnelValidationContext,
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> [String] {
        let analysis = DashboardFormulaLinter.analyze(
            formulaText,
            symbols: context.referenceIndex.formulaSymbols
        )
        for formulaDiag in analysis.diagnostics {
            diagnostics.append(
                DashboardInspectorDiagnostic(field: "\(prefix).formula", message: formulaDiag.message)
            )
        }

        let leafSummary = inspectFunnelFormulaLeafDrafts(
            analysis.resolvedLeafQueries,
            prefix: prefix,
            queriesByName: context.queriesByName,
            into: &diagnostics
        )
        let needsInheritedAgg =
            step.aggregation == nil && context.widget.aggregation == nil
            && leafSummary.hasMetricLeaf && !leafSummary.hadNonAdditive
        if needsInheritedAgg {
            if leafSummary.additiveAggs.isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).agg",
                        message: "Funnel step requires an additive aggregation (sum, count, or rate)."
                    )
                )
            } else if leafSummary.additiveAggs.count > 1 {
                let sorted = leafSummary.additiveAggs.map(\.rawValue).sorted().joined(separator: ", ")
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).formula",
                        message: "Funnel step formula references metric queries with conflicting aggregations "
                            + "(\(sorted)); set agg on the step or widget."
                    )
                )
            }
        }
        return analysis.resolvedLeafQueries
    }

    private struct DraftLeafSummary {
        let hasMetricLeaf: Bool
        let hadNonAdditive: Bool
        let additiveAggs: Set<MetricAggregation>
    }

    private static func inspectFunnelFormulaLeafDrafts(
        _ leaves: [String],
        prefix: String,
        queriesByName: [String: DashboardNamedQueryDraft],
        into diagnostics: inout [DashboardInspectorDiagnostic]
    ) -> DraftLeafSummary {
        var hasMetricLeaf = false
        var hadNonAdditive = false
        var additiveAggs: Set<MetricAggregation> = []

        for leafName in leaves {
            guard let namedQuery = queriesByName[leafName] else { continue }
            if !namedQuery.groupBy.isEmpty {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).formula",
                        message: "Funnel step formula references grouped query '\(leafName)'."
                    )
                )
            }
            if let top = namedQuery.top, top != 0 {
                diagnostics.append(
                    DashboardInspectorDiagnostic(
                        field: "\(prefix).formula",
                        message: "Funnel step formula references query '\(leafName)' which sets top."
                    )
                )
            }
            guard (namedQuery.source ?? .metrics) == .metrics else { continue }
            hasMetricLeaf = true
            if let agg = namedQuery.aggregation {
                if !Self.funnelAdditiveAggs.contains(agg) {
                    hadNonAdditive = true
                    diagnostics.append(
                        DashboardInspectorDiagnostic(
                            field: "\(prefix).formula",
                            message: "Funnel step formula references query '\(leafName)' with non-additive "
                                + "aggregation '\(agg.rawValue)'."
                        )
                    )
                } else {
                    additiveAggs.insert(agg)
                }
            }
        }
        return DraftLeafSummary(
            hasMetricLeaf: hasMetricLeaf,
            hadNonAdditive: hadNonAdditive,
            additiveAggs: additiveAggs
        )
    }
}
