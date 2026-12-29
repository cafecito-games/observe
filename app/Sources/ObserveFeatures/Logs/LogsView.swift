// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Action offered by ``LogsEmptyStatePresentation`` when the logs list is empty.
public enum LogsEmptyStateAction: Sendable, Equatable {
    case loadOlderPage
    case clearFilters
}

/// Pure presentation model for the empty state of ``LogsView``.
public struct LogsEmptyStatePresentation: Sendable, Equatable {
    public let systemImage: String
    public let title: String
    public let subtitle: String
    public let actionTitle: String?
    public let action: LogsEmptyStateAction?
    public let isLoadingMore: Bool

    public init(
        systemImage: String,
        title: String,
        subtitle: String,
        actionTitle: String?,
        action: LogsEmptyStateAction?,
        isLoadingMore: Bool = false
    ) {
        self.systemImage = systemImage
        self.title = title
        self.subtitle = subtitle
        self.actionTitle = actionTitle
        self.action = action
        self.isLoadingMore = isLoadingMore
    }
}

/// Live log tailing and structured log explorer screen for both the root **Logs** tab and scoped
/// drill-downs from alerts, issues, and traces.
@MainActor
public struct LogsView: View {
    private static let topAnchorID = "logs-live-top-anchor"

    @Environment(\.observeEffectiveScenePhase) private var scenePhase
    @Bindable internal var store: LogTailStore
    internal let context: ObserveShellContext
    private let title: String
    #if os(macOS)
        @State internal var macSearchText: String
    #endif

    public init(
        store: LogTailStore,
        context: ObserveShellContext,
        title: String = "Logs"
    ) {
        self.store = store
        self.context = context
        self.title = title
        #if os(macOS)
            self._macSearchText = State(initialValue: store.filter.queryText)
        #endif
    }

    public var body: some View {
        let summary = store.volumeSummary

        VStack(spacing: 0) {
            headerSection(summary: summary)
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.sm)

            LogFilterBarView(
                store: store,
                system: context.services.system,
                serverURL: context.activeServer.baseURL,
                onReenroll: { error in context.handleReenrollmentRequired(for: error) },
                onRecalledSavedFilter: {
                    if !store.isScoped {
                        context.setTimeRange(store.activeTimeRange)
                    }
                }
            )
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.md)

            LogStreamStatusBannerView(
                store: store,
                onReconnect: { store.reconnectNow() },
                onReenroll: { error in context.handleReenrollmentRequired(for: error) }
            )
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.sm)

            if !store.entries.isEmpty {
                ObserveChart.histogram(
                    buckets: summary.buckets,
                    unit: .count,
                    timeRange: summary.windowStart...summary.windowEnd,
                    showAxes: false,
                    accessibilityTitle: "Matching log volume over \(store.activeTimeRange.shortLabel)",
                    height: 40
                )
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.md)
            }

            logListContainer
                .padding(.top, ObserveSpacing.md)
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(title)
        #if os(macOS)
            .navigationSubtitle(macNavigationSubtitle)
            .observeSearchable(text: $macSearchText, prompt: "Search logs")
            .onSubmit(of: .search) {
                store.applyQueryText(macSearchText)
            }
            .onChange(of: macSearchText) { oldValue, newValue in
                if !oldValue.isEmpty && newValue.isEmpty {
                    store.applyQueryText("")
                }
            }
            .onChange(of: store.filter.queryText) { _, updated in
                if macSearchText != updated {
                    macSearchText = updated
                }
            }
        #endif
        .observeNavigationTitleDisplayMode(store.isScoped ? .inline : .large)
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                timeRangeMenu
                #if os(macOS)
                    macLogsToolbarActions
                #endif
            }
            #if os(macOS)
                ObserveMacServerSwitcherToolbarContent(context: context)
            #endif
        }
        .observeRefreshable {
            store.reload()
        }
        .focusedSceneValue(
            \.observeLiveUpdatesPause,
            ObserveLiveUpdatesPauseAction(isPaused: store.isPaused) {
                store.togglePause()
            }
        )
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
        .onChange(of: context.timeRange) { _, newRange in
            if !store.isScoped {
                store.setTimeRange(newRange)
            }
        }
        .onChange(of: context.activeServer.id) { _, newServerID in
            if !store.isScoped {
                store.switchServer(serverID: newServerID)
            }
        }
    }
}

