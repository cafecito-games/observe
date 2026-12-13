// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal func canCacheLastGoodWidgetData(_ assembled: DashboardWidgetData) -> Bool {
        if case .funnel(let funnelData) = assembled {
            return funnelData.hasValidRuntimeTelemetry
        }
        return true
    }

    internal func assembleMetricBatchWidgetData(
        result: BatchMetricsResult,
        execution: DashboardWidgetExecution
    ) -> Result<DashboardWidgetData, ObserveError> {
        if let funnelTarget = execution.funnelTarget {
            return assembleFunnelWidgetData(result: result, target: funnelTarget)
        }
        return assembleFormulaWidgetData(result: result, target: execution.formulaTarget)
    }

    internal func assembleFormulaWidgetData(
        result: BatchMetricsResult,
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
        var sparklineFormula: BatchFormulaResult?
        if let sparklineName = target.sparklineFormulaName {
            guard let resolvedSparkline = result.formula(named: sparklineName) else {
                return .failure(
                    .mappingFailed(
                        type: "BatchMetricsResult",
                        field: "formulas",
                        reason: "Batch metric response did not include sparkline formula '\(sparklineName)'."
                    )
                )
            }
            sparklineFormula = resolvedSparkline
        }
        return .success(
            .formula(
                DashboardFormulaWidgetData(
                    from: result.from,
                    to: result.to,
                    step: result.step,
                    primary: primaryFormula,
                    sparkline: sparklineFormula
                )
            )
        )
    }

    internal func assembleFunnelWidgetData(
        result: BatchMetricsResult,
        target: DashboardFunnelTarget
    ) -> Result<DashboardWidgetData, ObserveError> {
        var stageResults: [DashboardFunnelStageResult] = []
        stageResults.reserveCapacity(target.stages.count)

        for stage in target.stages {
            guard let formulaResult = result.formula(named: stage.formulaName) else {
                return .failure(
                    .mappingFailed(
                        type: "BatchMetricsResult",
                        field: "formulas",
                        reason: "Batch metric response did not include funnel stage formula '\(stage.formulaName)'."
                    )
                )
            }
            stageResults.append(
                DashboardFunnelStageResult(
                    stageID: stage.stageID,
                    label: stage.label,
                    formulaName: stage.formulaName,
                    effectiveAggregation: stage.effectiveAggregation,
                    sourceQueryName: stage.sourceQueryName,
                    metricName: stage.metricName,
                    formulaResult: formulaResult
                )
            )
        }

        return .success(
            .funnel(
                DashboardFunnelWidgetData(
                    from: result.from,
                    to: result.to,
                    step: result.step,
                    unit: target.unit,
                    layout: target.layout,
                    stages: stageResults
                )
            )
        )
    }
}
