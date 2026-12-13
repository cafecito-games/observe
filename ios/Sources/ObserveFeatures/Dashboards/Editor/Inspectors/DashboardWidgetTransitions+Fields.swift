// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Table-driven widget field inspector and clearer keeping transition cyclomatic complexity flat.
internal enum DashboardWidgetFieldCodec: Sendable {
    private struct FieldBinding: Sendable {
        let field: DashboardWidgetField
        let isPopulated: @Sendable (DashboardWidgetDraft) -> Bool
        let clear: @Sendable (inout DashboardKnownWidgetMutation) -> Void
    }

    private static let bindings: [FieldBinding] =
        headerAndQueryBindings + visualizationBindings + operationalAndNoteBindings

    static func populatedKnownFields(in widget: DashboardWidgetDraft) -> [DashboardWidgetField] {
        bindings.compactMap { binding in
            binding.isPopulated(widget) ? binding.field : nil
        }
    }

    static func clearDisallowedFields(
        in mutation: inout DashboardKnownWidgetMutation,
        keeping allowed: Set<DashboardWidgetField>
    ) {
        for binding in bindings where !allowed.contains(binding.field) {
            binding.clear(&mutation)
        }
    }

    static func rebuildWidget(
        _ existing: DashboardWidgetDraft,
        targetDescriptor: DashboardWidgetDescriptor,
        unknownFieldsPolicy: DashboardUnknownFieldsTransitionPolicy,
        queries: [DashboardNamedQueryDraft]
    ) -> DashboardWidgetDraft {
        let targetType = targetDescriptor.widgetType
        var rawObject: [String: JSONValue] =
            unknownFieldsPolicy == .preserveUnknown ? existing.rawObject : [:]
        if unknownFieldsPolicy == .discardUnknown {
            for key in DashboardEditKnownKeys.widget {
                if let value = existing.rawObject[key] {
                    rawObject[key] = value
                }
            }
        }
        rawObject["type"] = .string(targetType.rawValue)

        let base = copyDraft(existing, targetType: targetType, rawObject: rawObject)
        var mutation = DashboardKnownWidgetMutation(draft: base)
        clearDisallowedFields(in: &mutation, keeping: targetDescriptor.allSupportedFields)
        sanitizeTargetSemantics(
            in: &mutation,
            targetDescriptor: targetDescriptor,
            queries: queries
        )
        return mutation.draft
    }

    private static func copyDraft(
        _ existing: DashboardWidgetDraft,
        targetType: DashboardWidgetType,
        rawObject: [String: JSONValue]
    ) -> DashboardWidgetDraft {
        existing.copyWith(id: existing.id, kind: .known(targetType), rawObject: rawObject)
    }

    private static func sanitizeTargetSemantics(
        in mutation: inout DashboardKnownWidgetMutation,
        targetDescriptor: DashboardWidgetDescriptor,
        queries: [DashboardNamedQueryDraft]
    ) {
        if let agg = mutation.widget.aggregation {
            let allowedAggs = targetDescriptor.aggregationPolicy.allowedSingleAggregations
            if !allowedAggs.contains(agg) {
                mutation.setAggregation(nil)
            }
        }
        if let queryName = mutation.widget.query {
            let namedQuery = queries.first { $0.name == queryName }
            if let namedQuery, !targetDescriptor.namedQueryFilter.accepts(namedQuery) {
                mutation.setQuery(nil)
            }
        }
        if let source = mutation.widget.source {
            let sourceMode: DashboardWidgetInputMode = source == .logs ? .inlineLogs : .inlineMetrics
            if !targetDescriptor.supportedInputModes.contains(sourceMode) {
                mutation.setSource(nil)
            }
        }
        if targetDescriptor.widgetType == .stat, let compare = mutation.widget.compare, compare != .previousWindow {
            mutation.setCompare(nil)
        }
        seedRequiredTargetDefaults(in: &mutation, targetType: targetDescriptor.widgetType)
    }

