// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDraft {
    public func duplicateWithFreshIdentity(newID: UUID = UUID()) -> DashboardWidgetDraft {
        var copy = copyWith(id: newID, kind: kind, rawObject: rawObject)
        copy.bindings = bindings.map { $0.duplicateWithFreshIdentity() }
        copy.columns = columns.map { $0.duplicateWithFreshIdentity() }
        copy.annotations = annotations.map { $0.duplicateWithFreshIdentity() }
        copy.steps = steps.map { $0.duplicateWithFreshIdentity() }
        return copy
    }

    internal func copyWith(
        id: UUID,
        kind: DashboardWidgetDraftKind,
        rawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        var copy = DashboardWidgetDraft(id: id, kind: kind, rawObject: rawObject)
        copy.copyQueryAndVisualizationFields(from: self)
        copy.copyFilterFields(from: self)
        return copy
    }

    private mutating func copyQueryAndVisualizationFields(from source: DashboardWidgetDraft) {
        (title, span, project, range) = (source.title, source.span, source.project, source.range)
        (query, formula, self.source, metric) = (source.query, source.formula, source.source, source.metric)
        (whereFilters, groupBy, top, heatmapMode) = (
            source.whereFilters, source.groupBy, source.top, source.heatmapMode
        )
        (aggregation, aggregationOrder, aggregations) = (
            source.aggregation, source.aggregationOrder, source.aggregations
        )
        (step, unit, stackMode, histogramMode) = (source.step, source.unit, source.stackMode, source.histogramMode)
        (compare, compareOffset, compareDisplay, trendPolarity) = (
            source.compare, source.compareOffset, source.compareDisplay, source.trendPolarity
        )
        (target, sparkline, colourBy, threshold) = (source.target, source.sparkline, source.colourBy, source.threshold)
        annotations = source.annotations
        (of, style, pieStyle, showTotal) = (source.of, source.style, source.pieStyle, source.showTotal)
        (pieLabels, treemapLabels, treemapColour) = (source.pieLabels, source.treemapLabels, source.treemapColour)
        (orientation, barMode, categoryBy, seriesBy) = (
            source.orientation, source.barMode, source.categoryBy, source.seriesBy
        )
        (stateMap, freshness, statusSort, tileValues) = (
            source.stateMap, source.freshness, source.statusSort, source.tileValues
        )
        (xQuery, yQuery, xLabel, yLabel) = (source.xQuery, source.yQuery, source.xLabel, source.yLabel)
        (xUnit, yUnit, maxPoints) = (source.xUnit, source.yUnit, source.maxPoints)
        (timeZone, weekStart, colourScale) = (source.timeZone, source.weekStart, source.colourScale)
        (steps, funnelLayout) = (source.steps, source.funnelLayout)
        (mapScope, regionDimension) = (source.mapScope, source.regionDimension)
    }

    private mutating func copyFilterFields(from source: DashboardWidgetDraft) {
        (ruleset, states, levels, search) = (source.ruleset, source.states, source.levels, source.search)
        (status, level, orderBy) = (source.status, source.level, source.orderBy)
        (service, operation, name) = (source.service, source.operation, source.name)
        (minimumDurationMilliseconds, release, environment, limit) = (
            source.minimumDurationMilliseconds, source.release, source.environment, source.limit
        )
        (columns, sort) = (source.columns, source.sort)
        (markdown, mermaid, bindings) = (source.markdown, source.mermaid, source.bindings)
    }
}
