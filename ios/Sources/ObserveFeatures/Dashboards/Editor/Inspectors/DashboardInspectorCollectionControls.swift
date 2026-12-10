// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Multi-value token/list editor that adds discrete items without ever comma-splitting free text.
@MainActor
internal struct DashboardInspectorTokenListControl: View {
    let label: String
    let addPlaceholder: String
    let items: [String]
    let allowDuplicates: Bool
    let onChange: ([String]) -> Void

    @State private var pendingItem: String = ""
    @State private var localError: String?

    init(
        label: String,
        addPlaceholder: String,
        items: [String],
        allowDuplicates: Bool = false,
        onChange: @escaping ([String]) -> Void
    ) {
        self.label = label
        self.addPlaceholder = addPlaceholder
        self.items = items
        self.allowDuplicates = allowDuplicates
        self.onChange = onChange
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if !items.isEmpty {
                ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                    HStack(spacing: ObserveSpacing.xs) {
                        Text(item)
                            .font(ObserveTypography.code)
                            .foregroundStyle(ObserveColors.textPrimary)
                            .lineLimit(2)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        Button {
                            var updated = items
                            updated.remove(at: index)
                            onChange(updated)
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .foregroundStyle(ObserveColors.textTertiary)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Remove \(item) from \(label)")
                    }
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xs)
                    .background(
                        ObserveColors.surfaceControl,
                        in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
                    )
                }
            }
            HStack(spacing: ObserveSpacing.xs) {
                TextField(addPlaceholder, text: $pendingItem)
                    .textFieldStyle(.roundedBorder)
                    .font(ObserveTypography.code)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityLabel("Add item to \(label)")
                    .onSubmit { addPendingItem() }
                Button("Add") { addPendingItem() }
                    .buttonStyle(.bordered)
                    .disabled(pendingItem.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    .accessibilityLabel("Add to \(label)")
            }
            if let localError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: label, message: localError)]
                )
            }
        }
    }

    private func addPendingItem() {
        let trimmed = pendingItem.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        if !allowDuplicates && items.contains(trimmed) {
            localError = "'\(trimmed)' is already in \(label)."
            return
        }
        localError = nil
        var updated = items
        updated.append(trimmed)
        pendingItem = ""
        onChange(updated)
    }
}

/// Structured key-value editor for `where` dimension and attribute filters.
@MainActor
internal struct DashboardInspectorKeyValueEditor: View {
    let label: String
    let filters: [String: String]
    let onChange: ([String: String]) -> Void

    @State private var newKey: String = ""
    @State private var newValue: String = ""
    @State private var localError: String?

    private var sortedKeys: [String] { filters.keys.sorted() }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ForEach(sortedKeys, id: \.self) { key in
                filterRow(for: key)
            }
            addFilterRow
            if let localError {
                DashboardInspectorDiagnosticListView(
                    diagnostics: [DashboardInspectorDiagnostic(field: "where", message: localError)]
                )
            }
        }
    }

    private func filterRow(for key: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(key)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textSecondary)
                .frame(minWidth: 72, alignment: .leading)

            Text("=")
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            TextField(
                "Value or $var",
                text: Binding(
                    get: { filters[key] ?? "" },
                    set: { updatedValue in
                        var next = filters
                        next[key] = updatedValue
                        onChange(next)
                    }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.code)
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .accessibilityLabel("Filter value for \(key)")

            Button {
                var next = filters
                next.removeValue(forKey: key)
                onChange(next)
            } label: {
                Image(systemName: "trash")
                    .foregroundStyle(ObserveColors.severityCritical)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Remove filter \(key)")
        }
    }

    private var addFilterRow: some View {
        HStack(spacing: ObserveSpacing.xs) {
            TextField("Key", text: $newKey)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("New \(label) key")

            TextField("Value or $var", text: $newValue)
                .textFieldStyle(.roundedBorder)
                .font(ObserveTypography.code)
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityLabel("New \(label) value")
                .onSubmit { addFilter() }

            Button("Add") { addFilter() }
                .buttonStyle(.bordered)
                .disabled(newKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                .accessibilityLabel("Add \(label) filter")
        }
    }

    private func addFilter() {
        let trimmedKey = newKey.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty else {
            localError = "Filter key must not be empty."
            return
        }
        localError = nil
        var next = filters
        next[trimmedKey] = newValue
        newKey = ""
        newValue = ""
        onChange(next)
    }
}

/// Structured editor for `colour_by` threshold pairs enforcing local finite & ordering feedback.
@MainActor
internal struct DashboardInspectorColourThresholdsEditor: View {
    let thresholds: DashboardColourThresholdsDraft?
    let onUpdate: (DashboardColourThresholdsDraft?) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Toggle(
                "Enable colour thresholds",
                isOn: Binding(
                    get: { thresholds != nil },
                    set: { enabled in
                        if enabled {
                            onUpdate(DashboardColourThresholdsDraft(warnAbove: 80, criticalAbove: 95))
                        } else {
                            onValidationStateChanged?(nil)
                            onUpdate(nil)
                        }
                    }
                )
            )
            .font(ObserveTypography.body)

