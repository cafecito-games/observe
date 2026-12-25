// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Issue detail screen displaying header metadata, optimistic status actions (Resolve / Ignore / Reopen),
/// SwiftData bookmark toggle, counts strip, 24-hour events-per-hour histogram highlighting recent rises,
/// latest event tags & horizontally-scrollable stack trace, and links to trace and trace-scoped logs.
@MainActor
public struct IssueDetailView: View {
    @State private var store: IssueDetailStore
    private let context: ObserveShellContext

    public init(
        groupID: String,
        timeRange: TimeRange,
        context: ObserveShellContext,
        bookmarkStore: (any IssueBookmarkStoring)? = nil,
        store: IssueDetailStore? = nil
    ) {
        self.context = context
        let resolvedBookmarkStore = bookmarkStore ?? (try? SwiftDataIssueBookmarkStore.makeSharedPersistent())
        let initialStore =
            store
            ?? IssueDetailStore(
                groupID: groupID,
                timeRange: timeRange,
                serverID: context.activeServer.id,
                issueService: context.services.issues,
                traceService: context.services.traces,
                githubService: context.services.github,
                systemService: context.services.system,
                authSessionPerformer: context.shellStore.gitHubWebAuthSessionPerformer,
                statusMutator: ServiceIssueStatusMutator(issueService: context.services.issues),
                bookmarkStore: resolvedBookmarkStore,
                serverURL: context.activeServer.baseURL,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                },
                onGitHubLinksUpdated: { links in
                    context.shellStore.recordGitHubIssueLinks(links, forGroupID: groupID)
                }
            )
        _store = State(initialValue: initialStore)
    }

    public var body: some View {
        contentBody
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle(macNavigationTitle)
            #if os(macOS)
                .navigationSubtitle("\(context.activeServer.displayName) · Issues")
            #endif
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                #if os(macOS)
                    macIssueDetailToolbar
                #else
                    if let shareSummary = store.shareSummary {
                        ToolbarItem(placement: .primaryAction) {
                            ShareLink(item: shareSummary) {
                                Image(systemName: "square.and.arrow.up")
                                    .foregroundStyle(ObserveColors.textSecondary)
                            }
                            .accessibilityLabel("Share issue")
                            .help("Share Issue")
                        }
                    }
                #endif
            }
            .focusedSceneValue(\.observeIssueCommandContext, makeIssueCommandContext())
            .overlay(alignment: .bottom) {
                bannerOverlay
            }
            .sheet(isPresented: $store.isPresentingFileGitHubIssueSheet) {
                if let fileStore = store.makeFileGitHubIssueStore() {
                    FileGitHubIssueSheetView(
                        store: fileStore,
                        serverURL: context.activeServer.baseURL,
                        onDismiss: {
                            store.dismissFileGitHubIssueSheet()
                        }
                    )
                    .id(store.fileGitHubIssuePresentationID)
                }
            }
            .task {
                await store.loadIfNeeded()
            }
            .onDisappear {
                store.cancelPendingWork()
            }
    }

    @ViewBuilder
    private var contentBody: some View {
        switch store.state {
        case .idle,
            .loading:
            ObserveLoadingView(title: "Loading issue…")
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
        case .loaded(let detail):
            loadedContent(detail: detail)
        }
    }

    private func loadedContent(detail: IssueDetail) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: ObserveSpacing.lg) {
                if let header = store.headerModel {
                    IssueDetailHeaderView(header: header)
                }

                IssueDetailActionBarView(
                    status: detail.issue.status,
                    isBookmarked: store.isBookmarked,
                    isMutatingStatus: store.isMutatingStatus,
                    onStatusAction: { action in
                        Task { await store.performStatusAction(action) }
                    },
                    onToggleBookmark: {
                        store.toggleBookmark()
                    }
                )

                IssueDetailGitHubSectionView(
                    actionState: store.gitHubActionState,
                    isMutatingStatus: store.isMutatingStatus,
                    onFileGitHubIssue: {
                        store.presentFileGitHubIssueSheet()
                    }
                )

                if let counts = store.counts {
                    IssueDetailCountsStripView(counts: counts)
                }

                if let eventRateSeries = store.eventRateSeries {
                    IssueDetailEventRateSectionView(series: eventRateSeries)
                }

                IssueDetailLatestEventSectionView(
                    latestEvent: store.latestEvent,
                    relativeTimestamp: store.latestEventRelativeTimestamp,
                    tags: store.latestEventTags,
                    exceptions: store.latestEventExceptions,
                    traceLinks: store.traceLinkDestination,
                    onOpenTrace: {
                        store.openTrace(using: context.router)
                    },
                    onOpenTraceLogs: {
                        store.openTraceLogs(using: context.router)
                    }
                )
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.md)
            .padding(.bottom, hasOverlayBanner ? 96 : ObserveSpacing.xxl)
        }
        .observeRefreshable {
            await store.refresh()
        }
    }
}

