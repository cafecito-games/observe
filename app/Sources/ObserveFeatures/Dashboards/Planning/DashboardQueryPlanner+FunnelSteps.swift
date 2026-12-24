// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardQueryPlanner {
    internal static func compileSingleFunnelStep(
        _ stepContext: FunnelStepCompilationContext,
        seenStageIDs: inout Set<String>
    ) throws(DashboardPlanningError) -> CompiledFunnelStageInput {
        let step = stepContext.step
        let index = stepContext.index
        guard !step.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw .invalidWidgetConfiguration(reason: "steps[\(index)].label is required")
        }

        let queryName = DashboardVariableResolver.normalizeOptionalRawString(step.query)
        let formulaText = DashboardVariableResolver.normalizeOptionalRawString(step.formula)
        guard (queryName != nil) != (formulaText != nil) else {
            let reason =
                queryName != nil
                ? "steps[\(index)] cannot specify both query and formula"
                : "steps[\(index)] must specify either query or formula"
            throw .invalidWidgetConfiguration(reason: reason)
        }

        let stageID = try resolveFunnelStepID(
            stepContext,
            queryName: queryName,
            formulaText: formulaText,
            seenStageIDs: &seenStageIDs
        )
        try validateStepOverrideAggregation(step.aggregation, index: index)

        if let queryName {
            return try compileFunnelQueryStep(stepContext, stageID: stageID, queryName: queryName)
        }
        return try compileFunnelFormulaStep(stepContext, stageID: stageID, formulaText: formulaText ?? "")
    }

    private static func validateStepOverrideAggregation(
        _ aggregation: MetricAggregation?,
        index: Int
    ) throws(DashboardPlanningError) {
        guard let aggregation else { return }
        guard Self.formulaAdditiveAggregations.contains(aggregation) else {
            throw .invalidAggregation(
                reason: "steps[\(index)].agg does not allow non-additive aggregation "
                    + "'\(aggregation.rawValue)'; only sum, count, and rate are additive"
            )
        }
    }

    private static func resolveFunnelStepID(
        _ stepContext: FunnelStepCompilationContext,
        queryName: String?,
        formulaText: String?,
        seenStageIDs: inout Set<String>
    ) throws(DashboardPlanningError) -> String {
        let index = stepContext.index
        let effectiveID: String
        if let explicitID = DashboardVariableResolver.normalizeOptionalRawString(stepContext.step.id) {
            guard DashboardFunnelStep.isValidStepID(explicitID) else {
                throw .invalidWidgetConfiguration(reason: "steps[\(index)].id '\(explicitID)' is invalid")
            }
            effectiveID = explicitID
        } else if let queryName {
            effectiveID = queryName
        } else if let formulaText, stepContext.boardContext.document.formulas[formulaText] != nil {
            effectiveID = formulaText
        } else {
            throw .invalidWidgetConfiguration(
                reason: "steps[\(index)].id: funnel step id is required when using an inline formula"
            )
        }

        guard seenStageIDs.insert(effectiveID).inserted else {
            throw .invalidWidgetConfiguration(
                reason: "steps[\(index)].id: duplicate funnel step id '\(effectiveID)'"
            )
        }
        return effectiveID
    }

    private static func compileFunnelQueryStep(
        _ stepContext: FunnelStepCompilationContext,
        stageID: String,
        queryName: String
    ) throws(DashboardPlanningError) -> CompiledFunnelStageInput {
        let index = stepContext.index
        let document = stepContext.boardContext.document
        guard let namedQuery = document.queries[queryName] else {
            if document.formulas[queryName] != nil {
                throw .namedQueryIsFormula(name: queryName)
            }
            throw .missingNamedQuery(name: queryName)
        }
        try validateFunnelUngroupedQuery(namedQuery, field: "steps[\(index)].query", queryName: queryName)

        let isMetricBacked = (namedQuery.source ?? .metrics) == .metrics
        let effectiveAggregation = try resolveQueryStepAggregation(
            stepContext: stepContext,
            queryName: queryName,
            namedQuery: namedQuery,
            isMetricBacked: isMetricBacked
        )
        return CompiledFunnelStageInput(
            stageID: stageID,
            label: stepContext.step.label,
            expression: queryName,
            effectiveAggregation: effectiveAggregation,
            sourceQueryName: queryName,
            metricName: isMetricBacked ? namedQuery.metric : nil,
            leafNames: [queryName],
            helperFormulas: []
        )
    }

    private static func resolveQueryStepAggregation(
        stepContext: FunnelStepCompilationContext,
        queryName: String,
        namedQuery: DashboardNamedQuery,
        isMetricBacked: Bool
    ) throws(DashboardPlanningError) -> MetricAggregation {
        let overrideAgg = stepContext.step.aggregation ?? stepContext.widget.aggregation
        guard isMetricBacked else {
            return overrideAgg ?? .count
        }
        if let overrideAgg {
            return overrideAgg
        }
        guard let queryAgg = namedQuery.aggregation else {
            throw .invalidAggregation(
                reason: "steps[\(stepContext.index)].agg: funnel step requires an additive aggregation "
                    + "(sum, count, or rate)"
            )
        }
        guard Self.formulaAdditiveAggregations.contains(queryAgg) else {
            throw .invalidAggregation(
                reason: "steps[\(stepContext.index)].query '\(queryName)' uses non-additive aggregation "
                    + "'\(queryAgg.rawValue)'; only sum, count, and rate are additive"
            )
        }
        return queryAgg
    }

    private static func compileFunnelFormulaStep(
        _ stepContext: FunnelStepCompilationContext,
        stageID: String,
        formulaText: String
    ) throws(DashboardPlanningError) -> CompiledFunnelStageInput {
        let index = stepContext.index
        let trimmedFormula = formulaText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedFormula.isEmpty else {
            throw .invalidFormula(reason: "steps[\(index)].formula must not be empty")
        }

        let graph = try resolveAndValidateFormulaGraph(
            expressionText: trimmedFormula,
            context: stepContext.boardContext
        )
        let leafSummary = try inspectFunnelFormulaLeaves(
            graph.leafQueryNames,
            index: index,
            document: stepContext.boardContext.document
        )
        let effectiveAggregation = try resolveFormulaStepAggregation(
            stepContext: stepContext,
            hasMetricLeaf: leafSummary.hasMetricLeaf,
            additiveAggregations: leafSummary.additiveAggregations
        )
        return CompiledFunnelStageInput(
            stageID: stageID,
            label: stepContext.step.label,
            expression: graph.targetExpression,
            effectiveAggregation: effectiveAggregation,
            sourceQueryName: nil,
            metricName: nil,
            leafNames: graph.leafQueryNames,
            helperFormulas: graph.helperFormulas
        )
    }

    private struct FormulaLeafInspection {
        let hasMetricLeaf: Bool
        let additiveAggregations: Set<MetricAggregation>
    }

    private static func inspectFunnelFormulaLeaves(
        _ leafNames: [String],
        index: Int,
        document: DashboardDocument
    ) throws(DashboardPlanningError) -> FormulaLeafInspection {
        var hasMetricLeaf = false
        var additiveAggs: Set<MetricAggregation> = []

        for leafName in leafNames {
            guard let namedQuery = document.queries[leafName] else {
                throw .missingNamedQuery(name: leafName)
            }
            try validateFunnelUngroupedQuery(namedQuery, field: "steps[\(index)].formula", queryName: leafName)
            guard (namedQuery.source ?? .metrics) == .metrics else { continue }
            hasMetricLeaf = true
            if let leafAgg = namedQuery.aggregation {
                guard Self.formulaAdditiveAggregations.contains(leafAgg) else {
                    throw .invalidAggregation(
                        reason: "steps[\(index)].formula references query '\(leafName)' with non-additive "
                            + "aggregation '\(leafAgg.rawValue)'; only sum, count, and rate are additive"
                    )
                }
                additiveAggs.insert(leafAgg)
            }
        }
        return FormulaLeafInspection(hasMetricLeaf: hasMetricLeaf, additiveAggregations: additiveAggs)
    }

    private static func resolveFormulaStepAggregation(
        stepContext: FunnelStepCompilationContext,
        hasMetricLeaf: Bool,
        additiveAggregations: Set<MetricAggregation>
    ) throws(DashboardPlanningError) -> MetricAggregation {
        if let overrideAgg = stepContext.step.aggregation ?? stepContext.widget.aggregation {
            return overrideAgg
        }
        guard hasMetricLeaf else {
            return .count
        }
        switch additiveAggregations.count {
        case 0:
            throw .invalidAggregation(
                reason: "steps[\(stepContext.index)].agg: funnel step requires an additive aggregation "
                    + "(sum, count, or rate)"
            )
        case 1:
            return additiveAggregations.first ?? .sum
        default:
            let sortedNames = additiveAggregations.map(\.rawValue).sorted().joined(separator: ", ")
            throw .invalidAggregation(
                reason: "steps[\(stepContext.index)].formula references metric queries with conflicting "
                    + "aggregations (\(sortedNames)); set agg on the step or widget"
            )
        }
    }

    private static func validateFunnelUngroupedQuery(
        _ namedQuery: DashboardNamedQuery,
        field: String,
        queryName: String
    ) throws(DashboardPlanningError) {
        if !namedQuery.groupBy.isEmpty {
            throw .invalidGroupBy(
                reason: "\(field) references grouped query '\(queryName)'; "
                    + "funnels compare ungrouped cohort totals"
            )
        }
        if let top = namedQuery.top, top != 0 {
            throw .invalidWidgetConfiguration(
                reason: "\(field) references query '\(queryName)' which sets top; "
                    + "funnels compare ungrouped cohort totals"
            )
        }
    }
}
