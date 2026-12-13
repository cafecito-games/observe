// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Resolves single-region scoped Metrics explorer navigation from an individual `geo_map` region.
@MainActor
public enum GeoMapRegionDrilldown {
    /// Builds a ``MetricScope`` pinned to `[regionDimension: region.rawLabelValue]` while preserving
    /// project, resolved time bounds, aggregation, ambient `where` filters, and explicit step override.
    ///
    /// Returns `nil` in `.glance` mode, when no `openMetricsQuery` callback is wired, or on
    /// formula-backed maps that have no single metric endpoint target.
    public static func resolveScope(
        for region: ObserveGeoMapMappedRegion,
        regionDimension: String,
        context: DashboardWidgetRenderContext,
        presentationMode: DashboardPresentationMode = .viewer
    ) -> MetricScope? {
        guard presentationMode == .viewer,
            context.navigation.openMetricsQuery != nil
        else {
            return nil
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: context.widget,
            document: context.document,
            widgetPlan: context.widgetPlan,
            resolvedWindow: context.resolvedWindow
        )
        let descriptor = MetricWidgetChromeDescriptor(
            subtitle: nil,
            severity: .neutral,
            accessibilityValue: "",
            metricName: config.metricName,
            isPlaceholder: false
        )
        guard
            let baseScope = MetricWidgetChromeFactory.resolveDrilldownScope(
                context: context,
                descriptor: descriptor
            )
        else {
            return nil
        }

        var mergedWhere = baseScope.whereFilters
        mergedWhere[regionDimension] = region.rawLabelValue

        return MetricScope(
            project: baseScope.project,
            metricName: baseScope.metricName,
            timeRange: baseScope.timeRange,
            aggregations: baseScope.aggregations.isEmpty ? [config.aggregation] : baseScope.aggregations,
            groupBy: [],
            whereFilters: mergedWhere,
            topK: nil,
            stepOverride: baseScope.stepOverride
        )
    }
}

/// Concrete SwiftUI renderer for geographic choropleth `geo_map` dashboard widgets.
@MainActor
public struct GeoMapWidgetView: View {
    public let title: String
    public let prefersSideBySide: Bool
    public let outcome: MetricWidgetOutcome<GeoMapWidgetPresentation>
    public let onOpenMetrics: ((ObserveGeoMapMappedRegion) -> Void)?

    public init(
        title: String,
        prefersSideBySide: Bool = false,
        outcome: MetricWidgetOutcome<GeoMapWidgetPresentation>,
        onOpenMetrics: ((ObserveGeoMapMappedRegion) -> Void)? = nil
    ) {
        self.title = title
        self.prefersSideBySide = prefersSideBySide
        self.outcome = outcome
        self.onOpenMetrics = onOpenMetrics
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "globe.americas") { model in
            ObserveGeoMapChart(
                model: model.mapModel,
                prefersSideBySide: prefersSideBySide,
                onOpenMetrics: model.supportsRegionDrilldown ? onOpenMetrics : nil
            )
        }
    }
}