extension LogsView {
    private func headerSection(summary: LogVolumeSummary) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.md) {
            Text(summary.summaryLine(timeRange: store.activeTimeRange))
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)

            LogTailStatusPillView(store: store) {
                handleStatusPillTap()
            }
        }
    }

    private var timeRangeMenu: some View {
        Menu {
            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                Button {
                    store.setTimeRange(preset)
                    if !store.isScoped {
                        context.setTimeRange(preset)
                    }
                } label: {
                    if store.activeTimeRange == preset {
                        Label(preset.shortLabel, systemImage: "checkmark")
                    } else {
                        Text(preset.shortLabel)
                    }
                }
            }
        } label: {
            #if os(macOS)
                Label(store.activeTimeRange.shortLabel, systemImage: "clock")
                    .labelStyle(.titleAndIcon)
            #else
                Text(store.activeTimeRange.shortLabel)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .padding(.horizontal, ObserveSpacing.sm)
                    .padding(.vertical, ObserveSpacing.xs)
                    .background(ObserveColors.surfaceControl)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                            .stroke(ObserveColors.borderDefault, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
            #endif
        }
        .help("Select Log Time Window")
        .accessibilityLabel("Select log time window, currently \(store.activeTimeRange.shortLabel)")
    }

    @ViewBuilder
    private var logListContainer: some View {
        switch store.loadState {
        case .idle,
            .loading:
            ObserveLoadingView(title: "Loading logs…")

        case .failed(let error) where store.entries.isEmpty:
            ObserveFailureView(
                error: error,
                serverURL: context.activeServer.baseURL,
                onRetry: { store.reload() },
                onReenroll: { context.handleReenrollmentRequired(for: error) }
            )

        case .loaded,
            .failed:
            if store.entries.isEmpty {
                emptyLogStateView
            } else {
                populatedLogStream
            }
        }
    }

    /// Resolves the empty-state copy and primary action when `entries` is empty.
    public static func emptyStatePresentation(
        hasActiveFilters: Bool,
        hasMoreHistory: Bool,
        isLoadingMoreHistory: Bool,
        serverDisplayName: String
    ) -> LogsEmptyStatePresentation {
        if hasMoreHistory {
            return LogsEmptyStatePresentation(
                systemImage: "magnifyingglass",
                title: "No matches so far",
                subtitle: "Older logs in this window have not been searched yet.",
                actionTitle: "Search older logs",
                action: .loadOlderPage,
                isLoadingMore: isLoadingMoreHistory
            )
        }
        if hasActiveFilters {
            return LogsEmptyStatePresentation(
                systemImage: "text.alignleft",
                title: "No matching logs",
                subtitle: "Adjust or clear active filters to broaden the stream.",
                actionTitle: "Clear filters",
                action: .clearFilters
            )
        }
        return LogsEmptyStatePresentation(
            systemImage: "text.alignleft",
            title: "No logs in this window",
            subtitle: "Waiting for incoming structured logs from \(serverDisplayName).",
            actionTitle: nil,
            action: nil
        )
    }

    @ViewBuilder
    private var emptyLogStateView: some View {
        let presentation = Self.emptyStatePresentation(
            hasActiveFilters: store.filter.hasActiveFilters,
            hasMoreHistory: store.hasMoreHistory,
            isLoadingMoreHistory: store.isLoadingMoreHistory,
            serverDisplayName: context.activeServer.displayName
        )
        if presentation.isLoadingMore {
            ObserveLoadingView(title: "Searching older logs…")
        } else {
            ObserveEmptyStateView(
                systemImage: presentation.systemImage,
                title: presentation.title,
                subtitle: presentation.subtitle,
                actionTitle: presentation.actionTitle,
                onAction: emptyStateActionHandler(for: presentation.action)
            )
        }
    }

    private func emptyStateActionHandler(for action: LogsEmptyStateAction?) -> (() -> Void)? {
        switch action {
        case .loadOlderPage:
            return { store.loadOlderPage() }
        case .clearFilters:
            return { store.clearAllFilters() }
        case nil:
            return nil
        }
    }

    private var populatedLogStream: some View {
        ScrollViewReader { proxy in
            ZStack(alignment: .bottomTrailing) {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        Color.clear
                            .frame(height: 1)
                            .id(Self.topAnchorID)
                            .onAppear { store.setScrolledAwayFromLive(false) }
                            .onDisappear { store.setScrolledAwayFromLive(true) }

                        ForEach(store.entries) { entry in
                            LogRowView(
                                record: entry.record,
                                isExpanded: store.isExpanded(recordID: entry.id),
                                fallbackScopeIssueGroupID: store.filter.issueGroupID,
                                onToggleExpanded: { store.toggleExpanded(recordID: entry.id) },
                                onTapAttribute: { key, value in store.toggleAttribute(key: key, value: value) },
                                onOpenTrace: { traceID in
                                    context.router.openTrace(traceID: traceID, timeRange: store.activeTimeRange)
                                },
                                onOpenIssue: { groupID in
                                    context.router.openIssueDetail(groupID: groupID, timeRange: store.activeTimeRange)
                                }
                            )
                        }

                        if store.hasMoreHistory {
                            LogLoadMoreFooterView(
                                isLoading: store.isLoadingMoreHistory,
                                onLoadMore: { store.loadOlderPage() }
                            )
                        }

                        if store.streamState == .connected && !store.isPaused {
                            LogStreamingFooterView()
                        }
                    }
                }
                .onChange(of: store.scrollToLiveToken) { _, _ in
                    withAnimation(.easeOut(duration: 0.2)) {
                        proxy.scrollTo(Self.topAnchorID, anchor: .top)
                    }
                }

                if store.shouldShowJumpToLive {
                    LogJumpToLiveButton(pendingCount: store.pendingBufferedCount) {
                        store.jumpToLive()
                        withAnimation(.easeOut(duration: 0.2)) {
                            proxy.scrollTo(Self.topAnchorID, anchor: .top)
                        }
                    }
                    .padding(.trailing, ObserveSpacing.xl)
                    .padding(.bottom, ObserveSpacing.lg)
                }
            }
        }
    }

    private func handleStatusPillTap() {
        switch store.streamState {
        case .reconnecting:
            store.reconnectNow()
        case .failed(let error):
            if error.requiresReenrollment {
                context.handleReenrollmentRequired(for: error)
            } else if error.isRetryable {
                store.reconnectNow()
            }
        case .stopped:
            if !store.filter.supportsLiveTail() {
                store.setTimeRange(.last15Minutes)
            } else {
                store.reconnectNow()
            }
        case .idle,
            .connecting,
            .connected:
            store.togglePause()
        }
    }
}
