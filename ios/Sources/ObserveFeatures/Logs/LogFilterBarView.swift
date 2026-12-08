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
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "magnifyingglass")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(ObserveColors.textMuted)
                .accessibilityHidden(true)

            TextField(
                "Search logs…",
                text: $draftQuery
            )
            .font(ObserveTypography.code)
            .foregroundStyle(ObserveColors.textPrimary)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .submitLabel(.search)
            .onSubmit {
                store.applyQueryText(draftQuery)
            }
            .accessibilityLabel("Search logs")

            if !draftQuery.isEmpty {
                Button {
                    draftQuery = ""
                    store.applyQueryText("")
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.footnote)
                        .foregroundStyle(ObserveColors.textMuted)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear search")
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm + 1)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    draftQuery.isEmpty ? ObserveColors.borderDefault : ObserveColors.accentBorder,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private var filterChipsRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.xs + 2) {
                ForEach(Self.displayLevels, id: \.self) { level in
                    levelChip(for: level)
                }

                if !store.filter.service.isEmpty {
                    removableChip(label: "service=\(store.filter.service)") {
                        store.setService("")
                    }
                }

                if !store.filter.environment.isEmpty {
                    removableChip(label: "env=\(store.filter.environment)") {
                        store.setEnvironment("")
                    }
                }

                if let traceID = store.filter.traceID {
                    removableChip(label: "trace=\(LogRecordDisplayHelper.abbreviatedTraceID(traceID))") {
                        store.clearTraceFilter()
                    }
                }

                if let issueGroupID = store.filter.issueGroupID {
                    removableChip(label: "issue=\(issueGroupID)") {
                        store.clearIssueFilter()
                    }
                }

                ForEach(store.filter.sortedAttributes, id: \.key) { pair in
                    removableChip(label: "\(pair.key)=\(pair.value)") {
                        store.removeAttribute(key: pair.key)
                    }
                }

                addFilterChip

                if store.filter.hasActiveFilters {
                    Button("Clear") {
                        draftQuery = ""
                        store.clearAllFilters()
                    }
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xs + 1)
                }
            }
            .padding(.horizontal, ObserveSpacing.xl)
        }
        .padding(.horizontal, -ObserveSpacing.xl)
    }

    private func levelChip(for level: LogLevel) -> some View {
        let isSelected = store.filter.selectedLevels.contains(level)
        let styling = levelChipStyle(for: level, isSelected: isSelected)

        return Button {
            store.toggleLevel(level)
        } label: {
            Text(level.rawValue)
                .font(isSelected ? ObserveTypography.captionSemibold : ObserveTypography.caption)
                .foregroundStyle(styling.foreground)
                .padding(.horizontal, ObserveSpacing.sm + 2)
                .padding(.vertical, ObserveSpacing.xs + 1)
                .background(styling.background)
                .overlay(
                    Capsule()
                        .stroke(styling.border, lineWidth: 1)
                )
                .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(level.rawValue) level filter")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func removableChip(label: String, onRemove: @escaping () -> Void) -> some View {
        Button(action: onRemove) {
            HStack(spacing: ObserveSpacing.xs) {
                Text(label)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                Image(systemName: "xmark")
                    .font(.system(size: 9, weight: .bold))
                    .foregroundStyle(ObserveColors.textMuted)
            }
            .padding(.horizontal, ObserveSpacing.sm + 2)
            .padding(.vertical, ObserveSpacing.xs + 1)
            .background(ObserveColors.surfaceCard)
            .overlay(
                Capsule()
                    .stroke(ObserveColors.borderStrong, lineWidth: 1)
            )
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Remove filter \(label)")
    }

    private var addFilterChip: some View {
        Button {
            isPresentingFilterEditor = true
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "plus")
                    .font(.system(size: 10, weight: .bold))
                Text("Filter")
                    .font(ObserveTypography.captionSemibold)
            }
            .foregroundStyle(ObserveColors.accentText)
            .padding(.horizontal, ObserveSpacing.sm + 2)
            .padding(.vertical, ObserveSpacing.xs + 1)
            .background(ObserveColors.accentSurface)
            .overlay(
                Capsule()
                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
            )
            .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Add service, environment, or attribute filter")
    }

    private struct ChipStyle {
        let foreground: Color
        let background: Color
        let border: Color
    }

    private func levelChipStyle(for level: LogLevel, isSelected: Bool) -> ChipStyle {
        guard isSelected else {
            return ChipStyle(
                foreground: ObserveColors.textMuted,
                background: ObserveColors.surfaceCard,
                border: ObserveColors.borderDefault
            )
        }
        switch level {
        case .fatal,
            .error:
            return ChipStyle(
                foreground: ObserveColors.severityCritical,
                background: ObserveColors.severityCriticalSurface,
                border: ObserveColors.severityCriticalBorder
            )
        case .warn:
            return ChipStyle(
                foreground: ObserveColors.severityWarning,
                background: ObserveColors.severityWarningSurface,
                border: ObserveColors.severityWarningBorder
            )
        case .info,
            .debug,
            .trace:
            return ChipStyle(
                foreground: ObserveColors.accentText,
                background: ObserveColors.accentSurface,
                border: ObserveColors.accentBorder
            )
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
