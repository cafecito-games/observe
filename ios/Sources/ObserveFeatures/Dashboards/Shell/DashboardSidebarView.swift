// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Regular-width iPad two-section sidebar displaying merged dashboard catalog rows (`DASHBOARDS`)
/// with provenance badges and four-state alert indicators above the four `EXPLORE` destinations
/// (Issues, Logs, Metrics, Traces).
@MainActor
public struct DashboardSidebarView: View {
    private let context: ObserveShellContext
    @Binding private var selection: ObserveSidebarSelection?

    public init(
        context: ObserveShellContext,
        selection: Binding<ObserveSidebarSelection?>
    ) {
        self.context = context
        self._selection = selection
    }

    private var catalogStore: DashboardCatalogStore {
        context.dashboardSession.catalogStore
    }

    public var body: some View {
        List(selection: $selection) {
            dashboardsSection
            exploreSection
        }
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .background(ObserveColors.backgroundSecondary)
        .navigationTitle("Observe")
        .refreshable {
            await context.dashboardSession.refreshCatalog()
        }
        .task {
            await context.dashboardSession.loadCatalogIfNeeded()
        }
    }

    private var dashboardsSection: some View {
        Section {
            let entries = catalogStore.entries
            if !entries.isEmpty {
                ForEach(entries) { entry in
                    DashboardCatalogRowView(
                        entry: entry,
                        indicator: context.dashboardSession.alertIndicator(for: entry),
                        isSelected: selection == .dashboard(entry.id),
                        showsCompactMetadata: false
                    )
                    .tag(ObserveSidebarSelection.dashboard(entry.id))
                }

                if let refreshError = catalogStore.publishedRefreshError {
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
                }
            } else if case .failed(let error) = catalogStore.catalogState {
                DashboardCatalogRefreshErrorRow(
                    error: error,
                    serverURL: context.activeServer.baseURL,
                    onRetry: {
                        Task {
                            await context.dashboardSession.retryCatalog()
                        }
                    },
                    onReenroll: {
                        context.handleReenrollmentRequired(for: error)
                    }
                )
            } else {
                HStack(spacing: ObserveSpacing.sm) {
                    ProgressView()
                        .controlSize(.small)
                        .tint(ObserveColors.accent)
                    Text("Loading dashboards…")
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
                .padding(.vertical, ObserveSpacing.xxs)
            }
        } header: {
            Text("DASHBOARDS")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    private var exploreSection: some View {
        Section {
            ForEach(ObserveTab.exploreTabs) { tab in
                Label(tab.title, systemImage: tab.systemImage)
                    .tag(ObserveSidebarSelection.explore(tab))
            }
        } header: {
            Text("EXPLORE")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }
}
