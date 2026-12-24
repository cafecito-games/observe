// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension DashboardStore {
    internal func projectDiagramBindingPayload(
        _ payload: DashboardRequestPayload,
        binding: DashboardDiagramBindingExecution,
        succeededAt: Date
    ) -> DashboardDiagramBindingStatus {
        switch payload {
        case .metric(let result):
            return projectMetricBindingPayload(result, binding: binding, succeededAt: succeededAt)
        case .metricBatch(let result):
            return projectFormulaBindingPayload(result, binding: binding, succeededAt: succeededAt)
        case .log(let page):
            return projectLogBindingPayload(page, binding: binding, succeededAt: succeededAt)
        default:
            return .failed(
                .mappingFailed(
                    type: "DashboardDiagramData",
                    field: "bindings[\(binding.bindingIndex)]",
                    reason: "Unexpected response payload for diagram binding."
                )
            )
        }
    }

    private func projectMetricBindingPayload(
        _ result: MetricQueryResult,
        binding: DashboardDiagramBindingExecution,
        succeededAt: Date
    ) -> DashboardDiagramBindingStatus {
        if result.series.count > 1 {
            return .ambiguous(
                seriesCount: result.series.count,
                reason: "Query returned \(result.series.count) series; narrow filters to a single series."
            )
        }
        guard !MetricWidgetDataExtractor.isResultEmpty(result), let singleSeries = result.series.first else {
            return .missing(isStale: false)
        }
        let extraction = MetricWidgetDataExtractor.summaryValue(for: singleSeries, aggregation: binding.aggregation)
        let effectiveUnit = resolveMetricBindingUnit(binding: binding, seriesUnit: singleSeries.unit)
        return statusFromScalarExtraction(
            extraction,
            unit: effectiveUnit,
            thresholds: binding.colourThresholds,
            field: "agg",
            succeededAt: succeededAt
        )
    }

    private func projectFormulaBindingPayload(
        _ result: BatchMetricsResult,
        binding: DashboardDiagramBindingExecution,
        succeededAt: Date
    ) -> DashboardDiagramBindingStatus {
        guard let target = binding.formulaTarget,
            let formulaResult = result.formulas.first(where: { $0.name == target.primaryFormulaName })
        else {
            return .failed(
                .mappingFailed(
                    type: "DashboardDiagramData",
                    field: "formula",
                    reason: "Batch response did not include formula result for target '\(binding.target)'."
                )
            )
        }
        if formulaResult.series.count > 1 {
            return .ambiguous(
                seriesCount: formulaResult.series.count,
                reason: "Formula returned \(formulaResult.series.count) series; narrow filters to a single series."
            )
        }
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaResult),
            let singleSeries = formulaResult.series.first
        else {
            return .missing(isStale: false)
        }
        let extraction = MetricWidgetFormulaAdapter.summaryValue(
            for: singleSeries,
            output: formulaResult.output,
            aggregation: binding.aggregation,
            windowSeconds: result.to.timeIntervalSince(result.from)
        )
        let effectiveUnit = binding.unit ?? (binding.aggregation == .rate ? "per_second" : nil)
        return statusFromScalarExtraction(
            extraction,
            unit: effectiveUnit,
            thresholds: binding.colourThresholds,
            field: "formula",
            succeededAt: succeededAt
        )
    }

    private func statusFromScalarExtraction(
        _ extraction: MetricScalarExtraction,
        unit: String?,
        thresholds: DashboardColourThresholds?,
        field: String,
        succeededAt: Date
    ) -> DashboardDiagramBindingStatus {
        switch extraction {
        case .value(let numericValue):
            let formatted = MetricWidgetDataExtractor.formatMetricValue(numericValue, unit: unit)
            let severity = MetricWidgetResolvedConfig.evaluateSeverity(numericValue, thresholds: thresholds)
            return .value(
                numericValue,
                formatted: formatted,
                severity: severity,
                isStale: false,
                lastSucceededAt: succeededAt
            )
        case .empty:
            return .missing(isStale: false)
        case .missingAggregation(let agg):
            return .failed(
                .mappingFailed(
                    type: "DashboardDiagramData",
                    field: field,
                    reason: "Response is missing requested aggregation '\(agg.rawValue)'."
                )
            )
        case .nonFinite(let agg):
            return .failed(
                .mappingFailed(
                    type: "DashboardDiagramData",
                    field: field,
                    reason: "Response contained a non-finite value for '\(agg.rawValue)'."
                )
            )
        }
    }

    private func projectLogBindingPayload(
        _ page: LogPage,
        binding: DashboardDiagramBindingExecution,
        succeededAt: Date
    ) -> DashboardDiagramBindingStatus {
        if page.hasMore {
            return .ambiguous(
                seriesCount: page.logs.count,
                reason: "Log query truncated (\(page.logs.count)+ logs); narrow filters or time range."
            )
        }
        let countValue = Double(page.logs.count)
        let formatted = MetricWidgetDataExtractor.formatMetricValue(countValue, unit: binding.unit)
        let severity = MetricWidgetResolvedConfig.evaluateSeverity(countValue, thresholds: binding.colourThresholds)
        return .value(
            countValue,
            formatted: formatted,
            severity: severity,
            isStale: false,
            lastSucceededAt: succeededAt
        )
    }

    private func resolveMetricBindingUnit(
        binding: DashboardDiagramBindingExecution,
        seriesUnit: String?
    ) -> String? {
        if let explicitUnit = MetricWidgetResolvedConfig.nonEmptyTrimmed(binding.unit) {
            return explicitUnit
        }
        if binding.aggregation == .count {
            return nil
        }
        let normalizedSeriesUnit = MetricWidgetResolvedConfig.nonEmptyTrimmed(seriesUnit)
        if binding.aggregation == .rate && normalizedSeriesUnit == nil {
            return "per_second"
        }
        return normalizedSeriesUnit
    }

    internal func markReadingStale(
        _ reading: DashboardDiagramBindingReading,
        error: ObserveError
    ) -> DashboardDiagramBindingReading {
        let staleStatus: DashboardDiagramBindingStatus
        switch reading.status {
        case .value(let val, let formatted, let severity, _, let lastSucceededAt):
            staleStatus = .value(
                val,
                formatted: formatted,
                severity: severity,
                isStale: true,
                lastSucceededAt: lastSucceededAt
            )
        case .missing:
            staleStatus = .missing(isStale: true)
        case .loading, .ambiguous, .failed:
            staleStatus = .failed(error)
        }
        return DashboardDiagramBindingReading(
            bindingIndex: reading.bindingIndex,
            target: reading.target,
            label: reading.label,
            queryName: reading.queryName,
            formulaExpression: reading.formulaExpression,
            unit: reading.unit,
            status: staleStatus,
            refreshError: error,
            primaryRequest: reading.primaryRequest,
            resolvedProject: reading.resolvedProject,
            resolvedWindow: reading.resolvedWindow,
            resolvedWhere: reading.resolvedWhere,
            resolvedStep: reading.resolvedStep,
            aggregation: reading.aggregation
        )
    }

    internal func makeBindingReading(
        _ binding: DashboardDiagramBindingExecution,
        status: DashboardDiagramBindingStatus,
        refreshError: ObserveError? = nil
    ) -> DashboardDiagramBindingReading {
        DashboardDiagramBindingReading(
            bindingIndex: binding.bindingIndex,
            target: binding.target,
            label: binding.label,
            queryName: binding.queryName,
            formulaExpression: binding.formulaExpression,
            unit: binding.unit,
            status: status,
            refreshError: refreshError,
            primaryRequest: binding.primaryRequest,
            resolvedProject: binding.resolvedProject,
            resolvedWindow: binding.resolvedWindow,
            resolvedWhere: binding.resolvedWhere,
            resolvedStep: binding.resolvedStep,
            aggregation: binding.aggregation
        )
    }
}
