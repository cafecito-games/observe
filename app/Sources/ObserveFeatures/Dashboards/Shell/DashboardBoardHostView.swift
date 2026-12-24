// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Shell host view connecting a composite ``DashboardCatalogID`` to its session-preserved
/// ``DashboardStore``, ``DashboardViewerView``, ``DashboardNavigationActions``, injectable
/// ``DashboardWidgetRendererRegistry``, and optional Glance presentation hook.
@MainActor
public struct DashboardBoardHostView: View {
    @Environment(\.openURL) private var openURL
    @Environment(\.observeHorizontalSizeClass) private var horizontalSizeClass

    public let boardID: DashboardCatalogID
    private let context: ObserveShellContext
    private let rendererRegistry: DashboardWidgetRendererRegistry
    private let onEnterGlance: (@MainActor (DashboardStore) -> Void)?

    public init(
        boardID: DashboardCatalogID,
        context: ObserveShellContext,
        rendererRegistry: DashboardWidgetRendererRegistry = .default,
        onEnterGlance: (@MainActor (DashboardStore) -> Void)? = nil
    ) {
        self.boardID = boardID
        self.context = context
        self.rendererRegistry = rendererRegistry
        self.onEnterGlance = onEnterGlance
    }

    public var body: some View {
        let store = context.dashboardSession.boardStore(for: boardID)
        let widthMode = DashboardLayoutWidthMode.resolve(horizontalSizeClass: horizontalSizeClass)
        let glanceController = context.dashboardSession.glanceController
        let editSceneController = context.dashboardSession.editSceneController
        let navigation = DashboardNavigationActions(
            router: context.router,
            openExternalURL: { url in
                openURL(url)
            }
        )

        DashboardViewerView(
            store: store,
            serverURL: context.activeServer.baseURL,
            rendererRegistry: rendererRegistry,
            navigation: navigation,
            onEnterGlance: makeGlanceAction(for: store, widthMode: widthMode),
            onEnterEdit: makeEditAction(for: store, widthMode: widthMode),
            onReenroll: { error in
                context.handleReenrollmentRequired(for: error)
            }
        )
        .navigationTitle(navigationTitle(for: store))
        #if os(macOS)
            .navigationSubtitle(navigationSubtitle(for: store))
            .toolbar {
                macViewerToolbar(store: store, widthMode: widthMode)
            }
        #endif
        .observeNavigationTitleDisplayMode(.inline)
        .alert(
            "Unable to start Glance mode",
            isPresented: Binding(
                get: { glanceController.entryRefusalError != nil },
                set: { presented in
                    if !presented {
                        glanceController.clearEntryRefusalError()
                    }
                }
            ),
            actions: {
                Button("OK", role: .cancel) {
                    glanceController.clearEntryRefusalError()
                }
            },
            message: {
                Text(glanceController.entryRefusalError?.localizedDescription ?? "")
            }
        )
        .alert(
            "Unable to open Edit mode",
            isPresented: Binding(
                get: { editSceneController.entryError != nil },
                set: { presented in
                    if !presented {
                        editSceneController.clearEntryError()
                    }
                }
            ),
            actions: {
                Button("OK", role: .cancel) {
                    editSceneController.clearEntryError()
                }
            },
            message: {
                Text(editSceneController.entryError ?? "")
            }
        )
        .alert(
            editLockConflictTitle(for: editSceneController.editLockConflict),
            isPresented: Binding(
                get: { editSceneController.editLockConflict != nil },
                set: { presented in
                    if !presented {
                        editSceneController.clearEditLockConflict()
                    }
                }
            ),
            actions: {
                Button("Show Window") {
                    editSceneController.focusEditLockOwnerWindow()
                }
                Button("Cancel", role: .cancel) {
                    editSceneController.clearEditLockConflict()
                }
            },
            message: {
                Text("A dashboard can only be edited in one window at a time.")
            }
        )
        .task {
            await context.dashboardSession.loadCatalogIfNeeded()
        }
        .onChange(of: context.dashboardSession.catalogStore.catalogState) { _, _ in
            store.syncFromCatalog(triggerExecutionIfChanged: true)
        }
    }
}

extension DashboardBoardHostView {
    private func editLockConflictTitle(for conflict: ObserveEditLockConflict?) -> String {
        guard let conflict else {
            return "Board is being edited in another window"
        }
        return "“\(conflict.boardTitle)” is being edited in another window."
    }

    #if os(macOS)
        private func navigationSubtitle(for store: DashboardStore) -> String {
            let rangeLabel = resolvedRangeSubtitle(for: store)
            return "\(context.activeServer.displayName) · \(rangeLabel)"
        }

        private func resolvedRangeSubtitle(for store: DashboardStore) -> String {
            if let override = store.viewerState.rangeOverride {
                return ObserveRangeSubtitleFormatter.subtitle(for: override)
            }
            if let resolved = store.plan?.resolvedRange {
                return ObserveRangeSubtitleFormatter.subtitle(for: resolved)
            }
            if let document = store.activeDocument {
                return ObserveRangeSubtitleFormatter.subtitle(forDocumentRange: document.range)
            }
            return ObserveRangeSubtitleFormatter.subtitle(for: context.timeRange)
        }