    private static func seedRequiredTargetDefaults(
        in mutation: inout DashboardKnownWidgetMutation,
        targetType: DashboardWidgetType
    ) {
        switch targetType {
        case .note:
            let trimmed = mutation.widget.markdown?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if trimmed.isEmpty {
                mutation.setMarkdown(DashboardEditSession.starterNoteMarkdown)
            }
        case .diagram:
            let trimmed = mutation.widget.mermaid?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if trimmed.isEmpty {
                mutation.setMermaid(DashboardWidgetSeedFactory.defaultDiagramMermaid)
            }
        case .stateTimeline:
            if mutation.widget.stateMap.isEmpty {
                _ = try? mutation.setStateMap(DashboardStateMappingDraft.starterMappings)
            }
        default:
            break
        }
    }

    private static let headerAndQueryBindings: [FieldBinding] = [
        FieldBinding(field: .title, isPopulated: { $0.title != nil }, clear: { $0.setTitle(nil) }),
        FieldBinding(field: .span, isPopulated: { $0.span != nil }, clear: { _ = try? $0.setSpan(nil) }),
        FieldBinding(field: .project, isPopulated: { $0.project != nil }, clear: { $0.setProject(nil) }),
        FieldBinding(field: .range, isPopulated: { $0.range != nil }, clear: { $0.setRange(nil) }),
        FieldBinding(field: .query, isPopulated: { $0.query != nil }, clear: { $0.setQuery(nil) }),
        FieldBinding(field: .formula, isPopulated: { $0.formula != nil }, clear: { $0.setFormula(nil) }),
        FieldBinding(field: .source, isPopulated: { $0.source != nil }, clear: { $0.setSource(nil) }),
        FieldBinding(field: .metric, isPopulated: { $0.metric != nil }, clear: { $0.setMetric(nil) }),
        FieldBinding(
            field: .whereFilters,
            isPopulated: { !$0.whereFilters.isEmpty },
            clear: { $0.setWhereFilters([:]) }
        ),
        FieldBinding(field: .groupBy, isPopulated: { !$0.groupBy.isEmpty }, clear: { $0.setGroupBy([]) }),
        FieldBinding(field: .top, isPopulated: { $0.top != nil }, clear: { _ = try? $0.setTop(nil) }),
    ]
}

