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
    private let sidebarVisibility: NavigationSplitViewVisibility

    public init(
        context: ObserveShellContext,
        selection: Binding<ObserveSidebarSelection?>,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic
    ) {
        self.context = context
        self._selection = selection
        self.sidebarVisibility = sidebarVisibility
    }

    private var catalogStore: DashboardCatalogStore {
        context.dashboardSession.catalogStore
    }

    private var editSceneController: DashboardEditSceneController {
        context.dashboardSession.editSceneController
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
                    .contextMenu {
                        rowContextMenu(for: entry)
                    }
                    .accessibilityAction(named: "Edit \(entry.title)") {
                        _ = editSceneController.enterEditMode(
                            entry: entry,
                            widthMode: .regular,
                            router: context.router,
                            sidebarVisibility: sidebarVisibility
                        )
                    }
                    .accessibilityAction(named: "Duplicate \(entry.title) (\(entry.source.accessibilityLabel))") {
                        editSceneController.requestDuplicateBoard(
                            entry: entry,
                            widthMode: .regular,
                            router: context.router
                        )
                    }
                    .accessibilityAction(
                        named: entry.source == .local
                            ? "Delete local board \(entry.title) from this iPad"
                            : entry.source == .published
                                ? "Delete published board \(entry.title) from server"
                                : "Reset On call override to default"
                    ) {
                        if DashboardLifecycleValidation.isResetAllowed(for: entry) {
                            editSceneController.requestResetOnCall(
                                entry: entry,
                                widthMode: .regular,
                                router: context.router
                            )
                        } else if DashboardLifecycleValidation.isDeleteAllowed(for: entry) {
                            editSceneController.requestDeleteBoard(
                                entry: entry,
                                widthMode: .regular,
                                router: context.router
                            )
                        }
                    }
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
            HStack(spacing: ObserveSpacing.xs) {
                Text("DASHBOARDS")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)
                Spacer(minLength: 0)
                Button {
                    editSceneController.requestCreateNewBoard(
                        widthMode: .regular,
                        router: context.router
                    )
                } label: {
                    Image(systemName: "plus")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.accentText)
                }
                .buttonStyle(.plain)
                .keyboardShortcut("n", modifiers: .command)
                .accessibilityLabel("New local dashboard")
                .accessibilityIdentifier("dashboard-sidebar-new-board")
            }
        }
    }

    @ViewBuilder
    private func rowContextMenu(for entry: DashboardCatalogEntry) -> some View {
        let isReadable = entry.effectiveDocument != nil || entry.localRawJSON != nil
        if isReadable {
            Button {
                _ = editSceneController.enterEditMode(
                    entry: entry,
                    widthMode: .regular,
                    router: context.router,
                    sidebarVisibility: sidebarVisibility
                )
            } label: {
                Label("Edit \(entry.source.accessibilityLabel) Board", systemImage: "pencil")
            }
            Button {
                editSceneController.requestDuplicateBoard(
                    entry: entry,
                    widthMode: .regular,
                    router: context.router
                )
            } label: {
                Label("Duplicate to Local Board…", systemImage: "plus.square.on.square")
            }
        }
        destructiveContextMenuActions(for: entry)
    }

    @ViewBuilder
    private func destructiveContextMenuActions(for entry: DashboardCatalogEntry) -> some View {
        if DashboardLifecycleValidation.isResetAllowed(for: entry) {
            Divider()
            Button(role: .destructive) {
                editSceneController.requestResetOnCall(
                    entry: entry,
                    widthMode: .regular,
                    router: context.router
                )
            } label: {
                Label("Reset On call to Default…", systemImage: "arrow.counterclockwise")
            }
        }
        if entry.source == .local || entry.source == .published {
            Divider()
            let title = entry.source == .local ? "Delete from This iPad…" : "Delete Published Board…"
            Button(role: .destructive) {
                editSceneController.requestDeleteBoard(
                    entry: entry,
                    widthMode: .regular,
                    router: context.router
                )
            } label: {
                Label(title, systemImage: "trash")
            }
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
