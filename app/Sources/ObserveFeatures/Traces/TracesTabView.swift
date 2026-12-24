// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Root screen for the **Traces** tab.
///
/// Pairs server-backed transaction-name search (`ObserveTelemetrySearchField`), a separate `#`
/// direct trace-ID lookup action, horizontally scrolling removable filter chips, a contextual
/// filter editor sheet, one-row-per-trace summaries, pull-to-refresh, cursor pagination, and
/// explicit empty/no-match/error/unsupported states.
@MainActor
public struct TracesTabView: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @Environment(\.locale) internal var locale
    @Environment(\.timeZone) internal var timeZone
    @State internal var store: TracesListStore
    @State internal var isPresentingFilterSheet = false
    @State internal var isPresentingDirectLookupSheet = false

    internal let context: ObserveShellContext

    public init(
        context: ObserveShellContext,
        store: TracesListStore? = nil
    ) {
        self.context = context
        let initialStore =
            store
            ?? TracesListStore(
                traceService: context.services.traces,
                timeRange: context.timeRange,
                serverID: context.activeServer.id,
                serverURL: context.activeServer.baseURL,
                onReenrollmentRequired: { error in
                    context.handleReenrollmentRequired(for: error)
                }
            )
        _store = State(initialValue: initialStore)
    }

    private var searchBinding: Binding<String> {
        Binding(
            get: { store.searchText },
            set: { store.updateSearchText($0) }
        )
    }

    public var body: some View {
        VStack(spacing: 0) {
            controlsHeader
                .padding(.horizontal, ObserveSpacing.xl)
                .padding(.top, ObserveSpacing.xs)
                .padding(.bottom, ObserveSpacing.md)

            statusBanners
            contentBody
        }
        .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
        .navigationTitle(ObserveTab.traces.title)
        #if os(macOS)
            .navigationSubtitle(
                "\(context.activeServer.displayName) · \(ObserveRangeSubtitleFormatter.subtitle(for: store.timeRange))"
            )
            .observeSearchable(text: searchBinding, prompt: "Search transaction names")
            .onSubmit(of: .search) {
                Task { await store.submitSearchNow() }
            }
        #endif
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                timeRangeMenu
                #if os(macOS)
                    Button {
                        Task { await store.refresh() }
                    } label: {
                        Label("Refresh", systemImage: "arrow.clockwise")
                    }
                    .help("Refresh (⌘R)")

                    Button {
                        isPresentingFilterSheet = true
                    } label: {
                        Label("Filters", systemImage: "line.3.horizontal.decrease.circle")
                    }
                    .disabled(store.isUnsupportedServer)
                    .help("Trace Filters")

                    Button {
                        isPresentingDirectLookupSheet = true
                    } label: {
                        Label("Lookup Trace by ID", systemImage: "number")
                    }
                    .help("Open Trace by ID")
                #endif
            }
            #if os(macOS)
                ObserveMacServerSwitcherToolbarContent(context: context)
            #endif
        }
        .observeRefreshable {
            await store.refresh()
        }
        .sheet(isPresented: $isPresentingFilterSheet) {
            TraceFilterEditorSheet(store: store, system: context.services.system)
        }
        .sheet(isPresented: $isPresentingDirectLookupSheet) {
            TraceDirectLookupSheet(store: store, router: context.router)
        }
        .task {
            await store.loadIfNeeded()
        }
        .onChange(of: context.timeRange) { _, newRange in
            Task { await store.updateTimeRange(newRange) }
        }
        .onChange(of: context.activeServer.id) { _, newServerID in
            Task {
                await store.switchServer(
                    serverID: newServerID,
                    serverURL: context.activeServer.baseURL,
                    traceService: context.services.traces
                )
            }
        }
        .onDisappear {
            store.cancelPendingWork()
        }
    }

    private var controlsHeader: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if store.state.isLoaded && !store.isUnsupportedServer {
                Text(resultSummaryLine)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("traces-result-summary")
            }

            searchRow
            filterChipRail
        }
    }

    private var resultSummaryLine: String {
        TraceListPresentation.resultSummaryLine(
            loadedCount: store.summaries.count,
            hasMore: store.hasMore,
            facets: store.facets,
            loadedErrorCount: store.summaries.filter(\.hasError).count,
            listCoverage: store.listCoverage,
            locale: locale,
            timeZone: timeZone
        )
    }

    private var searchRow: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            ObserveTelemetrySearchField(
                text: searchBinding,
                prompt: "Search transaction names…",
                isMonospaced: true,
                submitLabel: .search,
                isDisabled: store.isUnsupportedServer,
                accessibilityLabel: "Search transaction names",
                clearAccessibilityLabel: "Clear trace search",
                accessibilityHint: "Filters traces by transaction name on the server",
                onSubmit: {
                    Task { await store.submitSearchNow() }
                },
                onClear: {
                    Task { await store.clearSearch() }
                }
            )
            .accessibilityIdentifier("traces-search-field")

            Button {
                isPresentingDirectLookupSheet = true
            } label: {
                Text("#")
                    .font(ObserveTypography.code.weight(.semibold))
                    .foregroundStyle(ObserveColors.textSecondary)
                    .frame(
                        width: ObserveFilterMetrics.minimumTouchTarget,
                        height: ObserveFilterMetrics.minimumTouchTarget
                    )
                    .background(ObserveColors.surfaceCard)
                    .overlay(
                        RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                            .stroke(
                                colorSchemeContrast == .increased
                                    ? ObserveColors.borderStrong
                                    : ObserveColors.borderDefault,
                                lineWidth: ObserveFilterMetrics.borderWidth(for: colorSchemeContrast)
                            )
                    )
                    .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Open trace by ID")
            .accessibilityHint("Opens a trace directly without changing active filters")
            .accessibilityIdentifier("traces-direct-lookup-button")
        }
    }

    private var filterChipRail: some View {
        let activeChips = TraceListPresentation.activeChips(for: store.filter)

        return ObserveFilterChipRail(
            spacing: ObserveFilterMetrics.chipSpacing,
            horizontalInset: ObserveSpacing.xl,
            bleedsToHorizontalEdges: true,
            accessibilityLabel: "Trace filters"
        ) {
            ProjectFilterChip(project: store.filter.project, system: context.services.system) { project in
                Task { await store.selectProject(project) }
            }

            ForEach(activeChips) { chip in
                ObserveFilterChip.removable(
                    chip.title,
                    tone: chip.tone,
                    isMonospaced: chip.isMonospaced,
                    isDisabled: store.isUnsupportedServer,
                    removeAccessibilityLabel: chip.removeAccessibilityLabel,
                    onRemove: {
                        removeChip(chip)
                    }
                )
            }

            ObserveFilterChip.addFilter(
                TraceListPresentation.filterButtonTitle(for: store.filter),
                isDisabled: store.isUnsupportedServer,
                accessibilityLabel: TraceListPresentation.filterButtonAccessibilityLabel(for: store.filter),
                accessibilityHint:
                    "Choose outcome, duration, services, environment, operation, release, server, or tags",
                action: {
                    isPresentingFilterSheet = true
                }
            )
            .accessibilityIdentifier("traces-open-filter-sheet-button")

            if store.filter.hasActiveFilters {
                ObserveFilterChip.clear(
                    "Clear",
                    style: .inlineText,
                    accessibilityLabel: "Clear all trace filters",
                    action: {
                        Task { await store.clearFilters() }
                    }
                )
                .accessibilityIdentifier("traces-clear-filters-button")
            }
        }
    }
}

