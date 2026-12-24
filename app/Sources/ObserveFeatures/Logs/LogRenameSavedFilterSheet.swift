// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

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
            .observeGroupedFormStyle()
            .scrollContentBackground(.hidden)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Rename Filter")
            .observeNavigationTitleDisplayMode(.inline)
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
        .observeSheetSizing(.compactForm, showDragIndicatorOnIOS: false)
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
