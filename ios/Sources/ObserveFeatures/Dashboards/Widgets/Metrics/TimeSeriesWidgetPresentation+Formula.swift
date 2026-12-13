// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TimeSeriesWidgetPresentationBuilder {
    private struct FormulaSeriesBundle {
        let pairs: [(ordered: FormulaOrderedSeries, built: ObserveSegmentedChartSeries)]
        let sawNonFinite: Bool

        var series: [ObserveSegmentedChartSeries] {
            pairs.map(\.built)
        }
    }

    internal static func buildFromFormula(
        context: BuildContext,
        formulaData: DashboardFormulaWidgetData
    ) -> MetricWidgetOutcome<TimeSeriesWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No time-series data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractFormulaSeries(
            widget: context.widget,
            config: context.config,
            formulaData: formulaData,
            locale: context.locale
        )
        guard !extracted.series.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawOtherValues: false,
                aggregation: context.config.aggregation
            )
        }

        let chartUnit = context.config.formulaChartUnit(aggregation: context.config.aggregation)
        let allDates = extracted.series.flatMap { $0.allPoints.map(\.timestamp) }
        let timeDomain = context.config.timeDomain(from: formulaData, fallbackDates: allDates)
        let baseline = buildFormulaBaseline(
            context: context,
            currentItems: extracted.pairs,
            formulaData: formulaData,
            timeDomain: timeDomain
        )
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            top: context.config.top
        )

        return finalizeLoaded(
            FinalizeInput(
                widget: context.widget,
                series: extracted.series,
                baseline: baseline,
                bucketStep: formulaData.step > 0 ? formulaData.step : nil,
                unit: chartUnit,
                timeDomain: timeDomain,
                config: context.config,
                aggregation: context.config.aggregation,
                subtitle: subtitle,
                locale: context.locale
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
        var builtPairs: [(ordered: FormulaOrderedSeries, built: ObserveSegmentedChartSeries)] = []
        var sawNonFinite = false

        for item in ordered {
            let seriesID = canonicalSeriesID(fallback: item.canonicalID, labels: item.series.labels)
            let extracted = MetricWidgetFormulaAdapter.extractSegments(
                from: item.series,
                step: formulaData.step,
                seriesIDPrefix: seriesID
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
            let built = ObserveSegmentedChartSeries(
                id: seriesID,
                name: item.displayLabel,
                segments: extracted.segments,
                color: ObserveColors.chartSeries(at: item.paletteIndex),
                strokePattern: item.strokePattern,
                summaryValue: summary.value,
                formattedSummaryValue: formattedSummary
            )
            builtPairs.append((ordered: item, built: built))
        }
        return FormulaSeriesBundle(pairs: builtPairs, sawNonFinite: sawNonFinite)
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