extension TracesTabView {
    private var timeRangeMenu: some View {
        Menu {
            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                Button {
                    context.setTimeRange(preset)
                } label: {
                    if store.timeRange == preset {
                        Label(preset.shortLabel, systemImage: "checkmark")
                    } else {
                        Text(preset.shortLabel)
                    }
                }
            }
        } label: {
            #if os(macOS)
                Label(store.timeRange.shortLabel, systemImage: "clock")
                    .labelStyle(.titleAndIcon)
            #else
                Text(store.timeRange.shortLabel)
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
        .help("Select Trace Time Window")
        .accessibilityLabel("Select trace time window, currently \(store.timeRange.shortLabel)")
    }

    private func removeChip(_ chip: TraceFilterChipDescriptor) {
        Task {
            switch chip.kind {
            case .errorsOnly:
                await store.removeErrorsOnlyFilter()
            case .duration:
                await store.removeDurationFilter()
            case .service(let service):
                await store.removeServiceFilter(service)
            case .environment:
                await store.removeEnvironmentFilter()
            case .operation(let operation):
                await store.removeOperationFilter(operation)
            case .release:
                await store.removeReleaseFilter()
            case .serverID:
                await store.removeServerFilter()
            case .tag(let tag):
                await store.removeTagFilter(tag)
            }
        }
    }
}
