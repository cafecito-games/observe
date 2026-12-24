// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension PieWidgetPresentationBuilder {
    private enum FormulaExtractionOutcome {
        case candidates([Candidate])
        case empty
        case failure(title: String, message: String)
    }

    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<PieWidgetPresentation> {
        guard MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) else {
            return .dataError(
                title: "Invalid pie aggregation",
                message:
                    "Pie chart requires an additive aggregation (sum, count, or rate); "
                    + "'\(config.aggregation.rawValue)' is not additive."
            )
        }
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No pie data", subtitle: "No matching samples in this time range.")
        }

        switch extractFormulaCandidates(widget: widget, config: config, formulaData: formulaData) {
        case .empty:
            return .empty(title: "No pie data", subtitle: "No matching samples in this time range.")
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .candidates(let candidates):
            let formatterUnit = config.formulaFormatterUnit(aggregation: config.aggregation)
            let chartUnit = config.formulaChartUnit(aggregation: config.aggregation)
            return finalizePresentation(
                FinalizeInput(
                    widget: widget,
                    config: config,
                    candidates: candidates,
                    aggregation: config.aggregation,
                    formatterUnit: formatterUnit,
                    chartUnit: chartUnit,
                    subtitle: MetricWidgetDataExtractor.metadataSubtitle(
                        aggregation: config.aggregation,
                        groupBy: config.groupBy,
                        top: config.top
                    ),
                    locale: locale
                )
            )
        }
    }

    private static func extractFormulaCandidates(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData
    ) -> FormulaExtractionOutcome {
        let formula = formulaData.primary
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(widget: widget, formula: formula)
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formula,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )

        var candidates: [Candidate] = []
        candidates.reserveCapacity(ordered.count)
        var sawEmptyGap = false

        for item in ordered {
            let extraction = MetricWidgetFormulaAdapter.summaryValue(
                for: item.series,
                output: formula.output,
                aggregation: config.aggregation,
                windowSeconds: formulaData.windowDuration
            )
            switch extraction {
            case .value(let rawValue):
                guard let normalized = validatedSliceValue(rawValue, label: item.displayLabel) else {
                    return invalidFormulaValueFailure(rawValue: rawValue, label: item.displayLabel)
                }
                candidates.append(Candidate(id: item.canonicalID, label: item.displayLabel, value: normalized))
            case .nonFinite(let agg):
                return .failure(
                    title: "Invalid formula data",
                    message: "Formula evaluation returned non-finite values for '\(agg.rawValue)'."
                )
            case .missingAggregation(let agg):
                return .failure(
                    title: "Missing aggregation",
                    message: "Formula evaluation did not include requested aggregation '\(agg.rawValue)'."
                )
            case .empty:
                sawEmptyGap = true
            }
        }

        if candidates.isEmpty {
            return .empty
        }
        if sawEmptyGap {
            return .failure(
                title: "Incomplete denominator",
                message: "Formula evaluation returned a gap for one or more groups, so shares cannot sum to 100%."
            )
        }
        return .candidates(candidates)
    }

    private static func invalidFormulaValueFailure(rawValue: Double, label: String) -> FormulaExtractionOutcome {
        let isNegative = rawValue.isFinite && rawValue < 0
        return .failure(
            title: isNegative ? "Negative slice value" : "Invalid formula data",
            message: isNegative
                ? "Pie slice '\(label)' has a negative value and cannot be plotted as a share."
                : "Formula evaluation returned non-finite values for '\(label)'."
        )
    }
}
