// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Editable inspector control for `state_timeline` `state_map` entries supporting exact codes,
/// half-open `[min, max)` threshold ranges, semantic tone selection, add/remove, and inline diagnostics.
@MainActor
internal struct DashboardInspectorStateMapEditor: View {
    private enum MatchMode: String, CaseIterable {
        case exact = "Exact value"
        case range = "Range [min, max)"
    }

    let mappings: [DashboardStateMappingDraft]
    let allDiagnostics: [DashboardInspectorDiagnostic]
    let onUpdate: ([DashboardStateMappingDraft]) -> Void
    let onValidationStateChanged: ((String?) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ForEach(Array(mappings.enumerated()), id: \.offset) { index, entry in
                entryCard(entry: entry, index: index)
            }

            Button {
                addEntry()
            } label: {
                Label("Add state mapping", systemImage: "plus.circle")
                    .font(ObserveTypography.captionSemibold)
            }
            .buttonStyle(.bordered)
            .accessibilityLabel("Add state mapping")
        }
    }

    private func entryCard(entry: DashboardStateMappingDraft, index: Int) -> some View {
        let entryDiags = entryDiagnostics(at: index)
        let mode: MatchMode = (entry.min != nil || entry.max != nil) ? .range : .exact

        return VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            entryHeaderRow(entry: entry, index: index)
            entryMatchModePicker(index: index, mode: mode)
            matcherInputs(entry: entry, index: index, mode: mode)

            ForEach(entryDiags, id: \.self) { diagnostic in
                Text(diagnostic.message)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.severityCritical)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(
                    entryDiags.isEmpty ? ObserveColors.borderSubtle : ObserveColors.severityCriticalBorder,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private func entryHeaderRow(entry: DashboardStateMappingDraft, index: Int) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            TextField(
                "State label",
                text: Binding(
                    get: { entry.label },
                    set: { newLabel in updateEntry(at: index) { $0.label = newLabel } }
                )
            )
            .textFieldStyle(.roundedBorder)
            .font(ObserveTypography.body)
            .accessibilityLabel("State \(index + 1) label")

            Picker(
                "Tone",
                selection: Binding(
                    get: { entry.tone },
                    set: { newTone in updateEntry(at: index) { $0.tone = newTone } }
                )
            ) {
                ForEach(DashboardStateTone.allCases, id: \.self) { tone in
                    Text(toneDisplayName(tone)).tag(tone)
                }
            }
            .pickerStyle(.menu)
            .accessibilityLabel("State \(index + 1) tone")

            Button(role: .destructive) {
                removeEntry(at: index)
            } label: {
                Image(systemName: "trash")
                    .font(ObserveTypography.caption)
            }
            .buttonStyle(.borderless)
            .accessibilityLabel("Remove state \(index + 1)")
        }
    }

    private func entryMatchModePicker(index: Int, mode: MatchMode) -> some View {
        Picker(
            "Matcher mode",
            selection: Binding(
                get: { mode },
                set: { newMode in switchMatchMode(at: index, to: newMode) }
            )
        ) {
            ForEach(MatchMode.allCases, id: \.self) { option in
                Text(option.rawValue).tag(option)
            }
        }
        .pickerStyle(.segmented)
        .accessibilityLabel("State \(index + 1) matcher mode")
    }

    @ViewBuilder
    private func matcherInputs(
        entry: DashboardStateMappingDraft,
        index: Int,
        mode: MatchMode
    ) -> some View {
        switch mode {
        case .exact:
            DashboardInspectorFiniteDoubleField(
                label: "Exact value",
                placeholder: "Exact numeric code (e.g. 1)",
                value: entry.value,
                allowEmpty: false,
                onCommit: { newValue in
                    updateEntry(at: index) { item in
                        item.value = newValue
                        item.min = nil
                        item.max = nil
                    }
                },
                onValidationStateChanged: onValidationStateChanged
            )
        case .range:
            HStack(spacing: ObserveSpacing.xs) {
                DashboardInspectorFiniteDoubleField(
                    label: "Min (inclusive)",
                    placeholder: "Min (>=)",
                    value: entry.min,
                    allowEmpty: true,
                    onCommit: { newMin in
                        updateEntry(at: index) { item in
                            item.value = nil
                            item.min = newMin
                        }
                    },
                    onValidationStateChanged: onValidationStateChanged
                )
                DashboardInspectorFiniteDoubleField(
                    label: "Max (exclusive)",
                    placeholder: "Max (<)",
                    value: entry.max,
                    allowEmpty: true,
                    onCommit: { newMax in
                        updateEntry(at: index) { item in
                            item.value = nil
                            item.max = newMax
                        }
                    },
                    onValidationStateChanged: onValidationStateChanged
                )
            }
        }
    }

    private func entryDiagnostics(at index: Int) -> [DashboardInspectorDiagnostic] {
        let exactPrefix = "state_map[\(index)]"
        let dottedPrefix = "state_map[\(index)]."
        return allDiagnostics.filter { diagnostic in
            guard let field = diagnostic.field else { return false }
            return field == exactPrefix || field.hasPrefix(dottedPrefix)
        }
    }

    private func updateEntry(at index: Int, mutate: (inout DashboardStateMappingDraft) -> Void) {
        guard mappings.indices.contains(index) else { return }
        var updated = mappings
        mutate(&updated[index])
        onUpdate(updated)
    }

    private func switchMatchMode(at index: Int, to newMode: MatchMode) {
        updateEntry(at: index) { item in
            switch newMode {
            case .exact:
                item.value = item.value ?? item.min ?? item.max ?? Double(index)
                item.min = nil
                item.max = nil
            case .range:
                let base = item.min ?? item.value ?? 0
                item.value = nil
                item.min = base
                item.max = item.max ?? (base + 1)
            }
        }
    }

    private func addEntry() {
        var updated = mappings
        let nextCode = nextUnusedIntegerCode(in: mappings)
        updated.append(
            DashboardStateMappingDraft(
                label: "State \(updated.count + 1)",
                tone: .info,
                value: nextCode
            )
        )
        onUpdate(updated)
    }

    private func removeEntry(at index: Int) {
        guard mappings.indices.contains(index) else { return }
        var updated = mappings
        updated.remove(at: index)
        onUpdate(updated)
    }

    private func nextUnusedIntegerCode(in entries: [DashboardStateMappingDraft]) -> Double {
        let used = Set(entries.compactMap(\.value))
        var candidate = 0
        while used.contains(Double(candidate)) {
            candidate += 1
        }
        return Double(candidate)
    }

    private func toneDisplayName(_ tone: DashboardStateTone) -> String {
        switch tone {
        case .healthy: return "Healthy"
        case .warning: return "Warning"
        case .critical: return "Critical"
        case .info: return "Info"
        case .neutral: return "Neutral"
        }
    }
}
