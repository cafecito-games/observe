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
        let chartUnit = context.config.formulaChartUnit(aggregation: agg)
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
        let sparklineSegments = buildFormulaSparklineSegments(
            context: context,
            defaultLabel: defaultLabel,
            formulaData: formulaData
        )
        let dates = sparklineSegments.flatMap { $0.points.map(\.timestamp) }
        let sparklineDomain =
            sparklineSegments.isEmpty
            ? nil
            : context.config.timeDomain(from: formulaData, fallbackDates: dates)
        let subtitle = MetricWidgetFormulaAdapter.scalarSubtitle(
            aggregation: agg,
            aggregationOrder: context.widget.aggregationOrder
        )
        let summary = buildAccessibilitySummary(
            formattedValue: formattedValue,
            severity: severity,
            comparison: comparison
        )

        return .loaded(
            StatWidgetPresentation(
                value: currentValue,
                formattedValue: formattedValue,
                aggregation: agg,
                unit: chartUnit,
                severity: severity,
                comparison: comparison,
                sparklineSegments: sparklineSegments,
                sparklineTimeDomain: sparklineDomain,
                subtitle: subtitle,
                accessibilitySummary: summary
            )
        )
    }

    private static func buildFormulaComparison(
        context: BuildContext,
        currentValue: Double,
        defaultLabel: String,
        formulaData: DashboardFormulaWidgetData,
        formatterUnit: String?
    ) -> StatComparisonPresentation? {
        guard context.widget.compare == .previousWindow else {
            return nil
        }
        switch MetricWidgetFormulaAdapter.combinedScalarValue(
            from: formulaData.primary,
            defaultLabel: defaultLabel,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy,
            usePreviousWindow: true
        ) {
        case .value(let previousValue):
            return .delta(
                StatComparisonDelta.make(
                    current: currentValue,
                    previous: previousValue,
                    unit: formatterUnit,
                    locale: context.locale
                )
            )
        case .empty:
            return .unavailable(label: "No prior window data")
        case .missingAggregation, .nonFinite:
            return .unavailable(label: "Prior window unavailable")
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
