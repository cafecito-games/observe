// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Responsive, accessible, read-only dashboard viewer shell rendering any decoded board across
/// regular-width iPad 12-column grids and compact-width iPhone single-column rows.
///
/// Owns a single board-level vertical `ScrollView`, lifecycle coordination with ``DashboardStore``,
/// header controls (title, source badge, revision/refresh status, range menu, variable pickers,
/// manual refresh, and regular-width Glance trigger), collapsible sections wired to query
/// suppression, and independent per-widget state shells. Concrete visualizations attach via
/// ``DashboardWidgetRendererRegistry`` without modifying this shell.
@MainActor
public struct DashboardViewerView: View {
    @Environment(\.observeHorizontalSizeClass) private var horizontalSizeClass
    @Environment(\.observeEffectiveScenePhase) private var scenePhase

    public let store: DashboardStore
    public let serverURL: URL?
    public let rendererRegistry: DashboardWidgetRendererRegistry
    public let navigation: DashboardNavigationActions
    private let onEnterGlance: (() -> Void)?
    private let onEnterEdit: (() -> Void)?
    private let onReenroll: ((ObserveError) -> Void)?

    public init(
        store: DashboardStore,
        serverURL: URL? = nil,
        rendererRegistry: DashboardWidgetRendererRegistry = .empty,
        navigation: DashboardNavigationActions = DashboardNavigationActions(),
        onEnterGlance: (() -> Void)? = nil,
        onEnterEdit: (() -> Void)? = nil,
        onReenroll: ((ObserveError) -> Void)? = nil
    ) {
        self.store = store
        self.serverURL = serverURL
        self.rendererRegistry = rendererRegistry
        self.navigation = navigation
        self.onEnterGlance = onEnterGlance
        self.onEnterEdit = onEnterEdit
        self.onReenroll = onReenroll
    }

    public var body: some View {
        contentView
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .onAppear {
                store.handleScenePhaseChange(scenePhase)
                store.onAppear()
            }
            .onDisappear {
                store.onDisappear()
            }
            .onChange(of: scenePhase) { _, newPhase in
                store.handleScenePhaseChange(newPhase)
            }
    }

    private var widthMode: DashboardLayoutWidthMode {
        DashboardLayoutWidthMode.resolve(horizontalSizeClass: horizontalSizeClass)
    }

    @ViewBuilder
    private var contentView: some View {
        if let document = store.activeDocument {
            loadedBoardScrollView(document: document)
        } else {
            switch store.documentState {
            case .idle,
                .loading:
                ObserveLoadingView(
                    title: "Loading dashboard…",
                    subtitle: store.catalogEntry?.title
                )
            case .failed(let error):
                ObserveFailureView(
                    error: error,
                    serverURL: serverURL,
                    context: .authenticatedRequest,
                    onRetry: {
                        Task {
                            await store.refreshCatalogAndSync()
                        }
                    },
                    onReenroll: {
                        onReenroll?(error)
                    }
                )
            case .loaded(let document):
                loadedBoardScrollView(document: document)
            }
        }
    }

    private var canvasHorizontalGutter: CGFloat {
        #if os(macOS)
            return ObserveSpacing.xxl
        #else
            return ObserveSpacing.xl
        #endif
    }

    private var canvasTopPadding: CGFloat {
        #if os(macOS)
            return ObserveSpacing.lg
        #else
            return ObserveSpacing.md
        #endif
    }

    private func loadedBoardScrollView(document: DashboardDocument) -> some View {
        let resolvedLayout = DashboardLayoutResolver.resolve(
            document: document,
            widthMode: widthMode,
            isSectionExpanded: { store.isSectionExpanded($0) },
            visibleSectionIDs: store.glanceVisibleSectionIDs
        )
        let hasAnyWidgets = document.sections.contains { section in
            section.rows.contains { !$0.widgets.isEmpty }
        }

        return ScrollView(.vertical) {
            loadedBoardBody(
                document: document,
                resolvedLayout: resolvedLayout,
                hasAnyWidgets: hasAnyWidgets
            )
            .padding(.horizontal, canvasHorizontalGutter)
            .padding(.top, canvasTopPadding)
            .padding(.bottom, ObserveSpacing.xxl)
        }
        .scrollIndicators(.automatic)
        #if os(macOS)
            .scrollEdgeEffectStyle(.soft, for: .top)
        #endif
        .observeRefreshable {
            if store.documentRefreshError != nil {
                await store.refreshCatalogAndSync()
            }
            await store.manualRefresh()
        }
        .focusedSceneValue(
            \.observeLiveUpdatesPause,
            ObserveLiveUpdatesPauseAction(isPaused: store.isLiveUpdatesPaused) {
                store.toggleLiveUpdatesPaused()
            }
        )
    }