extension DashboardWidgetFieldCodec {
    private static let visualizationBindings: [FieldBinding] = [
        FieldBinding(
            field: .heatmapMode,
            isPopulated: { $0.heatmapMode != nil },
            clear: { $0.setHeatmapMode(nil) }
        ),
        FieldBinding(
            field: .aggregation,
            isPopulated: { $0.aggregation != nil },
            clear: { $0.setAggregation(nil) }
        ),
        FieldBinding(
            field: .aggregationOrder,
            isPopulated: { $0.aggregationOrder != nil },
            clear: { $0.setAggregationOrder(nil) }
        ),
        FieldBinding(
            field: .aggregations,
            isPopulated: { !$0.aggregations.isEmpty },
            clear: { $0.setAggregations([]) }
        ),
        FieldBinding(field: .step, isPopulated: { $0.step != nil }, clear: { $0.setStep(nil) }),
        FieldBinding(field: .unit, isPopulated: { $0.unit != nil }, clear: { $0.setUnit(nil) }),
        FieldBinding(field: .stackMode, isPopulated: { $0.stackMode != nil }, clear: { $0.setStackMode(nil) }),
        FieldBinding(
            field: .histogramMode,
            isPopulated: { $0.histogramMode != nil },
            clear: { $0.setHistogramMode(nil) }
        ),
        FieldBinding(field: .compare, isPopulated: { $0.compare != nil }, clear: { $0.setCompare(nil) }),
        FieldBinding(
            field: .compareOffset,
            isPopulated: { $0.compareOffset != nil },
            clear: { $0.setCompareOffset(nil) }
        ),
        FieldBinding(
            field: .compareDisplay,
            isPopulated: { $0.compareDisplay != nil },
            clear: { $0.setCompareDisplay(nil) }
        ),
        FieldBinding(
            field: .trendPolarity,
            isPopulated: { $0.trendPolarity != nil },
            clear: { $0.setTrendPolarity(nil) }
        ),
        FieldBinding(
            field: .target,
            isPopulated: { $0.target != nil },
            clear: { _ = try? $0.setTarget(nil) }
        ),
        FieldBinding(field: .sparkline, isPopulated: { $0.sparkline }, clear: { $0.setSparkline(false) }),
        FieldBinding(
            field: .colourBy,
            isPopulated: { $0.colourBy != nil },
            clear: { _ = try? $0.setColourBy(nil) }
        ),
        FieldBinding(
            field: .threshold,
            isPopulated: { $0.threshold != nil },
            clear: { _ = try? $0.setThreshold(nil) }
        ),
        FieldBinding(
            field: .annotations,
            isPopulated: { !$0.annotations.isEmpty },
            clear: { _ = try? $0.setAnnotations([]) }
        ),
        FieldBinding(field: .of, isPopulated: { $0.of != nil }, clear: { _ = try? $0.setOf(nil) }),
        FieldBinding(field: .style, isPopulated: { $0.style != nil }, clear: { $0.setStyle(nil) }),
        FieldBinding(field: .pieStyle, isPopulated: { $0.pieStyle != nil }, clear: { $0.setPieStyle(nil) }),
        FieldBinding(field: .showTotal, isPopulated: { $0.showTotal }, clear: { $0.setShowTotal(false) }),
        FieldBinding(field: .pieLabels, isPopulated: { $0.pieLabels != nil }, clear: { $0.setPieLabels(nil) }),
        FieldBinding(
            field: .treemapLabels,
            isPopulated: { $0.treemapLabels != nil },
            clear: { $0.setTreemapLabels(nil) }
        ),
        FieldBinding(
            field: .treemapColour,
            isPopulated: { $0.treemapColour != nil },
            clear: { $0.setTreemapColour(nil) }
        ),
        FieldBinding(
            field: .orientation,
            isPopulated: { $0.orientation != nil },
            clear: { $0.setOrientation(nil) }
        ),
        FieldBinding(
            field: .barMode,
            isPopulated: { $0.barMode != nil },
            clear: { $0.setBarMode(nil) }
        ),
        FieldBinding(
            field: .categoryBy,
            isPopulated: { $0.categoryBy != nil },
            clear: { $0.setCategoryBy(nil) }
        ),
        FieldBinding(
            field: .seriesBy,
            isPopulated: { $0.seriesBy != nil },
            clear: { $0.setSeriesBy(nil) }
        ),
        FieldBinding(
            field: .stateMap,
            isPopulated: { !$0.stateMap.isEmpty },
            clear: { _ = try? $0.setStateMap([]) }
        ),
        FieldBinding(field: .freshness, isPopulated: { $0.freshness != nil }, clear: { $0.setFreshness(nil) }),
        FieldBinding(field: .statusSort, isPopulated: { $0.statusSort != nil }, clear: { $0.setStatusSort(nil) }),
        FieldBinding(field: .tileValues, isPopulated: { $0.tileValues }, clear: { $0.setTileValues(false) }),
        FieldBinding(field: .xQuery, isPopulated: { $0.xQuery != nil }, clear: { $0.setXQuery(nil) }),
        FieldBinding(field: .yQuery, isPopulated: { $0.yQuery != nil }, clear: { $0.setYQuery(nil) }),
        FieldBinding(field: .xLabel, isPopulated: { $0.xLabel != nil }, clear: { $0.setXLabel(nil) }),
        FieldBinding(field: .yLabel, isPopulated: { $0.yLabel != nil }, clear: { $0.setYLabel(nil) }),
        FieldBinding(field: .xUnit, isPopulated: { $0.xUnit != nil }, clear: { $0.setXUnit(nil) }),
        FieldBinding(field: .yUnit, isPopulated: { $0.yUnit != nil }, clear: { $0.setYUnit(nil) }),
        FieldBinding(
            field: .maxPoints,
            isPopulated: { $0.maxPoints != nil },
            clear: { _ = try? $0.setMaxPoints(nil) }
        ),
        FieldBinding(field: .timeZone, isPopulated: { $0.timeZone != nil }, clear: { $0.setTimeZone(nil) }),
        FieldBinding(field: .weekStart, isPopulated: { $0.weekStart != nil }, clear: { $0.setWeekStart(nil) }),
        FieldBinding(field: .colourScale, isPopulated: { $0.colourScale != nil }, clear: { $0.setColourScale(nil) }),
        FieldBinding(
            field: .steps,
            isPopulated: { !$0.steps.isEmpty },
            clear: { _ = try? $0.setSteps([]) }
        ),
        FieldBinding(
            field: .funnelLayout,
            isPopulated: { $0.funnelLayout != nil },
            clear: { $0.setFunnelLayout(nil) }
        ),
        FieldBinding(field: .mapScope, isPopulated: { $0.mapScope != nil }, clear: { $0.setMapScope(nil) }),
        FieldBinding(
            field: .regionDimension,
            isPopulated: { $0.regionDimension != nil },
            clear: { $0.setRegionDimension(nil) }
        ),
    ]
}

