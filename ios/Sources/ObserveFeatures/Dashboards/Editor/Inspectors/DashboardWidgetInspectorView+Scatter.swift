// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    private struct ScatterAxisPickerConfig {
        let label: String
        let accessibilityLabel: String
        let field: DashboardWidgetField
        let selectedName: String?
    }

    private struct ScatterTextFieldConfig {
        let label: String
        let placeholder: String
        let accessibilityLabel: String
        let field: DashboardWidgetField
        let value: String?
        let isCode: Bool
    }

    @ViewBuilder
    internal func scatterPairedQueryPickers(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        scatterAxisQueryPicker(
            config: ScatterAxisPickerConfig(
                label: "X Query",
                accessibilityLabel: "Scatter X query",
                field: .xQuery,
                selectedName: widget.xQuery
            ),
            allDiagnostics: allDiagnostics,
            onSelect: { newName in mutateWidget { $0.setXQuery(newName) } }
        )
        scatterAxisQueryPicker(
            config: ScatterAxisPickerConfig(
                label: "Y Query",
                accessibilityLabel: "Scatter Y query",
                field: .yQuery,
                selectedName: widget.yQuery
            ),
            allDiagnostics: allDiagnostics,
            onSelect: { newName in mutateWidget { $0.setYQuery(newName) } }
        )
    }

    @ViewBuilder
    internal func scatterDisplayControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        scatterAxisLabelControls(widget: widget, allowedFields: allowedFields, allDiagnostics: allDiagnostics)
        scatterAxisUnitControls(widget: widget, allowedFields: allowedFields, allDiagnostics: allDiagnostics)
        if allowedFields.contains(.maxPoints) {
            scatterMaxPointsControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    @ViewBuilder
    private func scatterAxisLabelControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.xLabel) {
            scatterTextField(
                config: ScatterTextFieldConfig(
                    label: "X Axis Label",
                    placeholder: "Defaults to X query metric",
                    accessibilityLabel: "Scatter X axis label",
                    field: .xLabel,
                    value: widget.xLabel,
                    isCode: false
                ),
                allDiagnostics: allDiagnostics,
                onChange: { newValue in mutateWidget { $0.setXLabel(newValue) } }
            )
        }
        if allowedFields.contains(.yLabel) {
            scatterTextField(
                config: ScatterTextFieldConfig(
                    label: "Y Axis Label",
                    placeholder: "Defaults to Y query metric",
                    accessibilityLabel: "Scatter Y axis label",
                    field: .yLabel,
                    value: widget.yLabel,
                    isCode: false
                ),
                allDiagnostics: allDiagnostics,
                onChange: { newValue in mutateWidget { $0.setYLabel(newValue) } }
            )
        }
    }

    @ViewBuilder
    private func scatterAxisUnitControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.xUnit) {
            scatterTextField(
                config: ScatterTextFieldConfig(
                    label: "X Axis Unit",
                    placeholder: "e.g. bytes, KB, req/s",
                    accessibilityLabel: "Scatter X axis unit",
                    field: .xUnit,
                    value: widget.xUnit,
                    isCode: true
                ),
                allDiagnostics: allDiagnostics,
                onChange: { newValue in mutateWidget { $0.setXUnit(newValue) } }
            )
        }
        if allowedFields.contains(.yUnit) {
            scatterTextField(
                config: ScatterTextFieldConfig(
                    label: "Y Axis Unit",
                    placeholder: "e.g. ms, %",
                    accessibilityLabel: "Scatter Y axis unit",
                    field: .yUnit,
                    value: widget.yUnit,
                    isCode: true
                ),
                allDiagnostics: allDiagnostics,
                onChange: { newValue in mutateWidget { $0.setYUnit(newValue) } }
            )
        }
    }

    private func scatterMaxPointsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let hintText =
            "Deterministic cap on plotted pairs "
            + "(1–\(DashboardWidget.maxScatterPoints), defaults to \(DashboardWidget.defaultScatterMaxPoints))."
        return DashboardInspectorFieldRow(
            label: "Max Points",
            hint: hintText,
            isHighlighted: isFocused(.maxPoints),
            diagnostics: diagnostics(for: .maxPoints, in: allDiagnostics)
        ) {
            ScatterMaxPointsField(
                value: widget.maxPoints,
                onCommit: { newMax in mutateWidget { try $0.setMaxPoints(newMax) } },
                onValidationStateChanged: { setUncommittedError($0, for: "max_points") }
            )
        }
    }

    private func scatterAxisQueryPicker(
        config: ScatterAxisPickerConfig,
        allDiagnostics: [DashboardInspectorDiagnostic],
        onSelect: @escaping (String?) -> Void
    ) -> some View {
        let eligibleQueries = session.draft.queries
            .filter { query in
                let isMetric = (query.source ?? .metrics) == .metrics
                let hasNoTop = (query.top ?? 0) == 0
                return (isMetric && hasNoTop) || query.name == config.selectedName
            }
            .sorted { $0.name < $1.name }

        return DashboardInspectorFieldRow(
            label: config.label,
            hint: eligibleQueries.isEmpty
                ? "Declare metric named queries without top under Queries first."
                : "Select a declared metric query matching step, window, and group_by.",
            isHighlighted: isFocused(config.field),
            diagnostics: diagnostics(for: config.field, in: allDiagnostics)
        ) {
            Picker(
                config.label,
                selection: Binding(
                    get: { config.selectedName ?? "" },
                    set: { newValue in onSelect(newValue.isEmpty ? nil : newValue) }
                )
            ) {
                Text("None").tag("")
                ForEach(eligibleQueries) { query in
                    Text(query.name).tag(query.name)
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel(config.accessibilityLabel)
        }
    }

    private func scatterTextField(
        config: ScatterTextFieldConfig,
        allDiagnostics: [DashboardInspectorDiagnostic],
        onChange: @escaping (String?) -> Void
    ) -> some View {
        DashboardInspectorFieldRow(
            label: config.label,
            isHighlighted: isFocused(config.field),
            diagnostics: diagnostics(for: config.field, in: allDiagnostics)
        ) {
            TextField(
                config.placeholder,
                text: Binding(
                    get: { config.value ?? "" },
                    set: { newValue in onChange(newValue) }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(config.isCode ? ObserveTypography.code : ObserveTypography.body)
            .autocorrectionDisabled(config.isCode)
            .textInputAutocapitalization(config.isCode ? .never : .sentences)
            .accessibilityLabel(config.accessibilityLabel)
        }
    }
}

private struct ScatterMaxPointsField: View {
    let value: Int?
    let onCommit: (Int?) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    @State private var draftText: String
    @State private var localError: String?

    init(
        value: Int?,
        onCommit: @escaping (Int?) -> Void,
        onValidationStateChanged: ((String?) -> Void)? = nil
    ) {
        self.value = value
        self.onCommit = onCommit
        self.onValidationStateChanged = onValidationStateChanged
        _draftText = State(initialValue: value.map(String.init) ?? "")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            TextField("\(DashboardWidget.defaultScatterMaxPoints) (default)", text: $draftText)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .keyboardType(.numberPad)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("Scatter max points")
                .onChange(of: draftText) { _, newValue in
                    validateAndMaybeCommit(newValue)
                }
                .onChange(of: value) { _, newExternal in
                    let formatted = newExternal.map(String.init) ?? ""
                    if localError == nil && draftText != formatted {
                        draftText = formatted
                    }
                }

            if let localError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: "max_points", message: localError)]
                )
            }
        }
    }

    private func validateAndMaybeCommit(_ raw: String) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            localError = nil
            onValidationStateChanged?(nil)
            onCommit(nil)
            return
        }
        guard let parsed = Int(trimmed), (1...DashboardWidget.maxScatterPoints).contains(parsed) else {
            let message = "Enter an integer between 1 and \(DashboardWidget.maxScatterPoints)."
            localError = message
            onValidationStateChanged?(message)
            return
        }
        localError = nil
        onValidationStateChanged?(nil)
        onCommit(parsed)
    }
}
