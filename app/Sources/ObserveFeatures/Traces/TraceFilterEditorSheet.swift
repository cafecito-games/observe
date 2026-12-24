// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Draft-based native filter editor sheet for the **Traces** tab.
///
/// Mutates only a local ``TraceFilterState`` draft while open: **Cancel** discards all edits with
/// zero network work, **Reset** clears draft filters while keeping the active time range, and
/// **Apply** validates field-level constraints and commits once atomically to ``TracesListStore``.
@MainActor
internal struct TraceFilterEditorSheet: View {
    @Environment(\.dismiss) internal var dismiss
    @Environment(\.locale) private var locale
    @Environment(\.timeZone) private var timeZone

    private let system: any SystemService
    @Bindable internal var store: TracesListStore
    @State internal var draft: TraceFilterState
    @State internal var minDurationText: String
    @State internal var maxDurationText: String
    @State internal var minDurationParseError: String?
    @State internal var maxDurationParseError: String?
    @State internal var serverValidationError: String?

    internal init(store: TracesListStore, system: any SystemService) {
        self.system = system
        self.store = store
        var initial = store.filter
        initial.queryText = store.searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        self._draft = State(initialValue: initial)
        self._minDurationText = State(
            initialValue: TraceListPresentation.editableDurationText(
                milliseconds: initial.minimumDurationMilliseconds
            )
        )
        self._maxDurationText = State(
            initialValue: TraceListPresentation.editableDurationText(
                milliseconds: initial.maximumDurationMilliseconds
            )
        )
    }

    internal var draftValidation: TraceFilterValidation {
        draft.validate()
    }

    internal var effectiveDurationError: String? {
        minDurationParseError
            ?? maxDurationParseError
            ?? draftValidation.minimumDurationError
            ?? draftValidation.maximumDurationError
            ?? draftValidation.durationRangeError
    }

    internal var canApply: Bool {
        minDurationParseError == nil
            && maxDurationParseError == nil
            && draftValidation.isValid
    }

    private var applyTitle: String {
        TraceListPresentation.applyButtonTitle(
            draft: draft,
            activeFilter: store.filter,
            facets: store.facets,
            locale: locale,
            timeZone: timeZone
        )
    }

    internal var body: some View {
        NavigationStack {
            Form {
                ProjectFilterChip(project: draft.project, system: system) { draft.project = $0 }

                TraceFacetInlineStatusSection(
                    facetState: store.facets,
                    valuesTruncated: store.facets.isFieldsTruncated,
                    onRetry: { Task { await store.retryFacets() } }
                )

                outcomeSection
                durationSection
                scopeSection
                tagsSection
            }
            .navigationTitle("Trace Filters")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        dismiss()
                    }
                    .accessibilityIdentifier("trace-filter-cancel-button")
                }

                ToolbarItem(placement: .topBarTrailing) {
                    Button("Reset") {
                        resetDraft()
                    }
                    .disabled(!draft.hasActiveNonSearchFilters)
                    .accessibilityIdentifier("trace-filter-reset-button")
                }
            }
            .safeAreaInset(edge: .bottom) {
                applyFooterBar
            }
        }
        .presentationDragIndicator(.visible)
    }

    private var outcomeSection: some View {
        Section("Outcome") {
            ObserveFilterRow(
                title: "Errors only",
                subtitle: "Any transaction or child span failed",
                countText: store.facets.errorOutcomeCount.map(TraceListPresentation.formattedCount),
                accessory: .checkmark(isSelected: draft.errorsOnly),
                accessibilityLabel: "Errors only",
                accessibilityHint: "Include only traces with at least one error",
                action: {
                    draft.errorsOnly.toggle()
                }
            )
            .accessibilityIdentifier("trace-filter-errors-only-row")
        }
    }

    private var durationSection: some View {
        let selectedPreset = TraceDurationPreset.matching(
            minimumMilliseconds: draft.minimumDurationMilliseconds,
            maximumMilliseconds: draft.maximumDurationMilliseconds
        )

        return Section {
            durationPresetGrid(selectedPreset: selectedPreset)
                .listRowInsets(EdgeInsets(top: 10, leading: 12, bottom: 10, trailing: 12))

            HStack(spacing: ObserveSpacing.md) {
                durationTextField(
                    label: "Min (ms)",
                    accessibilityLabel: "Minimum duration in milliseconds",
                    text: $minDurationText,
                    onChange: updateMinimumDuration
                )
                durationTextField(
                    label: "Max (ms)",
                    accessibilityLabel: "Maximum duration in milliseconds",
                    text: $maxDurationText,
                    onChange: updateMaximumDuration
                )
            }
        } header: {
            Text("Duration")
        } footer: {
            if let durationError = effectiveDurationError {
                Text(durationError)
                    .foregroundStyle(ObserveSeverity.critical.color)
            } else {
                Text("Filters by whole-trace duration across all transactions in the trace.")
            }
        }
    }

    private func durationTextField(
        label: String,
        accessibilityLabel: String,
        text: Binding<String>,
        onChange: @escaping (String) -> Void
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)
            TextField("Any", text: text)
                .font(ObserveTypography.code)
                .keyboardType(.decimalPad)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .onChange(of: text.wrappedValue) { _, newValue in
                    onChange(newValue)
                }
                .accessibilityLabel(accessibilityLabel)
        }
    }

    private func durationPresetGrid(selectedPreset: TraceDurationPreset?) -> some View {
        LazyVGrid(
            columns: [GridItem(.adaptive(minimum: 72), spacing: ObserveSpacing.xs)],
            spacing: ObserveSpacing.xs
        ) {
            ForEach(TraceDurationPreset.allCases) { preset in
                let hasNoParseErrors = minDurationParseError == nil && maxDurationParseError == nil
                let isSelected = selectedPreset == preset && hasNoParseErrors
                ObserveFilterChip.toggle(
                    preset.title,
                    isSelected: isSelected,
                    selectedTone: preset == .any ? .accent : .severity(.warning),
                    accessibilityLabel: "Minimum duration \(preset.title)",
                    action: {
                        applyDurationPreset(preset)
                    }
                )
            }
        }
    }

    private var applyFooterBar: some View {
        let activeError = serverValidationError ?? effectiveDurationError ?? draftValidation.firstErrorMessage
        return VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if let activeError {
                Text(activeError)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveSeverity.critical.color)
            }

            Button(action: applyDraft) {
                Text(applyTitle)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity, minHeight: ObserveFilterMetrics.minimumTouchTarget)
                    .background(canApply ? ObserveColors.accent : ObserveColors.borderStrong)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!canApply)
            .accessibilityIdentifier("trace-filter-apply-button")
        }
        .padding(.horizontal, ObserveSpacing.lg)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveColors.backgroundPrimary)
        .overlay(alignment: .top) {
            Divider()
        }
    }
}
