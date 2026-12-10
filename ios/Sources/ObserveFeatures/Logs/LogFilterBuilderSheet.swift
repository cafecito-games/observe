// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Pure validation helper for the progressive log filter builder so SwiftUI views and unit tests
/// share one fail-closed validation contract.
public enum LogFilterBuilderValidation: Sendable {
    /// Validates a composer draft before enabling Apply, returning `nil` when valid or a
    /// user-facing ``LogPredicateValidationError`` identifying the offending field/value.
    public static func validateDraft(
        field: LogPredicateField,
        operator: LogPredicateOperator,
        value: String,
        activePredicates: [LogPredicate],
        isEditingExistingField: Bool
    ) -> LogPredicateValidationError? {
        let isNewField = !isEditingExistingField && !activePredicates.contains(where: { $0.field == field })
        if isNewField && activePredicates.count >= LogGlob.maxPredicateCount {
            return .tooManyPredicates(maxCount: LogGlob.maxPredicateCount)
        }
        let candidate = LogPredicate(
            field: field,
            operator: `operator`,
            value: `operator` == .exists ? nil : value
        )
        return candidate.validationError()
    }

    /// Validates a manual custom attribute key before navigating to the Compose step.
    public static func validateCustomAttributeKey(_ rawKey: String) -> LogPredicateValidationError? {
        LogGlob.validateAttributeKey(rawKey)
    }
}

/// Presentation mode when opening ``LogFilterBuilderSheet``.
internal enum LogFilterBuilderEntryMode: Identifiable, Hashable {
    case discover
    case edit(LogPredicate)

    var id: String {
        switch self {
        case .discover:
            return "discover"
        case .edit(let predicate):
            return "edit:\(predicate.id)"
        }
    }
}

/// Progressive two-step log filter sheet: **Discover** eligible promoted fields and attributes
/// from server facets, then **Compose** an exact, wildcard, negated, or existence predicate.
@MainActor
internal struct LogFilterBuilderSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Bindable private var store: LogTailStore
    private let entryMode: LogFilterBuilderEntryMode
    private let serverURL: URL?
    private let onReenroll: (ObserveError) -> Void

    @State private var navigationPath: [LogPredicateField] = []

    init(
        store: LogTailStore,
        entryMode: LogFilterBuilderEntryMode,
        serverURL: URL?,
        onReenroll: @escaping (ObserveError) -> Void
    ) {
        self.store = store
        self.entryMode = entryMode
        self.serverURL = serverURL
        self.onReenroll = onReenroll
    }

    var body: some View {
        NavigationStack(path: $navigationPath) {
            switch entryMode {
            case .discover:
                LogFilterDiscoverView(
                    store: store,
                    navigationPath: $navigationPath,
                    serverURL: serverURL,
                    onDismiss: { dismiss() },
                    onReenroll: onReenroll
                )
                .navigationDestination(for: LogPredicateField.self) { field in
                    LogFilterComposeView(
                        store: store,
                        field: field,
                        initialPredicate: store.filter.predicate(for: field),
                        onApply: { updatedPredicate in
                            store.upsertPredicate(updatedPredicate)
                            dismiss()
                        },
                        onRemove: store.filter.hasPredicate(for: field)
                            ? {
                                store.removePredicate(for: field)
                                dismiss()
                            }
                            : nil,
                        onReenroll: onReenroll
                    )
                }

            case .edit(let predicate):
                LogFilterComposeView(
                    store: store,
                    field: predicate.field,
                    initialPredicate: predicate,
                    onApply: { updatedPredicate in
                        store.upsertPredicate(updatedPredicate)
                        dismiss()
                    },
                    onRemove: {
                        store.removePredicate(for: predicate.field)
                        dismiss()
                    },
                    onReenroll: onReenroll
                )
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Cancel") { dismiss() }
                    }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        .onAppear {
            switch entryMode {
            case .discover:
                store.loadFacets(for: store.filter, excludingField: nil)
            case .edit(let predicate):
                store.loadFacets(for: store.filter, excludingField: predicate.field)
            }
        }
        .onDisappear {
            store.cancelFacetDiscovery()
        }
    }
}
