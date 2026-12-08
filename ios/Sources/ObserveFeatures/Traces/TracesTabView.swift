// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Root screen for the **Traces** tab, pairing a direct trace ID lookup field with a recent
/// performance transactions list so operators can jump into any trace waterfall in one tap.
@MainActor
public struct TracesTabView: View {
    @State private var store: TracesListStore
    private let context: ObserveShellContext

    public init(
        context: ObserveShellContext,
        store: TracesListStore? = nil
    ) {
        self.context = context
        let initialStore =
            store
            ?? TracesListStore(
                traceService: context.services.traces,
                timeRange: context.timeRange,
                serverURL: context.activeServer.baseURL,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        _store = State(initialValue: initialStore)
    }

    public var body: some View {
        VStack(spacing: 0) {
            traceLookupBar
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.sm)
                .padding(.bottom, ObserveSpacing.md)

            contentBody
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.traces.title)
        .task {
            await store.loadIfNeeded()
        }
        .onChange(of: context.timeRange) { _, newRange in
            Task { await store.updateTimeRange(newRange) }
        }
        .onDisappear {
            store.cancelPendingWork()
        }
    }

    private var traceLookupBar: some View {
        HStack(spacing: ObserveSpacing.sm) {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "magnifyingglass")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textMuted)
                    .accessibilityHidden(true)

                TextField(
                    "Open trace ID or filter…",
                    text: $store.traceIDInput
                )
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.go)
                .onSubmit {
                    store.openLookupTrace(using: context.router)
                }

                if !store.traceIDInput.isEmpty {
                    Button {
                        store.traceIDInput = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(ObserveTypography.bodySecondary)
                            .foregroundStyle(ObserveColors.textMuted)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Clear trace filter")
                }
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.sm)
            .background(ObserveColors.surfaceControl)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))

            if store.canOpenLookupTraceID {
                Button {
                    store.openLookupTrace(using: context.router)
                } label: {
                    Text("Open")
                        .font(ObserveTypography.bodySemibold)
                        .foregroundStyle(ObserveColors.textOnAccent)
                        .padding(.horizontal, ObserveSpacing.md)
                        .padding(.vertical, ObserveSpacing.sm)
                        .background(ObserveColors.accent)
                        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Open trace by ID")
            }
        }
    }

    @ViewBuilder
    private var contentBody: some View {
        switch store.state {
        case .idle,
            .loading:
            ObserveLoadingView(title: "Loading traces…")
        case .failed(let error):
            ObserveFailureView(
                error: error,
                serverURL: context.activeServer.baseURL,
                onRetry: {
                    Task { await store.retry() }
                },
                onReenroll: {
                    context.handleReenrollmentRequired(for: error)
                }
            )
        case .loaded:
            let items = store.filteredTransactions
            if items.isEmpty {
                emptyTransactionsView
            } else {
                ScrollView {
                    LazyVStack(spacing: ObserveSpacing.sm) {
                        ForEach(items) { transaction in
                            transactionRow(transaction)
                        }
                    }
                    .padding(.horizontal, ObserveSpacing.xl)
                    .padding(.bottom, ObserveSpacing.xxl)
                }
                .refreshable {
                    await store.refresh()
                }
            }
        }
    }

    private func transactionRow(_ transaction: TransactionRecord) -> some View {
        Button {
            store.openTrace(traceID: transaction.traceID, using: context.router)
        } label: {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                transactionRowHeader(transaction)
                transactionRowMetadata(transaction)
            }
            .padding(ObserveSpacing.md)
            .background(transaction.isError ? ObserveSeverity.critical.surfaceColor : ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(
                        transaction.isError ? ObserveSeverity.critical.borderColor : ObserveColors.borderDefault,
                        lineWidth: 1
                    )
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(transactionAccessibilityLabel(transaction))
    }

    private func transactionRowHeader(_ transaction: TransactionRecord) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
            if transaction.isError {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveSeverity.critical.color)
                    .accessibilityHidden(true)
            }

            Text(transaction.name)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(transaction.isError ? ObserveSeverity.critical.color : ObserveColors.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)

            Spacer(minLength: ObserveSpacing.sm)

            Text(TraceWaterfallBuilder.formatRowDuration(milliseconds: transaction.durationMilliseconds))
                .font(ObserveTypography.code.weight(.semibold))
                .foregroundStyle(transaction.isError ? ObserveSeverity.critical.color : ObserveColors.textPrimary)
        }
    }

    private func transactionRowMetadata(_ transaction: TransactionRecord) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            if let service = transaction.service {
                Text(service)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
            }

            Text(TraceWaterfallBuilder.abbreviatedTraceID(transaction.traceID))
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textMuted)

            Text("· \(transaction.spanCount) \(transaction.spanCount == 1 ? "span" : "spans")")
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)

            Spacer(minLength: 0)

            Text(store.relativeTimestamp(for: transaction))
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textMuted)
        }
        .lineLimit(1)
    }

    private var emptyTransactionsView: some View {
        if let lookup = store.normalizedLookupInput {
            return ObserveEmptyStateView(
                systemImage: "magnifyingglass",
                title: "No matching recent traces",
                subtitle: "No loaded transactions match '\(lookup)'. Open it directly as a trace ID instead.",
                actionTitle: "Open trace \(TraceWaterfallBuilder.abbreviatedTraceID(lookup))",
                onAction: {
                    store.openLookupTrace(using: context.router)
                }
            )
        }
        return ObserveEmptyStateView(
            systemImage: ObserveTab.traces.systemImage,
            title: "No recent traces",
            subtitle:
                "No transactions were recorded on \(context.activeServer.displayName) "
                + "in the \(store.timeRange.shortLabel) window. Enter a trace ID above or pull to refresh.",
            actionTitle: "Refresh",
            onAction: {
                Task { await store.refresh() }
            }
        )
    }

    private func transactionAccessibilityLabel(_ transaction: TransactionRecord) -> String {
        let duration = TraceWaterfallBuilder.formatRowDuration(milliseconds: transaction.durationMilliseconds)
        var parts = [
            transaction.name,
            duration,
            "\(transaction.spanCount) spans",
        ]
        if let service = transaction.service {
            parts.append(service)
        }
        if transaction.isError {
            parts.append("error")
        }
        return parts.joined(separator: ", ")
    }
}
