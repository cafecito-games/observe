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
        previousPayload: DashboardRequestPayload? = nil,
        execution: DashboardWidgetExecution
    ) -> Result<DashboardWidgetData, ObserveError> {
        if let funnelTarget = execution.funnelTarget {
            return assembleFunnelWidgetData(result: result, target: funnelTarget)
        }
        return assembleFormulaWidgetData(
            result: result,
            previousPayload: previousPayload,
            requiresComparisonBaseline: execution.previousWindowRequest != nil,
            target: execution.formulaTarget
        )
    }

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

    internal func assembleDegradableFormulaWidgetData(
        result: BatchMetricsResult,
        previousPayload: DashboardRequestPayload?,
        target: DashboardFormulaTarget?
    ) -> Result<(data: DashboardWidgetData, baselineError: ObserveError?), ObserveError> {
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
        let baselineOutcome = resolveBaselineFormulaPayload(previousPayload, target: target)
        return .success(
            (
                data: .formula(
                    DashboardFormulaWidgetData(
                        from: result.from,
                        to: result.to,
                        step: result.step,
                        primary: primaryFormula,
                        sparkline: sparklineFormula,
                        baseline: baselineOutcome.formula,
                        baselineFrom: baselineOutcome.from,
                        baselineTo: baselineOutcome.to
                    )
                ),
                baselineError: baselineOutcome.error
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

    private struct BaselineFormulaOutcome {
        let formula: BatchFormulaResult?
        let from: Date?
        let to: Date?
        let error: ObserveError?
    }

    private func resolveBaselineFormulaPayload(
        _ previousPayload: DashboardRequestPayload?,
        target: DashboardFormulaTarget
    ) -> BaselineFormulaOutcome {
        guard let previousPayload else {
            return BaselineFormulaOutcome(formula: nil, from: nil, to: nil, error: nil)
        }
        guard case .metricBatch(let baselineBatch) = previousPayload else {
            let mismatch = ObserveError.mappingFailed(
                type: "DashboardWidgetData",
                field: "previousWindow",
                reason: "Unexpected baseline payload type for formula time series."
            )
            return BaselineFormulaOutcome(formula: nil, from: nil, to: nil, error: mismatch)
        }
        let expectedBaselineName = target.baselineFormulaName ?? target.primaryFormulaName
        guard let resolvedBaseline = baselineBatch.formula(named: expectedBaselineName) else {
            let missing = ObserveError.mappingFailed(
                type: "BatchMetricsResult",
                field: "formulas",
                reason: "Baseline batch response did not include formula '\(expectedBaselineName)'."
            )
            return BaselineFormulaOutcome(formula: nil, from: nil, to: nil, error: missing)
        }
        return BaselineFormulaOutcome(
            formula: resolvedBaseline,
            from: baselineBatch.from,
            to: baselineBatch.to,
            error: nil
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