extension IssueDetailView {
    private var macNavigationTitle: String {
        #if os(macOS)
            let headline = store.headerModel?.headline.trimmingCharacters(in: .whitespacesAndNewlines)
            if let headline, !headline.isEmpty {
                return headline
            }
        #endif
        return "Issue"
    }

    private func makeIssueCommandContext() -> ObserveIssueCommandContext? {
        guard case .loaded(let detail) = store.state else {
            return nil
        }
        let status = detail.issue.status
        let canResolve = status != .resolved && !store.isMutatingStatus
        let canIgnore = status != .ignored && !store.isMutatingStatus
        let canFileGitHub = store.gitHubActionState == .canFile && !store.isMutatingStatus
        let issueURL = context.activeServer.baseURL
            .appendingPathComponent("issues")
            .appendingPathComponent(detail.issue.groupID)
            .absoluteString

        return ObserveIssueCommandContext(
            canResolve: canResolve,
            canIgnore: canIgnore,
            canFileGitHubIssue: canFileGitHub,
            canCopyLink: true,
            resolve: {
                Task { await store.performStatusAction(.resolve) }
            },
            ignore: {
                Task { await store.performStatusAction(.ignore) }
            },
            fileGitHubIssue: {
                store.presentFileGitHubIssueSheet()
            },
            copyLink: {
                SystemObservePasteboard.shared.writeString(issueURL)
            }
        )
    }

    #if os(macOS)
        @ToolbarContentBuilder
        private var macIssueDetailToolbar: some ToolbarContent {
            ToolbarItemGroup(placement: .primaryAction) {
                if case .loaded(let detail) = store.state {
                    Button {
                        Task { await store.performStatusAction(.resolve) }
                    } label: {
                        Label("Resolve", systemImage: "checkmark.circle")
                    }
                    .disabled(detail.issue.status == .resolved || store.isMutatingStatus)
                    .help("Resolve Issue (⌃⌘R)")

                    Button {
                        Task { await store.performStatusAction(.ignore) }
                    } label: {
                        Label("Ignore", systemImage: "eye.slash")
                    }
                    .disabled(detail.issue.status == .ignored || store.isMutatingStatus)
                    .help("Ignore Issue (⌃⌘I)")

                    Button {
                        store.presentFileGitHubIssueSheet()
                    } label: {
                        Label("File GitHub Issue…", systemImage: "link.badge.plus")
                    }
                    .disabled(store.gitHubActionState != .canFile || store.isMutatingStatus)
                    .help("File GitHub Issue…")
                }

                if let shareSummary = store.shareSummary {
                    ShareLink(item: shareSummary) {
                        Label("Share", systemImage: "square.and.arrow.up")
                    }
                    .help("Share Issue")
                }
            }
        }
    #endif

    private var hasOverlayBanner: Bool {
        store.mutationErrorBanner != nil
            || store.undoBanner != nil
            || store.bookmarkErrorMessage != nil
    }

    @ViewBuilder
    private var bannerOverlay: some View {
        VStack(spacing: ObserveSpacing.sm) {
            if let bookmarkErrorMessage = store.bookmarkErrorMessage {
                bookmarkErrorBanner(message: bookmarkErrorMessage)
            }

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
        .animation(.easeInOut(duration: 0.2), value: store.bookmarkErrorMessage)
    }

    private func bookmarkErrorBanner(message: String) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.md) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveSeverity.warning.color)
                .padding(.top, ObserveSpacing.xxs)
                .accessibilityHidden(true)

            Text(message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)

            Button {
                store.dismissBookmarkError()
            } label: {
                Image(systemName: "xmark")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .frame(width: 24, height: 24)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss bookmark error")
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveSeverity.warning.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveSeverity.warning.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }
}
