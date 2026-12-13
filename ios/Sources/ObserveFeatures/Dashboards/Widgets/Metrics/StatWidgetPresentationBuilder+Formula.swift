// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StatWidgetPresentationBuilder {
    internal static func buildFromFormula(
        context: BuildContext,
        formulaData: DashboardFormulaWidgetData
    ) -> MetricWidgetOutcome<StatWidgetPresentation> {
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(
            widget: context.widget,
            formula: formulaData.primary
        )
        let extraction = MetricWidgetFormulaAdapter.combinedScalarValue(
            from: formulaData.primary,
            defaultLabel: defaultLabel,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            windowSeconds: formulaData.windowDuration
        )

        switch extraction {
        case .value(let currentValue):
            return makeFormulaLoaded(
                context: context,
                currentValue: currentValue,
                defaultLabel: defaultLabel,
                formulaData: formulaData
            )
        case .empty:
            return .empty(title: "No metric data", subtitle: "No matching samples in this time range.")
        case .missingAggregation(let agg):
            return .dataError(
                title: "Missing aggregation",
                message: "Formula response did not include requested aggregation '\(agg.rawValue)'."
            )
        case .nonFinite(let agg):
            return .dataError(
                title: "Invalid formula data",
                message: "Formula response contained non-finite values for '\(agg.rawValue)'."
            )
        }
    }

    private static func makeFormulaLoaded(
        context: BuildContext,
        currentValue: Double,
        defaultLabel: String,
        formulaData: DashboardFormulaWidgetData
    ) -> MetricWidgetOutcome<StatWidgetPresentation> {
        let agg = context.config.aggregation
        let formatterUnit = context.config.formulaFormatterUnit(aggregation: agg)
        let targetProgress: StatTargetProgressPresentation?
        switch resolveTargetProgress(context: context, currentValue: currentValue, formatterUnit: formatterUnit) {
        case .success(let progress):
            targetProgress = progress
        case .failure(let error):
            return .dataError(title: error.title, message: error.message)
        }

        let formattedValue = MetricWidgetDataExtractor.formatMetricValue(
            currentValue,
            unit: formatterUnit,
            locale: context.locale
        )
        let severity = context.config.severity(for: currentValue)
        let comparison = buildFormulaComparison(
            context: context,
            currentValue: currentValue,
            defaultLabel: defaultLabel,
            formulaData: formulaData,
            formatterUnit: formatterUnit
        )
        let spark = buildFormulaSparkline(context: context, defaultLabel: defaultLabel, formulaData: formulaData)
        return .loaded(
            StatWidgetPresentation(
                value: currentValue,
                formattedValue: formattedValue,
                aggregation: agg,
                unit: context.config.formulaChartUnit(aggregation: agg),
                severity: severity,
                targetProgress: targetProgress,
                comparison: comparison,
                sparklineSegments: spark.segments,
                sparklineTimeDomain: spark.domain,
                subtitle: MetricWidgetFormulaAdapter.scalarSubtitle(
                    aggregation: agg,
                    aggregationOrder: context.widget.aggregationOrder
                ),
                accessibilitySummary: buildAccessibilitySummary(
                    formattedValue: formattedValue,
                    severity: severity,
                    targetProgress: targetProgress,
                    comparison: comparison
                )
            )
        )
    }

    private static func buildFormulaSparkline(
        context: BuildContext,
        defaultLabel: String,
        formulaData: DashboardFormulaWidgetData
    ) -> (segments: [ObserveChartLineSegment], domain: ClosedRange<Date>?) {
        let segments = buildFormulaSparklineSegments(
            context: context,
            defaultLabel: defaultLabel,
            formulaData: formulaData
        )
        let domain =
            segments.isEmpty
            ? nil
            : context.config.timeDomain(
                from: formulaData, fallbackDates: segments.flatMap { $0.points.map(\.timestamp) })
        return (segments, domain)
    }

    private static func buildFormulaComparison(
        context: BuildContext,
        currentValue: Double,
        defaultLabel: String,
        formulaData: DashboardFormulaWidgetData,
        formatterUnit: String?
    ) -> StatComparisonPresentation? {
        guard let periodCopy = resolveComparisonPeriodCopy(for: context.widget) else {
            return nil
        }
        let baselineFormula: BatchFormulaResult
        let usePreviousWindow: Bool
        if context.widget.compare == .previousWindow {
            baselineFormula = formulaData.primary
            usePreviousWindow = true
        } else {
            guard let shiftedBaseline = formulaData.comparisonBaseline else {
                return .unavailable(label: periodCopy.unavailableLabel)
            }
            baselineFormula = shiftedBaseline
            usePreviousWindow = false
        }

        switch MetricWidgetFormulaAdapter.combinedScalarValue(
            from: baselineFormula,
            defaultLabel: defaultLabel,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            windowSeconds: formulaData.windowDuration,
            usePreviousWindow: usePreviousWindow
        ) {
        case .value(let previousValue):
            return .delta(
                StatComparisonDelta.make(
                    current: currentValue,
                    previous: previousValue,
                    unit: formatterUnit,
                    displayMode: context.widget.effectiveCompareDisplay,
                    trendPolarity: context.widget.trendPolarity,
                    periodLabel: periodCopy.visualSuffix,
                    accessibilityPeriodLabel: periodCopy.accessibilitySuffix,
                    locale: context.locale
                )
            )
        case .empty:
            return .unavailable(label: periodCopy.noDataLabel)
        case .missingAggregation, .nonFinite:
            return .unavailable(label: periodCopy.unavailableLabel)
        }
    }

    private static func buildFormulaSparklineSegments(
        context: BuildContext,
        defaultLabel: String,
        formulaData: DashboardFormulaWidgetData
    ) -> [ObserveChartLineSegment] {
        guard context.widget.sparkline else {
            return []
        }
        let sourceFormula: BatchFormulaResult
        if let sparkline = formulaData.sparkline {
            sourceFormula = sparkline
        } else if formulaData.primary.output == .series {
            sourceFormula = formulaData.primary
        } else {
            return []
        }
        return MetricWidgetFormulaAdapter.buildSparklineSegments(
            from: sourceFormula,
            defaultLabel: defaultLabel,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            step: formulaData.step
        )
    }
}
