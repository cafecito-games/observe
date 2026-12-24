// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Sheet listing device-local saved log filters scoped to the active server profile, with
/// one-tap recall, rename, swipe-delete, unreadable-record cleanup, and fail-closed persistence
/// error presentation.
@MainActor
internal struct LogSavedFiltersSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable private var store: LogTailStore
    let onRecalled: () -> Void

    @State private var isPresentingSaveCurrent = false
    @State private var renamingRecord: SavedLogFilterRecord?

    init(
        store: LogTailStore,
        onRecalled: @escaping () -> Void = {}
    ) {
        self.store = store
        self.onRecalled = onRecalled
    }

    private var hasNoVisibleSavedContent: Bool {
        store.savedFilters.isEmpty
            && store.unreadableSavedFilters.isEmpty
            && store.savedFiltersPersistenceError == nil
    }

    var body: some View {
        NavigationStack {
            Group {
                if hasNoVisibleSavedContent {
                    let subtitle =
                        "Save your current log search, severity levels, predicates, "
                        + "and window for one-tap recall on this device."
                    ObserveEmptyStateView(
                        systemImage: "bookmark",
                        title: "No saved log filters",
                        subtitle: subtitle,
                        actionTitle: store.canSaveFilters ? "Save current filter" : nil,
                        onAction: store.canSaveFilters ? { isPresentingSaveCurrent = true } : nil
                    )
                } else {
                    List {
                        if let errorMessage = store.savedFiltersPersistenceError {
                            Section {
                                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                                    Label("Saved filters unavailable", systemImage: "exclamationmark.triangle")
                                        .font(ObserveTypography.captionSemibold)
                                        .foregroundStyle(ObserveSeverity.critical.color)
                                    Text(errorMessage)
                                        .font(ObserveTypography.caption)
                                        .foregroundStyle(ObserveColors.textSecondary)
                                }
                                .padding(.vertical, ObserveSpacing.xxs)
                                .listRowBackground(ObserveSeverity.critical.surfaceColor)
                            }
                        }

                        if !store.savedFilters.isEmpty {
                            Section("Saved Filters") {
                                ForEach(store.savedFilters) { record in
                                    Button {
                                        if store.recallSavedFilter(record) {
                                            onRecalled()
                                            dismiss()
                                        }
                                    } label: {
                                        savedFilterRow(record)
                                    }
                                    .buttonStyle(.plain)
                                    .listRowBackground(ObserveColors.surfaceCard)
                                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                        Button(role: .destructive) {
                                            store.deleteSavedFilter(id: record.id)
                                        } label: {
                                            Label("Delete", systemImage: "trash")
                                        }

                                        Button {
                                            renamingRecord = record
                                        } label: {
                                            Label("Rename", systemImage: "pencil")
                                        }
                                        .tint(ObserveColors.accent)
                                    }
                                    .accessibilityAction(named: "Rename") {
                                        renamingRecord = record
                                    }
                                    .accessibilityAction(named: "Delete") {
                                        store.deleteSavedFilter(id: record.id)
                                    }
                                }
                            }
                        }

                        if !store.unreadableSavedFilters.isEmpty {
                            Section {
                                ForEach(store.unreadableSavedFilters) { record in
                                    unreadableFilterRow(record)
                                        .listRowBackground(ObserveSeverity.warning.surfaceColor)
                                        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                                            Button(role: .destructive) {
                                                store.deleteSavedFilter(id: record.id)
                                            } label: {
                                                Label("Delete", systemImage: "trash")
                                            }
                                        }
                                }
                            } header: {
                                Text("Unreadable Saved Filters")
                            } footer: {
                                let footerText =
                                    "These records cannot be recalled because their payload format "
                                    + "is unsupported or damaged. Swipe to delete."
                                Text(footerText)
                            }
                        }
                    }
                    .listStyle(.insetGrouped)
                    .scrollContentBackground(.hidden)
                }
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Saved Filters")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .primaryAction) {
                    Button("Save Current") {
                        isPresentingSaveCurrent = true
                    }
                    .disabled(!store.canSaveFilters)
                }
            }
            .sheet(isPresented: $isPresentingSaveCurrent) {
                LogSaveFilterSheet(store: store)
            }
            .sheet(item: $renamingRecord) { record in
                LogRenameSavedFilterSheet(store: store, record: record)
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .onAppear {
            store.loadSavedFilters()
        }
    }

    private func savedFilterRow(_ record: SavedLogFilterRecord) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(record.title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            if let snapshot = record.snapshot {
                Text(snapshot.summaryLine)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(3)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.vertical, ObserveSpacing.xxs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }

    private func unreadableFilterRow(_ record: SavedLogFilterRecord) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack {
                Text(record.title)
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                Spacer()
                Button(role: .destructive) {
                    store.deleteSavedFilter(id: record.id)
                } label: {
                    Text("Delete")
                        .font(ObserveTypography.captionSemibold)
                }
            }

            if let failure = record.payloadState.failureDescription {
                Text(failure)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.vertical, ObserveSpacing.xxs)
    }
}

