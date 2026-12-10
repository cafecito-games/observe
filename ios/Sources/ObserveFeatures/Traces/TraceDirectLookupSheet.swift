// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Dedicated sheet for opening a distributed trace directly by trace ID without modifying
/// the root Traces tab's active filters or search query.
@MainActor
internal struct TraceDirectLookupSheet: View {
    @Environment(\.dismiss) private var dismiss
    @FocusState private var isInputFocused: Bool

    @Bindable private var store: TracesListStore
    private let router: AppRouter

    internal init(store: TracesListStore, router: AppRouter) {
        self.store = store
        self.router = router
    }

    private var inputBinding: Binding<String> {
        Binding(
            get: { store.directTraceIDInput },
            set: { store.updateDirectTraceIDInput($0) }
        )
    }

    private var fieldValidation: ObserveTelemetrySearchValidation {
        switch store.directTraceIDValidation {
        case .valid:
            return .valid
        case .invalid(let message):
            return .invalid(message: message)
        }
    }

    internal var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                Text(
                    "Jump directly to a distributed trace waterfall by its trace ID. "
                        + "Your active trace filters stay unchanged."
                )
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)

                ObserveTelemetrySearchField(
                    text: inputBinding,
                    prompt: "Paste or enter trace ID…",
                    systemImage: "number",
                    isMonospaced: true,
                    submitLabel: .go,
                    validation: fieldValidation,
                    accessibilityLabel: "Trace ID",
                    clearAccessibilityLabel: "Clear trace ID",
                    accessibilityHint: "Opens the matching trace waterfall directly",
                    focus: $isInputFocused,
                    onSubmit: submitLookup
                )
                .accessibilityIdentifier("trace-direct-lookup-field")

                Button(action: submitLookup) {
                    Text("Open Trace")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textOnAccent)
                        .frame(maxWidth: .infinity, minHeight: ObserveFilterMetrics.minimumTouchTarget)
                        .background(ObserveColors.accent)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("trace-direct-lookup-submit")

                Spacer(minLength: 0)
            }
            .padding(ObserveSpacing.xl)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Open Trace by ID")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        store.resetDirectTraceIDLookup()
                        dismiss()
                    }
                }
            }
            .onAppear {
                isInputFocused = true
            }
        }
        .presentationDetents([.medium])
        .presentationDragIndicator(.visible)
    }

    private func submitLookup() {
        if store.openDirectTraceID(using: router) {
            store.resetDirectTraceIDLookup()
            dismiss()
        }
    }
}
