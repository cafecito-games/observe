// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Search input, level chips, active service/environment/attribute chips, and add-filter sheet
/// controlling both paginated log history and live SSE tail filters.
@MainActor
internal struct LogFilterBarView: View {
    @Bindable private var store: LogTailStore
    @State private var draftQuery: String
    @State private var isPresentingFilterEditor = false

    private static let displayLevels: [LogLevel] = [.error, .warn, .info, .debug, .fatal, .trace]

    internal init(store: LogTailStore) {
        self.store = store
        self._draftQuery = State(initialValue: store.filter.queryText)
    }

    internal var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            searchField
            filterChipsRow
        }
        .onChange(of: store.filter.queryText) { _, updated in
            if draftQuery != updated {
                draftQuery = updated
            }
        }
        .sheet(isPresented: $isPresentingFilterEditor) {
            LogAttributeFilterEditorSheet(store: store)
                .presentationDetents([.medium])
        }
    }

    private var searchField: some View {
        ObserveTelemetrySearchField(
            text: $draftQuery,
            prompt: "Search logs…",
            isMonospaced: true,
            submitLabel: .search,
            accessibilityLabel: "Search logs",
            clearAccessibilityLabel: "Clear search",
            onSubmit: {
                store.applyQueryText(draftQuery)
            },
            onClear: {
                store.applyQueryText("")
            }
        )
    }

    private var filterChipsRow: some View {
        ObserveFilterChipRail(
            spacing: ObserveFilterMetrics.chipSpacing,
            horizontalInset: ObserveSpacing.xl,
            bleedsToHorizontalEdges: true,
            accessibilityLabel: "Log filters"
        ) {
            ForEach(Self.displayLevels, id: \.self) { level in
                levelChip(for: level)
            }

            if !store.filter.service.isEmpty {
                ObserveFilterChip.removable(
                    "service=\(store.filter.service)",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter service equals \(store.filter.service)",
                    onRemove: {
                        store.setService("")
                    }
                )
            }

            if !store.filter.environment.isEmpty {
                ObserveFilterChip.removable(
                    "env=\(store.filter.environment)",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter environment equals \(store.filter.environment)",
                    onRemove: {
                        store.setEnvironment("")
                    }
                )
            }

            if let traceID = store.filter.traceID {
                let abbreviated = LogRecordDisplayHelper.abbreviatedTraceID(traceID)
                ObserveFilterChip.removable(
                    "trace=\(abbreviated)",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter trace equals \(abbreviated)",
                    onRemove: {
                        store.clearTraceFilter()
                    }
                )
            }

            if let issueGroupID = store.filter.issueGroupID {
                ObserveFilterChip.removable(
                    "issue=\(issueGroupID)",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter issue equals \(issueGroupID)",
                    onRemove: {
                        store.clearIssueFilter()
                    }
                )
            }

            ForEach(store.filter.sortedAttributes, id: \.key) { pair in
                ObserveFilterChip.removable(
                    "\(pair.key)=\(pair.value)",
                    isMonospaced: true,
                    removeAccessibilityLabel: "Remove filter \(pair.key) equals \(pair.value)",
                    onRemove: {
                        store.removeAttribute(key: pair.key)
                    }
                )
            }

            ObserveFilterChip.addFilter(
                "Filter",
                accessibilityLabel: "Add service, environment, or attribute filter",
                action: {
                    isPresentingFilterEditor = true
                }
            )

            if store.filter.hasActiveFilters {
                ObserveFilterChip.clear(
                    "Clear",
                    style: .inlineText,
                    accessibilityLabel: "Clear all log filters",
                    action: {
                        draftQuery = ""
                        store.clearAllFilters()
                    }
                )
            }
        }
    }

    private func levelChip(for level: LogLevel) -> some View {
        ObserveFilterChip.toggle(
            level.rawValue,
            isSelected: store.filter.selectedLevels.contains(level),
            selectedTone: selectedTone(for: level),
            accessibilityLabel: "\(level.rawValue) level filter",
            action: {
                store.toggleLevel(level)
            }
        )
    }

    private func selectedTone(for level: LogLevel) -> ObserveFilterChipTone {
        switch level {
        case .fatal,
            .error:
            return .severity(.critical)
        case .warn:
            return .severity(.warning)
        case .info,
            .debug,
            .trace:
            return .accent
        }
    }
}

@MainActor
private struct LogAttributeFilterEditorSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable private var store: LogTailStore

    @State private var service: String
    @State private var environment: String
    @State private var attributeKey: String = ""
    @State private var attributeValue: String = ""

    init(store: LogTailStore) {
        self.store = store
        self._service = State(initialValue: store.filter.service)
        self._environment = State(initialValue: store.filter.environment)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Scope") {
                    TextField("Service (e.g. checkout-api)", text: $service)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("Environment (e.g. production)", text: $environment)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Section("Attribute Filter (attr=key=value)") {
                    TextField("Key (e.g. region)", text: $attributeKey)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("Value (e.g. eu)", text: $attributeValue)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
            }
            .navigationTitle("Log Filters")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Apply") {
                        applyFilters()
                        dismiss()
                    }
                }
            }
        }
    }

    private func applyFilters() {
        store.setService(service)
        store.setEnvironment(environment)
        let trimmedKey = attributeKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedKey.isEmpty {
            store.setAttribute(key: trimmedKey, value: attributeValue)
        }
    }
}
