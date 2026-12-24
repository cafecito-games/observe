// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

#if os(macOS)
    import AppKit
#endif

/// Regular-width two-section sidebar displaying merged dashboard catalog rows above the four
/// Explore destinations (Issues, Logs, Metrics, Traces).
///
/// On iPadOS, renders the custom Observe surface list. On macOS 26, uses native `.listStyle(.sidebar)`
/// over system Liquid Glass with collapsible title-case sections, native `List(selection:)`,
/// `.searchable(placement: .sidebar)`, quiet `LOCAL`/`PUB` badges, 8 pt severity dots, and
/// "Open in New Window" context/keyboard actions (§4.2.1).
@MainActor
public struct DashboardSidebarView: View {
    internal let context: ObserveShellContext
    @Binding internal var selection: ObserveSidebarSelection?
    internal let sidebarVisibility: NavigationSplitViewVisibility
    internal let filterFocusTrigger: Int

    #if os(macOS)
        @Environment(\.openWindow) internal var openWindow
        @SceneStorage("observe.window.sidebarExpanded.dashboards") internal var isDashboardsExpanded = true
        @SceneStorage("observe.window.sidebarExpanded.explore") internal var isExploreExpanded = true
        @State internal var sidebarFilterText = ""
        @State internal var isSidebarFilterPresented = false
    #endif

    public init(
        context: ObserveShellContext,
        selection: Binding<ObserveSidebarSelection?>,
        sidebarVisibility: NavigationSplitViewVisibility = .automatic,
        filterFocusTrigger: Int = 0
    ) {
        self.context = context
        self._selection = selection
        self.sidebarVisibility = sidebarVisibility
        self.filterFocusTrigger = filterFocusTrigger
    }

    internal var catalogStore: DashboardCatalogStore {
        context.dashboardSession.catalogStore
    }

    internal var editSceneController: DashboardEditSceneController {
        context.dashboardSession.editSceneController
    }

    public var body: some View {
        #if os(macOS)
            macOSSidebarBody
        #else
            iOSSidebarBody
        #endif
    }

    private var iOSSidebarBody: some View {
        // Explicit row buttons avoid `List(selection:)`'s implicit `NavigationSplitView`
        // `NavigationColumnState.popAllForSelectionChange`, which otherwise clears the active
        // detail `NavigationStack` path whenever `selection` changes programmatically or via
        // sidebar taps.
        List {
            dashboardsSection
            exploreSection
        }
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .background(ObserveColors.backgroundSecondary)
        .navigationTitle("Observe")
        .observeRefreshable {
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
                    let isSelected = selection == .dashboard(entry.id)
                    Button {
                        selection = .dashboard(entry.id)
                    } label: {
                        DashboardCatalogRowView(
                            entry: entry,
                            indicator: context.dashboardSession.alertIndicator(for: entry),
                            isSelected: isSelected,
                            showsCompactMetadata: false
                        )
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .listRowBackground(sidebarRowBackground(isSelected: isSelected))
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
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
                            ? "Delete local board \(entry.title) from this \(ObserveDeviceNoun.current)"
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
    internal func destructiveContextMenuActions(for entry: DashboardCatalogEntry) -> some View {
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
            let title =
                entry.source == .local
                ? "Delete from This \(ObserveDeviceNoun.current)…"
                : "Delete Published Board…"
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
}

extension DashboardSidebarView {
    private var exploreSection: some View {
        Section {
            ForEach(ObserveTab.exploreTabs) { tab in
                let isSelected = selection == .explore(tab)
                Button {
                    selection = .explore(tab)
                } label: {
                    Label(tab.title, systemImage: tab.systemImage)
                        .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textPrimary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .listRowBackground(sidebarRowBackground(isSelected: isSelected))
                .accessibilityAddTraits(isSelected ? .isSelected : [])
            }
        } header: {
            Text("EXPLORE")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    private func sidebarRowBackground(isSelected: Bool) -> some View {
        RoundedRectangle(cornerRadius: 8, style: .continuous)
            .fill(isSelected ? ObserveColors.accent.opacity(0.16) : Color.clear)
            .padding(.horizontal, ObserveSpacing.xs)
    }
}
