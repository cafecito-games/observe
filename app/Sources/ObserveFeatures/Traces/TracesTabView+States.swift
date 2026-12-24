// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension TracesTabView {
    private struct InlineBannerConfiguration {
        let icon: String
        let tone: ObserveSeverity
        let message: String
        let primaryTitle: String
        let onPrimary: () -> Void
        let onDismiss: (() -> Void)?
    }

    @ViewBuilder
    internal var statusBanners: some View {
        if let refreshError = store.refreshError, store.hasPreservableLoadedState {
            inlineErrorBanner(
                InlineBannerConfiguration(
                    icon: "exclamationmark.triangle",
                    tone: .warning,
                    message: "Could not refresh traces: \(refreshError.localizedDescription)",
                    primaryTitle: "Retry",
                    onPrimary: { Task { await store.refresh() } },
                    onDismiss: { store.dismissRefreshError() }
                )
            )
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.bottom, ObserveSpacing.sm)
        }

        if let facetError = store.facets.status.error, store.state.isLoaded, !store.isUnsupportedServer {
            inlineErrorBanner(
                InlineBannerConfiguration(
                    icon: "line.3.horizontal.decrease.circle",
                    tone: .warning,
                    message: "Contextual filter counts are unavailable: \(facetError.localizedDescription)",
                    primaryTitle: "Retry",
                    onPrimary: { Task { await store.retryFacets() } },
                    onDismiss: nil
                )
            )
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.bottom, ObserveSpacing.sm)
        }
    }

    @ViewBuilder
    internal var contentBody: some View {
        if let unsupportedMessage = store.unsupportedServerMessage {
            ObserveEmptyStateView(
                systemImage: "arrow.up.circle",
                title: "Server upgrade required",
                subtitle: unsupportedMessage,
                actionTitle: "Open trace by ID",
                onAction: {
                    isPresentingDirectLookupSheet = true
                }
            )
        } else {
            switch store.state {
            case .idle,
                .loading:
                ObserveLoadingView(title: "Loading traces…")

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

            case .loaded:
                if store.summaries.isEmpty {
                    emptyStateView
                } else {
                    tracesListView
                }
            }
        }
    }

    private var tracesListView: some View {
        ScrollView {
            LazyVStack(spacing: ObserveSpacing.sm) {
                if let coverage = store.listCoverage, coverage.isPartial {
                    partialCoverageBanner(for: coverage)
                }

                ForEach(store.summaries) { summary in
                    TraceSummaryRowView(
                        summary: summary,
                        relativeTimestamp: store.relativeTimestamp(for: summary),
                        onTap: {
                            store.openTrace(traceID: summary.traceID, using: context.router)
                        }
                    )
                    .onAppear {
                        if store.shouldLoadMore(for: summary.traceID) {
                            Task { await store.loadNextPage() }
                        }
                    }
                }

                paginationFooter
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.bottom, ObserveSpacing.xxl)
        }
        .observeRefreshable {
            await store.refresh()
        }
    }

    private func partialCoverageBanner(for coverage: TraceQueryCoverage) -> some View {
        let discoveredProjects = Array(Set(store.summaries.compactMap(\.projectID))).sorted()
        return TracePartialCoverageBanner(
            coverage: coverage,
            timeRange: store.timeRange,
            project: store.filter.project,
            discoveredProjectIDs: discoveredProjects,
            system: context.services.system,
            onSelectTimeRange: { preset in
                context.setTimeRange(preset)
            },
            onSelectProject: { project in
                Task { await store.selectProject(project) }
            }
        )
    }

    @ViewBuilder
    private var paginationFooter: some View {
        switch store.paginationState {
        case .loadingMore:
            HStack(spacing: ObserveSpacing.sm) {
                ProgressView()
                    .controlSize(.small)
                Text("Loading more traces…")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, ObserveSpacing.md)

        case .failed(let error):
            VStack(spacing: ObserveSpacing.xs) {
                Text("Could not load more traces: \(error.localizedDescription)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveSeverity.critical.color)
                    .multilineTextAlignment(.center)

                if store.hasMore && store.nextCursor != nil {
                    Button("Try again") {
                        Task { await store.retryNextPage() }
                    }
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.accentText)
                    .frame(minHeight: ObserveFilterMetrics.minimumTouchTarget)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, ObserveSpacing.md)

        case .idle:
            if store.hasMore {
                Button("Load more traces") {
                    Task { await store.loadNextPage() }
                }
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.accentText)
                .frame(maxWidth: .infinity, minHeight: ObserveFilterMetrics.minimumTouchTarget)
            } else if store.hasPartialListCoverage {
                Label(
                    TraceCoveragePresentation.exhaustedPartialFooterText,
                    systemImage: "clock.badge.exclamationmark"
                )
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity)
                .padding(.vertical, ObserveSpacing.md)
                .accessibilityIdentifier("traces-partial-coverage-exhausted-footer")
            }
        }
    }

    @ViewBuilder
    private var emptyStateView: some View {
        if let coverage = store.listCoverage, let presentation = partialEmptyPresentation(for: coverage) {
            partialEmptyStateView(coverage: coverage, presentation: presentation)
        } else if store.filter.hasActiveFilters {
            ObserveEmptyStateView(
                systemImage: "magnifyingglass",
                title: "No matching traces",
                subtitle: "Try a shorter search, lower the duration, or clear one of the active filters.",
                actionTitle: "Clear all filters",
                onAction: {
                    Task { await store.clearFilters() }
                }
            )
        } else {
            ObserveEmptyStateView(
                systemImage: ObserveTab.traces.systemImage,
                title: "No traces",
                subtitle:
                    "No traces were recorded on \(context.activeServer.displayName) "
                    + "in the \(store.timeRange.shortLabel) window. Pull to refresh or open a trace by ID.",
                actionTitle: "Refresh",
                onAction: {
                    Task { await store.refresh() }
                }
            )
        }
    }

    private func partialEmptyPresentation(for coverage: TraceQueryCoverage) -> TraceCoverageNoticePresentation? {
        TraceCoveragePresentation.notice(
            for: coverage,
            scope: .list,
            locale: locale,
            timeZone: timeZone
        )
    }

    private func partialEmptyStateView(
        coverage: TraceQueryCoverage,
        presentation: TraceCoverageNoticePresentation
    ) -> some View {
        ScrollView {
            VStack(spacing: ObserveSpacing.lg) {
                partialCoverageBanner(for: coverage)

                ObserveEmptyStateView(
                    systemImage: store.filter.hasActiveFilters
                        ? "magnifyingglass"
                        : ObserveTab.traces.systemImage,
                    title: TraceCoveragePresentation.emptyPartialTitle,
                    subtitle: emptyPartialSubtitle(interval: presentation.searchedIntervalDescription),
                    actionTitle: store.filter.hasActiveFilters ? "Clear all filters" : "Refresh",
                    onAction: {
                        Task {
                            if store.filter.hasActiveFilters {
                                await store.clearFilters()
                            } else {
                                await store.refresh()
                            }
                        }
                    }
                )
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.bottom, ObserveSpacing.xxl)
        }
        .observeRefreshable {
            await store.refresh()
        }
    }

    private func emptyPartialSubtitle(interval: String) -> String {
        if store.filter.hasActiveFilters {
            return
                "No traces matched your filters in the searched interval (\(interval)). "
                + "Earlier activity wasn’t searched. Narrow the time window, select a project, or clear filters."
        }
        return
            "No traces were found on \(context.activeServer.displayName) in the searched interval (\(interval)). "
            + "Earlier activity wasn’t searched. Narrow the time window or select a project."
    }

    private func inlineErrorBanner(_ config: InlineBannerConfiguration) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: config.icon)
                .foregroundStyle(config.tone.color)
                .accessibilityHidden(true)

            Text(config.message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)

            Button(config.primaryTitle, action: config.onPrimary)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.accentText)

            if let onDismiss = config.onDismiss {
                Button(action: onDismiss) {
                    Image(systemName: "xmark")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textMuted)
                        .frame(minWidth: 28, minHeight: 28)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Dismiss notice")
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .background(config.tone.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(config.tone.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }
}
