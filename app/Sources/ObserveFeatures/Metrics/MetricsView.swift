// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Metric explorer screen providing searchable metric discovery, type-gated aggregation chips,
/// attribute-driven group-by and where editors, top-k and step controls, a multi-series
/// ``ObserveChart`` with detailed summary/delta legend, SwiftData saved-query recall, and a
/// native alert creation flow.
@MainActor
public struct MetricsView: View {
    @State private var store: MetricQueryStore
    private let context: ObserveShellContext
    private let title: String
    private let syncsWithShellTimeRange: Bool

    @State private var isPresentingMetricPicker: Bool = false
    @State private var isPresentingWhereEditor: Bool = false
    @State private var isPresentingSavedQueries: Bool = false
    @State private var isPresentingSaveQuery: Bool = false
    @State private var activeAlertDraft: MetricAlertRuleDraft?

    public init(
        context: ObserveShellContext,
        store: MetricQueryStore? = nil,
        initialQuery: MetricExplorerQuery? = nil,
        initialMetricName: String? = nil,
        initialTimeRange: TimeRange? = nil,
        title: String = ObserveTab.metrics.title,
        syncsWithShellTimeRange: Bool = true
    ) {
        self.context = context
        self.title = title
        self.syncsWithShellTimeRange = syncsWithShellTimeRange

        let resolvedStore: MetricQueryStore
        if let store {
            resolvedStore = store
        } else {
            let savedStore = Self.makeDefaultSavedQueryStore()
            let resolvedInitialQuery =
                initialQuery
                ?? MetricExplorerQuery(
                    metricName: initialMetricName ?? "",
                    timeRange: initialTimeRange ?? context.timeRange
                )
            resolvedStore = MetricQueryStore(
                metricService: context.services.metrics,
                savedQueryStore: savedStore,
                serverID: context.activeServer.id,
                serverURL: context.activeServer.baseURL,
                initialQuery: resolvedInitialQuery,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        }
        _store = State(initialValue: resolvedStore)
    }

    public var body: some View {
        Group {
            switch store.metricNames {
            case .idle,
                .loading:
                ObserveLoadingView(title: "Loading metrics…")
            case .failed(let error):
                ObserveFailureView(
                    error: error,
                    serverURL: context.activeServer.baseURL,
                    onRetry: {
                        Task { await store.retryMetricNames() }
                    },
                    onReenroll: {
                        context.handleReenrollmentRequired(for: error)
                    }
                )
            case .loaded(let names):
                if names.isEmpty && !store.query.hasMetricName {
                    ObserveEmptyStateView(
                        systemImage: ObserveTab.metrics.systemImage,
                        title: "No metrics yet",
                        subtitle:
                            "No trace metrics have been ingested on \(context.activeServer.displayName).",
                        actionTitle: "Refresh",
                        onAction: {
                            Task { await store.refresh() }
                        }
                    )
                } else {
                    explorerContent
                }
            }
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(title)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                savedQueriesToolbarButton
            }
        }
        .task {
            await store.loadIfNeeded()
        }
        .onChange(of: context.timeRange) { _, updatedRange in
            guard syncsWithShellTimeRange, store.query.timeRange != updatedRange else {
                return
            }
            Task {
                await store.setTimeRange(updatedRange)
            }
        }
        .onDisappear {
            store.cancelPendingWork()
        }
        .sheet(isPresented: $isPresentingMetricPicker) {
            MetricPickerSheet(store: store)
        }
        .sheet(isPresented: $isPresentingWhereEditor) {
            MetricWhereFilterSheet(
                availableAttributes: store.availableAttributes,
                existingFilters: store.query.whereFilters,
                onSelectFilter: { key, value in
                    Task { await store.setWhereFilter(key: key, value: value) }
                }
            )
        }
        .sheet(isPresented: $isPresentingSavedQueries) {
            MetricSavedQueriesSheet(
                savedQueries: store.savedQueries,
                onRecall: { record in Task { await store.recallSavedQuery(record) } },
                onDelete: { id in store.deleteSavedQuery(id: id) }
            )
        }
        .sheet(isPresented: $isPresentingSaveQuery) {
            MetricSaveQuerySheet(
                query: store.query,
                defaultTitle: store.suggestedSaveTitle,
                onSave: { name in store.saveCurrentQuery(title: name) }
            )
        }
        .sheet(item: $activeAlertDraft) { draft in
            MetricAlertDraftSheet(
                draft: draft,
                alertRuleService: context.services.alertRules,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        }
    }

    private var explorerContent: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: ObserveSpacing.md) {
                if let summary = store.discoverySummaryText {
                    Text(summary)
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                }

                metricSelectorButton

                ProjectFilterChip(
                    project: store.query.project,
                    system: context.services.system,
                    discoveredIDs: store.allMetricNames.map(\.projectID)
                ) { project in
                    Task { await store.selectProject(project) }
                }

                MetricQueryBuilderCard(
                    query: store.query,
                    supportedAggregations: store.supportedAggregations,
                    availableGroupByKeys: store.availableGroupByKeys,
                    hasReportedAttributes: !store.availableAttributes.isEmpty,
                    onToggleAggregation: { aggregation in
                        Task { await store.toggleAggregation(aggregation) }
                    },
                    onAddGroupBy: { key in Task { await store.addGroupBy(key) } },
                    onRemoveGroupBy: { key in Task { await store.removeGroupBy(key) } },
                    onOpenWhereEditor: {
                        isPresentingWhereEditor = true
                    },
                    onRemoveWhereFilter: { key in
                        Task { await store.removeWhereFilter(forKey: key) }
                    },
                    onSelectTopK: { topK in Task { await store.setTopK(topK) } },
                    onSelectStep: { step in Task { await store.setStepOverride(step) } },
                    onSelectTimeRange: { timeRange in
                        if syncsWithShellTimeRange {
                            context.setTimeRange(timeRange)
                        }
                        Task { await store.setTimeRange(timeRange) }
                    }
                )

                if let persistenceError = store.persistenceErrorMessage {
                    Text(persistenceError)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.severityWarning)
                }