        @ToolbarContentBuilder
        private func macViewerToolbar(
            store: DashboardStore,
            widthMode: DashboardLayoutWidthMode
        ) -> some ToolbarContent {
            ToolbarItemGroup(placement: .primaryAction) {
                macTimeRangeMenu(store: store)
                macRefreshButton(store: store)
                macPauseLiveButton(store: store)
            }

            ToolbarSpacer(.fixed)

            ToolbarItemGroup(placement: .primaryAction) {
                if let glanceAction = makeGlanceAction(for: store, widthMode: widthMode) {
                    Button(action: glanceAction) {
                        Label("Glance", systemImage: "display")
                    }
                    .help("Enter Glance (⌃⌘G)")
                }

                if let editAction = makeEditAction(for: store, widthMode: widthMode) {
                    Button(action: editAction) {
                        Label("Edit", systemImage: "pencil")
                            .labelStyle(.titleAndIcon)
                    }
                    .buttonStyle(.bordered)
                    .help("Edit Dashboard (⌘E)")
                    .accessibilityIdentifier("dashboard-viewer-edit-button")
                }
            }

            ObserveMacServerSwitcherToolbarContent(context: context)
        }

        private func macTimeRangeMenu(store: DashboardStore) -> some View {
            let isOverridden = store.viewerState.rangeOverride != nil
            let defaultRaw = store.activeDocument?.range.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let defaultShort = defaultRaw.isEmpty ? DashboardDocument.defaultRange : defaultRaw
            let rangeText = resolvedRangeSubtitle(for: store)

            return Menu {
                ForEach(Array(TimeRange.standardPresets.enumerated()), id: \.element) { index, preset in
                    Button {
                        store.setRangeOverride(preset)
                        context.setTimeRange(preset)
                    } label: {
                        let label = ObserveRangeSubtitleFormatter.subtitle(for: preset)
                        if store.viewerState.rangeOverride == preset {
                            Label(label, systemImage: "checkmark")
                        } else {
                            Text(label)
                        }
                    }
                    .keyboardShortcut(
                        KeyEquivalent(Character("\(index + 1)")),
                        modifiers: [.command, .control]
                    )
                }

                Divider()

                Button {
                    store.setRangeOverride(nil)
                } label: {
                    let title = "Board default (\(defaultShort))"
                    if !isOverridden {
                        Label(title, systemImage: "checkmark")
                    } else {
                        Text(title)
                    }
                }
                .keyboardShortcut("0", modifiers: [.command, .control])
            } label: {
                Label(rangeText, systemImage: "clock")
                    .labelStyle(.titleAndIcon)
            }
            .tint(isOverridden ? ObserveColors.accent : nil)
            .help("Time Range (⌃⌘1–⌃⌘5)")
        }

        private func macRefreshButton(store: DashboardStore) -> some View {
            let isRefreshing = store.isRefreshing || store.isDocumentRefreshing
            return Button {
                Task {
                    if store.documentRefreshError != nil {
                        await store.refreshCatalogAndSync()
                    }
                    await store.manualRefresh()
                }
            } label: {
                ZStack {
                    Image(systemName: "arrow.clockwise")
                        .opacity(isRefreshing ? 0 : 1)
                    if isRefreshing {
                        ProgressView()
                            .controlSize(.small)
                    }
                }
                .frame(width: 18, height: 18)
            }
            .help("Refresh (⌘R)")
            .accessibilityLabel("Refresh dashboard")
        }

        private func macPauseLiveButton(store: DashboardStore) -> some View {
            Button {
                store.toggleLiveUpdatesPaused()
            } label: {
                Label(
                    store.isLiveUpdatesPaused ? "Resume Live Updates" : "Pause Live Updates",
                    systemImage: store.isLiveUpdatesPaused ? "play" : "pause"
                )
            }
            .help(
                store.isLiveUpdatesPaused
                    ? "Resume Live Updates (⌥⌘R)"
                    : "Pause Live Updates (⌥⌘R)"
            )
        }
    #endif

    private func makeGlanceAction(
        for store: DashboardStore,
        widthMode: DashboardLayoutWidthMode
    ) -> (() -> Void)? {
        guard widthMode == .regular else {
            return nil
        }
        if let onEnterGlance {
            return {
                onEnterGlance(store)
            }
        }
        let glanceController = context.dashboardSession.glanceController
        return {
            _ = glanceController.enter(store: store, widthMode: widthMode)
        }
    }

    private func makeEditAction(
        for store: DashboardStore,
        widthMode: DashboardLayoutWidthMode
    ) -> (() -> Void)? {
        guard widthMode == .regular,
            store.activeDocument != nil,
            let entry = store.catalogEntry
        else {
            return nil
        }
        let editSceneController = context.dashboardSession.editSceneController
        let router = context.router
        return {
            _ = editSceneController.enterEditMode(
                entry: entry,
                widthMode: widthMode,
                router: router
            )
        }
    }

    private func navigationTitle(for store: DashboardStore) -> String {
        if let documentTitle = nonEmptyTrimmed(store.activeDocument?.title) {
            return documentTitle
        }
        if let entryTitle = nonEmptyTrimmed(store.catalogEntry?.title) {
            return entryTitle
        }
        return ObserveTab.dashboards.title
    }

    private func nonEmptyTrimmed(_ value: String?) -> String? {
        guard let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        return trimmed
    }
}
