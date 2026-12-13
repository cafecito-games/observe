// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardInspectorReferenceIndex {
    internal struct IndexAccumulator {
        let queryNames: Set<String>
        let formulaNames: Set<String>
        var variableRefs: [String: [DashboardReferenceOccurrence]] = [:]
        var queryRefs: [String: [DashboardReferenceOccurrence]] = [:]
        var formulaRefs: [String: [DashboardReferenceOccurrence]] = [:]
        var queryFormulaUsers: Set<String> = []
        var unparsableFormulas: [DashboardUnparsableFormulaLocation] = []
        var unknownWarnings: [DashboardUnknownObjectWarning] = []

        mutating func indexBoard(_ draft: DashboardDocumentDraft) {
            if let project = draft.project {
                recordVariableRefs(
                    in: project,
                    entity: .board(field: "project"),
                    displayTitle: "Board",
                    field: "project"
                )
            }
            recordUnknownFields(draft.unknownFields, entity: .board(field: nil), ownerLabel: "Board")
            if let glance = draft.glance {
                recordUnknownFields(
                    glance.unknownFields,
                    entity: .glance(field: nil),
                    ownerLabel: "Glance configuration"
                )
            }
            for variable in draft.variables {
                recordUnknownFields(
                    variable.unknownFields,
                    entity: .variable(id: variable.id, name: variable.name, field: nil),
                    ownerLabel: "Variable '\(variable.name)'"
                )
            }
        }

        mutating func indexNamedQueries(_ draft: DashboardDocumentDraft) {
            for query in draft.queries.sorted(by: { $0.name < $1.name }) {
                let label = "Query '\(query.name)'"
                if let project = query.project {
                    recordVariableRefs(
                        in: project,
                        entity: .namedQuery(id: query.id, name: query.name, field: "project"),
                        displayTitle: label,
                        field: "project"
                    )
                }
                if let search = query.search {
                    recordVariableRefs(
                        in: search,
                        entity: .namedQuery(id: query.id, name: query.name, field: "q"),
                        displayTitle: label,
                        field: "q"
                    )
                }
                for key in query.whereFilters.keys.sorted() {
                    if let value = query.whereFilters[key] {
                        recordVariableRefs(
                            in: value,
                            entity: .namedQuery(id: query.id, name: query.name, field: "where.\(key)"),
                            displayTitle: label,
                            field: "where.\(key)"
                        )
                    }
                }
                recordUnknownFields(
                    query.unknownFields,
                    entity: .namedQuery(id: query.id, name: query.name, field: nil),
                    ownerLabel: label
                )
            }
        }

        mutating func indexNamedFormulas(_ draft: DashboardDocumentDraft) {
            for formula in draft.formulas.sorted(by: { $0.name < $1.name }) {
                let entity = DashboardEditEntityRef.namedFormula(
                    id: formula.id,
                    name: formula.name,
                    field: "expression"
                )
                indexFormulaExpression(
                    formula.expression,
                    entity: entity,
                    displayTitle: "Formula '\(formula.name)'",
                    field: "expression"
                )
            }
        }

        mutating func indexSectionsAndWidgets(_ draft: DashboardDocumentDraft) {
            for section in draft.sections {
                recordUnknownFields(
                    section.unknownFields,
                    entity: .section(id: section.id, sectionID: section.sectionID, field: nil),
                    ownerLabel: "Section '\(section.title)'"
                )
                for (rowIndex, row) in section.rows.enumerated() {
                    recordUnknownFields(
                        row.unknownFields,
                        entity: .row(id: row.id, sectionID: section.sectionID, rowIndex: rowIndex, field: nil),
                        ownerLabel: "Row \(rowIndex + 1) in '\(section.title)'"
                    )
                    for widget in row.widgets {
                        indexWidget(widget)
                    }
                }
            }
        }

        private mutating func indexWidget(_ widget: DashboardWidgetDraft) {
            let label = widgetDisplayLabel(widget)
            if widget.isUnsupported {
                let message =
                    "Unsupported widget \(label) ('\(widget.rawType)') may contain uninspectable "
                    + "references and will not be modified."
                unknownWarnings.append(
                    DashboardUnknownObjectWarning(
                        entity: .widget(id: widget.id, rawType: widget.rawType, field: nil),
                        description: message
                    )
                )
                return
            }

            recordUnknownFields(
                widget.unknownFields,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: nil),
                ownerLabel: "Widget \(label)"
            )
            indexTableUnknownFields(widget, label: label)
            indexWidgetAnnotationUnknownFields(widget, label: label)
            indexWidgetVariableFields(widget, label: label)
            indexWidgetDataSourceRefs(widget, label: label)
        }

        private mutating func indexWidgetVariableFields(_ widget: DashboardWidgetDraft, label: String) {
            let fields: [(String, String?)] = [
                ("project", widget.project), ("service", widget.service), ("release", widget.release),
                ("env", widget.environment), ("op", widget.operation), ("name", widget.name),
                ("q", widget.search), ("ruleset", widget.ruleset),
            ]
            for (field, rawValue) in fields {
                if let rawValue {
                    recordVariableRefs(
                        in: rawValue,
                        entity: .widget(id: widget.id, rawType: widget.rawType, field: field),
                        displayTitle: "Widget \(label)",
                        field: field
                    )
                }
            }
            for key in widget.whereFilters.keys.sorted() {
                if let value = widget.whereFilters[key] {
                    recordVariableRefs(
                        in: value,
                        entity: .widget(id: widget.id, rawType: widget.rawType, field: "where.\(key)"),
                        displayTitle: "Widget \(label)",
                        field: "where.\(key)"
                    )
                }
            }
        }

        private mutating func indexWidgetDataSourceRefs(_ widget: DashboardWidgetDraft, label: String) {
            let queryFields: [(String, String?)] = [
                ("query", widget.query),
                ("x_query", widget.xQuery),
                ("y_query", widget.yQuery),
            ]
            for (field, rawName) in queryFields {
                if let queryName = rawName, !queryName.isEmpty {
                    let occurrence = DashboardReferenceOccurrence(
                        entity: .widget(id: widget.id, rawType: widget.rawType, field: field),
                        displayTitle: "Widget \(label)",
                        field: field
                    )
                    queryRefs[queryName, default: []].append(occurrence)
                }
            }
            indexWidgetAnnotationQueryRefs(widget, label: label)
            if let formulaText = widget.formula, !formulaText.isEmpty {
                let entity = DashboardEditEntityRef.widget(
                    id: widget.id,
                    rawType: widget.rawType,
                    field: "formula"
                )
                indexFormulaExpression(
                    formulaText,
                    entity: entity,
                    displayTitle: "Widget \(label)",
                    field: "formula"
                )
            }
            indexDiagramBindingRefs(widget, label: label)
            indexTableColumnDataSourceRefs(widget, label: label)
            indexFunnelStepRefs(widget, label: label)
        }

        internal mutating func indexFormulaExpression(
            _ expression: String,
            entity: DashboardEditEntityRef,
            displayTitle: String,
            field: String
        ) {
            do {
                let parsed = try DashboardFormulaParser.parse(expression)
                for identifier in parsed.referencedIdentifiers {
                    let occurrence = DashboardReferenceOccurrence(
                        entity: entity,
                        displayTitle: displayTitle,
                        field: field
                    )
                    if queryNames.contains(identifier) {
                        queryRefs[identifier, default: []].append(occurrence)
                        queryFormulaUsers.insert(identifier)
                    } else if formulaNames.contains(identifier) {
                        formulaRefs[identifier, default: []].append(occurrence)
                    }
                }
            } catch {
                unparsableFormulas.append(
                    DashboardUnparsableFormulaLocation(
                        entity: entity,
                        displayTitle: displayTitle,
                        message: error.localizedDescription
                    )
                )
            }
        }

        private mutating func recordVariableRefs(
            in raw: String,
            entity: DashboardEditEntityRef,
            displayTitle: String,
            field: String
        ) {
            for varName in DashboardInspectorReferenceIndex.extractVariableReferences(from: raw) {
                variableRefs[varName, default: []].append(
                    DashboardReferenceOccurrence(
                        entity: entity,
                        displayTitle: displayTitle,
                        field: field
                    )
                )
            }
        }

        internal mutating func recordUnknownFields(
            _ unknownFields: [String: JSONValue],
            entity: DashboardEditEntityRef,
            ownerLabel: String
        ) {
            guard !unknownFields.isEmpty else { return }
            let sortedKeys = unknownFields.keys.sorted().joined(separator: ", ")
            let message =
                "\(ownerLabel) has unknown fields (\(sortedKeys)) that cannot be inspected "
                + "for references and will be preserved unchanged."
            unknownWarnings.append(
                DashboardUnknownObjectWarning(entity: entity, description: message)
            )
        }
    }
}

