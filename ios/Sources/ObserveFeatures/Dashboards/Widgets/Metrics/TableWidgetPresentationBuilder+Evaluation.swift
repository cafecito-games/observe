// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TableWidgetPresentationBuilder {
    private struct ColumnCellError: Error {
        let message: String
    }

    private struct MetricCellInput {
        let series: MetricSeries
        let joinKey: String
        let column: DashboardTableColumnExecution
        let step: TimeInterval
        let formatterUnit: String?
        let locale: Locale
    }

    private struct FormulaCellInput {
        let series: BatchMetricSeries
        let joinKey: String
        let sparkSeries: BatchMetricSeries?
        let column: DashboardTableColumnExecution
        let formulaData: DashboardFormulaWidgetData
        let formatterUnit: String?
        let locale: Locale
    }

    internal static func evaluateColumn(
        _ entry: DashboardTableColumnData,
        context: ColumnEvaluationContext
    ) -> EvaluatedColumn {
        let column = entry.column
        let metricRequest: CanonicalMetricRequest?
        if case .metric(let request) = column.requestKey {
            metricRequest = request
        } else {
            metricRequest = nil
        }

        switch entry.payload {
        case .loading:
            return makeNonLoadedColumn(column, request: metricRequest, status: .loading)
        case .failed(let error):
            return makeNonLoadedColumn(
                column,
                request: metricRequest,
                status: .failed(message: error.localizedDescription)
            )
        case .serverSupportRequired(let feature):
            return makeNonLoadedColumn(column, request: metricRequest, status: .serverSupportRequired(feature))
        case .metric(let result):
            return evaluateMetricColumn(column: column, request: metricRequest, result: result, context: context)
        case .formula(let formulaData):
            return evaluateFormulaColumn(column: column, formulaData: formulaData, context: context)
        }
    }

    private static func makeNonLoadedColumn(
        _ column: DashboardTableColumnExecution,
        request: CanonicalMetricRequest?,
        status: TableColumnStatus
    ) -> EvaluatedColumn {
        EvaluatedColumn(
            presentation: TableColumnPresentation(
                id: column.id,
                label: column.label,
                unit: column.unit,
                showsSparkline: column.sparkline,
                status: status,
                drillDownRequest: request,
                explicitStep: column.explicitStep,
                timeDomain: nil
            ),
            cellsByKey: [:],
            dimensionsByKey: [:]
        )
    }

    private static func makeUnitConfig(
        column: DashboardTableColumnExecution,
        metricName: String?,
        window: DashboardAbsoluteWindow?,
        groupDimensions: [String]
    ) -> MetricWidgetResolvedConfig {
        MetricWidgetResolvedConfig(
            metricName: metricName,
            aggregation: column.effectiveAggregation,
            explicitAggregation: column.effectiveAggregation,
            quantileAggregations: [],
            groupBy: groupDimensions,
            top: nil,
            widgetUnit: MetricWidgetResolvedConfig.nonEmptyTrimmed(column.unit),
            thresholdRule: nil,
            colourBy: column.colourBy,
            barOrientation: .horizontal,
            barMode: .ranked,
            categoryBy: nil,
            seriesBy: nil,
            resolvedWindow: window,
            plannedStep: column.explicitStep
        )
    }

    private static func evaluateMetricColumn(
        column: DashboardTableColumnExecution,
        request: CanonicalMetricRequest?,
        result: MetricQueryResult,
        context: ColumnEvaluationContext
    ) -> EvaluatedColumn {
        let unitConfig = makeUnitConfig(
            column: column,
            metricName: request?.name,
            window: request?.window ?? context.resolvedWindow,
            groupDimensions: context.plan.groupDimensions
        )
        let formatterUnit = unitConfig.formatterUnit(from: result, aggregation: column.effectiveAggregation)

        var cellsByKey: [String: ExtractedColumnCell] = [:]
        var dimensionsByKey: [String: [String: String]] = [:]

        for series in result.series {
            switch validateSeriesJoinKey(
                labels: series.labels,
                columnLabel: column.label,
                dimensions: context.plan.groupDimensions,
                existingKeys: Set(cellsByKey.keys)
            ) {
            case .failure(let error):
                return makeNonLoadedColumn(column, request: request, status: .dataError(message: error.message))
            case .success(let joinKey):
                let input = MetricCellInput(
                    series: series,
                    joinKey: joinKey,
                    column: column,
                    step: result.step,
                    formatterUnit: formatterUnit,
                    locale: context.locale
                )
                switch extractMetricCell(input) {
                case .success(let cell):
                    cellsByKey[joinKey] = cell
                    dimensionsByKey[joinKey] = series.labels
                case .failure(let error):
                    return makeNonLoadedColumn(column, request: request, status: .dataError(message: error.message))
                }
            }
        }

        return EvaluatedColumn(
            presentation: TableColumnPresentation(
                id: column.id,
                label: column.label,
                unit: column.unit,
                showsSparkline: column.sparkline,
                status: .loaded,
                drillDownRequest: request,
                explicitStep: column.explicitStep,
                timeDomain: unitConfig.timeDomain(from: result)
            ),
            cellsByKey: cellsByKey,
            dimensionsByKey: dimensionsByKey
        )
    }

    private static func validateSeriesJoinKey(
        labels: [String: String],
        columnLabel: String,
        dimensions: [String],
        existingKeys: Set<String>
    ) -> Result<String, ColumnCellError> {
        let expectedKeys = Set(dimensions)
        guard Set(labels.keys) == expectedKeys else {
            let expectedList = dimensions.joined(separator: ", ")
            return .failure(
                ColumnCellError(
                    message: "Column '\(columnLabel)' returned labels that do not match [\(expectedList)]."
                )
            )
        }
        let joinKey = canonicalJoinKey(for: labels, dimensions: dimensions)
        guard !existingKeys.contains(joinKey) else {
            return .failure(
                ColumnCellError(
                    message: "Column '\(columnLabel)' returned duplicate series for the same group key."
                )
            )
        }
        return .success(joinKey)
    }

    private static func extractMetricCell(
        _ input: MetricCellInput
    ) -> Result<ExtractedColumnCell, ColumnCellError> {
        let column = input.column
        let extraction = MetricWidgetDataExtractor.summaryValue(
            for: input.series,
            aggregation: column.effectiveAggregation
        )
        switch extraction {
        case .value(let rawValue):
            let formatted = MetricWidgetDataExtractor.formatMetricValue(
                rawValue,
                unit: input.formatterUnit,
                locale: input.locale
            )
            let severity = MetricWidgetResolvedConfig.evaluateSeverity(rawValue, thresholds: column.colourBy)
            let segments: [ObserveChartLineSegment] =
                column.sparkline
                ? MetricWidgetDataExtractor.extractSegments(
                    from: input.series,
                    aggregation: column.effectiveAggregation,
                    step: input.step,
                    seriesIDPrefix: "\(column.id)-\(input.joinKey)"
                ).segments
                : []
            return .success(
                ExtractedColumnCell(
                    value: rawValue,
                    formattedText: formatted,
                    severity: severity,
                    sparklineSegments: segments
                )
            )
        case .empty:
            return .success(
                ExtractedColumnCell(value: nil, formattedText: nil, severity: .neutral, sparklineSegments: [])
            )
        case .missingAggregation(let missing):
            return .failure(
                ColumnCellError(message: "Column '\(column.label)' is missing aggregation '\(missing.rawValue)'.")
            )
        case .nonFinite:
            return .failure(
                ColumnCellError(message: "Column '\(column.label)' returned a non-finite metric value.")
            )
        }
    }

    private static func evaluateFormulaColumn(
        column: DashboardTableColumnExecution,
        formulaData: DashboardFormulaWidgetData,
        context: ColumnEvaluationContext
    ) -> EvaluatedColumn {
        let unitConfig = makeUnitConfig(
            column: column,
            metricName: nil,
            window: context.resolvedWindow,
            groupDimensions: context.plan.groupDimensions
        )
        let formatterUnit = unitConfig.formulaFormatterUnit(aggregation: column.effectiveAggregation)

        let sparklinesByKey: [String: BatchMetricSeries]
        switch indexFormulaSparklines(column: column, formulaData: formulaData, context: context) {
        case .success(let indexed):
            sparklinesByKey = indexed
        case .failure(let error):
            return makeNonLoadedColumn(column, request: nil, status: .dataError(message: error.message))
        }

        let extracted = extractFormulaColumnCells(
            column: column,
            formulaData: formulaData,
            sparklinesByKey: sparklinesByKey,
            formatterUnit: formatterUnit,
            context: context
        )
        switch extracted {
        case .failure(let error):
            return makeNonLoadedColumn(column, request: nil, status: .dataError(message: error.message))
        case .success(let result):
            return EvaluatedColumn(
                presentation: TableColumnPresentation(
                    id: column.id,
                    label: column.label,
                    unit: column.unit,
                    showsSparkline: column.sparkline,
                    status: .loaded,
                    drillDownRequest: nil,
                    explicitStep: nil,
                    timeDomain: unitConfig.timeDomain(from: formulaData)
                ),
                cellsByKey: result.cellsByKey,
                dimensionsByKey: result.dimensionsByKey
            )
        }
    }

    private struct ExtractedFormulaCells {
        let cellsByKey: [String: ExtractedColumnCell]
        let dimensionsByKey: [String: [String: String]]
    }

    private static func extractFormulaColumnCells(
        column: DashboardTableColumnExecution,
        formulaData: DashboardFormulaWidgetData,
        sparklinesByKey: [String: BatchMetricSeries],
        formatterUnit: String?,
        context: ColumnEvaluationContext
    ) -> Result<ExtractedFormulaCells, ColumnCellError> {
        var cellsByKey: [String: ExtractedColumnCell] = [:]
        var dimensionsByKey: [String: [String: String]] = [:]

        for series in formulaData.primary.series {
            switch validateSeriesJoinKey(
                labels: series.labels,
                columnLabel: column.label,
                dimensions: context.plan.groupDimensions,
                existingKeys: Set(cellsByKey.keys)
            ) {
            case .failure(let error):
                return .failure(error)
            case .success(let joinKey):
                let input = FormulaCellInput(
                    series: series,
                    joinKey: joinKey,
                    sparkSeries: sparklinesByKey[joinKey],
                    column: column,
                    formulaData: formulaData,
                    formatterUnit: formatterUnit,
                    locale: context.locale
                )
                switch extractFormulaCell(input) {
                case .success(let cell):
                    cellsByKey[joinKey] = cell
                    dimensionsByKey[joinKey] = series.labels
                case .failure(let error):
                    return .failure(error)
                }
            }
        }
        return .success(ExtractedFormulaCells(cellsByKey: cellsByKey, dimensionsByKey: dimensionsByKey))
    }

    private static func indexFormulaSparklines(
        column: DashboardTableColumnExecution,
        formulaData: DashboardFormulaWidgetData,
        context: ColumnEvaluationContext
    ) -> Result<[String: BatchMetricSeries], ColumnCellError> {
        guard column.sparkline, let sparklineFormula = formulaData.sparkline else {
            return .success([:])
        }
        var indexed: [String: BatchMetricSeries] = [:]
        for series in sparklineFormula.series {
            switch validateSeriesJoinKey(
                labels: series.labels,
                columnLabel: column.label,
                dimensions: context.plan.groupDimensions,
                existingKeys: Set(indexed.keys)
            ) {
            case .failure(let error):
                return .failure(error)
            case .success(let joinKey):
                indexed[joinKey] = series
            }
        }
        return .success(indexed)
    }

    private static func extractFormulaCell(
        _ input: FormulaCellInput
    ) -> Result<ExtractedColumnCell, ColumnCellError> {
        let column = input.column
        let extraction = MetricWidgetFormulaAdapter.summaryValue(
            for: input.series,
            output: input.formulaData.primary.output,
            aggregation: column.effectiveAggregation,
            windowSeconds: input.formulaData.windowDuration
        )
        switch extraction {
        case .value(let rawValue):
            let formatted = MetricWidgetDataExtractor.formatMetricValue(
                rawValue, unit: input.formatterUnit, locale: input.locale
            )
            let severity = MetricWidgetResolvedConfig.evaluateSeverity(rawValue, thresholds: column.colourBy)
            let segments: [ObserveChartLineSegment] =
                (column.sparkline ? input.sparkSeries : nil).map {
                    MetricWidgetFormulaAdapter.extractSegments(
                        from: $0, step: input.formulaData.step, seriesIDPrefix: "\(column.id)-\(input.joinKey)"
                    ).segments
                } ?? []
            return .success(
                ExtractedColumnCell(
                    value: rawValue, formattedText: formatted, severity: severity, sparklineSegments: segments
                )
            )
        case .empty:
            return .success(
                ExtractedColumnCell(value: nil, formattedText: nil, severity: .neutral, sparklineSegments: [])
            )
        case .missingAggregation, .nonFinite:
            return .failure(ColumnCellError(message: "Column '\(column.label)' returned a non-finite formula value."))
        }
    }
}
