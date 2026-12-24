// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Pure presentation model for a `geo_map` dashboard widget.
public struct GeoMapWidgetPresentation: Sendable, Equatable {
    public let mapModel: ObserveGeoMapModel
    public let subtitle: String
    public let severity: ObserveSeverity
    public let accessibilitySummary: String
    public let supportsRegionDrilldown: Bool

    public init(
        mapModel: ObserveGeoMapModel,
        subtitle: String,
        severity: ObserveSeverity,
        accessibilitySummary: String,
        supportsRegionDrilldown: Bool
    ) {
        self.mapModel = mapModel
        self.subtitle = subtitle
        self.severity = severity
        self.accessibilitySummary = accessibilitySummary
        self.supportsRegionDrilldown = supportsRegionDrilldown
    }
}

/// Deterministic normalization and strict code-joining builder for `geo_map` widgets.
public enum GeoMapWidgetPresentationBuilder: Sendable {
    public static let defaultVisibleRankedRowLimit = 8

    internal struct RegionCandidate: Sendable, Equatable {
        let id: String
        let rawLabelValue: String
        let value: Double
    }

    internal struct BuildContext: Sendable {
        let widget: DashboardWidget
        let config: MetricWidgetResolvedConfig
        let regionDimension: String
        let catalogResult: Result<ObserveGeoMapBoundaryCatalog, ObserveGeoMapCatalogError>
        let locale: Locale
    }

    internal struct FinalizeInput: Sendable {
        let context: BuildContext
        let candidates: [RegionCandidate]
        let formatterUnit: String?
        let chartUnit: ObserveChartUnit
        let supportsRegionDrilldown: Bool
    }

    internal struct StyledMapResult: Sendable {
        let regions: [ObserveGeoMapMappedRegion]
        let legend: ObserveGeoMapLegend
        let severity: ObserveSeverity
    }

    /// Normalizes a telemetry region label for `scope` strictly via ASCII whitespace trimming,
    /// ASCII uppercasing, and `_` -> `-` substitution for `us_states`.
    public static func normalizeRegionCode(_ rawLabel: String, for scope: DashboardGeoMapScope) -> String {
        let trimmed = trimASCIIWhitespace(rawLabel)
        let uppercased = uppercaseASCII(trimmed)
        return scope == .usStates ? uppercased.replacingOccurrences(of: "_", with: "-") : uppercased
    }

    /// Builds a ``GeoMapWidgetPresentation`` from fetched metric or formula widget data.
    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        catalogResult: Result<ObserveGeoMapBoundaryCatalog, ObserveGeoMapCatalogError> =
            ObserveGeoMapBoundaryCatalog.bundledResult,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )
        guard let regionDimension = validatedRegionDimension(widget: widget, config: config) else {
            return invalidDimensionOutcome(widget: widget, config: config)
        }
        guard let data else {
            return .empty(title: "No geographic data", subtitle: "No matching samples in this time range.")
        }
        let context = BuildContext(
            widget: widget,
            config: config,
            regionDimension: regionDimension,
            catalogResult: catalogResult,
            locale: locale
        )
        return dispatchBuild(data: data, context: context)
    }

    private static func validatedRegionDimension(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig
    ) -> String? {
        guard config.groupBy.count == 1, let soleGroupBy = config.groupBy.first else { return nil }
        if let explicitDim = MetricWidgetResolvedConfig.nonEmptyTrimmed(widget.regionDimension) {
            if explicitDim != soleGroupBy {
                return nil
            }
        }
        return soleGroupBy
    }

    private static func invalidDimensionOutcome(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        guard config.groupBy.count == 1, let soleGroupBy = config.groupBy.first else {
            return .dataError(
                title: "Invalid geographic grouping",
                message: "geo_map requires exactly one group_by dimension; got \(config.groupBy.count)."
            )
        }
        let explicitDim = MetricWidgetResolvedConfig.nonEmptyTrimmed(widget.regionDimension) ?? ""
        return .dataError(
            title: "Mismatched region dimension",
            message: "region_dimension '\(explicitDim)' does not match group_by dimension '\(soleGroupBy)'."
        )
    }

    private static func dispatchBuild(
        data: DashboardWidgetData,
        context: BuildContext
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        switch data {
        case .metric(let result, _):
            return buildFromMetric(result: result, context: context)
        case .formula(let formulaData):
            return buildFromFormula(formulaData: formulaData, context: context)
        case .log:
            return .dataError(
                title: "Unsupported data source",
                message: "geo_map widget requires a metric source, not logs."
            )
        default:
            return .dataError(
                title: "Unexpected widget payload",
                message: "geo_map widget received incompatible telemetry data."
            )
        }
    }

    private static func buildFromMetric(
        result: MetricQueryResult,
        context: BuildContext
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        guard !MetricWidgetDataExtractor.isResultEmpty(result) else {
            return .empty(title: "No geographic data", subtitle: "No matching samples in this time range.")
        }
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: result, groupBy: context.config.groupBy)
        var candidates: [RegionCandidate] = []
        candidates.reserveCapacity(ordered.count)

        for item in ordered {
            switch MetricWidgetDataExtractor.summaryValue(for: item.series, aggregation: context.config.aggregation) {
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
                    title: "Invalid metric data",
                    message: "Metric series returned non-finite values for '\(agg.rawValue)'."
                )
            case .missingAggregation(let agg):
                return .dataError(
                    title: "Missing aggregation",
                    message: "Metric response did not include requested aggregation '\(agg.rawValue)'."
                )
            }
        }

        return finalizePresentation(
            FinalizeInput(
                context: context,
                candidates: candidates,
                formatterUnit: context.config.formatterUnit(from: result, aggregation: context.config.aggregation),
                chartUnit: context.config.chartUnit(from: result, aggregations: [context.config.aggregation]),
                supportsRegionDrilldown: context.config.metricName != nil
            )
        )
    }

    internal static func finalizePresentation(
        _ input: FinalizeInput
    ) -> MetricWidgetOutcome<GeoMapWidgetPresentation> {
        guard !input.candidates.isEmpty else {
            return .empty(title: "No geographic data", subtitle: "No matching samples in this time range.")
        }
        let catalog: ObserveGeoMapBoundaryCatalog
        switch input.context.catalogResult {
        case .success(let loaded):
            catalog = loaded
        case .failure(let error):
            return .dataError(title: "Geographic boundary data unavailable", message: error.localizedDescription)
        }

        let scope = input.context.widget.effectiveMapScope
        guard let scopeCatalog = catalog.catalog(for: scope) else {
            return .dataError(
                title: "Geographic boundary data unavailable",
                message: "Bundled boundary catalog is missing scope '\(scope.rawValue)'."
            )
        }

        switch joinCandidates(input: input, catalog: catalog, scopeCatalog: scopeCatalog, scope: scope) {
        case .failure(let failure):
            return .dataError(title: failure.title, message: failure.message)
        case .success(let joined):
            return assembleLoadedPresentation(input: input, joined: joined, scope: scope, scopeCatalog: scopeCatalog)
        }
    }
}
