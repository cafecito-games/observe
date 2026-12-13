// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension FunnelWidgetPresentationBuilder {
    internal enum StageExtractionResult {
        case success([Double?])
        case failure(String)
    }

    private struct StageEvaluationInput {
        let index: Int
        let currentCount: Double?
        let previousCount: Double?
        let baselineCount: Double?
        let unit: String?
        let locale: Locale
    }

    private struct StepTransitionMetrics {
        let conversionPercent: Double?
        let formattedConversion: String
        let dropOffCount: Double?
        let dropOffPercent: Double?
        let formattedDelta: String?
    }

    internal static func extractValidatedStageCounts(
        from stages: [DashboardFunnelStageResult]
    ) -> StageExtractionResult {
        var counts: [Double?] = []
        counts.reserveCapacity(stages.count)

        for stage in stages {
            guard let formulaResult = stage.formulaResult else {
                return .failure("Missing formula result for funnel stage '\(stage.label)'.")
            }
            guard formulaResult.series.count <= 1 else {
                return .failure(
                    "Funnel stage '\(stage.label)' returned multiple series; "
                        + "funnels require ungrouped cohort totals."
                )
            }
            guard let singleSeries = formulaResult.series.first, let number = singleSeries.value else {
                counts.append(nil)
                continue
            }
            guard number.isFinite else {
                return .failure("Funnel stage '\(stage.label)' returned a non-finite count.")
            }
            guard number >= 0 else {
                return .failure(
                    "Funnel stage '\(stage.label)' returned a negative count; "
                        + "funnel counts must be non-negative."
                )
            }
            counts.append(number == 0 ? 0 : number)
        }
        return .success(counts)
    }

    internal static func buildRenderedStages(
        stageResults: [DashboardFunnelStageResult],
        extractedCounts: [Double?],
        maxCount: Double,
        unit: String?,
        locale: Locale
    ) -> [ObserveFunnelStage] {
        let baselineCount = extractedCounts[0]
        return stageResults.enumerated().map { index, stageResult in
            let currentCount = extractedCounts[index]
            let previousCount = index > 0 ? extractedCounts[index - 1] : nil
            let input = StageEvaluationInput(
                index: index,
                currentCount: currentCount,
                previousCount: previousCount,
                baselineCount: baselineCount,
                unit: unit,
                locale: locale
            )
            return buildSingleRenderedStage(
                stageResult: stageResult,
                input: input,
                maxCount: maxCount
            )
        }
    }

    private static func buildSingleRenderedStage(
        stageResult: DashboardFunnelStageResult,
        input: StageEvaluationInput,
        maxCount: Double
    ) -> ObserveFunnelStage {
        var anomalies: [ObserveFunnelAnomalyFlag] = []
        if input.currentCount == nil {
            appendUnique(.missingDataGap, to: &anomalies)
        }

        let stepTransition = evaluateStepTransition(input, anomalies: &anomalies)
        let (overallPercent, formattedOverall) = evaluateOverallConversion(input, anomalies: &anomalies)

        let formattedCount =
            input.currentCount.map { ObserveFunnelFormatting.formatCount($0, unit: input.unit, locale: input.locale) }
            ?? "No data"
        let barFraction: Double =
            if let current = input.currentCount, maxCount > 0 {
                current / maxCount
            } else {
                0
            }

        return ObserveFunnelStage(
            id: stageResult.stageID,
            ordinal: input.index + 1,
            label: stageResult.label,
            count: input.currentCount,
            formattedCount: formattedCount,
            barFraction: barFraction,
            stepConversionPercent: stepTransition.conversionPercent,
            formattedStepConversion: stepTransition.formattedConversion,
            stepDropOffCount: stepTransition.dropOffCount,
            stepDropOffPercent: stepTransition.dropOffPercent,
            formattedStepDelta: stepTransition.formattedDelta,
            overallConversionPercent: overallPercent,
            formattedOverallConversion: formattedOverall,
            anomalies: anomalies
        )
    }

    private static func evaluateStepTransition(
        _ input: StageEvaluationInput,
        anomalies: inout [ObserveFunnelAnomalyFlag]
    ) -> StepTransitionMetrics {
        guard input.index > 0 else {
            return StepTransitionMetrics(
                conversionPercent: nil, formattedConversion: "—",
                dropOffCount: nil, dropOffPercent: nil, formattedDelta: nil
            )
        }
        guard let currentCount = input.currentCount, let previousCount = input.previousCount else {
            if input.currentCount != nil && input.previousCount == nil {
                appendUnique(.missingDataGap, to: &anomalies)
            }
            return StepTransitionMetrics(
                conversionPercent: nil, formattedConversion: "—",
                dropOffCount: nil, dropOffPercent: nil, formattedDelta: nil
            )
        }
        guard previousCount > 0 else {
            return evaluateZeroPreviousStepTransition(currentCount: currentCount, input: input, anomalies: &anomalies)
        }

        let conversion = (currentCount / previousCount) * 100.0
        let dropOff = previousCount - currentCount
        let dropOffPct = (dropOff / previousCount) * 100.0
        let formattedDelta = formatStepDelta(
            currentCount: currentCount,
            previousCount: previousCount,
            input: input,
            anomalies: &anomalies
        )
        return StepTransitionMetrics(
            conversionPercent: conversion,
            formattedConversion: ObserveFunnelFormatting.formatPercent(conversion, locale: input.locale),
            dropOffCount: dropOff,
            dropOffPercent: dropOffPct,
            formattedDelta: formattedDelta
        )
    }

    private static func evaluateZeroPreviousStepTransition(
        currentCount: Double,
        input: StageEvaluationInput,
        anomalies: inout [ObserveFunnelAnomalyFlag]
    ) -> StepTransitionMetrics {
        appendUnique(.zeroDenominator, to: &anomalies)
        var deltaText: String?
        if currentCount > 0 {
            appendUnique(.nonMonotonicIncrease, to: &anomalies)
            let gainText = ObserveFunnelFormatting.formatCount(currentCount, unit: input.unit, locale: input.locale)
            deltaText = "+\(gainText) gain"
        }
        return StepTransitionMetrics(
            conversionPercent: nil, formattedConversion: "—",
            dropOffCount: nil, dropOffPercent: nil, formattedDelta: deltaText
        )
    }

    private static func formatStepDelta(
        currentCount: Double,
        previousCount: Double,
        input: StageEvaluationInput,
        anomalies: inout [ObserveFunnelAnomalyFlag]
    ) -> String {
        if currentCount > previousCount {
            appendUnique(.nonMonotonicIncrease, to: &anomalies)
            let gain = currentCount - previousCount
            let gainPct = (gain / previousCount) * 100.0
            let gainText = ObserveFunnelFormatting.formatCount(gain, unit: input.unit, locale: input.locale)
            let gainPctText = ObserveFunnelFormatting.formatPercent(gainPct, locale: input.locale)
            return "+\(gainText) (+\(gainPctText) gain)"
        }
        let dropOff = previousCount - currentCount
        let dropOffPct = (dropOff / previousCount) * 100.0
        let dropText = ObserveFunnelFormatting.formatCount(dropOff, unit: input.unit, locale: input.locale)
        let dropPctText = ObserveFunnelFormatting.formatPercent(dropOffPct, locale: input.locale)
        return "-\(dropText) (\(dropPctText) drop)"
    }

    private static func evaluateOverallConversion(
        _ input: StageEvaluationInput,
        anomalies: inout [ObserveFunnelAnomalyFlag]
    ) -> (Double?, String) {
        guard let currentCount = input.currentCount, let baselineCount = input.baselineCount else {
            if input.currentCount != nil && input.baselineCount == nil {
                appendUnique(.missingDataGap, to: &anomalies)
            }
            return (nil, "—")
        }
        guard baselineCount > 0 else {
            appendUnique(.zeroDenominator, to: &anomalies)
            return (nil, "—")
        }
        let overall = input.index == 0 ? 100.0 : (currentCount / baselineCount) * 100.0
        return (overall, ObserveFunnelFormatting.formatPercent(overall, locale: input.locale))
    }

    private static func appendUnique(
        _ flag: ObserveFunnelAnomalyFlag,
        to anomalies: inout [ObserveFunnelAnomalyFlag]
    ) {
        if !anomalies.contains(flag) {
            anomalies.append(flag)
        }
    }
}
