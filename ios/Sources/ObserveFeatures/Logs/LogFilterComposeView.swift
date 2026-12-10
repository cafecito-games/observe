// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Step 2 of the progressive log filter builder: choose an operator (`equals`, `matches`,
/// `is not`, `exists`), select reported values or enter a custom value/pattern, preview live
/// wildcard matches, validate fail-closed, and apply atomically.
@MainActor
internal struct LogFilterComposeView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Bindable private var store: LogTailStore

    let field: LogPredicateField
    let initialPredicate: LogPredicate?
    let onApply: (LogPredicate) -> Void
    let onRemove: (() -> Void)?
    let onReenroll: (ObserveError) -> Void

    @State private var selectedOperator: LogPredicateOperator
    @State private var valueText: String

    init(
        store: LogTailStore,
        field: LogPredicateField,
        initialPredicate: LogPredicate?,
        onApply: @escaping (LogPredicate) -> Void,
        onRemove: (() -> Void)?,
        onReenroll: @escaping (ObserveError) -> Void
    ) {
        self.store = store
        self.field = field
        self.initialPredicate = initialPredicate
        self.onApply = onApply
        self.onRemove = onRemove
        self.onReenroll = onReenroll
        self._selectedOperator = State(initialValue: initialPredicate?.operator ?? .equals)
        self._valueText = State(initialValue: initialPredicate?.value ?? "")
    }

    private var validationError: LogPredicateValidationError? {
        LogFilterBuilderValidation.validateDraft(
            field: field,
            operator: selectedOperator,
            value: valueText,
            activePredicates: store.filter.canonicalPredicates,
            isEditingExistingField: initialPredicate != nil
        )
    }

    private var canApply: Bool {
        validationError == nil
    }

    private var fieldFacet: LogFacetField? {
        store.facetDiscovery.facetField(for: field)
    }

    var body: some View {
        Form {
            fieldHeaderSection
            operatorSection

            if selectedOperator == .exists {
                existsExplanationSection
            } else {
                valueInputSection
                if selectedOperator == .matches {
                    LogFilterWildcardPreviewSection(
                        preview: store.wildcardPreview,
                        pattern: valueText,
                        onRetry: { triggerWildcardPreview(for: valueText) },
                        onReenroll: onReenroll
                    )
                } else {
                    reportedValuesSection
                }
            }

            if let onRemove {
                Section {
                    Button(role: .destructive, action: onRemove) {
                        Label("Remove filter", systemImage: "trash")
                            .frame(maxWidth: .infinity, alignment: .center)
                    }
                    .listRowBackground(ObserveColors.surfaceCard)
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(field.displayKey)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button("Apply", action: applyDraft)
                    .fontWeight(.semibold)
                    .disabled(!canApply)
            }
        }
        .onAppear {
            if initialPredicate != nil {
                store.loadFacetsIfNeeded(for: store.filter, excludingField: field)
            }
            if selectedOperator == .matches, !valueText.isEmpty {
                triggerWildcardPreview(for: valueText)
            }
        }
        .onChange(of: selectedOperator) { _, updated in
            if updated == .matches {
                triggerWildcardPreview(for: valueText)
            } else {
                store.cancelWildcardPreview()
            }
        }
        .onChange(of: valueText) { _, updated in
            if selectedOperator == .matches {
                triggerWildcardPreview(for: updated)
            }
        }
    }
}

