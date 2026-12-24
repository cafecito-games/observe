// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Compact-width root screen for the **Dashboards** tab, listing merged built-in, local, and
/// published dashboards and opening any selected board onto the dashboard navigation stack.
@MainActor
public struct DashboardCatalogListView: View {
    private let context: ObserveShellContext

    public init(context: ObserveShellContext) {
        self.context = context
    }

    private var catalogStore: DashboardCatalogStore {
        context.dashboardSession.catalogStore
    }

    public var body: some View {
        contentView
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle(ObserveTab.dashboards.title)
            .observeNavigationTitleDisplayMode(.large)
            .task {
                await context.dashboardSession.loadCatalogIfNeeded()
            }
    }

    @ViewBuilder
    private var contentView: some View {
        let entries = catalogStore.entries
        if !entries.isEmpty {
            loadedListView(entries: entries)
        } else {
            switch catalogStore.catalogState {
            case .idle,
                .loading:
                ObserveLoadingView(
                    title: "Loading dashboards…",
                    subtitle: "Reading built-in, local, and published dashboards."
                )
            case .failed(let error):
                ObserveFailureView(
                    error: error,
                    serverURL: context.activeServer.baseURL,
                    context: .authenticatedRequest,
                    onRetry: {
                        Task {
                            await context.dashboardSession.retryCatalog()
                        }
                    },
                    onReenroll: {
                        context.handleReenrollmentRequired(for: error)
                    }
                )
            case .loaded:
                ObserveEmptyStateView(
                    systemImage: ObserveTab.dashboards.systemImage,
                    title: "No dashboards",
                    subtitle: "Pull to refresh or publish a dashboard to this server."
                )
            }
        }
    }

    private func loadedListView(entries: [DashboardCatalogEntry]) -> some View {
        List {
            if let refreshError = catalogStore.publishedRefreshError {
                Section {
                    DashboardCatalogRefreshErrorRow(
                        error: refreshError,
                        serverURL: context.activeServer.baseURL,
                        onRetry: {
                            Task {
                                await context.dashboardSession.refreshCatalog()
                            }
                        },
                        onReenroll: {
                            context.handleReenrollmentRequired(for: refreshError)
                        }
                    )
                    .listRowBackground(ObserveColors.severityWarningSurface)
                }
            }

            Section {
                ForEach(entries) { entry in
                    catalogEntryRow(entry)
                }
            }
        }
        .observeGroupedListStyle()
        .scrollContentBackground(.hidden)
        .observeRefreshable {
            await context.dashboardSession.refreshCatalog()
        }
    }

    private func catalogEntryRow(_ entry: DashboardCatalogEntry) -> some View {
        let isSelected = context.router.selectedDashboardID == entry.id
        return Button {
            context.router.openDashboard(entry.id)
        } label: {
            HStack(spacing: ObserveSpacing.sm) {
                DashboardCatalogRowView(
                    entry: entry,
                    indicator: context.dashboardSession.alertIndicator(for: entry),
                    isSelected: isSelected,
                    showsCompactMetadata: true
                )

                Image(systemName: "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowBackground(
            isSelected
                ? ObserveColors.surfaceSelected
                : ObserveColors.surfaceCard
        )
    }
}

/// Compact non-destructive refresh failure row shared by the iPad sidebar and iPhone catalog list
/// when published dashboards failed to refresh while built-in/local entries remain usable.
@MainActor
internal struct DashboardCatalogRefreshErrorRow: View {
    let presentation: ObserveFailurePresentation
    let onRetry: () -> Void
    let onReenroll: () -> Void

    init(
        error: ObserveError,
        serverURL: URL?,
        onRetry: @escaping () -> Void,
        onReenroll: @escaping () -> Void
    ) {
        self.presentation = ObserveFailurePresentation(
            error: error,
            serverURL: serverURL,
            context: .authenticatedRequest
        )
        self.onRetry = onRetry
        self.onReenroll = onReenroll
    }

    var body: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            Image(
                systemName: presentation.requiresReenrollment
                    ? "exclamationmark.shield.fill"
                    : "exclamationmark.triangle.fill"
            )
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(
                presentation.requiresReenrollment
                    ? ObserveColors.severityCritical
                    : ObserveColors.severityWarning
            )
            .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                Text(presentation.title)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)

                Text("Showing available built-in and local dashboards.")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Spacer(minLength: ObserveSpacing.xs)

            if presentation.requiresReenrollment {
                Button("Re-enrol", action: onReenroll)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .buttonStyle(.plain)
            } else if presentation.offersRetry {
                Button("Retry", action: onRetry)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .buttonStyle(.plain)
            }
        }
        .padding(.vertical, ObserveSpacing.xxs)
    }
}
