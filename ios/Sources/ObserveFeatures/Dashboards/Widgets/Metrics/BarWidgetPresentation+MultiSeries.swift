// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension BarWidgetPresentationBuilder {
    internal struct MultiSeriesTriple {
        let categoryKey: String
        let seriesKey: String
        let value: Double
    }

    internal struct CategorySeriesPair: Hashable {
        let category: String
        let series: String
    }

    internal struct ResolvedDimensionKeys {
        let categoryKey: String
        let seriesKey: String
    }

    internal struct MultiSeriesPresentationInput {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let keys: ResolvedDimensionKeys
        let triples: [MultiSeriesTriple]
        let formatterUnit: String?
        let chartUnit: ObserveChartUnit
        let aggregation: MetricAggregation
        let subtitle: String
        let locale: Locale
    }

    internal enum ResolutionOutcome<Value> {
        case success(Value)
        case failure(MetricWidgetOutcome<BarWidgetPresentation>)
    }

    internal static func buildMultiSeriesFromMetric(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: MetricQueryResult,
        locale: Locale
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        if let aggFailure = validateStackedAggregation(config: config) {
            return aggFailure
        }
        let keys: ResolvedDimensionKeys
        switch resolveMultiSeriesKeys(widget: widget, config: config, isFormula: false) {
        case .success(let resolved):
            keys = resolved
        case .failure(let errorOutcome):
            return errorOutcome
        }

        guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
            return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
        }

        let extraction = extractMetricTriples(primary: primary, config: config, keys: keys)
        switch extraction {
        case .failure(let errorOutcome):
            return errorOutcome
        case .success(let triples):
            guard !triples.isEmpty else {
                return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
            }
            let formatterUnit = config.formatterUnit(from: primary, aggregation: config.aggregation)
            let chartUnit = config.chartUnit(from: primary, aggregations: [config.aggregation])
            return buildMultiSeriesPresentation(
                MultiSeriesPresentationInput(
                    widget: widget,
                    config: config,
                    keys: keys,
                    triples: triples,
                    formatterUnit: formatterUnit,
                    chartUnit: chartUnit,
                    aggregation: config.aggregation,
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

    internal static func buildMultiSeriesFromFormula(
        widget: DashboardWidget,
        document: DashboardDocument,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        let effectiveAggregation: MetricAggregation
        switch resolveFormulaStackedAggregation(widget: widget, document: document, config: config) {
        case .success(let resolvedAgg):
            effectiveAggregation = resolvedAgg
        case .failure(let errorOutcome):
            return errorOutcome
        }
        let keys: ResolvedDimensionKeys
        switch resolveMultiSeriesKeys(widget: widget, config: config, isFormula: true) {
        case .success(let resolved):
            keys = resolved
        case .failure(let errorOutcome):
            return errorOutcome
        }

        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
        }

        let extraction = extractFormulaTriples(
            formulaData: formulaData,
            config: config,
            aggregation: effectiveAggregation,
            keys: keys
        )
        switch extraction {
        case .failure(let errorOutcome):
            return errorOutcome
        case .success(let triples):
            guard !triples.isEmpty else {
                return .empty(title: "No bar data", subtitle: "No matching samples in this time range.")
            }
            let formatterUnit = config.formulaFormatterUnit(aggregation: effectiveAggregation)
            let chartUnit = config.formulaChartUnit(aggregation: effectiveAggregation)
            return buildMultiSeriesPresentation(
                MultiSeriesPresentationInput(
                    widget: widget,
                    config: config,
                    keys: keys,
                    triples: triples,
                    formatterUnit: formatterUnit,
                    chartUnit: chartUnit,
                    aggregation: effectiveAggregation,
                    subtitle: MetricWidgetDataExtractor.metadataSubtitle(
                        aggregation: effectiveAggregation,
                        groupBy: config.groupBy,
                        top: config.top
                    ),
                    locale: locale
                )
            )
        }
    }

    internal static func buildMultiSeriesFromLogs(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        primary: LogPage,
        locale: Locale
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        let keys: ResolvedDimensionKeys
        switch resolveMultiSeriesKeys(widget: widget, config: config, isFormula: false) {
        case .success(let resolved):
            keys = resolved
        case .failure(let errorOutcome):
            return errorOutcome
        }

        if let truncatedMessage = MetricWidgetDataExtractor.truncatedLogPageMessage(for: primary) {
            return .dataError(title: "Incomplete log window", message: truncatedMessage)
        }

        let logCounts: [MetricWidgetDataExtractor.LogCategorySeriesCount]
        switch MetricWidgetDataExtractor.logCategorySeriesCounts(
            from: primary,
            categoryBy: keys.categoryKey,
            seriesBy: keys.seriesKey
        ) {
        case .counts(let counts):
            logCounts = counts
        case .missingDimension(let missingKey):
            return .dataError(
                title: "Ambiguous bar series data",
                message:
                    "Log record is missing required '\(missingKey)' dimension "
                    + "for '\(keys.categoryKey)' / '\(keys.seriesKey)' bar."
            )
        }
        guard !logCounts.isEmpty else {
            return .empty(title: "No matching logs", subtitle: "No logs matched in this time range.")
        }

        let triples = logCounts.map {
            MultiSeriesTriple(categoryKey: $0.categoryKey, seriesKey: $0.seriesKey, value: $0.count)
        }
        let chartUnit =
            config.widgetUnit.map { MetricChartPresentationBuilder.resolveChartUnit(rawUnit: $0, aggregations: []) }
            ?? .count
        return buildMultiSeriesPresentation(
            MultiSeriesPresentationInput(
                widget: widget,
                config: config,
                keys: keys,
                triples: triples,
                formatterUnit: config.widgetUnit,
                chartUnit: chartUnit,
                aggregation: .count,
                subtitle: "logs",
                locale: locale
            )
        )
    }
}
