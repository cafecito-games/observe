// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCanonicalCompiler {
    internal static func decodeRootJSONObject(from data: Data) throws -> [String: JSONValue] {
        let value: JSONValue
        do {
            value = try JSONDecoder().decode(JSONValue.self, from: data)
        } catch {
            throw DashboardEditError.invalidBaseline(
                message: "Malformed dashboard JSON: \(error.localizedDescription)"
            )
        }
        guard case .object(let rootObject) = value else {
            throw DashboardEditError.invalidBaseline(message: "Dashboard payload must be a JSON object.")
        }
        return rootObject
    }

    internal static func buildDraft(
        from document: DashboardDocument,
        rootObject: [String: JSONValue],
        matchingBaseline baseline: DashboardDocumentDraft?
    ) -> DashboardDocumentDraft {
        DashboardDocumentDraft(
            version: document.version,
            dashboard: document.dashboard,
            title: document.title,
            project: document.project,
            range: explicitNonEmptyString(in: rootObject, key: "range"),
            refresh: explicitNonEmptyString(in: rootObject, key: "refresh"),
            variables: buildVariables(from: document, rootObject: rootObject, baseline: baseline),
            glance: buildGlance(from: document.glance, rootObject: rootObject),
            queries: buildNamedQueries(from: document.queries, rootObject: rootObject, baseline: baseline),
            formulas: buildNamedFormulas(from: document.formulas, baseline: baseline),
            sections: buildSections(from: document.sections, rootObject: rootObject, baseline: baseline),
            rawObject: rootObject
        )
    }

    private static func buildVariables(
        from document: DashboardDocument,
        rootObject: [String: JSONValue],
        baseline: DashboardDocumentDraft?
    ) -> [DashboardVariableDraft] {
        let rawElements = rootObject["variables"]?.arrayValue ?? []
        var baselineIDsByName: [String: [UUID]] = [:]
        if let baseline {
            for variable in baseline.variables {
                baselineIDsByName[variable.name, default: []].append(variable.id)
            }
        }
        return document.variables.enumerated().map { index, variable in
            let rawObject = (index < rawElements.count ? rawElements[index].objectValue : nil) ?? [:]
            let reusedID: UUID
            if var queue = baselineIDsByName[variable.name], !queue.isEmpty {
                reusedID = queue.removeFirst()
                baselineIDsByName[variable.name] = queue
            } else {
                reusedID = UUID()
            }
            return DashboardVariableDraft(
                id: reusedID,
                name: variable.name,
                from: variable.from,
                values: variable.values,
                defaultValue: variable.defaultValue,
                rawObject: rawObject
            )
        }
    }

    private static func buildGlance(
        from glance: DashboardGlanceConfig?,
        rootObject: [String: JSONValue]
    ) -> DashboardGlanceDraft? {
        guard let glance else { return nil }
        return DashboardGlanceDraft(
            sections: glance.sections,
            dimAfter: glance.dimAfter,
            alertTakeover: glance.alertTakeover,
            rawObject: rootObject["glance"]?.objectValue ?? [:]
        )
    }

    private static func buildNamedQueries(
        from queries: [String: DashboardNamedQuery],
        rootObject: [String: JSONValue],
        baseline: DashboardDocumentDraft?
    ) -> [DashboardNamedQueryDraft] {
        let rawQueryMap = rootObject["queries"]?.objectValue ?? [:]
        let baselineIDsByName: [String: UUID] =
            baseline.map { Dictionary(uniqueKeysWithValues: $0.queries.map { ($0.name, $0.id) }) } ?? [:]

        return queries.keys.sorted().compactMap { name in
            guard let query = queries[name] else { return nil }
            return DashboardNamedQueryDraft(
                id: baselineIDsByName[name] ?? UUID(),
                name: name,
                project: query.project,
                source: query.source,
                metric: query.metric,
                search: query.search,
                levels: query.levels,
                whereFilters: query.whereFilters,
                groupBy: query.groupBy,
                top: query.top,
                aggregation: query.aggregation,
                step: query.step,
                range: query.range,
                rawObject: rawQueryMap[name]?.objectValue ?? [:]
            )
        }
    }

    private static func buildNamedFormulas(
        from formulas: [String: String],
        baseline: DashboardDocumentDraft?
    ) -> [DashboardNamedFormulaDraft] {
        let baselineIDsByName: [String: UUID] =
            baseline.map { Dictionary(uniqueKeysWithValues: $0.formulas.map { ($0.name, $0.id) }) } ?? [:]

        return formulas.keys.sorted().compactMap { name in
            guard let expression = formulas[name] else { return nil }
            return DashboardNamedFormulaDraft(
                id: baselineIDsByName[name] ?? UUID(),
                name: name,
                expression: expression
            )
        }
    }

    private static func buildSections(
        from sections: [DashboardSection],
        rootObject: [String: JSONValue],
        baseline: DashboardDocumentDraft?
    ) -> [DashboardSectionDraft] {
        let rawSections = rootObject["sections"]?.arrayValue ?? []
        let baselineSectionsByKey: [String: DashboardSectionDraft] =
            baseline.map {
                Dictionary(uniqueKeysWithValues: $0.sections.map { ($0.sectionID, $0) })
            } ?? [:]

        return sections.enumerated().map { sectionIndex, section in
            let rawSection = (sectionIndex < rawSections.count ? rawSections[sectionIndex].objectValue : nil) ?? [:]
            let baselineSection = baselineSectionsByKey[section.id]
            return DashboardSectionDraft(
                id: baselineSection?.id ?? UUID(),
                sectionID: section.id,
                title: section.title,
                collapsed: section.collapsed,
                rows: buildRows(from: section.rows, rawSection: rawSection, baselineSection: baselineSection),
                rawObject: rawSection
            )
        }
    }

    private static func buildRows(
        from rows: [DashboardRow],
        rawSection: [String: JSONValue],
        baselineSection: DashboardSectionDraft?
    ) -> [DashboardRowDraft] {
        let rawRows = rawSection["rows"]?.arrayValue ?? []
        return rows.enumerated().map { rowIndex, row in
            let rawRow = (rowIndex < rawRows.count ? rawRows[rowIndex].objectValue : nil) ?? [:]
            let baselineRow =
                baselineSection.flatMap { rowIndex < $0.rows.count ? $0.rows[rowIndex] : nil }
            return DashboardRowDraft(
                id: baselineRow?.id ?? UUID(),
                height: row.height,
                widgets: buildWidgets(from: row.widgets, rawRow: rawRow, baselineRow: baselineRow),
                rawObject: rawRow
            )
        }
    }

    private static func buildWidgets(
        from widgets: [DashboardWidget],
        rawRow: [String: JSONValue],
        baselineRow: DashboardRowDraft?
    ) -> [DashboardWidgetDraft] {
        let rawWidgets = rawRow["widgets"]?.arrayValue ?? []
        return widgets.enumerated().map { widgetIndex, widget in
            let rawWidget = (widgetIndex < rawWidgets.count ? rawWidgets[widgetIndex].objectValue : nil) ?? [:]
            let baselineWidget =
                baselineRow.flatMap { widgetIndex < $0.widgets.count ? $0.widgets[widgetIndex] : nil }
            let reusedID: UUID =
                (baselineWidget?.rawType == widget.rawType ? baselineWidget?.id : nil) ?? UUID()
            return buildWidgetDraft(from: widget, rawWidget: rawWidget, id: reusedID)
        }
    }

    private static func buildWidgetDraft(
        from widget: DashboardWidget,
        rawWidget: [String: JSONValue],
        id: UUID
    ) -> DashboardWidgetDraft {
        switch widget.kind {
        case .unsupported(let rawType, let rawObject):
            return DashboardWidgetDraft(
                id: id,
                kind: .unsupported(type: rawType),
                title: widget.title,
                span: widget.span,
                rawObject: rawWidget.isEmpty ? rawObject : rawWidget
            )
        case .known(let widgetType):
            return buildKnownWidgetDraft(widget, type: widgetType, rawWidget: rawWidget, id: id)
        }
    }

    private static func buildKnownWidgetDraft(
        _ widget: DashboardWidget,
        type widgetType: DashboardWidgetType,
        rawWidget: [String: JSONValue],
        id: UUID
    ) -> DashboardWidgetDraft {
        var draft = DashboardWidgetDraft(id: id, kind: .known(widgetType), rawObject: rawWidget)
        populateQueryAndVisualizationFields(of: &draft, from: widget, rawWidget: rawWidget)
        populateFilterFields(of: &draft, from: widget, rawWidget: rawWidget)
        return draft
    }

    private static func populateQueryAndVisualizationFields(
        of draft: inout DashboardWidgetDraft,
        from widget: DashboardWidget,
        rawWidget: [String: JSONValue]
    ) {
        (draft.title, draft.span, draft.project, draft.range) = (
            widget.title, widget.span, widget.project, widget.range
        )
        (draft.query, draft.formula, draft.source, draft.metric) = (
            widget.query, widget.formula, widget.source, widget.metric
        )
        (draft.whereFilters, draft.groupBy, draft.top, draft.heatmapMode) = (
            widget.whereFilters, widget.groupBy, widget.top, widget.heatmapMode
        )
        (draft.aggregation, draft.aggregationOrder, draft.aggregations) = (
            widget.aggregation, widget.aggregationOrder, widget.aggregations
        )
        (draft.step, draft.unit, draft.stackMode, draft.histogramMode) = (
            widget.step, widget.unit, widget.stackMode, widget.histogramMode
        )
        (draft.compare, draft.compareOffset, draft.compareDisplay, draft.trendPolarity) = (
            widget.compare, widget.compareOffset, widget.compareDisplay, widget.trendPolarity
        )
        (draft.target, draft.sparkline, draft.of, draft.style) = (
            widget.target, widget.sparkline, widget.of, widget.style
        )
        draft.colourBy = buildColourThresholds(widget.colourBy, rawWidget: rawWidget)
        draft.threshold = buildThresholdRule(widget.threshold, rawWidget: rawWidget)
        draft.annotations = buildAnnotations(widget.annotations, rawWidget: rawWidget)
        (draft.pieStyle, draft.showTotal, draft.pieLabels) = (widget.pieStyle, widget.showTotal, widget.pieLabels)
        (draft.treemapLabels, draft.treemapColour) = (widget.treemapLabels, widget.treemapColour)
        (draft.orientation, draft.barMode) = (widget.orientation, widget.barMode)
        (draft.categoryBy, draft.seriesBy) = (widget.categoryBy, widget.seriesBy)
        draft.stateMap = buildStateMap(widget.stateMap, rawWidget: rawWidget)
        (draft.freshness, draft.statusSort, draft.tileValues) = (widget.freshness, widget.statusSort, widget.tileValues)
        (draft.xQuery, draft.yQuery, draft.xLabel, draft.yLabel) = (
            widget.xQuery, widget.yQuery, widget.xLabel, widget.yLabel
        )
        (draft.xUnit, draft.yUnit, draft.maxPoints) = (widget.xUnit, widget.yUnit, widget.maxPoints)
        (draft.timeZone, draft.weekStart, draft.colourScale) = (widget.timeZone, widget.weekStart, widget.colourScale)
        draft.steps = buildFunnelSteps(widget.steps, rawWidget: rawWidget)
        draft.funnelLayout = widget.funnelLayout
        (draft.mapScope, draft.regionDimension) = (widget.mapScope, widget.regionDimension)
    }

    private static func populateFilterFields(
        of draft: inout DashboardWidgetDraft,
        from widget: DashboardWidget,
        rawWidget: [String: JSONValue]
    ) {
        (draft.ruleset, draft.states, draft.levels, draft.search) = (
            widget.ruleset, widget.states, widget.levels, widget.search
        )
        (draft.status, draft.level, draft.orderBy) = (widget.status, widget.level, widget.orderBy)
        (draft.service, draft.operation, draft.name) = (widget.service, widget.operation, widget.name)
        (draft.minimumDurationMilliseconds, draft.release, draft.environment, draft.limit) = (
            widget.minimumDurationMilliseconds, widget.release, widget.environment, widget.limit
        )
        draft.columns = buildTableColumns(widget.columns, rawWidget: rawWidget)
        draft.sort = buildTableSort(widget.sort, rawWidget: rawWidget)
        draft.markdown = widget.markdown
        draft.mermaid = widget.mermaid
        draft.bindings = buildDiagramBindings(widget.bindings, rawWidget: rawWidget)
    }

    private static func buildTableColumns(
        _ columns: [DashboardTableColumn],
        rawWidget: [String: JSONValue]
    ) -> [DashboardTableColumnDraft] {
        let rawColumns = rawWidget["columns"]?.arrayValue ?? []
        return columns.enumerated().map { index, column in
            let rawColumn = (index < rawColumns.count ? rawColumns[index].objectValue : nil) ?? [:]
            return DashboardTableColumnDraft(
                columnID: column.id,
                label: column.label,
                query: column.query,
                formula: column.formula,
                aggregation: column.aggregation,
                aggregationOrder: column.aggregationOrder,
                unit: column.unit,
                sparkline: column.sparkline,
                colourBy: buildColourThresholds(column.colourBy, rawWidget: rawColumn),
                rawObject: rawColumn
            )
        }
    }

    private static func buildTableSort(
        _ sort: DashboardTableSort?,
        rawWidget: [String: JSONValue]
    ) -> DashboardTableSortDraft? {
        sort.map {
            DashboardTableSortDraft(
                column: $0.column,
                direction: $0.direction,
                rawObject: rawWidget["sort"]?.objectValue ?? [:]
            )
        }
    }

    private static func buildColourThresholds(
        _ thresholds: DashboardColourThresholds?,
        rawWidget: [String: JSONValue]
    ) -> DashboardColourThresholdsDraft? {
        thresholds.map {
            DashboardColourThresholdsDraft(
                warnAbove: $0.warnAbove,
                criticalAbove: $0.criticalAbove,
                warnBelow: $0.warnBelow,
                criticalBelow: $0.criticalBelow,
                rawObject: rawWidget["colour_by"]?.objectValue ?? [:]
            )
        }
    }

    private static func buildThresholdRule(
        _ rule: DashboardThresholdRule?,
        rawWidget: [String: JSONValue]
    ) -> DashboardThresholdRuleDraft? {
        rule.map {
            DashboardThresholdRuleDraft(
                op: $0.op,
                value: $0.value,
                label: $0.label,
                rawObject: rawWidget["threshold"]?.objectValue ?? [:]
            )
        }
    }

    private static func buildDiagramBindings(
        _ bindings: [DashboardDiagramBinding],
        rawWidget: [String: JSONValue]
    ) -> [DashboardDiagramBindingDraft] {
        let rawElements = rawWidget["bindings"]?.arrayValue ?? []
        return bindings.enumerated().map { index, binding in
            let rawObject = (index < rawElements.count ? rawElements[index].objectValue : nil)
            return DashboardDiagramBindingDraft(
                target: binding.target,
                label: binding.label,
                query: binding.query,
                formula: binding.formula,
                aggregation: binding.aggregation,
                aggregationOrder: binding.aggregationOrder,
                unit: binding.unit,
                warnAbove: binding.warnAbove,
                criticalAbove: binding.criticalAbove,
                warnBelow: binding.warnBelow,
                criticalBelow: binding.criticalBelow,
                rawObject: rawObject
            )
        }
    }

    private static func buildStateMap(
        _ mappings: [DashboardStateMapping],
        rawWidget: [String: JSONValue]
    ) -> [DashboardStateMappingDraft] {
        let rawEntries = rawWidget["state_map"]?.arrayValue ?? []
        return mappings.enumerated().map { index, mapping in
            let rawEntry = (index < rawEntries.count ? rawEntries[index].objectValue : nil)
            return DashboardStateMappingDraft(
                label: mapping.label,
                tone: mapping.tone,
                value: mapping.value,
                min: mapping.min,
                max: mapping.max,
                rawObject: rawEntry
            )
        }
    }
    private static func buildFunnelSteps(
        _ steps: [DashboardFunnelStep],
        rawWidget: [String: JSONValue]
    ) -> [DashboardFunnelStepDraft] {
        let rawEntries = rawWidget["steps"]?.arrayValue ?? []
        return steps.enumerated().map { index, step in
            let rawEntry = (index < rawEntries.count ? rawEntries[index].objectValue : nil)
            return DashboardFunnelStepDraft(
                stepID: step.id,
                label: step.label,
                query: step.query,
                formula: step.formula,
                aggregation: step.aggregation,
                rawObject: rawEntry
            )
        }
    }
    private static func explicitNonEmptyString(
        in object: [String: JSONValue],
        key: String
    ) -> String? {
        guard case .string(let rawValue) = object[key] else {
            return nil
        }
        let trimmed = rawValue.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}