extension DashboardWidgetFieldCodec {
    private static let operationalAndNoteBindings: [FieldBinding] = [
        FieldBinding(field: .ruleset, isPopulated: { $0.ruleset != nil }, clear: { $0.setRuleset(nil) }),
        FieldBinding(field: .states, isPopulated: { !$0.states.isEmpty }, clear: { $0.setStates([]) }),
        FieldBinding(field: .levels, isPopulated: { !$0.levels.isEmpty }, clear: { $0.setLevels([]) }),
        FieldBinding(field: .search, isPopulated: { $0.search != nil }, clear: { $0.setSearch(nil) }),
        FieldBinding(field: .status, isPopulated: { $0.status != nil }, clear: { $0.setStatus(nil) }),
        FieldBinding(field: .level, isPopulated: { $0.level != nil }, clear: { $0.setLevel(nil) }),
        FieldBinding(field: .orderBy, isPopulated: { $0.orderBy != nil }, clear: { $0.setOrderBy(nil) }),
        FieldBinding(field: .service, isPopulated: { $0.service != nil }, clear: { $0.setService(nil) }),
        FieldBinding(field: .operation, isPopulated: { $0.operation != nil }, clear: { $0.setOperation(nil) }),
        FieldBinding(field: .name, isPopulated: { $0.name != nil }, clear: { $0.setName(nil) }),
        FieldBinding(
            field: .minimumDurationMilliseconds,
            isPopulated: { $0.minimumDurationMilliseconds != nil },
            clear: { _ = try? $0.setMinimumDurationMilliseconds(nil) }
        ),
        FieldBinding(field: .release, isPopulated: { $0.release != nil }, clear: { $0.setRelease(nil) }),
        FieldBinding(
            field: .environment,
            isPopulated: { $0.environment != nil },
            clear: { $0.setEnvironment(nil) }
        ),
        FieldBinding(field: .limit, isPopulated: { $0.limit != nil }, clear: { _ = try? $0.setLimit(nil) }),
        FieldBinding(
            field: .columns,
            isPopulated: { !$0.columns.isEmpty },
            clear: { _ = try? $0.setColumns([]) }
        ),
        FieldBinding(field: .sort, isPopulated: { $0.sort != nil }, clear: { _ = try? $0.setSort(nil) }),
        FieldBinding(field: .markdown, isPopulated: { $0.markdown != nil }, clear: { $0.setMarkdown(nil) }),
        FieldBinding(field: .mermaid, isPopulated: { $0.mermaid != nil }, clear: { $0.setMermaid(nil) }),
        FieldBinding(
            field: .bindings,
            isPopulated: { !$0.bindings.isEmpty },
            clear: { _ = try? $0.setBindings([]) }
        ),
    ]
}
