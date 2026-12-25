// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    internal func needsDataSourceBanner(for descriptor: DashboardWidgetDescriptor) -> some View {
        let description =
            "Choose a named query, formula, or inline source below to enable live preview "
            + "for this \(descriptor.displayName.lowercased()) widget."
        return HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            Image(systemName: "tray.and.arrow.down")
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text("Needs data source")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                Text(description)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(ObserveSpacing.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            ObserveColors.severityWarningSurface,
            in: RoundedRectangle(cornerRadius: ObserveRadius.md)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Needs data source")
    }

    internal func generalSection(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorSectionCard(
            title: descriptor.displayName,
            subtitle: "Common widget identity, layout width, and scope overrides."
        ) {
            typeAndTitleControls(widget: widget, descriptor: descriptor, allDiagnostics: allDiagnostics)
            widthControl(widget: widget, allDiagnostics: allDiagnostics)
            scopeOverrideControls(
                widget: widget,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
        }
    }

    @ViewBuilder
    private func typeAndTitleControls(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(label: "Widget Type") {
            Picker(
                "Widget Type",
                selection: Binding(
                    get: { descriptor.widgetType },
                    set: { requestTypeSwitch(to: $0) }
                )
            ) {
                ForEach(DashboardWidgetDescriptorMatrix.allDescriptors, id: \.widgetType) { item in
                    Text(item.displayName).tag(item.widgetType)
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Widget type")
        }

        DashboardInspectorFieldRow(
            label: "Title",
            isHighlighted: isFocused(.title),
            diagnostics: diagnostics(for: .title, in: allDiagnostics)
        ) {
            TextField(
                "Optional title",
                text: Binding(
                    get: { widget.title ?? "" },
                    set: { newTitle in mutateWidget { $0.setTitle(newTitle) } }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.body)
            .accessibilityLabel("Widget title")
        }
    }

    private func widthControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let resolvedSpan = resolvedColumnWidth(for: widget)
        return DashboardInspectorFieldRow(
            label: "Width",
            isHighlighted: isFocused(.span),
            diagnostics: diagnostics(for: .span, in: allDiagnostics)
        ) {
            HStack {
                Text(
                    resolvedSpan.map { "\($0) of \(DashboardDocument.rowColumns) columns" }
                        ?? "Auto"
                )
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)

                Spacer(minLength: 0)

                if let onResizeWidget {
                    Button("Resize") { onResizeWidget(widget.id) }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                        .accessibilityLabel("Resize widget width")
                }
            }
        }
    }

    @ViewBuilder
    private func scopeOverrideControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.project) {
            DashboardInspectorFieldRow(
                label: "Project Override",
                hint: "Inherits board default project when empty.",
                isHighlighted: isFocused(.project),
                diagnostics: diagnostics(for: .project, in: allDiagnostics)
            ) {
                TextField(
                    "Inherit board project",
                    text: Binding(
                        get: { widget.project ?? "" },
                        set: { newProject in mutateWidget { $0.setProject(newProject) } }
                    )
                )
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .observePlainTextEntry()
                .accessibilityLabel("Widget project override")
            }
        }

        if allowedFields.contains(.range) {
            DashboardInspectorFieldRow(
                label: "Range Override",
                hint: "Positive Go duration (inherits board default when empty).",
                isHighlighted: isFocused(.range),
                diagnostics: diagnostics(for: .range, in: allDiagnostics)
                    + (rangeError.map { [DashboardInspectorDiagnostic(field: "range", message: $0)] } ?? [])
            ) {
                TextField("Inherit board range", text: $rangeDraft)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .observePlainTextEntry()
                    .accessibilityLabel("Widget range override")
                    .onChange(of: rangeDraft) { _, newValue in commitRange(newValue) }
            }
        }
    }

    // MARK: - Data Input Mode Card

    internal func dataInputSection(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        inputMode: DashboardWidgetInputMode,
        referenceIndex: DashboardInspectorReferenceIndex,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let supportedModes = DashboardWidgetDescriptorMatrix.supportedInputModes(for: widget)
        return DashboardInspectorSectionCard(
            title: "Data Source",
            subtitle: "Mutually exclusive query, formula, or inline telemetry input."
        ) {
            if supportedModes.count > 1 { inputModePicker(inputMode: inputMode, supportedModes: supportedModes) }
            dataInputModeBody(
                widget: widget, descriptor: descriptor, inputMode: inputMode,
                referenceIndex: referenceIndex, allDiagnostics: allDiagnostics
            )
        }
    }

    @ViewBuilder
    private func inputModePicker(
        inputMode: DashboardWidgetInputMode,
        supportedModes: [DashboardWidgetInputMode]
    ) -> some View {
        let binding = Binding(get: { inputMode }, set: { requestInputModeSwitch(to: $0) })
        let picker = Picker("Input Mode", selection: binding) {
            ForEach(supportedModes, id: \.self) { Text($0.displayName).tag($0) }
        }
        .accessibilityLabel("Widget data input mode")
        #if os(macOS)
            if supportedModes.count > 2 {
                DashboardInspectorFieldRow(label: "Input Mode") { picker.pickerStyle(.menu).labelsHidden() }
            } else {
                picker.pickerStyle(.segmented).labelsHidden()
            }
        #else
            picker.pickerStyle(.segmented)
        #endif
    }

    @ViewBuilder
    private func dataInputModeBody(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        inputMode: DashboardWidgetInputMode,
        referenceIndex: DashboardInspectorReferenceIndex,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        switch inputMode {
        case .none:
            EmptyView()
        case .namedQuery:
            namedQueryPicker(widget: widget, descriptor: descriptor, allDiagnostics: allDiagnostics)
        case .formula:
            DashboardFormulaEditorView(
                label: "Widget Formula",
                expression: widget.formula ?? "",
                symbols: referenceIndex.formulaSymbols,
                editingFormulaName: nil,
                serverDiagnostics: serverDiagnostics.filter { $0.field == "formula" },
                isHighlighted: isFocused(.formula)
            ) { newExpression in
                mutateWidget { $0.setFormula(newExpression) }
            }
        case .inlineMetrics:
            inlineMetricField(widget: widget, allDiagnostics: allDiagnostics)
        case .inlineLogs:
            Text("Inline log filters are configured in the Filters & Options section below.")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
        case .pairedQueries:
            scatterPairedQueryPickers(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    private func inlineMetricField(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Metric Name",
            isHighlighted: isFocused(.metric),
            diagnostics: diagnostics(for: .metric, in: allDiagnostics)
        ) {
            TextField(
                "e.g. http.server.duration",
                text: Binding(
                    get: { widget.metric ?? "" },
                    set: { newMetric in
                        mutateWidget { mutation in
                            mutation.setSource(.metrics)
                            mutation.setMetric(newMetric)
                        }
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .observePlainTextEntry()
            .accessibilityLabel("Inline metric name")
        }
    }

    private func namedQueryPicker(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        let isDistributionHeatmap =
            descriptor.widgetType == .heatmap && widget.effectiveHeatmapMode == .distribution
        let eligibleQueries = session.draft.queries
            .filter { query in
                guard descriptor.namedQueryFilter.accepts(query) else { return false }
                if isDistributionHeatmap && query.aggregation != nil {
                    return query.name == widget.query
                }
                return true
            }
            .sorted { $0.name < $1.name }

        let emptyHint =
            isDistributionHeatmap
            ? "Declare a metric named query without agg under Queries first."
            : "Declare a compatible named query under Queries first."
        let distributionHint =
            isDistributionHeatmap
            ? "Only metric queries without agg can be used in distribution mode."
            : nil

        return DashboardInspectorFieldRow(
            label: "Named Query",
            hint: eligibleQueries.isEmpty ? emptyHint : distributionHint,
            isHighlighted: isFocused(.query),
            diagnostics: diagnostics(for: .query, in: allDiagnostics)
        ) {
            Picker(
                "Named Query",
                selection: Binding(
                    get: { widget.query },
                    set: { selectedName in
                        mutateWidget { mutation in
                            mutation.setFormula(nil)
                            mutation.setSource(nil)
                            mutation.setMetric(nil)
                            mutation.setQuery(selectedName)
                        }
                    }
                )
            ) {
                Text("Select a query").tag(String?.none)
                ForEach(eligibleQueries) { query in
                    Text(query.name).tag(Optional(query.name))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Named query")
        }
    }

    private func resolvedColumnWidth(for widget: DashboardWidgetDraft) -> Int? {
        guard let loc = session.location(forWidgetID: widget.id),
            let spans = try? session.resolveEffectiveSpans(forRowID: loc.rowID),
            spans.indices.contains(loc.widgetIndex)
        else {
            return widget.span
        }
        return spans[loc.widgetIndex]
    }

    private func commitRange(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            rangeError = nil
            setUncommittedError(nil, for: "range")
            mutateWidget { $0.setRange(nil) }
            return
        }
        guard DashboardInspectorValidation.isValidPositiveDuration(trimmed) else {
            let message = "Range must be a positive Go duration (for example, 1h)."
            rangeError = message
            setUncommittedError(message, for: "range")
            return
        }
        rangeError = nil
        setUncommittedError(nil, for: "range")
        mutateWidget { $0.setRange(trimmed) }
    }

    internal func commitStep(_ text: String, requiresDivisibleByTenSeconds: Bool = false) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            stepError = nil
            setUncommittedError(nil, for: "step")
            mutateWidget { $0.setStep(nil) }
            return
        }
        guard DashboardInspectorValidation.isValidPositiveDuration(trimmed) else {
            let message =
                requiresDivisibleByTenSeconds
                ? "Step must be a positive Go duration divisible by 10s (for example, 10s, 1m, 5m)."
                : "Step must be a positive Go duration (for example, 1m)."
            stepError = message
            setUncommittedError(message, for: "step")
            return
        }
        if requiresDivisibleByTenSeconds && !DashboardDurationParser.isDivisibleByTenSeconds(trimmed) {
            let message = "Distribution heatmap step must be divisible by 10s (for example, 10s, 1m, 5m)."
            stepError = message
            setUncommittedError(message, for: "step")
            return
        }
        stepError = nil
        setUncommittedError(nil, for: "step")
        mutateWidget { $0.setStep(trimmed) }
    }
}
