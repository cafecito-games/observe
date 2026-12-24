// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

#if os(macOS)
    import AppKit

    extension DashboardSidebarView {
        internal var macOSSidebarBody: some View {
            List(selection: macSelectionBinding) {
                macDashboardsSection
                macExploreSection
            }
            .listStyle(.sidebar)
            .navigationSplitViewColumnWidth(min: 220, ideal: 248, max: 320)
            .searchable(
                text: $sidebarFilterText,
                isPresented: $isSidebarFilterPresented,
                placement: .sidebar,
                prompt: "Filter"
            )
            .onChange(of: filterFocusTrigger) { _, _ in
                isSidebarFilterPresented = true
            }
            .onDeleteCommand {
                handleMacDeleteCommand()
            }
            .observeRefreshable {
                await context.dashboardSession.refreshCatalog()
            }
            .task {
                await context.dashboardSession.loadCatalogIfNeeded()
            }
        }

        private var macSelectionBinding: Binding<ObserveSidebarSelection?> {
            Binding(
                get: { selection },
                set: { newValue in
                    guard let newValue, newValue != selection else {
                        return
                    }
                    selection = newValue
                }
            )
        }

        private var filteredDashboardEntries: [DashboardCatalogEntry] {
            let trimmed = sidebarFilterText.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else {
                return catalogStore.entries
            }
            return catalogStore.entries.filter { entry in
                entry.title.localizedCaseInsensitiveContains(trimmed)
                    || entry.dashboardName.localizedCaseInsensitiveContains(trimmed)
            }
        }

        private var macDashboardsSection: some View {
            Section(isExpanded: $isDashboardsExpanded) {
                macDashboardsSectionContent
            } header: {
                HStack(spacing: ObserveSpacing.xs) {
                    Text("Dashboards")
                    Spacer(minLength: 0)
                    Button {
                        editSceneController.requestCreateNewBoard(
                            widthMode: .regular,
                            router: context.router
                        )
                    } label: {
                        Image(systemName: "plus")
                            .font(.system(size: 12, weight: .semibold))
                            .foregroundStyle(.secondary)
                    }
                    .buttonStyle(.borderless)
                    .help("New Local Dashboard (⌥⌘N)")
                    .accessibilityLabel("New local dashboard")
                    .accessibilityIdentifier("dashboard-sidebar-new-board")
                }
            }
        }

        @ViewBuilder
        private var macDashboardsSectionContent: some View {
            let allEntries = catalogStore.entries
            let visibleEntries = filteredDashboardEntries
            if !allEntries.isEmpty {
                ForEach(visibleEntries) { entry in
                    macDashboardRow(for: entry)
                        .tag(ObserveSidebarSelection.dashboard(entry.id))
                        .contextMenu {
                            macRowContextMenu(for: entry)
                        }
                        .accessibilityAction(named: "Open \(entry.title) in New Window") {
                            openBoardInNewWindow(entry.id)
                        }
                        .accessibilityAction(named: "Edit \(entry.title)") {
                            _ = editSceneController.enterEditMode(
                                entry: entry,
                                widthMode: .regular,
                                router: context.router,
                                sidebarVisibility: sidebarVisibility
                            )
                        }
                }

                if visibleEntries.isEmpty {
                    Text("No matching dashboards")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }

                if let refreshError = catalogStore.publishedRefreshError {
                    DashboardCatalogRefreshErrorRow(
                        error: refreshError,
                        serverURL: context.activeServer.baseURL,
                        onRetry: { Task { await context.dashboardSession.refreshCatalog() } },
                        onReenroll: { context.handleReenrollmentRequired(for: refreshError) }
                    )
                }
            } else if case .failed(let error) = catalogStore.catalogState {
                DashboardCatalogRefreshErrorRow(
                    error: error,
                    serverURL: context.activeServer.baseURL,
                    onRetry: { Task { await context.dashboardSession.retryCatalog() } },
                    onReenroll: { context.handleReenrollmentRequired(for: error) }
                )
            } else if !catalogStore.catalogState.isLoaded {
                HStack(spacing: ObserveSpacing.sm) {
                    ProgressView().controlSize(.small)
                    Text("Loading dashboards…")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                .padding(.vertical, ObserveSpacing.xxs)
            }
        }

        private var macExploreSection: some View {
            Section(isExpanded: $isExploreExpanded) {
                ForEach(ObserveTab.exploreTabs) { tab in
                    Label(tab.title, systemImage: tab.systemImage)
                        .font(.body)
                        .lineLimit(1)
                        .tag(ObserveSidebarSelection.explore(tab))
                }
            } header: {
                Text("Explore")
            }
        }

        private func macDashboardRow(for entry: DashboardCatalogEntry) -> some View {
            let indicator = context.dashboardSession.alertIndicator(for: entry)
            let symbolName = entry.source == .builtIn ? "bell.badge" : "rectangle.grid.2x2"
            return HStack(spacing: 6) {
                Label {
                    Text(entry.title)
                        .font(.body)
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                } icon: {
                    Image(systemName: symbolName)
                }
                .help(entry.title)

                Spacer(minLength: 4)
                macAlertDot(for: indicator)

                if entry.source == .local || entry.source == .published {
                    Text(entry.source == .local ? "LOCAL" : "PUB")
                        .font(.system(size: 10, weight: .semibold))
                        .tracking(0.4)
                        .foregroundStyle(.tertiary)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .overlay(Capsule().stroke(.quaternary, lineWidth: 1))
                        .accessibilityLabel(
                            entry.source == .local ? "Local dashboard" : "Published dashboard"
                        )
                }
            }
            .contentShape(Rectangle())
            .onTapGesture {
                if NSEvent.modifierFlags.contains(.option) {
                    openBoardInNewWindow(entry.id)
                } else {
                    selection = .dashboard(entry.id)
                }
            }
        }

        @ViewBuilder
        private func macAlertDot(for indicator: DashboardBoardAlertIndicator) -> some View {
            switch indicator {
            case .firing:
                Circle()
                    .fill(ObserveColors.severityCritical)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)
            case .pending:
                Circle()
                    .fill(ObserveColors.severityWarning)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)
            case .unknown:
                Circle()
                    .strokeBorder(.tertiary, lineWidth: 1)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)
            case .healthy:
                EmptyView()
            }
        }

        @ViewBuilder
        private func macRowContextMenu(for entry: DashboardCatalogEntry) -> some View {
            Button {
                openBoardInNewWindow(entry.id)
            } label: {
                Label("Open in New Window", systemImage: "macwindow.badge.plus")
            }

            Divider()

            if entry.effectiveDocument != nil || entry.localRawJSON != nil {
                Button {
                    _ = editSceneController.enterEditMode(
                        entry: entry,
                        widthMode: .regular,
                        router: context.router,
                        sidebarVisibility: sidebarVisibility
                    )
                } label: {
                    Label("Edit Board", systemImage: "pencil")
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

        private func openBoardInNewWindow(_ boardID: DashboardCatalogID) {
            let route = ObserveWindowRoute(
                serverID: context.activeServer.id,
                destination: .dashboard(boardID)
            )
            openWindow(id: "main", value: route)
        }

        private func handleMacDeleteCommand() {
            guard case .dashboard(let boardID) = selection,
                let entry = catalogStore.entry(for: boardID),
                DashboardLifecycleValidation.isDeleteAllowed(for: entry)
            else {
                return
            }
            editSceneController.requestDeleteBoard(
                entry: entry,
                widthMode: .regular,
                router: context.router
            )
        }
    }
#endif