            if let current = thresholds {
                thresholdFields(for: current)
            }
        }
    }

    private func thresholdFields(for current: DashboardColourThresholdsDraft) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            DashboardInspectorFiniteDoubleField(
                label: "Warn above", placeholder: "Optional", value: current.warnAbove,
                onCommit: { newValue in apply(current) { $0.warnAbove = newValue } },
                onValidationStateChanged: onValidationStateChanged
            )
            DashboardInspectorFiniteDoubleField(
                label: "Critical above", placeholder: "Optional", value: current.criticalAbove,
                onCommit: { newValue in apply(current) { $0.criticalAbove = newValue } },
                onValidationStateChanged: onValidationStateChanged
            )
            DashboardInspectorFiniteDoubleField(
                label: "Warn below", placeholder: "Optional", value: current.warnBelow,
                onCommit: { newValue in apply(current) { $0.warnBelow = newValue } },
                onValidationStateChanged: onValidationStateChanged
            )
            DashboardInspectorFiniteDoubleField(
                label: "Critical below", placeholder: "Optional", value: current.criticalBelow,
                onCommit: { newValue in apply(current) { $0.criticalBelow = newValue } },
                onValidationStateChanged: onValidationStateChanged
            )

            let pairDiagnostics = DashboardInspectorValidation.validateColourThresholds(current)
            if !pairDiagnostics.isEmpty {
                DashboardInspectorDiagnosticListView(diagnostics: pairDiagnostics)
            }
        }
    }

    private func apply(
        _ current: DashboardColourThresholdsDraft,
        mutate: (inout DashboardColourThresholdsDraft) -> Void
    ) {
        var next = current
        mutate(&next)
        var raw = next.rawObject
        updateRawDouble(next.warnAbove, key: "warn_above", in: &raw)
        updateRawDouble(next.criticalAbove, key: "critical_above", in: &raw)
        updateRawDouble(next.warnBelow, key: "warn_below", in: &raw)
        updateRawDouble(next.criticalBelow, key: "critical_below", in: &raw)
        onUpdate(
            DashboardColourThresholdsDraft(
                warnAbove: next.warnAbove, criticalAbove: next.criticalAbove,
                warnBelow: next.warnBelow, criticalBelow: next.criticalBelow,
                rawObject: raw
            )
        )
    }

    private func updateRawDouble(_ value: Double?, key: String, in raw: inout [String: JSONValue]) {
        if let value { raw[key] = .double(value) } else { raw.removeValue(forKey: key) }
    }
}

/// Structured editor for a horizontal chart `threshold` reference line (`op`, `value`, `label`).
@MainActor
internal struct DashboardInspectorThresholdRuleEditor: View {
    let threshold: DashboardThresholdRuleDraft?
    let onUpdate: (DashboardThresholdRuleDraft?) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Toggle(
                "Show threshold reference line",
                isOn: Binding(
                    get: { threshold != nil },
                    set: { enabled in
                        if enabled {
                            onUpdate(DashboardThresholdRuleDraft(op: .greaterThan, value: 0))
                        } else {
                            onValidationStateChanged?(nil)
                            onUpdate(nil)
                        }
                    }
                )
            )
            .font(ObserveTypography.body)

            if let current = threshold {
                ruleControls(for: current)
            }
        }
    }

    private func ruleControls(for current: DashboardThresholdRuleDraft) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            operatorPicker(for: current)
            valueField(for: current)
            labelField(for: current)
        }
    }

    private func operatorPicker(for current: DashboardThresholdRuleDraft) -> some View {
        Picker(
            "Operator",
            selection: Binding(
                get: { current.op },
                set: { newOp in
                    var raw = current.rawObject
                    raw["op"] = .string(newOp.rawValue)
                    onUpdate(
                        DashboardThresholdRuleDraft(
                            op: newOp, value: current.value, label: current.label, rawObject: raw
                        )
                    )
                }
            )
        ) {
            ForEach(DashboardThresholdOperator.allCases, id: \.self) { Text($0.rawValue).tag($0) }
        }
        .pickerStyle(.segmented)
        .accessibilityLabel("Threshold operator")
    }

    private func valueField(for current: DashboardThresholdRuleDraft) -> some View {
        DashboardInspectorFiniteDoubleField(
            label: "Threshold value",
            placeholder: "0",
            value: current.value,
            allowEmpty: false,
            onCommit: { newValue in
                guard let newValue else {
                    onValidationStateChanged?("Threshold value is required.")
                    return
                }
                var raw = current.rawObject
                raw["value"] = .double(newValue)
                onUpdate(
                    DashboardThresholdRuleDraft(
                        op: current.op, value: newValue, label: current.label, rawObject: raw
                    )
                )
            },
            onValidationStateChanged: onValidationStateChanged
        )
    }

    private func labelField(for current: DashboardThresholdRuleDraft) -> some View {
        TextField(
            "Optional label (e.g. SLO)",
            text: Binding(
                get: { current.label ?? "" },
                set: { newLabel in
                    let normalized = DashboardEditValidation.normalizeOptionalString(newLabel)
                    var raw = current.rawObject
                    if let normalized { raw["label"] = .string(normalized) } else { raw.removeValue(forKey: "label") }
                    onUpdate(
                        DashboardThresholdRuleDraft(
                            op: current.op, value: current.value, label: normalized, rawObject: raw
                        )
                    )
                }
            )
        )
        .textFieldStyle(.roundedBorder)
        .font(ObserveTypography.body)
        .accessibilityLabel("Threshold label")
    }
}
