// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Root **Issues** screen providing status segmentation, debounced search, level/service/window
/// filter chips, paginated issue rows with visible-row-only 24-hour sparklines, and optimistic
/// swipe-to-resolve/ignore/reopen with undo and rollback feedback.
@MainActor
public struct IssuesView: View {
    @State private var store: IssueStore
    private let context: ObserveShellContext

    public init(context: ObserveShellContext, store: IssueStore? = nil) {
        self.context = context
        let initialStore =
            store
            ?? IssueStore(
                issueService: context.services.issues,
                initialQuery: IssueListQuery(timeRange: context.timeRange),
                serverURL: context.activeServer.baseURL,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        _store = State(initialValue: initialStore)
    }

    public var body: some View {
        VStack(spacing: 0) {
            controlsHeader
            contentBody
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.issues.title)
        #if os(macOS)
            .navigationSubtitle(
                "\(context.activeServer.displayName) · "
                    + ObserveRangeSubtitleFormatter.subtitle(for: store.query.timeRange)
            )
            // macOS places issue search in the unified toolbar (⌘F-focusable) instead of an inline header field.
            .observeSearchable(
                text: Binding(
                    get: { store.searchText },
                    set: { store.updateSearch($0) }
                ),
                prompt: "Search titles and culprits"
            )
            .onSubmit(of: .search) {
                Task { await store.submitSearch() }
            }
            .toolbar {
                macIssuesToolbar
            }
        #endif
        .overlay(alignment: .bottom) {
            bannerOverlay
        }
        .task {
            await store.loadIfNeeded()
            syncFiledGitHubLinks()
        }
        .onChange(of: context.shellStore.issueGitHubLinksRevision) { _, _ in
            syncFiledGitHubLinks()
        }
        .onChange(of: context.timeRange) { _, updatedRange in
            guard store.query.timeRange != updatedRange else {
                return
            }
            Task {
                await store.selectTimeRange(updatedRange)
            }
        }
        .onDisappear {
            store.cancelPendingWork()
        }
    }

    private func syncFiledGitHubLinks() {
        for (groupID, links) in context.shellStore.filedGitHubLinksByGroupID {
            store.applyGitHubLinks(links, forGroupID: groupID)
        }
    }

    private var summaryText: String? {
        guard case .loaded(let loadedIssues) = store.state else {
            return nil
        }
        return IssuePresentation.headerSummary(
            issues: loadedIssues,
            status: store.query.status,
            hasMore: store.query.hasMore,
            relativeTo: store.currentDate
        )
    }

    private var controlsHeader: some View {
        IssueControlsHeaderView(
            summaryText: summaryText,
            searchText: store.searchText,
            selectedStatus: store.query.status,
            selectedLevel: store.query.level,
            selectedService: store.query.normalizedService,
            availableServices: store.knownServices,
            selectedTimeRange: store.query.timeRange,
            hasActiveFilters: store.query.hasActiveFilters,
            onSearchChanged: { store.updateSearch($0) },
            onSubmitSearch: {
                Task { await store.submitSearch() }
            },
            onClearSearch: {
                Task { await store.clearSearch() }
            },
            onSelectStatus: { status in
                Task { await store.selectStatus(status) }
            },
            onSelectLevel: { level in
                Task { await store.selectLevel(level) }
            },
            onSelectService: { service in
                Task { await store.selectService(service) }
            },
            onSelectTimeRange: { timeRange in
                context.setTimeRange(timeRange)
                Task { await store.selectTimeRange(timeRange) }
            },
            onClearFilters: {
                Task { await store.clearFilters() }
            }
        )
    }

    @ViewBuilder
    private var contentBody: some View {
        switch store.state {
        case .idle,
            .loading:
            ObserveLoadingView(title: "Loading issues…")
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
        case .loaded(let loadedIssues):
            if loadedIssues.isEmpty {
                emptyStateView
            } else {
                issuesList(loadedIssues)
            }
        }
    }

    private var emptyStateView: some View {
        let presentation = store.emptyStatePresentation
        return ObserveEmptyStateView(
            systemImage: ObserveTab.issues.systemImage,
            title: presentation.title,
            subtitle: presentation.subtitle,
            actionTitle: presentation.actionTitle,
            onAction: presentation.action.map { action in
                {
                    handleEmptyStateAction(action)
                }
            }
        )
    }

    private func handleEmptyStateAction(_ action: IssueEmptyStateAction) {
        switch action {
        case .loadOlderIssues:
            Task { await store.loadNextPage() }
        case .widenTimeRange(let targetRange):
            context.setTimeRange(targetRange)
            Task { await store.selectTimeRange(targetRange) }
        case .clearFilters:
            Task { await store.clearFilters() }
        }
    }

    private func issuesList(_ loadedIssues: [IssueGroup]) -> some View {
        List {
            ForEach(loadedIssues) { issue in
                IssueRowView(
                    issue: issue,
                    sparklineState: store.sparklines[issue.groupID],
                    referenceDate: store.currentDate,
                    onSelect: {
                        store.selectIssue(issue, using: context.router)
                    }
                )
                .listRowInsets(EdgeInsets())
                .listRowBackground(ObserveColors.backgroundPrimary)
                .listRowSeparatorTint(ObserveColors.borderSubtle)
                .onAppear {
                    store.rowDidAppear(groupID: issue.groupID)
                    store.loadNextPageIfNeeded(currentIssueID: issue.groupID)
                }
                .onDisappear {
                    store.rowDidDisappear(groupID: issue.groupID)
                }
                .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                    swipeButtons(for: issue)
                }
                .contextMenu {
                    swipeButtons(for: issue)
                }
            }

            IssueListFooterView(
                isLoadingMore: store.isLoadingMore,
                paginationError: store.paginationError,
                hasMore: store.query.hasMore,
                status: store.query.status,
                serverURL: context.activeServer.baseURL,
                onRetryLoadMore: {
                    Task { await store.loadNextPage() }
                }
            )
            .listRowInsets(EdgeInsets())
            .listRowBackground(ObserveColors.backgroundPrimary)
            .listRowSeparator(.hidden)
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(ObserveColors.backgroundPrimary)
        .observeRefreshable {
            await store.refresh()
        }
    }
}

extension IssuesView {
    #if os(macOS)
        @ToolbarContentBuilder
        private var macIssuesToolbar: some ToolbarContent {
            ToolbarItemGroup(placement: .primaryAction) {
                Menu {
                    ForEach(TimeRange.standardPresets, id: \.self) { preset in
                        Button {
                            context.setTimeRange(preset)
                            Task { await store.selectTimeRange(preset) }
                        } label: {
                            if store.query.timeRange == preset {
                                Label(ObserveRangeSubtitleFormatter.subtitle(for: preset), systemImage: "checkmark")
                            } else {
                                Text(ObserveRangeSubtitleFormatter.subtitle(for: preset))
                            }
                        }
                    }
                } label: {
                    Label(ObserveRangeSubtitleFormatter.subtitle(for: store.query.timeRange), systemImage: "clock")
                        .labelStyle(.titleAndIcon)
                }
                .help("Time Range (⌃⌘1–⌃⌘5)")

                Button {
                    Task { await store.refresh() }
                } label: {
                    ZStack {
                        Image(systemName: "arrow.clockwise")
                            .opacity(store.isRefreshing ? 0 : 1)
                        if store.isRefreshing {
                            ProgressView().controlSize(.small)
                        }
                    }
                    .frame(width: 18, height: 18)
                }
                .help("Refresh (⌘R)")
                .accessibilityLabel("Refresh issues")
            }

            ToolbarSpacer(.fixed)

            ToolbarItemGroup(placement: .primaryAction) {
                Menu {
                    ForEach(IssueStatus.allCases, id: \.self) { status in
                        Button {
                            Task { await store.selectStatus(status) }
                        } label: {
                            if store.query.status == status {
                                Label(status.rawValue.capitalized, systemImage: "checkmark")
                            } else {
                                Text(status.rawValue.capitalized)
                            }
                        }
                    }
                } label: {
                    Label(store.query.status.rawValue.capitalized, systemImage: "line.3.horizontal.decrease.circle")
                }
                .help("Filter by Issue Status")
            }

            ObserveMacServerSwitcherToolbarContent(context: context)
        }
    #endif

