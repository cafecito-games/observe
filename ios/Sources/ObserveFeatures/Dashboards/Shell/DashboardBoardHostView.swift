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

    public let boardID: DashboardCatalogID
    private let context: ObserveShellContext
    private let rendererRegistry: DashboardWidgetRendererRegistry
    private let onEnterGlance: (@MainActor (DashboardStore) -> Void)?

    public init(
        boardID: DashboardCatalogID,
        context: ObserveShellContext,
        rendererRegistry: DashboardWidgetRendererRegistry = .empty,
        onEnterGlance: (@MainActor (DashboardStore) -> Void)? = nil
    ) {
        self.boardID = boardID
        self.context = context
        self.rendererRegistry = rendererRegistry
        self.onEnterGlance = onEnterGlance
    }

    public var body: some View {
        let store = context.dashboardSession.boardStore(for: boardID)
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
            onEnterGlance: makeGlanceAction(for: store),
            onReenroll: { error in
                context.handleReenrollmentRequired(for: error)
            }
        )
        .navigationTitle(navigationTitle(for: store))
        .navigationBarTitleDisplayMode(.inline)
        .task {
            await context.dashboardSession.loadCatalogIfNeeded()
        }
        .onChange(of: context.dashboardSession.catalogStore.catalogState) { _, _ in
            store.syncFromCatalog(triggerExecutionIfChanged: true)
        }
    }

    private func makeGlanceAction(for store: DashboardStore) -> (() -> Void)? {
        guard let onEnterGlance else {
            return nil
        }
        return {
            onEnterGlance(store)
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
