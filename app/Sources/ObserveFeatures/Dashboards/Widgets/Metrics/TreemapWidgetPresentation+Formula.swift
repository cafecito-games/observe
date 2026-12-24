// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension TreemapWidgetPresentationBuilder {
    private enum FormulaExtractionOutcome {
        case samples([LeafSample])
        case empty
        case failure(title: String, message: String)
    }

    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<TreemapWidgetPresentation> {
        guard MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) else {
            return invalidAggregationError(for: config.aggregation)
        }
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No treemap data", subtitle: "No matching samples in this time range.")
        }

        switch extractFormulaSamples(config: config, formulaData: formulaData) {
        case .empty:
            return .empty(title: "No treemap data", subtitle: "No matching samples in this time range.")
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .samples(let samples):
            let formatterUnit = config.formulaFormatterUnit(aggregation: config.aggregation)
            let chartUnit = config.formulaChartUnit(aggregation: config.aggregation)
            return finalizePresentation(
                FinalizeInput(
                    widget: widget,
                    config: config,
                    samples: samples,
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

    private static func extractFormulaSamples(
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData
    ) -> FormulaExtractionOutcome {
        let formula = formulaData.primary
        var samples: [LeafSample] = []
        samples.reserveCapacity(formula.series.count)
        var sawEmptyGap = false

        for series in formula.series {
            let segments = makePathSegments(from: series.labels, dimensions: config.groupBy)
            let displayPath = segments.map(\.displayName).joined(separator: " / ")
            let extraction = MetricWidgetFormulaAdapter.summaryValue(
                for: series,
                output: formula.output,
                aggregation: config.aggregation,
                windowSeconds: formulaData.windowDuration
            )
            switch extraction {
            case .value(let rawValue):
                guard let normalized = validatedLeafValue(rawValue) else {
                    return invalidFormulaValueFailure(rawValue: rawValue, path: displayPath)
                }
                samples.append(LeafSample(segments: segments, value: normalized))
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

        if samples.isEmpty {
            return .empty
        }
        if sawEmptyGap {
            return .failure(
                title: "Incomplete treemap hierarchy",
                message:
                    "Formula evaluation returned a gap for one or more groups, "
                    + "so parent totals cannot be computed accurately."
            )
        }
        return .samples(samples)
    }

    private static func invalidFormulaValueFailure(rawValue: Double, path: String) -> FormulaExtractionOutcome {
        let isNegative = rawValue.isFinite && rawValue < 0
        return .failure(
            title: isNegative ? "Negative treemap weight" : "Invalid formula data",
            message: isNegative
                ? "Treemap leaf '\(path)' has a negative value and cannot be plotted as an area."
                : "Formula evaluation returned non-finite values for '\(path)'."
        )
    }
}
