// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension GeoMapWidgetPresentationBuilder {
    internal static func buildFromFormula(
        formulaData: DashboardFormulaWidgetData,
        context: BuildContext
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No geographic data", subtitle: "No matching samples in this time range.")
        }

        let formula = formulaData.primary
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(widget: context.widget, formula: formula)
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formula,
            defaultLabel: defaultLabel,
            groupBy: context.config.groupBy
        )

        var candidates: [RegionCandidate] = []
        candidates.reserveCapacity(ordered.count)

        for item in ordered {
            let extraction = MetricWidgetFormulaAdapter.summaryValue(
                for: item.series,
                output: formula.output,
                aggregation: context.config.aggregation,
                windowSeconds: formulaData.windowDuration
            )
            switch extraction {
            case .value(let rawValue):
                let normalizedValue = rawValue == 0 ? 0.0 : rawValue
                let rawLabel = item.series.labels[context.regionDimension] ?? ""
                candidates.append(
                    RegionCandidate(id: item.canonicalID, rawLabelValue: rawLabel, value: normalizedValue)
                )
            case .empty:
                continue
            case .nonFinite(let agg):
                return .dataError(
                    title: "Invalid formula data",
                    message: "Formula evaluation returned non-finite values for '\(agg.rawValue)'."
                )
            case .missingAggregation(let agg):
                return .dataError(
                    title: "Missing aggregation",
                    message: "Formula evaluation did not include requested aggregation '\(agg.rawValue)'."
                )
            }
        }

        return finalizePresentation(
            FinalizeInput(
                context: context,
                candidates: candidates,
                formatterUnit: context.config.formulaFormatterUnit(aggregation: context.config.aggregation),
                chartUnit: context.config.formulaChartUnit(aggregation: context.config.aggregation),
                supportsRegionDrilldown: false
            )
        )
    }
}