                chartSection
            }
            .padding(.horizontal, ObserveSpacing.xl)
            .padding(.top, ObserveSpacing.xs)
            .padding(.bottom, ObserveSpacing.lg)
        }
        .observeRefreshable {
            await store.refresh()
        }
        .safeAreaInset(edge: .bottom) {
            bottomActionBar
        }
    }
}

extension MetricsView {
    private var savedQueriesToolbarButton: some View {
        Button {
            store.loadSavedQueries()
            isPresentingSavedQueries = true
        } label: {
            let count = store.savedQueries.count
            Text(count > 0 ? "Saved · \(count)" : "Saved")
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.md)
                .padding(.vertical, ObserveSpacing.xs + 2)
                .background(ObserveColors.surfaceControl)
                .overlay(
                    Capsule()
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .clipShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Saved queries, \(store.savedQueries.count) saved")
    }

    private var metricSelectorButton: some View {
        Button {
            store.metricSearchText = ""
            isPresentingMetricPicker = true
        } label: {
            HStack(spacing: ObserveSpacing.md) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                    Text(store.query.hasMetricName ? store.query.metricName : "Select a metric")
                        .font(ObserveTypography.cardTitle.monospaced())
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)

                    if let subtitle = selectedMetricSubtitle {
                        Text(subtitle)
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .lineLimit(1)
                    }
                }

                Spacer(minLength: ObserveSpacing.sm)

                Image(systemName: "chevron.down")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(
            store.query.hasMetricName
                ? "Selected metric \(store.query.metricName). Tap to change metric."
                : "Select a metric"
        )
    }

    private var selectedMetricSubtitle: String? {
        guard let info = store.selectedMetricInfo else {
            return nil
        }
        var parts: [String] = [info.type.rawValue]
        if let unit = info.unit, !unit.isEmpty {
            parts.append(unit)
        }
        parts.append("\(store.selectedSeriesCount) series")
        return parts.joined(separator: " · ")
    }

    @ViewBuilder
    private var chartSection: some View {
        switch store.queryResult {
        case .idle:
            ObserveEmptyStateView(
                systemImage: "chart.xyaxis.line",
                title: "Select a metric",
                subtitle: "Pick a metric above to explore its time series."
            )
            .frame(minHeight: 220)
        case .loading:
            ObserveLoadingView(title: "Running metric query…")
                .frame(minHeight: 220)
        case .failed(let error):
            ObserveFailureView(
                error: error,
                serverURL: context.activeServer.baseURL,
                onRetry: {
                    Task { await store.retryQuery() }
                },
                onReenroll: {
                    context.handleReenrollmentRequired(for: error)
                }
            )
            .frame(minHeight: 220)
        case .loaded:
            if let presentation = store.chartPresentation, !presentation.isEmpty {
                ObserveChart(
                    series: presentation.chartSeries,
                    unit: presentation.unit,
                    timeRange: presentation.timeDomain,
                    showAreaFill: false,
                    showAxes: true,
                    legend: .detailed,
                    accessibilityTitle: presentation.accessibilityTitle,
                    height: 180
                )
                .padding(.top, ObserveSpacing.xs)
            } else {
                ObserveEmptyStateView(
                    systemImage: "chart.xyaxis.line",
                    title: "No data in this window",
                    subtitle:
                        "No samples matched \(store.query.metricName) over the "
                        + "\(store.query.timeRange.shortLabel) window. Try widening the window or adjusting filters.",
                    actionTitle: "Retry",
                    onAction: {
                        Task { await store.retryQuery() }
                    }
                )
                .frame(minHeight: 220)
            }
        }
    }

    private var bottomActionBar: some View {
        HStack(spacing: ObserveSpacing.sm) {
            Button {
                isPresentingSaveQuery = true
            } label: {
                Text("Save query")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.surfaceControl)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(ObserveColors.borderStrong, lineWidth: 1)
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!store.query.hasMetricName)

            Button {
                activeAlertDraft = store.makeAlertRuleDraft()
            } label: {
                Text(store.needsAlertProject ? "Select project to alert" : "Alert on this")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textOnAccent)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, ObserveSpacing.md)
                    .background(ObserveColors.accent)
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .disabled(!store.query.hasMetricName || store.needsAlertProject)
        }
        .padding(.horizontal, ObserveSpacing.xl)
        .padding(.vertical, ObserveSpacing.md)
        .background(ObserveColors.backgroundPrimary)
    }

    private static func makeDefaultSavedQueryStore() -> any SavedMetricQueryStoring {
        if let container = try? SavedMetricQueryContainerFactory.sharedPersistentContainer() {
            return SwiftDataSavedMetricQueryStore(modelContainer: container)
        }
        return InMemorySavedMetricQueryStore()
    }
}
