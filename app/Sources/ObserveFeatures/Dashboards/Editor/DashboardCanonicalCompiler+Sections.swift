// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardCanonicalCompiler {
    internal struct CompiledSections {
        let sectionValues: [JSONValue]
        let sectionIndicesByID: [UUID: Int]
        let rowPositionsByID: [UUID: DashboardRowPosition]
        let widgetPositionsByID: [UUID: DashboardWidgetPosition]
    }

    internal static func compileSections(
        from draft: DashboardDocumentDraft
    ) throws -> CompiledSections {
        guard !draft.sections.isEmpty else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .board(field: "sections"),
                reason: "dashboard must contain at least one section."
            )
        }
        var seenSectionIDs: Set<String> = []
        var sectionValues: [JSONValue] = []
        sectionValues.reserveCapacity(draft.sections.count)
        var sectionIndicesByID: [UUID: Int] = [:]
        var rowPositionsByID: [UUID: DashboardRowPosition] = [:]
        var widgetPositionsByID: [UUID: DashboardWidgetPosition] = [:]

        for (sectionIndex, section) in draft.sections.enumerated() {
            let value = try compileSection(
                section,
                sectionIndex: sectionIndex,
                seenSectionIDs: &seenSectionIDs,
                rowPositionsByID: &rowPositionsByID,
                widgetPositionsByID: &widgetPositionsByID
            )
            sectionIndicesByID[section.id] = sectionIndex
            sectionValues.append(value)
        }

        return CompiledSections(
            sectionValues: sectionValues,
            sectionIndicesByID: sectionIndicesByID,
            rowPositionsByID: rowPositionsByID,
            widgetPositionsByID: widgetPositionsByID
        )
    }

    private static func compileSection(
        _ section: DashboardSectionDraft,
        sectionIndex: Int,
        seenSectionIDs: inout Set<String>,
        rowPositionsByID: inout [UUID: DashboardRowPosition],
        widgetPositionsByID: inout [UUID: DashboardWidgetPosition]
    ) throws -> JSONValue {
        let sectionKey = try DashboardEditValidation.requireIdentifier(
            section.sectionID,
            entity: .section(id: section.id, sectionID: section.sectionID, field: "id")
        )
        guard seenSectionIDs.insert(sectionKey).inserted else {
            throw DashboardEditError.duplicateIdentifier(
                entity: .section(id: section.id, sectionID: sectionKey, field: "id"),
                identifier: sectionKey
            )
        }
        let sectionTitle = try DashboardEditValidation.requireNonEmptyString(
            section.title,
            entity: .section(id: section.id, sectionID: sectionKey, field: "title")
        )
        guard !section.rows.isEmpty else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .section(id: section.id, sectionID: sectionKey, field: "rows"),
                reason: "section '\(sectionKey)' must contain at least one row."
            )
        }

        var compiledRows: [JSONValue] = []
        compiledRows.reserveCapacity(section.rows.count)
        for (rowIndex, row) in section.rows.enumerated() {
            let rowValue = try compileRow(
                row,
                sectionKey: sectionKey,
                rowIndex: rowIndex,
                widgetPositionsByID: &widgetPositionsByID
            )
            rowPositionsByID[row.id] = DashboardRowPosition(sectionID: sectionKey, rowIndex: rowIndex)
            compiledRows.append(rowValue)
        }

        var sectionObject = section.rawObject
        sectionObject["id"] = .string(sectionKey)
        setTrimmedPreservingRaw("title", semanticValue: sectionTitle, in: &sectionObject)
        sectionObject["rows"] = .array(compiledRows)
        try DashboardEditValidation.validateFiniteNumbers(
            in: .object(sectionObject),
            entity: .section(id: section.id, sectionID: sectionKey, field: nil),
            path: "sections[\(sectionIndex)]"
        )
        return .object(sectionObject)
    }

    private static func compileRow(
        _ row: DashboardRowDraft,
        sectionKey: String,
        rowIndex: Int,
        widgetPositionsByID: inout [UUID: DashboardWidgetPosition]
    ) throws -> JSONValue {
        guard !row.widgets.isEmpty else {
            throw DashboardEditError.structuralInvariantViolation(
                entity: .row(id: row.id, sectionID: sectionKey, rowIndex: rowIndex, field: "widgets"),
                reason: "row must contain at least one widget."
            )
        }
        var compiledWidgets: [JSONValue] = []
        compiledWidgets.reserveCapacity(row.widgets.count)
        for (widgetIndex, widget) in row.widgets.enumerated() {
            let widgetObject = try compileWidget(widget)
            widgetPositionsByID[widget.id] = DashboardWidgetPosition(
                sectionID: sectionKey,
                rowIndex: rowIndex,
                widgetIndex: widgetIndex
            )
            compiledWidgets.append(.object(widgetObject))
        }
        var rowObject = row.rawObject
        setTrimmedPreservingRaw("height", semanticValue: row.height.rawValue, in: &rowObject)
        rowObject["widgets"] = .array(compiledWidgets)
        try DashboardEditValidation.validateFiniteNumbers(
            in: .object(rowObject),
            entity: .row(id: row.id, sectionID: sectionKey, rowIndex: rowIndex, field: nil),
            path: "rows[\(rowIndex)]"
        )
        return .object(rowObject)
    }

    internal static func compileWidget(
        _ widget: DashboardWidgetDraft
    ) throws -> [String: JSONValue] {
        let widgetEntity = DashboardEditEntityRef.widget(
            id: widget.id,
            rawType: widget.rawType,
            field: nil
        )
        if widget.isUnsupported {
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(widget.rawObject),
                entity: widgetEntity,
                path: ""
            )
            return widget.rawObject
        }
        try validateKnownWidgetNumericFields(widget)

        var object = widget.rawObject
        setTrimmedPreservingRaw("type", semanticValue: widget.rawType, in: &object)
        try attachValidatedNestedWidgetObjects(widget, into: &object)
        try DashboardEditValidation.validateFiniteNumbers(
            in: .object(object),
            entity: widgetEntity,
            path: ""
        )
        return object
    }

    private static func validateKnownWidgetNumericFields(_ widget: DashboardWidgetDraft) throws {
        if let span = widget.span, !(1...DashboardDocument.rowColumns).contains(span) {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "span"),
                reason: "must be between 1 and \(DashboardDocument.rowColumns) (got \(span))."
            )
        }
        if let top = widget.top, top < 0 {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "top"),
                reason: "must be non-negative (got \(top))."
            )
        }
        if let limit = widget.limit, limit < 0 {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "limit"),
                reason: "must be non-negative (got \(limit))."
            )
        }
        try validatePositiveFiniteWidgetField(widget.of, field: "of", widget: widget)
        try validatePositiveFiniteWidgetField(widget.target, field: "target", widget: widget)
        if let maxPoints = widget.maxPoints, !(1...DashboardWidget.maxScatterPoints).contains(maxPoints) {
            throw DashboardEditError.invalidFieldValue(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "max_points"),
                reason: "must be between 1 and \(DashboardWidget.maxScatterPoints) (got \(maxPoints))."
            )
        }
        if let minDuration = widget.minimumDurationMilliseconds {
            _ = try DashboardEditValidation.requireFiniteDouble(
                minDuration,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "min_ms"),
                path: "min_ms"
            )
            guard minDuration >= 0 else {
                throw DashboardEditError.invalidFieldValue(
                    entity: .widget(id: widget.id, rawType: widget.rawType, field: "min_ms"),
                    reason: "must be a non-negative finite number."
                )
            }
        }
    }

    private static func validatePositiveFiniteWidgetField(
        _ value: Double?,
        field: String,
        widget: DashboardWidgetDraft
    ) throws {
        guard let value else { return }
        let entity: DashboardEditEntityRef = .widget(id: widget.id, rawType: widget.rawType, field: field)
        _ = try DashboardEditValidation.requireFiniteDouble(value, entity: entity, path: field)
        guard value > 0 else {
            throw DashboardEditError.invalidFieldValue(
                entity: entity,
                reason: "must be a positive finite number."
            )
        }
    }

    private static func attachValidatedNestedWidgetObjects(
        _ widget: DashboardWidgetDraft,
        into object: inout [String: JSONValue]
    ) throws {
        if let colourBy = widget.colourBy {
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(colourBy.rawObject),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "colour_by"),
                path: "colour_by"
            )
            object["colour_by"] = .object(colourBy.rawObject)
        }
        if let threshold = widget.threshold {
            _ = try DashboardEditValidation.requireFiniteDouble(
                threshold.value,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "threshold.value"),
                path: "threshold.value"
            )
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(threshold.rawObject),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "threshold"),
                path: "threshold"
            )
            object["threshold"] = .object(threshold.rawObject)
        }
        if !widget.annotations.isEmpty {
            object["annotations"] = .array(try compileValidatedAnnotations(widget))
        } else {
            object.removeValue(forKey: "annotations")
        }
        if !widget.bindings.isEmpty {
            object["bindings"] = .array(try compileValidatedDiagramBindings(widget))
        }
        if !widget.stateMap.isEmpty {
            object["state_map"] = .array(try compileValidatedStateMap(widget))
        }
        if !widget.steps.isEmpty {
            object["steps"] = .array(try compileValidatedFunnelSteps(widget))
        }
        if !widget.columns.isEmpty {
            object["columns"] = .array(try compileValidatedTableColumns(widget))
        }
        if let sort = widget.sort {
            let compiled = sort.compiledJSONObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(compiled),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "sort"),
                path: "sort"
            )
            object["sort"] = .object(compiled)
        }
    }

    private static func compileValidatedDiagramBindings(_ widget: DashboardWidgetDraft) throws -> [JSONValue] {
        var compiledBindings: [JSONValue] = []
        compiledBindings.reserveCapacity(widget.bindings.count)
        for (index, binding) in widget.bindings.enumerated() {
            let bindingObject = binding.synchronizedRawObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(bindingObject),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "bindings[\(index)]"),
                path: "bindings[\(index)]"
            )
            compiledBindings.append(.object(bindingObject))
        }
        return compiledBindings
    }

    private static func compileValidatedAnnotations(_ widget: DashboardWidgetDraft) throws -> [JSONValue] {
        var compiledAnnotations: [JSONValue] = []
        compiledAnnotations.reserveCapacity(widget.annotations.count)
        for (index, annotation) in widget.annotations.enumerated() {
            if let limit = annotation.limit, !(0...DashboardWidgetAnnotation.maxLimit).contains(limit) {
                throw DashboardEditError.invalidFieldValue(
                    entity: .widget(
                        id: widget.id,
                        rawType: widget.rawType,
                        field: "annotations[\(index)].limit"
                    ),
                    reason:
                        "must be between 0 and \(DashboardWidgetAnnotation.maxLimit) (got \(limit))."
                )
            }
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(annotation.rawObject),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "annotations[\(index)]"),
                path: "annotations[\(index)]"
            )
            compiledAnnotations.append(.object(annotation.rawObject))
        }
        return compiledAnnotations
    }

    private static func compileValidatedTableColumns(_ widget: DashboardWidgetDraft) throws -> [JSONValue] {
        var compiledColumns: [JSONValue] = []
        compiledColumns.reserveCapacity(widget.columns.count)
        for (index, column) in widget.columns.enumerated() {
            let compiled = column.compiledJSONObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(compiled),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "columns[\(index)]"),
                path: "columns[\(index)]"
            )
            compiledColumns.append(.object(compiled))
        }
        return compiledColumns
    }

    private static func compileValidatedStateMap(_ widget: DashboardWidgetDraft) throws -> [JSONValue] {
        var compiledEntries: [JSONValue] = []
        compiledEntries.reserveCapacity(widget.stateMap.count)
        for (index, entry) in widget.stateMap.enumerated() {
            let prefix = "state_map[\(index)]"
            let bounds: [(String, Double?)] = [
                ("\(prefix).value", entry.value),
                ("\(prefix).min", entry.min),
                ("\(prefix).max", entry.max),
            ]
            for (fieldPath, number) in bounds {
                if let number {
                    _ = try DashboardEditValidation.requireFiniteDouble(
                        number,
                        entity: .widget(id: widget.id, rawType: widget.rawType, field: fieldPath),
                        path: fieldPath
                    )
                }
            }
            let entryRaw = entry.compiledRawObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(entryRaw),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: prefix),
                path: prefix
            )
            compiledEntries.append(.object(entryRaw))
        }
        return compiledEntries
    }

    private static func compileValidatedFunnelSteps(_ widget: DashboardWidgetDraft) throws -> [JSONValue] {
        var compiledSteps: [JSONValue] = []
        compiledSteps.reserveCapacity(widget.steps.count)
        for (index, step) in widget.steps.enumerated() {
            let prefix = "steps[\(index)]"
            let stepRaw = step.compiledRawObject()
            try DashboardEditValidation.validateFiniteNumbers(
                in: .object(stepRaw),
                entity: .widget(id: widget.id, rawType: widget.rawType, field: prefix),
                path: prefix
            )
            compiledSteps.append(.object(stepRaw))
        }
        return compiledSteps
    }
}
