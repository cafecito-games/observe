// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Inspector editor for bounded `timeseries` event annotation overlays (up to 4 sources).
@MainActor
internal struct DashboardInspectorAnnotationsEditor: View {
    let annotations: [DashboardWidgetAnnotationDraft]
    let availableLogQueries: [String]
    let onUpdate: ([DashboardWidgetAnnotationDraft]) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if annotations.isEmpty {
                Text("Overlay deployment or incident markers from declared log queries.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            } else {
                ForEach(Array(annotations.enumerated()), id: \.element.id) { index, annotation in
                    annotationCard(annotation, at: index)
                }
            }

            if annotations.count < DashboardWidgetAnnotation.maxPerWidget {
                Button {
                    addAnnotation()
                } label: {
                    Label("Add Annotation", systemImage: "plus.circle")
                        .font(ObserveTypography.captionSemibold)
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(availableLogQueries.isEmpty)
                .accessibilityLabel("Add annotation source")
            }

            if availableLogQueries.isEmpty {
                Text("Declare a named query with source: logs to attach annotations.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
    }

    private func annotationCard(_ annotation: DashboardWidgetAnnotationDraft, at index: Int) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(spacing: ObserveSpacing.xs) {
                Text("Annotation \(index + 1)")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Spacer(minLength: ObserveSpacing.xs)
                Button {
                    moveAnnotation(from: index, to: index - 1)
                } label: {
                    Image(systemName: "arrow.up")
                }
                .buttonStyle(.borderless)
                .disabled(index == 0)
                .accessibilityLabel("Move annotation \(index + 1) up")

                Button {
                    moveAnnotation(from: index, to: index + 1)
                } label: {
                    Image(systemName: "arrow.down")
                }
                .buttonStyle(.borderless)
                .disabled(index + 1 >= annotations.count)
                .accessibilityLabel("Move annotation \(index + 1) down")

                Button(role: .destructive) {
                    removeAnnotation(at: index)
                } label: {
                    Image(systemName: "trash")
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Remove annotation \(index + 1)")
            }

            queryPicker(for: annotation, at: index)
            kindPicker(for: annotation, at: index)
            optionalTextFields(for: annotation, at: index)
            limitField(for: annotation, at: index)
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceControl, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
    }

    private func queryPicker(for annotation: DashboardWidgetAnnotationDraft, at index: Int) -> some View {
        let choices = queryChoices(including: annotation.query)
        return Picker(
            "Log Query",
            selection: Binding(
                get: { annotation.query },
                set: { newQuery in
                    updateAnnotation(at: index) { $0.setQuery(newQuery) }
                }
            )
        ) {
            ForEach(choices, id: \.self) { queryName in
                Text(queryName).tag(queryName)
            }
        }
        .pickerStyle(.menu)
        .accessibilityLabel("Annotation \(index + 1) log query")
    }

    private func kindPicker(for annotation: DashboardWidgetAnnotationDraft, at index: Int) -> some View {
        Picker(
            "Kind",
            selection: Binding(
                get: { annotation.kind },
                set: { newKind in
                    updateAnnotation(at: index) { $0.setKind(newKind) }
                }
            )
        ) {
            Text("Deployment").tag(DashboardAnnotationKind.deployment)
            Text("Incident").tag(DashboardAnnotationKind.incident)
        }
        .pickerStyle(.segmented)
        .accessibilityLabel("Annotation \(index + 1) kind")
    }

    private func optionalTextFields(for annotation: DashboardWidgetAnnotationDraft, at index: Int) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            TextField(
                "Label (defaults to \(annotation.kind.defaultCategoryLabel))",
                text: Binding(
                    get: { annotation.label ?? "" },
                    set: { newValue in
                        updateAnnotation(at: index) { $0.setLabel(newValue) }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.body)
            .accessibilityLabel("Annotation \(index + 1) label")

            TextField(
                "Label field (e.g. release, body, attr.title)",
                text: Binding(
                    get: { annotation.labelField ?? "" },
                    set: { newValue in
                        updateAnnotation(at: index) { $0.setLabelField(newValue) }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Annotation \(index + 1) label field")
        }
    }

    private func limitField(for annotation: DashboardWidgetAnnotationDraft, at index: Int) -> some View {
        DashboardInspectorNonNegativeIntField(
            label: "Annotation \(index + 1) limit",
            placeholder:
                "Default (\(DashboardWidgetAnnotation.defaultLimit), max \(DashboardWidgetAnnotation.maxLimit))",
            value: annotation.limit,
            onCommit: { newLimit in
                if let newLimit, newLimit > DashboardWidgetAnnotation.maxLimit {
                    onValidationStateChanged?(
                        "Annotation limit must be between 0 and \(DashboardWidgetAnnotation.maxLimit)."
                    )
                    return
                }
                onValidationStateChanged?(nil)
                updateAnnotation(at: index) { try $0.setLimit(newLimit) }
            },
            onValidationStateChanged: onValidationStateChanged
        )
    }

    private func queryChoices(including currentQuery: String) -> [String] {
        var choices = availableLogQueries
        if !currentQuery.isEmpty, !choices.contains(currentQuery) {
            choices.insert(currentQuery, at: 0)
        }
        return choices
    }

    private func addAnnotation() {
        let usedQueries = Set(annotations.map(\.query))
        let nextQuery = availableLogQueries.first { !usedQueries.contains($0) } ?? availableLogQueries.first ?? ""
        let nextKind: DashboardAnnotationKind = annotations.isEmpty ? .deployment : .incident
        var updated = annotations
        updated.append(DashboardWidgetAnnotationDraft(query: nextQuery, kind: nextKind))
        onUpdate(updated)
    }

    private func removeAnnotation(at index: Int) {
        guard annotations.indices.contains(index) else { return }
        var updated = annotations
        updated.remove(at: index)
        onValidationStateChanged?(nil)
        onUpdate(updated)
    }

    private func moveAnnotation(from sourceIndex: Int, to destinationIndex: Int) {
        guard annotations.indices.contains(sourceIndex),
            annotations.indices.contains(destinationIndex),
            sourceIndex != destinationIndex
        else {
            return
        }
        var updated = annotations
        let item = updated.remove(at: sourceIndex)
        updated.insert(item, at: destinationIndex)
        onUpdate(updated)
    }

    private func updateAnnotation(
        at index: Int,
        _ transform: (inout DashboardWidgetAnnotationMutation) throws -> Void
    ) {
        guard annotations.indices.contains(index) else { return }
        var updated = annotations
        var mutation = DashboardWidgetAnnotationMutation(draft: updated[index])
        do {
            try transform(&mutation)
            updated[index] = mutation.build()
            onUpdate(updated)
        } catch {
            onValidationStateChanged?(error.localizedDescription)
        }
    }
}

extension DashboardWidgetInspectorView {
    internal func annotationsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let logQueries = session.draft.queries
            .filter { $0.source == .logs }
            .map(\.name)
            .sorted()
        return DashboardInspectorFieldRow(
            label: "Annotations",
            hint: "Up to \(DashboardWidgetAnnotation.maxPerWidget) log-backed deployment or incident overlays.",
            isHighlighted: isFocused(.annotations),
            diagnostics: diagnostics(for: .annotations, in: allDiagnostics)
        ) {
            DashboardInspectorAnnotationsEditor(
                annotations: widget.annotations,
                availableLogQueries: logQueries,
                onUpdate: { updated in mutateWidget { try $0.setAnnotations(updated) } },
                onValidationStateChanged: { setUncommittedError($0, for: "annotations") }
            )
        }
    }
}
