// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension BarWidgetPresentationBuilder {
    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
        }

        let extracted = extractFormulaCandidates(widget: widget, config: config, formulaData: formulaData)
        guard !extracted.candidates.isEmpty else {
            return failureOrEmpty(
                sawNonFinite: extracted.sawNonFinite,
                sawMissing: false,
                aggregation: config.aggregation
            )
        }

        let ranked = rankCandidates(extracted.candidates)
        let formatterUnit = config.formulaFormatterUnit(aggregation: config.aggregation)
        let chartUnit = config.formulaChartUnit(aggregation: config.aggregation)
        let built = buildBarItems(ranked: ranked, config: config, unit: formatterUnit, locale: locale)
        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let summary = ObserveHorizontalBarAccessibilityModel(
            title: title,
            items: built.items,
            unit: chartUnit,
            locale: locale
        ).makeSummary()

        return .loaded(
            BarWidgetPresentation(
                items: built.items,
                unit: chartUnit,
                aggregation: config.aggregation,
                totalSeriesCount: ranked.count,
                severity: config.colourBy == nil ? .neutral : built.highestSeverity,
                subtitle: MetricWidgetDataExtractor.metadataSubtitle(
                    aggregation: config.aggregation,
                    groupBy: config.groupBy,
                    top: config.top
                ),
                accessibilitySummary: summary
            )
        )
    }

    private static func extractFormulaCandidates(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData
    ) -> CandidateExtraction {
        let formula = formulaData.primary
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(widget: widget, formula: formula)
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formula,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )
        var candidates: [Candidate] = []
        var sawNonFinite = false

        for item in ordered {
            switch MetricWidgetFormulaAdapter.summaryValue(
                for: item.series,
                output: formula.output,
                aggregation: config.aggregation,
                windowSeconds: formulaData.windowDuration
            ) {
            case .value(let val):
                candidates.append(Candidate(id: item.canonicalID, label: item.displayLabel, value: val))
            case .nonFinite:
                sawNonFinite = true
            case .missingAggregation, .empty:
                continue
            }
        }
        return CandidateExtraction(candidates: candidates, sawNonFinite: sawNonFinite, sawMissing: false)
    }
}
