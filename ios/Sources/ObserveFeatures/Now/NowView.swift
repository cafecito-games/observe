// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Root **Now** triage screen presenting live alert counts, firing rule cards with sparklines,
/// pending rules, today's resolved transitions, pull-to-refresh, and visibility/foreground-gated polling.
@MainActor
public struct NowView: View {
    @Environment(\.scenePhase) private var scenePhase

    private let store: AlertsStore
    private let serverURL: URL?

    public init(store: AlertsStore, serverURL: URL? = nil) {
        self.store = store
        self.serverURL = serverURL
    }

    public var body: some View {
        contentView
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle(ObserveTab.now.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Text("OBSERVE")
                        .font(ObserveTypography.microLabel)
                        .tracking(ObserveTypography.sectionHeaderTracking)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .accessibilityAddTraits(.isHeader)
                }
                ToolbarItem(placement: .principal) {
                    Color.clear
                        .frame(width: 1, height: 1)
                        .accessibilityHidden(true)
                }
            }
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

    @ViewBuilder
    private var contentView: some View {
        switch store.state {
        case .idle,
            .loading:
            ObserveLoadingView(
                title: "Loading alerts…",
                subtitle: "Fetching evaluated rule states and active sparklines."
            )
        case .failed(let error):
            ObserveFailureView(
                error: error,
                serverURL: serverURL,
                context: .authenticatedRequest,
                onRetry: {
                    Task {
                        await store.retry()
                    }
                },
                onReenroll: {
                    store.triggerReenrollment(for: error)
                }
            )
        case .loaded:
            if let presentation = store.presentation {
                loadedScrollView(presentation: presentation)
            } else {
                ObserveLoadingView(title: "Loading alerts…")
            }
        }
    }

    private func loadedScrollView(presentation: NowSnapshotPresentation) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                headerSection(presentation: presentation)

                if let refreshError = store.refreshError {
                    NowInlineRefreshErrorBanner(
                        error: refreshError,
                        serverURL: serverURL,
                        onRetry: {
                            Task {
                                await store.pullToRefresh()
                            }
                        }
                    )
                    .padding(.top, ObserveSpacing.md)
                }

                NowSummaryStrip(counts: presentation.counts)
                    .padding(.top, ObserveSpacing.lg)

                if presentation.showsHealthyEmptyState {
                    NowHealthyEmptyStateCard(counts: presentation.counts)
                        .padding(.top, ObserveSpacing.lg)
                } else {
                    firingSection(items: presentation.firing)
                }

                if !presentation.pending.isEmpty {
                    pendingSection(items: presentation.pending)
                }

                if !presentation.resolvedToday.isEmpty {
                    resolvedTodaySection(items: presentation.resolvedToday)
                }
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.sm)
            .padding(.bottom, ObserveSpacing.xxl)
        }
        .scrollIndicators(.automatic)
        .refreshable {
            await store.pullToRefresh()
        }
    }

    private func headerSection(presentation: NowSnapshotPresentation) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .lastTextBaseline, spacing: ObserveSpacing.md) {
                Text(ObserveTab.now.title)
                    .font(ObserveTypography.screenTitle)
                    .foregroundStyle(ObserveColors.textPrimary)

                Spacer(minLength: ObserveSpacing.sm)

                NowLiveIndicatorBadge(
                    state: store.liveIndicatorState,
                    hasFiringAlerts: presentation.counts.firing > 0
                )
            }

            TimelineView(.periodic(from: .now, by: 15)) { context in
                Text(headerSubtitle(counts: presentation.counts, referenceDate: context.date))
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        }
    }

    private func firingSection(items: [NowAlertRuleItem]) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            HStack(alignment: .firstTextBaseline) {
                Text("FIRING")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)

                Spacer()

                Text("by severity")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .padding(.top, ObserveSpacing.xl)

            ForEach(items) { item in
                NowFiringRuleCard(item: item) {
                    store.selectRule(item)
                }
            }
        }
    }

    private func pendingSection(items: [NowAlertRuleItem]) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm + ObserveSpacing.xxs) {
            Text("PENDING")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .padding(.top, ObserveSpacing.xl)

            ForEach(items) { item in
                NowPendingRuleCard(item: item) {
                    store.selectRule(item)
                }
            }
        }
    }

    private func resolvedTodaySection(items: [NowResolvedItem]) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text("RESOLVED TODAY")
                .font(ObserveTypography.sectionHeader)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .padding(.top, ObserveSpacing.xl)
                .padding(.bottom, ObserveSpacing.xs)

            ForEach(items) { item in
                NowResolvedTodayRow(item: item) {
                    store.selectResolved(item)
                }
            }
        }
    }

    private func headerSubtitle(counts: NowSummaryCounts, referenceDate: Date) -> String {
        let totalRules = counts.total
        let ruleWord = totalRules == 1 ? "rule" : "rules"
        let refreshed = store.refreshedCaption(relativeTo: referenceDate)
        return "\(totalRules) \(ruleWord) evaluated · \(refreshed)"
    }
}