    private func loadedBoardBody(
        document: DashboardDocument,
        resolvedLayout: DashboardResolvedBoardLayout,
        hasAnyWidgets: Bool
    ) -> some View {
        LazyVStack(alignment: .leading, spacing: DashboardLayoutTokens.sectionSpacing) {
            DashboardHeaderView(
                store: store,
                document: document,
                widthMode: widthMode,
                serverURL: serverURL,
                onEnterGlance: onEnterGlance,
                onEnterEdit: widthMode == .regular ? onEnterEdit : nil,
                onReenroll: onReenroll
            )

            if !hasAnyWidgets {
                ObserveEmptyStateView(
                    systemImage: "square.dashed",
                    title: "This board has no widgets",
                    subtitle: "Open edit mode to add metric, alert, log, or trace widgets.",
                    actionTitle: (widthMode == .regular && onEnterEdit != nil) ? "Edit Board" : nil,
                    onAction: widthMode == .regular ? onEnterEdit : nil
                )
                .padding(.top, ObserveSpacing.xxl)
            } else {
                DashboardBoardSectionsView(
                    layout: resolvedLayout,
                    document: document,
                    store: store,
                    serverURL: serverURL,
                    rendererRegistry: rendererRegistry,
                    navigation: navigation,
                    allowsCollapse: store.glanceVisibleSectionIDs == nil,
                    onReenroll: onReenroll
                )
            }
        }
    }
}

/// Reusable ordered sections/rows grid rendered inside ``DashboardViewerView`` and shared with
/// chromeless Glance mode so both presentations share one layout and widget host pipeline.
@MainActor
public struct DashboardBoardSectionsView: View {
    @Environment(\.dashboardPresentationMode) private var presentationMode

    public let layout: DashboardResolvedBoardLayout
    public let document: DashboardDocument
    public let store: DashboardStore
    public let serverURL: URL?
    public let rendererRegistry: DashboardWidgetRendererRegistry
    public let navigation: DashboardNavigationActions
    public let allowsCollapse: Bool
    private let onReenroll: ((ObserveError) -> Void)?

    public init(
        layout: DashboardResolvedBoardLayout,
        document: DashboardDocument,
        store: DashboardStore,
        serverURL: URL? = nil,
        rendererRegistry: DashboardWidgetRendererRegistry = .empty,
        navigation: DashboardNavigationActions = DashboardNavigationActions(),
        allowsCollapse: Bool = true,
        onReenroll: ((ObserveError) -> Void)? = nil
    ) {
        self.layout = layout
        self.document = document
        self.store = store
        self.serverURL = serverURL
        self.rendererRegistry = rendererRegistry
        self.navigation = navigation
        self.allowsCollapse = allowsCollapse
        self.onReenroll = onReenroll
    }

    public var body: some View {
        if layout.sections.isEmpty {
            ObserveEmptyStateView(
                systemImage: "rectangle.grid.2x2",
                title: "Empty dashboard",
                subtitle: "This dashboard does not define any visible sections."
            )
        } else {
            VStack(alignment: .leading, spacing: DashboardLayoutTokens.sectionSpacing(for: presentationMode)) {
                ForEach(layout.sections) { section in
                    DashboardSectionView(
                        section: section,
                        widthMode: layout.widthMode,
                        document: document,
                        store: store,
                        serverURL: serverURL,
                        rendererRegistry: rendererRegistry,
                        navigation: navigation,
                        allowsCollapse: allowsCollapse,
                        onReenroll: onReenroll
                    )
                }
            }
        }
    }
}
