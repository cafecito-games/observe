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

            #if !os(macOS)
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
            #endif

            Spacer(minLength: 0)
        }
        .padding(.horizontal, 20)
        .padding(.vertical, ObserveSpacing.md)
        .observeSheetChrome(
            title: "Open Trace by ID",
            cancellation: ObserveSheetAction("Cancel") {
                store.resetDirectTraceIDLookup()
                dismiss()
            },
            confirmation: macOSOpenTraceAction
        )
        .onAppear {
            isInputFocused = true
        }
        .observeSheetSizing(.compactForm)
    }

    private var macOSOpenTraceAction: ObserveSheetAction? {
        #if os(macOS)
            return ObserveSheetAction("Open Trace") {
                submitLookup()
            }
        #else
            return nil
        #endif
    }

    private func submitLookup() {
        if store.openDirectTraceID(using: router) {
            store.resetDirectTraceIDLookup()
            dismiss()
        }
    }
}
