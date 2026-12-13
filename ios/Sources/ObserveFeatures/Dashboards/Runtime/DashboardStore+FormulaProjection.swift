// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal func assembleFormulaWidgetData(
        result: BatchMetricsResult,
        previousPayload: DashboardRequestPayload? = nil,
        requiresComparisonBaseline: Bool = false,
        target: DashboardFormulaTarget?
    ) -> Result<DashboardWidgetData, ObserveError> {
        guard let target else {
            return .failure(
                .mappingFailed(
                    type: "DashboardWidgetData",
                    field: "formulaTarget",
                    reason: "Missing formula target metadata for batch metric widget."
                )
            )
        }
        guard let primaryFormula = result.formula(named: target.primaryFormulaName) else {
            return .failure(
                .mappingFailed(
                    type: "BatchMetricsResult",
                    field: "formulas",
                    reason: "Batch metric response did not include formula '\(target.primaryFormulaName)'."
                )
            )
        }
        let sparklineFormula: BatchFormulaResult?
        switch resolveSparklineFormula(in: result, name: target.sparklineFormulaName) {
        case .success(let resolvedSparkline):
            sparklineFormula = resolvedSparkline
        case .failure(let error):
            return .failure(error)
        }
        var comparisonBaseline: BatchFormulaResult?
        if requiresComparisonBaseline || previousPayload != nil {
            switch resolveFormulaComparisonBaseline(previousPayload: previousPayload, target: target) {
            case .success(let resolvedBaseline):
                comparisonBaseline = resolvedBaseline
            case .failure(let error):
                return .failure(error)
            }
        }
        return .success(
            .formula(
                DashboardFormulaWidgetData(
                    from: result.from,
                    to: result.to,
                    step: result.step,
                    primary: primaryFormula,
                    sparkline: sparklineFormula,
                    comparisonBaseline: comparisonBaseline
                )
            )
        )
    }

    private func resolveSparklineFormula(
        in result: BatchMetricsResult,
        name: String?
    ) -> Result<BatchFormulaResult?, ObserveError> {
        guard let sparklineName = name else {
            return .success(nil)
        }
        guard let resolvedSparkline = result.formula(named: sparklineName) else {
            return .failure(
                .mappingFailed(
                    type: "BatchMetricsResult",
                    field: "formulas",
                    reason: "Batch metric response did not include sparkline formula '\(sparklineName)'."
                )
            )
        }
        return .success(resolvedSparkline)
    }

    private func resolveFormulaComparisonBaseline(
        previousPayload: DashboardRequestPayload?,
        target: DashboardFormulaTarget
    ) -> Result<BatchFormulaResult, ObserveError> {
        guard case .metricBatch(let baselineResult) = previousPayload else {
            return .failure(
                .mappingFailed(
                    type: "DashboardWidgetData",
                    field: "previousWindowRequest",
                    reason: "Expected batch metric payload for formula comparison baseline."
                )
            )
        }
        let baselineName = target.comparisonFormulaName ?? target.primaryFormulaName
        guard let resolvedBaseline = baselineResult.formula(named: baselineName) else {
            return .failure(
                .mappingFailed(
                    type: "BatchMetricsResult",
                    field: "formulas",
                    reason: "Baseline batch metric response did not include formula '\(baselineName)'."
                )
            )
        }
        return .success(resolvedBaseline)
    }
}
