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
    let allowReorder: Bool
    let onChange: ([String]) -> Void

    @State private var pendingItem: String = ""
    @State private var localError: String?

    init(
        label: String,
        addPlaceholder: String,
        items: [String],
        allowDuplicates: Bool = false,
        allowReorder: Bool = false,
        onChange: @escaping ([String]) -> Void
    ) {
        self.label = label
        self.addPlaceholder = addPlaceholder
        self.items = items
        self.allowDuplicates = allowDuplicates
        self.allowReorder = allowReorder
        self.onChange = onChange
    }

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if !items.isEmpty {
                ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                    tokenRow(index: index, item: item)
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

    private func tokenRow(index: Int, item: String) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(item)
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(2)
                .frame(maxWidth: .infinity, alignment: .leading)
            if allowReorder && items.count > 1 {
                reorderButtons(index: index, item: item)
            }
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

    @ViewBuilder
    private func reorderButtons(index: Int, item: String) -> some View {
        Button {
            guard index > 0 else { return }
            var updated = items
            updated.swapAt(index, index - 1)
            onChange(updated)
        } label: {
            Image(systemName: "arrow.up.circle")
                .foregroundStyle(index > 0 ? ObserveColors.textSecondary : ObserveColors.textTertiary)
        }
        .buttonStyle(.plain)
        .disabled(index == 0)
        .accessibilityLabel("Move \(item) up in \(label)")

        Button {
            guard index + 1 < items.count else { return }
            var updated = items
            updated.swapAt(index, index + 1)
            onChange(updated)
        } label: {
            Image(systemName: "arrow.down.circle")
                .foregroundStyle(index + 1 < items.count ? ObserveColors.textSecondary : ObserveColors.textTertiary)
        }
        .buttonStyle(.plain)
        .disabled(index + 1 == items.count)
        .accessibilityLabel("Move \(item) down in \(label)")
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
