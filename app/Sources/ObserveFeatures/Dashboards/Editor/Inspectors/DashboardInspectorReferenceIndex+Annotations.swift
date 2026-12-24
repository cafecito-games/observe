// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardInspectorReferenceIndex.IndexAccumulator {
    internal mutating func indexWidgetAnnotationUnknownFields(
        _ widget: DashboardWidgetDraft,
        label: String
    ) {
        for (index, annotation) in widget.annotations.enumerated() {
            recordUnknownFields(
                annotation.unknownFields,
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "annotations[\(index)]"),
                ownerLabel: "Widget \(label) annotation \(index + 1)"
            )
        }
    }

    internal mutating func indexWidgetAnnotationQueryRefs(
        _ widget: DashboardWidgetDraft,
        label: String
    ) {
        for (index, annotation) in widget.annotations.enumerated() where !annotation.query.isEmpty {
            let occurrence = DashboardReferenceOccurrence(
                entity: .widget(id: widget.id, rawType: widget.rawType, field: "annotations[\(index)].query"),
                displayTitle: "Widget \(label)",
                field: "annotations[\(index)].query"
            )
            queryRefs[annotation.query, default: []].append(occurrence)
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

extension DashboardEditSession {
    internal static func rewriteWidgetAnnotations(
        in mutation: inout DashboardKnownWidgetMutation,
        widget: DashboardWidgetDraft,
        oldName: String,
        newName: String
    ) throws {
        guard widget.annotations.contains(where: { $0.query == oldName }) else {
            return
        }
        let rewrittenAnnotations: [DashboardWidgetAnnotationDraft] = widget.annotations.map { annotation in
            guard annotation.query == oldName else { return annotation }
            var annotationMutation = DashboardWidgetAnnotationMutation(
                draft: annotation,
                widgetID: widget.id,
                rawType: widget.rawType
            )
            annotationMutation.setQuery(newName)
            return annotationMutation.build()
        }
        try mutation.setAnnotations(rewrittenAnnotations)
    }
}
