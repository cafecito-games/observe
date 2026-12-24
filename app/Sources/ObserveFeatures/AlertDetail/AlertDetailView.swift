// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Alert detail triage screen displaying an alert rule's series against its threshold with the
/// breaching region distinguished, rule state timeline, time range selector, current/peak/baseline
/// statistics, and independently loaded correlations.
@MainActor
public struct AlertDetailView: View {
    private let store: AlertDetailStore
    private let serverURL: URL?

    public init(store: AlertDetailStore, serverURL: URL? = nil) {
        self.store = store
        self.serverURL = serverURL
    }

    public var body: some View {
        contentView
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Alert Detail")
            .observeNavigationTitleDisplayMode(.inline)
            .onAppear {
                store.onAppear()
            }
            .onDisappear {
                store.onDisappear()
            }
    }

    @ViewBuilder
    private var contentView: some View {
        switch store.ruleState {
        case .idle,
            .loading:
            ObserveLoadingView(
                title: "Loading alert…",
                subtitle: "Fetching rule state, metric series, and correlated telemetry."
            )
        case .failed(let error):
            ObserveFailureView(
                error: error,
                serverURL: serverURL,
                context: .authenticatedRequest,
                onRetry: {
                    Task {
                        await store.retryAll()
                    }
                },
                onReenroll: {
                    store.triggerReenrollment(for: error)
                }
            )
        case .loaded(let detail):
            loadedScrollView(detail: detail)
        }
    }

    private func loadedScrollView(detail: AlertRuleDetailSnapshot) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                headerSection(detail: detail)

                AlertDetailStatusBanner(
                    detail: detail,
                    referenceDate: store.referenceDate,
                    timeZone: store.timeZone,
                    locale: store.locale
                )
                .padding(.top, ObserveSpacing.md + ObserveSpacing.xxs)

                chartSection(detail: detail)
                    .padding(.top, ObserveSpacing.lg)

                if let timeline = store.timeline {
                    AlertDetailStateTimelineView(
                        timeline: timeline,
                        locale: store.locale
                    )
                    .padding(.top, ObserveSpacing.sm)
                }

                AlertDetailRangeSelector(
                    activeTimeRange: store.activeTimeRange,
                    onSelect: { preset in
                        store.selectTimeRange(preset)
                    }
                )
                .padding(.top, ObserveSpacing.md + ObserveSpacing.xxs)

                AlertDetailStatStrip(
                    detail: detail,
                    seriesState: store.series,
                    activeTimeRange: store.activeTimeRange,
                    locale: store.locale
                )
                .padding(.top, ObserveSpacing.md + ObserveSpacing.xxs)

                AlertDetailCorrelationsSection(
                    store: store,
                    serverURL: serverURL
                )
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.sm)
            .padding(.bottom, ObserveSpacing.xxl)
        }
        .scrollIndicators(.automatic)
        .observeRefreshable {
            await store.pullToRefresh()
        }
    }

    private func headerSection(detail: AlertRuleDetailSnapshot) -> some View {
        let resolvedUnit = store.series.value?.rawUnit ?? detail.metadata.inferredUnit
        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs + 1) {
            Text(detail.displayTitle)
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.textPrimary)

            Text(detail.contextSubtitle)
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textTertiary)

            if let conditionSummary = detail.conditionSummary(unit: resolvedUnit, locale: store.locale) {
                Text(conditionSummary)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        }
    }

    @ViewBuilder
    private func chartSection(detail: AlertRuleDetailSnapshot) -> some View {
        switch store.series {
        case .idle,
            .loading:
            chartPlaceholderCard {
                ProgressView()
                    .controlSize(.regular)
                    .tint(ObserveColors.accent)
                Text("Loading metric series…")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
        case .failed(let error):
            seriesFailureCard(error: error)
        case .loaded(let seriesState):
            loadedChartContent(detail: detail, seriesState: seriesState)
        }
    }

    @ViewBuilder
    private func loadedChartContent(
        detail: AlertRuleDetailSnapshot,
        seriesState: AlertDetailSeriesState
    ) -> some View {
        if !seriesState.isMetricBacked {
            emptyChartMessageCard(
                systemImage: "waveform.path.ecg",
                title: "No metric series for \(detail.ruleKindLabel)",
                subtitle: "Inspect the state timeline and correlated telemetry below."
            )
        } else if seriesState.points.isEmpty {
            emptyChartMessageCard(
                systemImage: "chart.xyaxis.line",
                title: "No samples in this \(seriesState.timeRange.shortLabel) window",
                subtitle: "Try selecting a wider time range to inspect earlier samples."
            )
        } else {
            ObserveChart(
                name: seriesState.seriesName,
                points: seriesState.points,
                color: seriesLineColor(for: detail),
                unit: seriesState.chartUnit,
                timeRange: seriesState.windowBounds,
                threshold: seriesState.threshold,
                showAreaFill: true,
                showTerminalPoint: true,
                showAxes: true,
                yAxisBaseline: .automatic,
                accessibilityTitle: "\(seriesState.seriesName) over \(seriesState.timeRange.shortLabel)",
                height: 184
            )
        }
    }

    private func emptyChartMessageCard(
        systemImage: String,
        title: String,
        subtitle: String
    ) -> some View {
        chartPlaceholderCard {
            Image(systemName: systemImage)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textSecondary)
                .accessibilityHidden(true)
            Text(title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
            Text(subtitle)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .multilineTextAlignment(.center)
        }
    }

    private func seriesLineColor(for detail: AlertRuleDetailSnapshot) -> Color {
        switch detail.status {
        case .firing,
            .pending:
            return detail.statusSeverity.color
        case .ok:
            return ObserveColors.accent
        }
    }

    private func chartPlaceholderCard<Content: View>(
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(spacing: ObserveSpacing.sm) {
            content()
        }
        .frame(maxWidth: .infinity)
        .frame(height: 184)
        .padding(.horizontal, ObserveSpacing.lg)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private func seriesFailureCard(error: ObserveError) -> some View {
        let guidance = error.presentationGuidance(serverURL: serverURL, context: .authenticatedRequest)
        return VStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.severityWarning)
                .accessibilityHidden(true)

            Text(guidance.title)
                .font(ObserveTypography.cardTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.center)

            Text(guidance.message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.center)
                .lineLimit(3)

            if guidance.isRetryable {
                Button("Retry chart") {
                    store.triggerSeriesRetry()
                }
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.accentText)
                .padding(.top, ObserveSpacing.xxs)
                .buttonStyle(.plain)
            }
        }
        .frame(maxWidth: .infinity)
        .frame(minHeight: 184)
        .padding(ObserveSpacing.lg)
        .background(ObserveColors.severityWarningSurface)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.severityWarningBorder, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }
}
