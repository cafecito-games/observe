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
        .task {
            await context.dashboardSession.loadCatalogIfNeeded()
        }
        .onChange(of: context.dashboardSession.catalogStore.catalogState) { _, _ in
            store.syncFromCatalog(triggerExecutionIfChanged: true)
        }
    }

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
