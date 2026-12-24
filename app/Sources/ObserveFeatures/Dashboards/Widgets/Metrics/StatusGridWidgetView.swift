// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Resolves single-host scoped Metrics explorer navigation from an individual `status_grid` tile.
@MainActor
public enum StatusGridTileDrilldown {
    /// Builds a ``MetricScope`` pinned to `tile`'s dimension labels while preserving project,
    /// resolved time bounds, aggregation, ambient `where` filters, and explicit step override.
    ///
    /// Returns `nil` in `.glance` mode, when no `openMetricsQuery` callback is wired, or on
    /// formula-backed grids that have no single metric endpoint target.
    public static func resolveScope(
        for tile: ObserveStatusGridTile,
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
        for (key, value) in tile.drilldownLabels {
            mergedWhere[key] = value
        }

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

/// Concrete SwiftUI renderer for fleet health `status_grid` dashboard widgets.
@MainActor
public struct StatusGridWidgetView: View {
    public let title: String
    public let outcome: MetricWidgetOutcome<StatusGridWidgetPresentation>
    public let onSelectTile: ((ObserveStatusGridTile) -> Void)?

    public init(
        title: String,
        outcome: MetricWidgetOutcome<StatusGridWidgetPresentation>,
        onSelectTile: ((ObserveStatusGridTile) -> Void)? = nil
    ) {
        self.title = title
        self.outcome = outcome
        self.onSelectTile = onSelectTile
    }

    public var body: some View {
        MetricWidgetOutcomeView(outcome: outcome, emptySystemImage: "square.grid.2x2") { model in
            ObserveStatusGridView(
                model: model.gridModel,
                onSelectTile: model.supportsTileDrilldown ? onSelectTile : nil
            )
        }
    }
}