/// Sheet prompting for a title and previewing the exact persisted filter snapshot before saving.
@MainActor
internal struct LogSaveFilterSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable private var store: LogTailStore

    @State private var title: String
    @State private var inlineError: String?

    init(store: LogTailStore) {
        self.store = store
        self._title = State(initialValue: "")
    }

    private var snapshot: SavedLogFilterSnapshot {
        store.filter.toSavedSnapshot()
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField(snapshot.defaultTitle, text: $title)
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .submitLabel(.done)
                        .onSubmit {
                            performSave()
                        }
                } header: {
                    Text("Filter Name")
                } footer: {
                    Text("Leave blank to use \"\(snapshot.defaultTitle)\".")
                }
                .listRowBackground(ObserveColors.surfaceCard)

                Section("Filter Snapshot") {
                    if !snapshot.queryText.isEmpty {
                        snapshotRow("Search", value: snapshot.queryText)
                    }
                    if !snapshot.levels.isEmpty {
                        snapshotRow("Levels", value: snapshot.levels.map(\.rawValue).joined(separator: ", "))
                    }
                    ForEach(snapshot.predicates) { predicate in
                        snapshotRow(predicate.field.displayKey, value: predicate.displayText)
                    }
                    snapshotRow("Window", value: snapshot.timeRange.shortLabel)
                }
                .listRowBackground(ObserveColors.surfaceCard)

                if let errorMessage = inlineError ?? store.savedFiltersPersistenceError {
                    Section {
                        Label(errorMessage, systemImage: "exclamationmark.triangle")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveSeverity.critical.color)
                            .listRowBackground(ObserveSeverity.critical.surfaceColor)
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Save Filter")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        performSave()
                    }
                    .fontWeight(.semibold)
                    .disabled(!store.canSaveFilters)
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func performSave() {
        if store.saveCurrentFilter(title: title) != nil {
            inlineError = nil
            dismiss()
        } else {
            inlineError = store.savedFiltersPersistenceError ?? "Unable to save log filter."
        }
    }

    private func snapshotRow(_ label: String, value: String) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.md) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
            Spacer()
            Text(value)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.trailing)
        }
    }
}

/// Sheet renaming an existing saved log filter while preserving its snapshot and creation timestamp.
@MainActor
internal struct LogRenameSavedFilterSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable private var store: LogTailStore
    let record: SavedLogFilterRecord

    @State private var title: String
    @State private var inlineError: String?

    init(store: LogTailStore, record: SavedLogFilterRecord) {
        self.store = store
        self.record = record
        self._title = State(initialValue: record.title)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Filter Name") {
                    TextField(record.snapshot?.defaultTitle ?? record.title, text: $title)
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .submitLabel(.done)
                        .onSubmit {
                            performRename()
                        }
                }
                .listRowBackground(ObserveColors.surfaceCard)

                if let inlineError {
                    Section {
                        Label(inlineError, systemImage: "exclamationmark.triangle")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveSeverity.critical.color)
                            .listRowBackground(ObserveSeverity.critical.surfaceColor)
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Rename Filter")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        performRename()
                    }
                    .fontWeight(.semibold)
                }
            }
        }
        .presentationDetents([.medium])
    }

    private func performRename() {
        if store.renameSavedFilter(id: record.id, title: title) != nil {
            inlineError = nil
            dismiss()
        } else {
            inlineError = store.savedFiltersPersistenceError ?? "Unable to rename saved filter."
        }
    }
}
