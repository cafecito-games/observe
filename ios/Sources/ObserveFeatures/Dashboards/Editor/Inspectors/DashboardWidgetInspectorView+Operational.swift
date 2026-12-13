// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

extension DashboardWidgetInspectorView {
    private static let operationalNoteFields: Set<DashboardWidgetField> = [
        .ruleset, .states, .levels, .search, .status, .level, .orderBy,
        .service, .operation, .name, .minimumDurationMilliseconds,
        .release, .environment, .limit, .markdown,
    ]

    internal func hasAnyOperationalOrNoteControl(
        in allowedFields: Set<DashboardWidgetField>,
        inputMode: DashboardWidgetInputMode
    ) -> Bool {
        inputMode == .inlineLogs || !allowedFields.isDisjoint(with: Self.operationalNoteFields)
    }

    @ViewBuilder
    internal func operationalAndNoteSection(
        widget: DashboardWidgetDraft,
        descriptor: DashboardWidgetDescriptor,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorSectionCard(
            title: descriptor.widgetType == .note ? "Note Content" : "Filters & Options"
        ) {
            noteAndAlertControls(
                widget: widget,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
            logAndIssueControls(
                widget: widget,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
            transactionAndSessionControls(
                widget: widget,
                allowedFields: allowedFields,
                allDiagnostics: allDiagnostics
            )
        }
    }

    @ViewBuilder
    private func noteAndAlertControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.markdown) {
            DashboardInspectorFieldRow(
                label: "Markdown",
                hint: "Supports Markdown headings, tables, block quotes, nested/task lists, "
                    + "code fences, and https:// links.",
                isHighlighted: isFocused(.markdown),
                diagnostics: diagnostics(for: .markdown, in: allDiagnostics)
            ) {
                TextEditor(
                    text: Binding(
                        get: { widget.markdown ?? "" },
                        set: { newMarkdown in mutateWidget { $0.setMarkdown(newMarkdown) } }
                    )
                )
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .frame(minHeight: 110)
                .padding(ObserveSpacing.xs)
                .background(
                    ObserveColors.surfaceControl,
                    in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
                )
                .accessibilityLabel("Note markdown content")
            }
        }
        if allowedFields.contains(.ruleset) {
            optionalCodeField(
                field: .ruleset,
                placeholder: "All rulesets or $var",
                value: widget.ruleset,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setRuleset(newValue) } }
        }
        if allowedFields.contains(.states) {
            alertStatesControl(widget: widget, allDiagnostics: allDiagnostics)
        }
    }

    @ViewBuilder
    private func logAndIssueControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.levels) {
            logLevelsControl(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.search) {
            optionalCodeField(
                field: .search,
                placeholder: "Optional search or $var",
                value: widget.search,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setSearch(newValue) } }
        }
        if allowedFields.contains(.status) {
            issueStatusPicker(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.level) {
            issueLevelPicker(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.orderBy) {
            issueOrderPicker(widget: widget, allDiagnostics: allDiagnostics)
        }
        if allowedFields.contains(.service) {
            optionalCodeField(
                field: .service,
                placeholder: "All services or $var",
                value: widget.service,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setService(newValue) } }
        }
    }

    @ViewBuilder
    private func transactionAndSessionControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        transactionControls(
            widget: widget,
            allowedFields: allowedFields,
            allDiagnostics: allDiagnostics
        )
        sessionAndLimitControls(
            widget: widget,
            allowedFields: allowedFields,
            allDiagnostics: allDiagnostics
        )
    }

    @ViewBuilder
    private func transactionControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.operation) {
            optionalCodeField(
                field: .operation,
                placeholder: "e.g. http.server",
                value: widget.operation,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setOperation(newValue) } }
        }
        if allowedFields.contains(.name) {
            optionalCodeField(
                field: .name,
                placeholder: "e.g. POST /checkout",
                value: widget.name,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setName(newValue) } }
        }
        if allowedFields.contains(.minimumDurationMilliseconds) {
            DashboardInspectorFieldRow(
                label: "Minimum Duration (ms)",
                isHighlighted: isFocused(.minimumDurationMilliseconds),
                diagnostics: diagnostics(for: .minimumDurationMilliseconds, in: allDiagnostics)
            ) {
                DashboardInspectorFiniteDoubleField(
                    label: "Minimum Duration (ms)",
                    placeholder: "0",
                    value: widget.minimumDurationMilliseconds,
                    requireNonNegative: true,
                    onCommit: { newMinMs in
                        mutateWidget { try $0.setMinimumDurationMilliseconds(newMinMs) }
                    },
                    onValidationStateChanged: { setUncommittedError($0, for: "min_ms") }
                )
            }
        }
    }

    @ViewBuilder
    private func sessionAndLimitControls(
        widget: DashboardWidgetDraft,
        allowedFields: Set<DashboardWidgetField>,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        if allowedFields.contains(.release) {
            optionalCodeField(
                field: .release,
                placeholder: "All releases or $var",
                value: widget.release,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setRelease(newValue) } }
        }
        if allowedFields.contains(.environment) {
            optionalCodeField(
                field: .environment,
                placeholder: "All environments or $var",
                value: widget.environment,
                allDiagnostics: allDiagnostics
            ) { newValue in mutateWidget { $0.setEnvironment(newValue) } }
        }
        if allowedFields.contains(.limit) {
            DashboardInspectorFieldRow(
                label: "Item Limit",
                isHighlighted: isFocused(.limit),
                diagnostics: diagnostics(for: .limit, in: allDiagnostics)
            ) {
                DashboardInspectorNonNegativeIntField(
                    label: "Limit",
                    placeholder: "Default",
                    value: widget.limit,
                    onCommit: { newLimit in mutateWidget { try $0.setLimit(newLimit) } },
                    onValidationStateChanged: { setUncommittedError($0, for: "limit") }
                )
            }
        }
    }

    private func alertStatesControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Alert States",
            isHighlighted: isFocused(.states),
            diagnostics: diagnostics(for: .states, in: allDiagnostics)
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(DashboardInspectorValidation.canonicalAlertStates, id: \.self) { state in
                    let isSelected = widget.states.contains(state)
                    Button(state.rawValue) {
                        var next = widget.states
                        if isSelected { next.removeAll { $0 == state } } else { next.append(state) }
                        mutateWidget { $0.setStates(next) }
                    }
                    .font(ObserveTypography.codeCompact)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xs)
                    .background(
                        isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                        in: Capsule()
                    )
                    .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                    .buttonStyle(.plain)
                    .accessibilityLabel("Toggle alert state \(state.rawValue)")
                }
            }
        }
    }

    private func logLevelsControl(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Log Levels",
            isHighlighted: isFocused(.levels),
            diagnostics: diagnostics(for: .levels, in: allDiagnostics)
        ) {
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(DashboardInspectorValidation.canonicalLogLevels, id: \.self) { level in
                    let isSelected = widget.levels.contains(level)
                    Button(level.rawValue) {
                        var next = widget.levels
                        if isSelected { next.removeAll { $0 == level } } else { next.append(level) }
                        mutateWidget { $0.setLevels(next) }
                    }
                    .font(ObserveTypography.codeCompact)
                    .padding(.horizontal, ObserveSpacing.xs)
                    .padding(.vertical, ObserveSpacing.xxs)
                    .background(
                        isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                        in: Capsule()
                    )
                    .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                    .buttonStyle(.plain)
                    .accessibilityLabel("Toggle log level \(level.rawValue)")
                }
            }
        }
    }

    private func issueStatusPicker(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Issue Status",
            isHighlighted: isFocused(.status),
            diagnostics: diagnostics(for: .status, in: allDiagnostics)
        ) {
            Picker(
                "Issue Status",
                selection: Binding(
                    get: { widget.status },
                    set: { newStatus in mutateWidget { $0.setStatus(newStatus) } }
                )
            ) {
                Text("Any").tag(IssueStatus?.none)
                ForEach(DashboardInspectorValidation.canonicalIssueStatuses, id: \.self) { status in
                    Text(status.rawValue.capitalized).tag(Optional(status))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Issue status")
        }
    }

    private func issueLevelPicker(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Issue Level",
            isHighlighted: isFocused(.level),
            diagnostics: diagnostics(for: .level, in: allDiagnostics)
        ) {
            Picker(
                "Issue Level",
                selection: Binding(
                    get: { widget.level },
                    set: { newLevel in mutateWidget { $0.setLevel(newLevel) } }
                )
            ) {
                Text("Any").tag(EventLevel?.none)
                ForEach(EventLevel.allCases, id: \.self) { level in
                    Text(level.rawValue.capitalized).tag(Optional(level))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Issue severity level")
        }
    }

    private func issueOrderPicker(
        widget: DashboardWidgetDraft,
        allDiagnostics: [DashboardInspectorDiagnostic]
    ) -> some View {
        DashboardInspectorFieldRow(
            label: "Sort Order",
            isHighlighted: isFocused(.orderBy),
            diagnostics: diagnostics(for: .orderBy, in: allDiagnostics)
        ) {
            Picker(
                "Sort Order",
                selection: Binding(
                    get: { widget.orderBy },
                    set: { newOrder in mutateWidget { $0.setOrderBy(newOrder) } }
                )
            ) {
                Text("Default (Last Seen)").tag(DashboardIssueOrderBy?.none)
                ForEach(DashboardInspectorValidation.canonicalIssueOrderBy, id: \.self) { order in
                    Text(order.rawValue).tag(Optional(order))
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("Issue sort order")
        }
    }

    private func optionalCodeField(
        field: DashboardWidgetField,
        placeholder: String,
        value: String?,
        allDiagnostics: [DashboardInspectorDiagnostic],
        onSet: @escaping (String?) -> Void
    ) -> some View {
        DashboardInspectorFieldRow(
            label: field.displayName,
            isHighlighted: isFocused(field),
            diagnostics: diagnostics(for: field, in: allDiagnostics)
        ) {
            TextField(
                placeholder,
                text: Binding(
                    get: { value ?? "" },
                    set: { onSet($0) }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel(field.displayName)
        }
    }
}
