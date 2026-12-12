// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Search input, level chips, editable/removable canonical predicate chips, progressive filter
/// builder, and root-only saved-filter controls governing both paginated log history and live SSE
/// tailing.
@MainActor
internal struct LogFilterBarView: View {
    @Bindable private var store: LogTailStore
    private let system: any SystemService
    private let serverURL: URL?
    private let onReenroll: (ObserveError) -> Void
    private let onRecalledSavedFilter: () -> Void

    @State private var draftQuery: String
    @State private var activeBuilderMode: LogFilterBuilderEntryMode?
    @State private var isPresentingSavedFilters = false
    @State private var isPresentingSaveCurrent = false

    private static let displayLevels: [LogLevel] = [.error, .warn, .info, .debug, .fatal, .trace]

    internal init(
        store: LogTailStore,
        system: any SystemService,
        serverURL: URL? = nil,
        onReenroll: @escaping (ObserveError) -> Void = { _ in },
        onRecalledSavedFilter: @escaping () -> Void = {}
    ) {
        self.store = store
        self.system = system
        self.serverURL = serverURL
        self.onReenroll = onReenroll
        self.onRecalledSavedFilter = onRecalledSavedFilter
        self._draftQuery = State(initialValue: store.filter.queryText)
    }

    internal var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            searchField
            filterChipsRow
            savedFeedbackBanner
        }
        .onChange(of: store.filter.queryText) { _, updated in
            if draftQuery != updated {
                draftQuery = updated
            }
        }
        .sheet(item: $activeBuilderMode) { mode in
            LogFilterBuilderSheet(
                store: store,
                entryMode: mode,
                serverURL: serverURL,
                onReenroll: onReenroll
            )
        }
        .sheet(isPresented: $isPresentingSavedFilters) {
            LogSavedFiltersSheet(
                store: store,
                onRecalled: onRecalledSavedFilter
            )
        }
        .sheet(isPresented: $isPresentingSaveCurrent) {
            LogSaveFilterSheet(store: store)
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
            ProjectFilterChip(project: store.filter.project, system: system) { project in
                var draft = store.filter
                draft.project = project
                store.applyFilterDraft(draft)
            }

            ForEach(Self.displayLevels, id: \.self) { level in
                levelChip(for: level)
            }

            ForEach(store.filter.canonicalPredicates) { predicate in
                LogPredicateChipView(
                    predicate: predicate,
                    onEdit: {
                        activeBuilderMode = .edit(predicate)
                    },
                    onRemove: {
                        store.removePredicate(for: predicate.field)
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

            ObserveFilterChip.addFilter(
                "Filter",
                accessibilityLabel: "Add log filter",
                accessibilityHint: "Discover fields and compose exact, wildcard, negated, or existence filters",
                action: {
                    activeBuilderMode = .discover
                }
            )

            if !store.isScoped {
                savedFiltersButton
                saveCurrentButton
            }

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

    private var savedFiltersButton: some View {
        let count = store.savedFilterCount
        let title = count > 0 ? "Saved · \(count)" : "Saved"
        let hasError = store.savedFiltersPersistenceError != nil
        let label =
            hasError
            ? "Saved filters unavailable"
            : (count > 0 ? "Saved filters, \(count) saved" : "Saved filters")

        return Button {
            isPresentingSavedFilters = true
        } label: {
            ObserveFilterChipLabel(
                title: title,
                tone: hasError ? .severity(.critical) : (count > 0 ? .accent : .neutral),
                leadingSystemImage: hasError ? "exclamationmark.triangle" : "bookmark"
            )
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
        .accessibilityHint("View, recall, rename, or delete saved log filters")
    }

    private var saveCurrentButton: some View {
        Button {
            isPresentingSaveCurrent = true
        } label: {
            ObserveFilterChipLabel(
                title: "Save",
                tone: .neutral,
                leadingSystemImage: "bookmark.fill",
                isDisabled: !store.canSaveFilters
            )
        }
        .buttonStyle(.plain)
        .disabled(!store.canSaveFilters)
        .accessibilityLabel("Save current log filter")
        .accessibilityHint(
            store.canSaveFilters
                ? "Save search text, levels, predicates, and time window on this device"
                : "Unavailable because saved filter storage failed"
        )
    }

    @ViewBuilder
    private var savedFeedbackBanner: some View {
        if !store.isScoped {
            if let errorMessage = store.savedFiltersPersistenceError {
                HStack(spacing: ObserveSpacing.sm) {
                    Image(systemName: "exclamationmark.triangle")
                        .foregroundStyle(ObserveSeverity.critical.color)
                        .accessibilityHidden(true)
                    Text(errorMessage)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveSeverity.critical.surfaceColor)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            } else if let statusMessage = store.savedFilterStatusMessage {
                HStack(spacing: ObserveSpacing.sm) {
                    Image(systemName: "checkmark.circle")
                        .foregroundStyle(ObserveColors.accentText)
                        .accessibilityHidden(true)
                    Text(statusMessage)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Button {
                        store.clearSavedFilterStatusMessage()
                    } label: {
                        Image(systemName: "xmark")
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(ObserveColors.textMuted)
                            .frame(minWidth: 28, minHeight: 28)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Dismiss saved filter notice")
                }
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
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
