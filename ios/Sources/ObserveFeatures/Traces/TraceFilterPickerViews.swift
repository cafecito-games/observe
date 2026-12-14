// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Multi-select contextual facet picker for trace `service` and `operation` filters.
@MainActor
internal struct TraceMultiValueFacetPickerView: View {
    let title: String
    let valuePlaceholder: String
    let facetField: TraceFacetField?
    let facetState: TraceFacetDiscoveryState
    @Binding var selectedValues: [String]
    let onRetryFacets: () -> Void

    @State private var customValue: String = ""
    @State private var customError: String?

    private var unselectedKnownValues: [TraceFacetValue] {
        facetField?.values ?? []
    }

    private var customSelectedValues: [String] {
        let known = Set(unselectedKnownValues.map(\.value))
        return selectedValues.filter { !known.contains($0) }.sorted()
    }

    internal var body: some View {
        Form {
            TraceFacetInlineStatusSection(
                facetState: facetState,
                valuesTruncated: facetField?.valuesTruncated ?? false,
                onRetry: onRetryFacets
            )

            if !customSelectedValues.isEmpty {
                Section("Selected") {
                    ForEach(customSelectedValues, id: \.self) { value in
                        ObserveFilterRow(
                            title: value,
                            subtitle: "Custom filter",
                            accessory: .checkmark(isSelected: true),
                            accessibilityLabel: "\(title) \(value)",
                            action: { toggle(value) }
                        )
                    }
                }
            }

            Section(facetState.isPartialCoverage ? "Available in searched interval" : "Available in window") {
                if unselectedKnownValues.isEmpty {
                    Text(emptyMessage)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textMuted)
                } else {
                    ForEach(unselectedKnownValues) { item in
                        let isSelected = selectedValues.contains(item.value)
                        ObserveFilterRow(
                            title: item.value,
                            countText: TraceListPresentation.formattedCount(item.count),
                            accessory: .checkmark(isSelected: isSelected),
                            accessibilityLabel: "\(title) \(item.value)",
                            action: { toggle(item.value) }
                        )
                    }
                }
            }

            Section {
                customEntryRow
            } header: {
                Text("Custom value")
            } footer: {
                if let customError {
                    Text(customError)
                        .foregroundStyle(ObserveSeverity.critical.color)
                } else if facetField?.valuesTruncated == true {
                    let message =
                        facetState.isPartialCoverage
                        ? "More values exist in the searched interval than shown above. "
                            + "Enter an exact value if needed."
                        : "More values exist in this time window than shown above. "
                            + "Enter an exact value if needed."
                    Text(message)
                }
            }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !selectedValues.isEmpty {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Clear") {
                        selectedValues = []
                    }
                }
            }
        }
    }

    private var emptyMessage: String {
        if facetState.isInitialLoading {
            return "Loading contextual values…"
        }
        if facetState.status.isUnsupportedServer {
            return "Server facets are unavailable. Enter a custom value below."
        }
        if facetState.status.error != nil {
            return "Could not load contextual values. Retry above or enter a value manually."
        }
        if facetState.isPartialCoverage {
            return "No values reported in the searched interval."
        }
        return "No values reported in this window."
    }

    private var customEntryRow: some View {
        HStack(spacing: ObserveSpacing.sm) {
            TextField(valuePlaceholder, text: $customValue)
                .font(ObserveTypography.code)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.done)
                .onSubmit(addCustomValue)
                .onChange(of: customValue) { _, _ in
                    if customError != nil {
                        customError = nil
                    }
                }

            Button("Add", action: addCustomValue)
                .font(ObserveTypography.bodySemibold)
                .disabled(customValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
    }

    private func toggle(_ value: String) {
        if let index = selectedValues.firstIndex(of: value) {
            selectedValues.remove(at: index)
        } else {
            selectedValues.append(value)
            selectedValues.sort()
        }
    }

    private func addCustomValue() {
        let trimmed = customValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            customError = "Enter a non-empty value."
            return
        }
        if !selectedValues.contains(trimmed) {
            selectedValues.append(trimmed)
            selectedValues.sort()
        }
        customValue = ""
        customError = nil
    }
}

/// Single-select contextual facet picker for `environment`, `release`, and `server_id` filters.
@MainActor
internal struct TraceSingleValueFacetPickerView: View {
    let title: String
    let anyLabel: String
    let valuePlaceholder: String
    let facetField: TraceFacetField?
    let facetState: TraceFacetDiscoveryState
    @Binding var selectedValue: String?
    let onRetryFacets: () -> Void

    @State private var customValue: String = ""
    @State private var customError: String?

    private var knownValues: [TraceFacetValue] {
        facetField?.values ?? []
    }

    private var customSelectedValue: String? {
        guard let selectedValue else {
            return nil
        }
        let isKnown = knownValues.contains(where: { $0.value == selectedValue })
        return isKnown ? nil : selectedValue
    }

    internal var body: some View {
        Form {
            TraceFacetInlineStatusSection(
                facetState: facetState,
                valuesTruncated: facetField?.valuesTruncated ?? false,
                onRetry: onRetryFacets
            )

            Section {
                ObserveFilterRow(
                    title: anyLabel,
                    accessory: .checkmark(isSelected: selectedValue == nil),
                    action: { selectedValue = nil }
                )

                if let customSelectedValue {
                    ObserveFilterRow(
                        title: customSelectedValue,
                        subtitle: "Custom filter",
                        accessory: .checkmark(isSelected: true),
                        action: { selectedValue = nil }
                    )
                }

                ForEach(knownValues) { item in
                    ObserveFilterRow(
                        title: item.value,
                        countText: TraceListPresentation.formattedCount(item.count),
                        accessory: .checkmark(isSelected: selectedValue == item.value),
                        action: {
                            selectedValue = (selectedValue == item.value) ? nil : item.value
                        }
                    )
                }
            } header: {
                Text(facetState.isPartialCoverage ? "Available in searched interval" : "Available in window")
            }

            Section {
                HStack(spacing: ObserveSpacing.sm) {
                    TextField(valuePlaceholder, text: $customValue)
                        .font(ObserveTypography.code)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.done)
                        .onSubmit(applyCustomValue)
                        .onChange(of: customValue) { _, _ in
                            if customError != nil {
                                customError = nil
                            }
                        }

                    Button("Use", action: applyCustomValue)
                        .font(ObserveTypography.bodySemibold)
                        .disabled(customValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            } header: {
                Text("Custom value")
            } footer: {
                if let customError {
                    Text(customError)
                        .foregroundStyle(ObserveSeverity.critical.color)
                } else if facetField?.valuesTruncated == true {
                    let message =
                        facetState.isPartialCoverage
                        ? "More values exist in the searched interval than shown above. "
                            + "Enter an exact value if needed."
                        : "More values exist in this window than shown above. "
                            + "Enter an exact value if needed."
                    Text(message)
                }
            }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
    }

    private func applyCustomValue() {
        let trimmed = customValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            customError = "Enter a non-empty value."
            return
        }
        selectedValue = trimmed
        customValue = ""
        customError = nil
    }
}
