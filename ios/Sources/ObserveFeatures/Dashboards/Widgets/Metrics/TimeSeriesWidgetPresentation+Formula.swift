// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TimeSeriesWidgetPresentationBuilder {
    private struct FormulaSeriesBundle {
        let series: [ObserveSegmentedChartSeries]
        let sawNonFinite: Bool
    }

    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractFormulaSeries(
            widget: widget,
            config: config,
            formulaData: formulaData,
            locale: locale
        )
        guard !extracted.series.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawOtherValues: false,
                aggregation: config.aggregation
            )
        }

        let chartUnit = config.formulaChartUnit(aggregation: config.aggregation)
        let allDates = extracted.series.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = config.timeDomain(from: formulaData, fallbackDates: allDates)
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: config.aggregation,
            groupBy: config.groupBy,
            top: config.top
        )

        return finalizeLoaded(
            FinalizeInput(
                widget: widget,
                series: extracted.series,
                unit: chartUnit,
                timeDomain: timeDomain,
                config: config,
                aggregation: config.aggregation,
                subtitle: subtitle,
                locale: locale
            )
        )
    }

    private static func extractFormulaSeries(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> FormulaSeriesBundle {
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(
            widget: widget,
            formula: formulaData.primary
        )
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formulaData.primary,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )
        let formatterUnit = config.formulaFormatterUnit(aggregation: config.aggregation)
        var builtSeries: [ObserveSegmentedChartSeries] = []
        var sawNonFinite = false

        for item in ordered {
            let extracted = MetricWidgetFormulaAdapter.extractSegments(
                from: item.series,
                step: formulaData.step,
                seriesIDPrefix: item.canonicalID
            )
            sawNonFinite = sawNonFinite || extracted.sawNonFinite
            guard !extracted.segments.isEmpty else {
                continue
            }

            let summary = resolveFormulaSummary(
                for: item.series,
                output: formulaData.primary.output,
                aggregation: config.aggregation,
                windowSeconds: formulaData.windowDuration
            )
            sawNonFinite = sawNonFinite || summary.sawNonFinite

            let formattedSummary = summary.value.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
            }
            builtSeries.append(
                ObserveSegmentedChartSeries(
                    id: item.canonicalID,
                    name: item.displayLabel,
                    segments: extracted.segments,
                    color: ObserveColors.chartSeries(at: item.paletteIndex),
                    strokePattern: item.strokePattern,
                    summaryValue: summary.value,
                    formattedSummaryValue: formattedSummary
                )
            )
        }
        return FormulaSeriesBundle(series: builtSeries, sawNonFinite: sawNonFinite)
    }

    private static func resolveFormulaSummary(
        for series: BatchMetricSeries,
        output: BatchMetricOutput,
        aggregation: MetricAggregation,
        windowSeconds: TimeInterval
    ) -> (value: Double?, sawNonFinite: Bool) {
        switch MetricWidgetFormulaAdapter.summaryValue(
            for: series,
            output: output,
            aggregation: aggregation,
            windowSeconds: windowSeconds
        ) {
        case .value(let val):
            return (val, false)
        case .nonFinite:
            return (nil, true)
        case .missingAggregation, .empty:
            return (nil, false)
        }
    }
}
