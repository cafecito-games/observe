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
        sheetContent
            .observeSheetChrome(
                title: "Saved Filters",
                cancellation: ObserveSheetAction("Done") {
                    dismiss()
                },
                confirmation: ObserveSheetAction(
                    saveActionTitle,
                    isDisabled: !store.canSaveFilters
                ) {
                    isPresentingSaveCurrent = true
                }
            )
            .sheet(isPresented: $isPresentingSaveCurrent) {
                LogSaveFilterSheet(store: store)
            }
            .sheet(item: $renamingRecord) { record in
                LogRenameSavedFilterSheet(store: store, record: record)
            }
            .observeSheetSizing(.form)
            .onAppear {
                store.loadSavedFilters()
            }
    }

    private var saveActionTitle: String {
        #if os(macOS)
            return "Save Current Filter…"
        #else
            return "Save Current"
        #endif
    }

    @ViewBuilder
    private var sheetContent: some View {
        if hasNoVisibleSavedContent {
            let subtitle =
                "Save your current log search, severity levels, predicates, "
                + "and window for one-tap recall on this \(ObserveDeviceNoun.current)."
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
                    savedFiltersSection
                }

                if !store.unreadableSavedFilters.isEmpty {
                    unreadableSavedFiltersSection
                }
            }
            .observeGroupedListStyle()
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundPrimary)
        }
    }

    @ViewBuilder
    private var savedFiltersSection: some View {
        #if os(macOS)
            // macOS omits the duplicate section header because the sheet title already reads "Saved Filters".
            Section {
                savedFilterRows
            }
        #else
            Section("Saved Filters") {
                savedFilterRows
            }
        #endif
    }

    private var savedFilterRows: some View {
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
            .observeSheetListRowBackground()
            .listRowSeparatorTint(ObserveColors.borderSubtle)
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
            .contextMenu {
                Button {
                    renamingRecord = record
                } label: {
                    Label("Rename", systemImage: "pencil")
                }

                Button(role: .destructive) {
                    store.deleteSavedFilter(id: record.id)
                } label: {
                    Label("Delete", systemImage: "trash")
                }
            }
            .accessibilityAction(named: "Rename") {
                renamingRecord = record
            }
            .accessibilityAction(named: "Delete") {
                store.deleteSavedFilter(id: record.id)
            }
        }
    }

    private var unreadableSavedFiltersSection: some View {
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
                    .contextMenu {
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
            #if os(macOS)
                let footerText =
                    "These records cannot be recalled because their payload format "
                    + "is unsupported or damaged. Choose Delete to remove."
            #else
                let footerText =
                    "These records cannot be recalled because their payload format "
                    + "is unsupported or damaged. Swipe to delete."
            #endif
            Text(footerText)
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
            .observeSheetListRowBackground()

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
            .observeSheetListRowBackground()

            if let errorMessage = inlineError ?? store.savedFiltersPersistenceError {
                Section {
                    Label(errorMessage, systemImage: "exclamationmark.triangle")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveSeverity.critical.color)
                        .listRowBackground(ObserveSeverity.critical.surfaceColor)
                }
            }
        }
        .observeGroupedFormStyle()
        .scrollContentBackground(.hidden)
        .observeSheetChrome(
            title: "Save Filter",
            cancellation: ObserveSheetAction("Cancel") {
                dismiss()
            },
            confirmation: ObserveSheetAction("Save", isDisabled: !store.canSaveFilters) {
                performSave()
            }
        )
        .observeSheetSizing(.form, showDragIndicatorOnIOS: false)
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