extension DashboardInspectorReferenceIndex.IndexAccumulator {
    fileprivate func widgetDisplayLabel(_ widget: DashboardWidgetDraft) -> String {
        if let title = widget.title, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return "'\(title)'"
        }
        return "(\(widget.rawType))"
    }

    internal mutating func indexDiagramBindingRefs(_ widget: DashboardWidgetDraft, label: String) {
        for (bindingIndex, binding) in widget.bindings.enumerated() {
            let prefix = "bindings[\(bindingIndex)]"
            recordUnknownFields(
                binding.unknownFields,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: prefix),
                ownerLabel: "Widget \(label) binding \(bindingIndex + 1)"
            )
            if let queryName = binding.query, !queryName.isEmpty {
                let field = "\(prefix).query"
                let occurrence = DashboardReferenceOccurrence(
                    entity: .widget(id: widget.id, rawType: widget.rawType, field: field),
                    displayTitle: "Widget \(label)",
                    field: field
                )
                queryRefs[queryName, default: []].append(occurrence)
            }
            if let formulaText = binding.formula, !formulaText.isEmpty {
                let field = "\(prefix).formula"
                let entity = DashboardEditEntityRef.widget(
                    id: widget.id,
                    rawType: widget.rawType,
                    field: field
                )
                indexFormulaExpression(
                    formulaText,
                    entity: entity,
                    displayTitle: "Widget \(label)",
                    field: field
                )
            }
        }
    }

    fileprivate mutating func indexTableUnknownFields(_ widget: DashboardWidgetDraft, label: String) {
        for (columnIndex, column) in widget.columns.enumerated() {
            recordUnknownFields(
                column.unknownFields,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "columns[\(columnIndex)]"),
                ownerLabel: "Widget \(label) column '\(column.columnID)'"
            )
            if let colourBy = column.colourBy {
                recordUnknownFields(
                    colourBy.unknownFields,
                    entity: .widget(
                        id: widget.id,
                        rawType: widget.rawType,
                        field: "columns[\(columnIndex)].colour_by"
                    ),
                    ownerLabel: "Widget \(label) column '\(column.columnID)' thresholds"
                )
            }
        }
        if let sort = widget.sort {
            recordUnknownFields(
                sort.unknownFields,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "sort"),
                ownerLabel: "Widget \(label) sort"
            )
        }
    }

    fileprivate mutating func indexTableColumnDataSourceRefs(_ widget: DashboardWidgetDraft, label: String) {
        for (columnIndex, column) in widget.columns.enumerated() {
            if let queryName = column.query, !queryName.isEmpty {
                let field = "columns[\(columnIndex)].query"
                let occurrence = DashboardReferenceOccurrence(
                    entity: .widget(id: widget.id, rawType: widget.rawType, field: field),
                    displayTitle: "Widget \(label)",
                    field: field
                )
                queryRefs[queryName, default: []].append(occurrence)
            }
            if let formulaText = column.formula, !formulaText.isEmpty {
                let field = "columns[\(columnIndex)].formula"
                let entity = DashboardEditEntityRef.widget(
                    id: widget.id,
                    rawType: widget.rawType,
                    field: field
                )
                indexFormulaExpression(
                    formulaText,
                    entity: entity,
                    displayTitle: "Widget \(label)",
                    field: field
                )
            }
        }
    }

    internal mutating func indexFunnelStepRefs(_ widget: DashboardWidgetDraft, label: String) {
        for (stepIndex, step) in widget.steps.enumerated() {
            let prefix = "steps[\(stepIndex)]"
            recordUnknownFields(
                step.unknownFields,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: prefix),
                ownerLabel: "Widget \(label) stage \(stepIndex + 1)"
            )
            if let queryName = step.query, !queryName.isEmpty {
                let field = "\(prefix).query"
                let occurrence = DashboardReferenceOccurrence(
                    entity: .widget(id: widget.id, rawType: widget.rawType, field: field),
                    displayTitle: "Widget \(label)",
                    field: field
                )
                queryRefs[queryName, default: []].append(occurrence)
            }
            if let formulaText = step.formula, !formulaText.isEmpty {
                let field = "\(prefix).formula"
                let entity = DashboardEditEntityRef.widget(
                    id: widget.id,
                    rawType: widget.rawType,
                    field: field
                )
                indexFormulaExpression(
                    formulaText,
                    entity: entity,
                    displayTitle: "Widget \(label)",
                    field: field
                )
            }
        }
    }
}
