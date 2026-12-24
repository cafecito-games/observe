// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StackedAreaWidgetPresentationBuilder {
    private struct FormulaStackInputs {
        let inputs: [ObserveStackedAreaInputSeries]
        let totalSeriesCount: Int
        let allTimestamps: Set<Date>
        let sawNonFinite: Bool
    }

    private struct ScannedFormulaStackSeries {
        let input: ObserveStackedAreaInputSeries?
        let timestamps: [Date]
        let sawNonFinite: Bool
    }

    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<StackedAreaWidgetPresentation> {
        if let explicitAgg = config.explicitAggregation {
            guard MetricWidgetResolvedConfig.additiveAggregations.contains(explicitAgg) else {
                return .dataError(
                    title: "Non-additive aggregation",
                    message: "Stacked area requires an additive aggregation (sum, count, or rate), "
                        + "not '\(explicitAgg.rawValue)'."
                )
            }
        }

        let effectiveAgg: MetricAggregation =
            MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation)
            ? config.aggregation : .sum
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No stacked data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractFormulaStackInputs(
            widget: widget,
            config: config,
            formulaData: formulaData,
            aggregation: effectiveAgg,
            locale: locale
        )
        guard !extracted.inputs.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite, sawOtherValues: false, aggregation: effectiveAgg)
        }

        return stackAndFinalize(
            StackBuildRequest(
                widget: widget,
                inputs: extracted.inputs,
                expectedSeriesCount: extracted.totalSeriesCount,
                allKnownTimestamps: Array(extracted.allTimestamps),
                bucketStep: formulaData.step,
                unit: config.formulaChartUnit(aggregation: effectiveAgg),
                resolveTimeDomain: { config.timeDomain(from: formulaData, fallbackDates: $0) },
                config: config,
                aggregation: effectiveAgg,
                baseSubtitle: MetricWidgetDataExtractor.metadataSubtitle(
                    aggregation: effectiveAgg,
                    groupBy: config.groupBy,
                    top: config.top
                ),
                locale: locale
            )
        )
    }

    private static func extractFormulaStackInputs(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        aggregation: MetricAggregation,
        locale: Locale
    ) -> FormulaStackInputs {
        let formula = formulaData.primary
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(widget: widget, formula: formula)
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formula,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )
        let formatterUnit = config.formulaFormatterUnit(aggregation: aggregation)
        var inputs: [ObserveStackedAreaInputSeries] = []
        var allTimestamps: Set<Date> = []
        var sawNonFinite = false

        for item in ordered {
            let scanned = scanFormulaStackSeries(
                item: item,
                formulaData: formulaData,
                aggregation: aggregation,
                formatterUnit: formatterUnit,
                locale: locale
            )
            allTimestamps.formUnion(scanned.timestamps)
            sawNonFinite = sawNonFinite || scanned.sawNonFinite
            if let input = scanned.input {
                inputs.append(input)
            }
        }
        return FormulaStackInputs(
            inputs: inputs,
            totalSeriesCount: ordered.count,
            allTimestamps: allTimestamps,
            sawNonFinite: sawNonFinite
        )
    }

    private static func scanFormulaStackSeries(
        item: FormulaOrderedSeries,
        formulaData: DashboardFormulaWidgetData,
        aggregation: MetricAggregation,
        formatterUnit: String?,
        locale: Locale
    ) -> ScannedFormulaStackSeries {
        var valuesByTimestamp: [Date: Double] = [:]
        var timestamps: [Date] = []
        var sawNonFinite = false

        for point in item.series.points {
            timestamps.append(point.timestamp)
            guard let raw = point.value else {
                continue
            }
            if raw.isFinite {
                valuesByTimestamp[point.timestamp] = raw
            } else {
                sawNonFinite = true
            }
        }
        guard !valuesByTimestamp.isEmpty else {
            return ScannedFormulaStackSeries(input: nil, timestamps: timestamps, sawNonFinite: sawNonFinite)
        }

        let summaryValue: Double?
        switch MetricWidgetFormulaAdapter.summaryValue(
            for: item.series,
            output: formulaData.primary.output,
            aggregation: aggregation,
            windowSeconds: formulaData.windowDuration
        ) {
        case .value(let val):
            summaryValue = val
        case .nonFinite:
            sawNonFinite = true
            summaryValue = nil
        case .missingAggregation, .empty:
            summaryValue = nil
        }

        let formattedSummary = summaryValue.map {
            MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
        }
        let input = ObserveStackedAreaInputSeries(
            id: item.canonicalID,
            name: item.displayLabel,
            valuesByTimestamp: valuesByTimestamp,
            color: ObserveColors.chartSeries(at: item.paletteIndex),
            strokePattern: item.strokePattern,
            summaryValue: summaryValue,
            formattedSummaryValue: formattedSummary
        )
        return ScannedFormulaStackSeries(input: input, timestamps: timestamps, sawNonFinite: sawNonFinite)
    }
}
