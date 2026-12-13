// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension BarWidgetPresentationBuilder {
    internal static func resolveFormulaStackedAggregation(
        widget: DashboardWidget,
        document: DashboardDocument,
        config: MetricWidgetResolvedConfig
    ) -> ResolutionOutcome<MetricAggregation> {
        guard config.barMode.isStacked else {
            return .success(config.aggregation)
        }
        if let explicitAgg = config.explicitAggregation {
            if !MetricWidgetResolvedConfig.additiveAggregations.contains(explicitAgg) {
                return .failure(
                    .dataError(
                        title: "Non-additive aggregation",
                        message: "\(config.barMode.rawValue) bar does not allow non-additive aggregation "
                            + "'\(explicitAgg.rawValue)'; only sum, count, and rate are additive."
                    )
                )
            }
        }
        if let formulaText = widget.formula {
            let analysis = DashboardFormulaLinter.analyze(
                formulaText,
                symbols: DashboardFormulaSymbols(document: document)
            )
            for leafName in analysis.resolvedLeafQueries {
                if let leafAgg = document.queries[leafName]?.aggregation {
                    if !MetricWidgetResolvedConfig.additiveAggregations.contains(leafAgg) {
                        return .failure(
                            .dataError(
                                title: "Non-additive aggregation",
                                message: "\(config.barMode.rawValue) bar formula references query '\(leafName)' "
                                    + "with non-additive aggregation '\(leafAgg.rawValue)'."
                            )
                        )
                    }
                }
            }
        }
        let resolved: MetricAggregation =
            MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation)
            ? config.aggregation : .sum
        return .success(resolved)
    }

    internal static func validateStackedAggregation(
        config: MetricWidgetResolvedConfig
    ) -> MetricWidgetOutcome<BarWidgetPresentation>? {
        guard config.barMode.isStacked else {
            return nil
        }
        if config.explicitAggregation == nil {
            if !MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) {
                return .dataError(
                    title: "Non-additive aggregation",
                    message: "\(config.barMode.rawValue) bar requires an additive aggregation (sum, count, or rate)."
                )
            }
        }
        guard MetricWidgetResolvedConfig.additiveAggregations.contains(config.aggregation) else {
            return .dataError(
                title: "Non-additive aggregation",
                message: "\(config.barMode.rawValue) bar does not allow non-additive aggregation "
                    + "'\(config.aggregation.rawValue)'; only sum, count, and rate are additive."
            )
        }
        return nil
    }

    internal static func resolveMultiSeriesKeys(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        isFormula: Bool
    ) -> ResolutionOutcome<ResolvedDimensionKeys> {
        if isFormula, widget.categoryBy == nil || widget.seriesBy == nil {
            return .failure(
                .dataError(
                    title: "Ambiguous bar series",
                    message: "Formula-backed \(config.barMode.rawValue) bar requires explicit "
                        + "category_by and series_by."
                )
            )
        }
        guard config.groupBy.count == 2 else {
            return .failure(
                .dataError(
                    title: "Ambiguous bar series",
                    message: "\(config.barMode.rawValue) bar requires exactly two group_by dimensions; "
                        + "got \(config.groupBy.count)."
                )
            )
        }
        guard let categoryKey = config.categoryBy,
            !categoryKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            let seriesKey = config.seriesBy,
            !seriesKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            categoryKey != seriesKey,
            config.groupBy.contains(categoryKey),
            config.groupBy.contains(seriesKey)
        else {
            return .failure(
                .dataError(
                    title: "Ambiguous bar series",
                    message: "Multi-series bar requires distinct category_by and series_by keys matching group_by."
                )
            )
        }
        return .success(ResolvedDimensionKeys(categoryKey: categoryKey, seriesKey: seriesKey))
    }

    internal static func extractMetricTriples(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig,
        keys: ResolvedDimensionKeys
    ) -> ResolutionOutcome<[MultiSeriesTriple]> {
        var triples: [MultiSeriesTriple] = []
        var seenPairs: Set<CategorySeriesPair> = []
        var sawNonFinite = false
        var sawMissing = false

        for series in primary.series {
            switch MetricWidgetDataExtractor.summaryValue(for: series, aggregation: config.aggregation) {
            case .nonFinite:
                sawNonFinite = true
            case .missingAggregation:
                sawMissing = true
            case .empty:
                continue
            case .value(let rawValue):
                switch validatedTriple(
                    group: series.labels,
                    rawValue: rawValue,
                    keys: keys,
                    mode: config.barMode,
                    seenPairs: &seenPairs
                ) {
                case .success(let triple):
                    triples.append(triple)
                case .failure(let errorOutcome):
                    return .failure(errorOutcome)
                }
            }
        }

        if sawNonFinite || sawMissing {
            return .failure(
                failureOrEmpty(
                    sawNonFinite: sawNonFinite,
                    sawMissing: sawMissing,
                    aggregation: config.aggregation
                )
            )
        }
        return .success(triples)
    }

    internal static func extractFormulaTriples(
        formulaData: DashboardFormulaWidgetData,
        config: MetricWidgetResolvedConfig,
        aggregation: MetricAggregation,
        keys: ResolvedDimensionKeys
    ) -> ResolutionOutcome<[MultiSeriesTriple]> {
        var triples: [MultiSeriesTriple] = []
        var seenPairs: Set<CategorySeriesPair> = []
        var sawNonFinite = false

        for series in formulaData.primary.series {
            switch MetricWidgetFormulaAdapter.summaryValue(
                for: series,
                output: formulaData.primary.output,
                aggregation: aggregation,
                windowSeconds: formulaData.windowDuration
            ) {
            case .nonFinite:
                sawNonFinite = true
            case .missingAggregation, .empty:
                continue
            case .value(let rawValue):
                switch validatedTriple(
                    group: series.labels,
                    rawValue: rawValue,
                    keys: keys,
                    mode: config.barMode,
                    seenPairs: &seenPairs
                ) {
                case .success(let triple):
                    triples.append(triple)
                case .failure(let errorOutcome):
                    return .failure(errorOutcome)
                }
            }
        }

        if sawNonFinite {
            return .failure(
                failureOrEmpty(
                    sawNonFinite: true,
                    sawMissing: false,
                    aggregation: aggregation
                )
            )
        }
        return .success(triples)
    }

    private static func validatedTriple(
        group: [String: String],
        rawValue: Double,
        keys: ResolvedDimensionKeys,
        mode: ObserveBarLayoutMode,
        seenPairs: inout Set<CategorySeriesPair>
    ) -> ResolutionOutcome<MultiSeriesTriple> {
        guard let categoryValue = group[keys.categoryKey],
            !categoryValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
            let seriesValue = group[keys.seriesKey],
            !seriesValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        else {
            return .failure(
                .dataError(
                    title: "Ambiguous bar series",
                    message: "Series is missing required '\(keys.categoryKey)' or '\(keys.seriesKey)' label."
                )
            )
        }

        let pair = CategorySeriesPair(category: categoryValue, series: seriesValue)
        guard seenPairs.insert(pair).inserted else {
            return .failure(
                .dataError(
                    title: "Ambiguous bar series",
                    message: "Multiple series collided on category '\(categoryValue)' and series '\(seriesValue)'."
                )
            )
        }

        let normalizedValue = ObserveCategoricalBarGeometry.normalizeZero(rawValue)
        if mode.isStacked && normalizedValue < 0 {
            return .failure(
                .dataError(
                    title: "Negative stacked value",
                    message: "\(mode.rawValue) bar cannot stack negative value \(normalizedValue) "
                        + "for '\(categoryValue)' / '\(seriesValue)'."
                )
            )
        }

        return .success(
            MultiSeriesTriple(
                categoryKey: categoryValue,
                seriesKey: seriesValue,
                value: normalizedValue
            )
        )
    }

    private struct RankedMultiSeriesCategory {
        let id: String
        let rankValue: Double
        let triples: [MultiSeriesTriple]
    }

    internal static func buildMultiSeriesPresentation(
        _ input: MultiSeriesPresentationInput
    ) -> MetricWidgetOutcome<BarWidgetPresentation> {
        let rankedCategories = rankMultiSeriesCategories(input.triples, isStacked: input.config.barMode.isStacked)
        let allSortedSeriesIDs = Set(rankedCategories.flatMap { $0.triples.map(\.seriesKey) }).sorted()
        let paletteIndexBySeries = Dictionary(
            uniqueKeysWithValues: allSortedSeriesIDs.enumerated().map { ($1, $0) }
        )
        let visibleCategories = input.config.top.map { Array(rankedCategories.prefix($0)) } ?? rankedCategories
        let visibleSortedSeriesIDs = Set(visibleCategories.flatMap { $0.triples.map(\.seriesKey) }).sorted()
        let seriesEntries = visibleSortedSeriesIDs.map { seriesID in
            ObserveBarSeriesEntry(
                id: seriesID,
                label: seriesID,
                paletteIndex: paletteIndexBySeries[seriesID] ?? 0
            )
        }
        let builtCategories = visibleCategories.map { category in
            buildMultiSeriesCategory(
                category,
                paletteIndexBySeries: paletteIndexBySeries,
                input: input
            )
        }
        let title = DashboardWidgetDisplayTitle.resolve(for: input.widget)
        let summary = ObserveCategoricalBarAccessibilityModel(
            title: title,
            orientation: input.config.barOrientation,
            mode: input.config.barMode,
            categories: builtCategories,
            series: seriesEntries,
            unit: input.chartUnit,
            categoryAxisTitle: input.keys.categoryKey,
            locale: input.locale
        ).makeSummary()

        return .loaded(
            BarWidgetPresentation(
                orientation: input.config.barOrientation,
                mode: input.config.barMode,
                items: [],
                categories: builtCategories,
                series: seriesEntries,
                categoryKey: input.keys.categoryKey,
                seriesKey: input.keys.seriesKey,
                unit: input.chartUnit,
                aggregation: input.aggregation,
                totalSeriesCount: allSortedSeriesIDs.count,
                totalCategoryCount: rankedCategories.count,
                severity: .neutral,
                subtitle: input.subtitle,
                accessibilitySummary: summary
            )
        )
    }

    private static func rankMultiSeriesCategories(
        _ triples: [MultiSeriesTriple],
        isStacked: Bool
    ) -> [RankedMultiSeriesCategory] {
        var entriesByCategory: [String: [MultiSeriesTriple]] = [:]
        for triple in triples {
            entriesByCategory[triple.categoryKey, default: []].append(triple)
        }
        return entriesByCategory.map { categoryID, categoryTriples -> RankedMultiSeriesCategory in
            let sortedTriples = categoryTriples.sorted { $0.seriesKey < $1.seriesKey }
            let rankValue: Double =
                isStacked
                ? sortedTriples.reduce(0.0) { $0 + $1.value }
                : (sortedTriples.map(\.value).max() ?? 0)
            return RankedMultiSeriesCategory(
                id: categoryID,
                rankValue: ObserveCategoricalBarGeometry.normalizeZero(rankValue),
                triples: sortedTriples
            )
        }.sorted { lhs, rhs in
            if lhs.rankValue != rhs.rankValue {
                return lhs.rankValue > rhs.rankValue
            }
            return lhs.id < rhs.id
        }
    }

    private static func buildMultiSeriesCategory(
        _ category: RankedMultiSeriesCategory,
        paletteIndexBySeries: [String: Int],
        input: MultiSeriesPresentationInput
    ) -> ObserveBarCategory {
        let sortedTriples = category.triples.sorted { $0.seriesKey < $1.seriesKey }
        let rawEntries = sortedTriples.map { triple in
            ObserveCategoricalBarGeometry.RawEntry(
                seriesID: triple.seriesKey,
                seriesLabel: triple.seriesKey,
                paletteIndex: paletteIndexBySeries[triple.seriesKey] ?? 0,
                value: triple.value,
                formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                    triple.value,
                    unit: input.formatterUnit,
                    locale: input.locale
                ),
                severity: .neutral
            )
        }
        let total = ObserveCategoricalBarGeometry.normalizeZero(
            sortedTriples.reduce(0.0) { $0 + $1.value }
        )
        let formattedTotal = MetricWidgetDataExtractor.formatMetricValue(
            total,
            unit: input.formatterUnit,
            locale: input.locale
        )
        return ObserveCategoricalBarGeometry.buildCategory(
            id: category.id,
            label: category.id,
            mode: input.config.barMode,
            entries: rawEntries,
            formattedTotal: formattedTotal,
            locale: input.locale
        )
    }
}