    @ViewBuilder
    private func swipeButtons(for issue: IssueGroup) -> some View {
        ForEach(IssueStatusAction.availableActions(for: issue.status), id: \.self) { action in
            Button {
                Task { await store.updateStatus(of: issue, to: action.targetStatus) }
            } label: {
                Label(action.buttonTitle, systemImage: action.systemImage)
            }
            .tint(swipeTint(for: action))
        }
    }

    private func swipeTint(for action: IssueStatusAction) -> Color {
        switch action {
        case .resolve:
            return ObserveColors.severityHealthy
        case .ignore:
            return ObserveColors.severityNeutral
        case .reopen:
            return ObserveColors.accent
        }
    }

    @ViewBuilder
    private var bannerOverlay: some View {
        VStack(spacing: ObserveSpacing.sm) {
            if let errorBanner = store.mutationErrorBanner {
                IssueMutationErrorBannerView(
                    banner: errorBanner,
                    onDismiss: { store.dismissMutationErrorBanner() },
                    onReenroll: errorBanner.error.requiresReenrollment
                        ? { context.handleReenrollmentRequired(for: errorBanner.error) }
                        : nil
                )
            }

            if let undoBanner = store.undoBanner {
                IssueUndoBannerView(
                    banner: undoBanner,
                    onUndo: {
                        Task { await store.undoLastStatusChange() }
                    },
                    onDismiss: { store.dismissUndoBanner() }
                )
            }
        }
        .padding(.horizontal, ObserveSpacing.lg)
        .padding(.bottom, ObserveSpacing.md)
        .animation(.easeInOut(duration: 0.2), value: store.undoBanner?.id)
        .animation(.easeInOut(duration: 0.2), value: store.mutationErrorBanner?.id)
    }
}