extension LogFilterComposeView {
    private var fieldHeaderSection: some View {
        Section {
            HStack(spacing: ObserveSpacing.sm) {
                Text(field.canonicalKey)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                Spacer()
                Text(field.kind == .promoted ? "Promoted" : "Attribute")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xxs)
                    .background(ObserveColors.accentSurface)
                    .clipShape(Capsule())
            }
            .listRowBackground(ObserveColors.surfaceCard)
        }
    }

    private var operatorSection: some View {
        Section("Operator") {
            if dynamicTypeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(LogPredicateOperator.allCases, id: \.self) { op in
                        ObserveFilterRow(
                            title: op.displayTitle,
                            accessory: .checkmark(isSelected: selectedOperator == op),
                            accessibilityLabel: "Operator \(op.displayTitle)",
                            action: { selectedOperator = op }
                        )
                    }
                }
                .listRowBackground(ObserveColors.surfaceCard)
            } else {
                Picker("Operator", selection: $selectedOperator) {
                    ForEach(LogPredicateOperator.allCases, id: \.self) { op in
                        Text(op.displayTitle).tag(op)
                    }
                }
                .pickerStyle(.segmented)
                .accessibilityLabel("Predicate operator")
                .listRowBackground(ObserveColors.surfaceCard)
            }
        }
    }

    private var existsExplanationSection: some View {
        Section("Presence Check") {
            Text(
                "Matches logs where \(field.displayKey) is present and non-empty. No value is required."
            )
            .font(ObserveTypography.bodySecondary)
            .foregroundStyle(ObserveColors.textSecondary)
            .listRowBackground(ObserveColors.surfaceCard)
        }
    }

    private var valueInputSection: some View {
        let literalNote =
            "Wildcard characters (*, ?, \\) will be matched literally. "
            + "Switch to 'matches' for glob matching."
        let wildcardHelp =
            "Use * to match any characters and ? to match one character. "
            + "Escape literal characters with \\*, \\?, or \\\\."

        return Section {
            TextField(
                selectedOperator == .matches
                    ? "Wildcard pattern (e.g. uzir-*)"
                    : "Enter or select a value",
                text: $valueText
            )
            .font(ObserveTypography.code)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .submitLabel(.done)
            .onSubmit {
                if canApply {
                    applyDraft()
                }
            }
            .accessibilityLabel(
                selectedOperator == .matches
                    ? "Wildcard pattern for \(field.accessibleName)"
                    : "Value for \(field.accessibleName)"
            )
            .listRowBackground(ObserveColors.surfaceCard)

            if let validationError {
                Label(validationError.localizedDescription, systemImage: "exclamationmark.circle")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveSeverity.critical.color)
                    .listRowBackground(ObserveColors.surfaceCard)
            } else if selectedOperator == .equals, LogGlob.containsSpecialCharacters(valueText) {
                Label(literalNote, systemImage: "info.circle")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .listRowBackground(ObserveColors.surfaceCard)
            }
        } header: {
            Text(selectedOperator == .matches ? "Wildcard Pattern" : "Value")
        } footer: {
            if selectedOperator == .matches {
                Text(wildcardHelp)
            }
        }
    }

    private var reportedValuesSection: some View {
        Section("Reported Values") {
            if store.facetDiscovery.isInitialLoading {
                HStack(spacing: ObserveSpacing.sm) {
                    ProgressView().controlSize(.small)
                    Text("Loading reported values…")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .listRowBackground(ObserveColors.surfaceCard)
            } else if let facet = fieldFacet, !facet.values.isEmpty {
                if store.facetDiscovery.isShowingStaleResults {
                    Text("Showing previous counts (stale). Retry discovery or enter a custom value.")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveSeverity.warning.color)
                        .listRowBackground(ObserveSeverity.warning.surfaceColor)
                }

                ForEach(facet.values) { item in
                    ObserveFilterRow(
                        title: item.value,
                        countText: "\(item.count)",
                        accessory: .checkmark(isSelected: valueText == item.value),
                        accessibilityLabel: "\(item.value), \(item.count) matching logs",
                        action: { valueText = item.value }
                    )
                    .listRowBackground(ObserveColors.surfaceCard)
                }

                if facet.valuesTruncated {
                    let truncatedCopy =
                        "Showing top \(facet.values.count) reported values. "
                        + "Enter a custom value above if yours isn't listed."
                    Text(truncatedCopy)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .listRowBackground(ObserveColors.surfaceControl)
                }
            } else {
                let emptyCopy =
                    "No values were reported for \(field.displayKey) in this window. "
                    + "You can still enter a custom value above."
                Text(emptyCopy)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .listRowBackground(ObserveColors.surfaceCard)
            }
        }
    }

    private func triggerWildcardPreview(for pattern: String) {
        let baseFilter = store.filter.removingPredicate(for: field)
        store.scheduleWildcardPreview(for: field, pattern: pattern, baseFilter: baseFilter)
    }

    private func applyDraft() {
        guard canApply else {
            return
        }
        let predicate = LogPredicate(
            field: field,
            operator: selectedOperator,
            value: selectedOperator == .exists ? nil : valueText
        )
        onApply(predicate)
    }
}
