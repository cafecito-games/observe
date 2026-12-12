// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Observation
import ObserveKit

/// `@MainActor @Observable` store owning the Metrics explorer: metric discovery, the single
/// canonical ``MetricExplorerQuery`` under construction, type-gated aggregation selection,
/// attribute-driven group-by and where editors, top-k and step controls, multi-series chart
/// presentation, SwiftData saved queries, and prefilled "Alert on this" rules.
@MainActor
@Observable
public final class MetricQueryStore {
    public internal(set) var query: MetricExplorerQuery
    public internal(set) var metricNames: Loadable<[MetricNameInfo]> = .idle
    public internal(set) var queryResult: Loadable<MetricQueryResult> = .idle
    public internal(set) var savedQueries: [SavedMetricQueryRecord] = []
    public internal(set) var persistenceErrorMessage: String?
    public var metricSearchText: String = ""
    public internal(set) var isRefreshing: Bool = false

    public let serverID: String
    public let serverURL: URL?

    @ObservationIgnored
    internal let metricService: any MetricService
    @ObservationIgnored
    internal let savedQueryStore: any SavedMetricQueryStoring
    @ObservationIgnored
    internal let now: @Sendable () -> Date
    @ObservationIgnored
    internal let onReenrollmentRequired: (@MainActor (ObserveError) -> Void)?

    @ObservationIgnored
    internal var namesGeneration: UInt64 = 0
    @ObservationIgnored
    internal var queryGeneration: UInt64 = 0
    @ObservationIgnored
    internal var activeNamesTask: Task<Void, Never>?
    @ObservationIgnored
    internal var activeQueryTask: Task<Void, Never>?

    public init(
        metricService: any MetricService,
        savedQueryStore: any SavedMetricQueryStoring = InMemorySavedMetricQueryStore(),
        serverID: String = "default",
        serverURL: URL? = nil,
        initialQuery: MetricExplorerQuery = MetricExplorerQuery(),
        now: @escaping @Sendable () -> Date = { Date() },
        onReenrollmentRequired: (@MainActor (ObserveError) -> Void)? = nil
    ) {
        self.metricService = metricService
        self.savedQueryStore = savedQueryStore
        self.serverID = serverID
        self.serverURL = serverURL
        self.query = initialQuery
        self.now = now
        self.onReenrollmentRequired = onReenrollmentRequired
    }

    /// Loads saved queries, discovers metric names, selects a default metric if needed, and runs
    /// the initial metric query.
    public func loadIfNeeded() async {
        loadSavedQueries()

        let hasOrphanedNamesLoading = metricNames.isLoading && activeNamesTask == nil
        let hasOrphanedQueryLoading = queryResult.isLoading && activeQueryTask == nil

        if metricNames.isIdle || hasOrphanedNamesLoading {
            await fetchMetricNames(autoSelectIfEmpty: true, runQueryAfter: true)
            return
        }

        if query.hasMetricName && (queryResult.isIdle || hasOrphanedQueryLoading) {
            await executeCurrentQuery()
        }
    }

    /// Invalidates cached metric responses and reloads both discovery metadata and the active query.
    public func refresh() async {
        isRefreshing = true
        defer { isRefreshing = false }
        await metricService.invalidateCache()
        loadSavedQueries()
        await fetchMetricNames(autoSelectIfEmpty: true, runQueryAfter: true)
    }

    /// Retries loading metric discovery metadata after a failure.
    public func retryMetricNames() async {
        await fetchMetricNames(autoSelectIfEmpty: true, runQueryAfter: true)
    }

    /// Retries executing the current metric query after a failure.
    public func retryQuery() async {
        guard query.hasMetricName else {
            await retryMetricNames()
            return
        }
        await executeCurrentQuery()
    }

    /// Cancels all in-flight discovery and query tasks when leaving the screen.
    public func cancelPendingWork() {
        activeNamesTask?.cancel()
        activeNamesTask = nil
        activeQueryTask?.cancel()
        activeQueryTask = nil
    }

    /// Cancels any stale in-flight metric query and runs the current canonical ``query``.
    public func executeCurrentQuery() async {
        guard query.hasMetricName else {
            activeQueryTask?.cancel()
            activeQueryTask = nil
            queryResult = .idle
            return
        }

        activeQueryTask?.cancel()
        queryGeneration &+= 1
        let generation = queryGeneration
        queryResult = .loading

        let request = query.toMetricQuery(for: selectedMetricInfo?.type)
        let service = metricService

        let task = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            do {
                let result = try await service.fetchMetrics(request)
                guard !Task.isCancelled, self.queryGeneration == generation else {
                    return
                }
                self.queryResult = .loaded(result)
                self.activeQueryTask = nil
            } catch {
                guard !Task.isCancelled, self.queryGeneration == generation else {
                    return
                }
                self.activeQueryTask = nil
                if Self.isCancellation(error) {
                    return
                }
                let observeError = Self.normalizeError(error)
                self.queryResult = .failed(observeError)
                if observeError.requiresReenrollment {
                    self.onReenrollmentRequired?(observeError)
                }
            }
        }

        activeQueryTask = task
        await task.value
    }

    internal func fetchMetricNames(
        autoSelectIfEmpty: Bool,
        runQueryAfter: Bool
    ) async {
        activeNamesTask?.cancel()
        namesGeneration &+= 1
        let generation = namesGeneration

        if !metricNames.isLoaded {
            metricNames = .loading
        }

        let service = metricService
        let task = Task { @MainActor [weak self] in
            guard let self else {
                return
            }
            do {
                let fetched = try await service.fetchMetricNames(project: nil)
                guard !Task.isCancelled, self.namesGeneration == generation else {
                    return
                }
                let sorted = fetched.sorted { lhs, rhs in
                    if lhs.name != rhs.name {
                        return lhs.name.localizedCaseInsensitiveCompare(rhs.name) == .orderedAscending
                    }
                    return lhs.projectID < rhs.projectID
                }
                self.metricNames = .loaded(sorted)
                self.reconcileQueryWithDiscoveredMetrics(sorted, autoSelectIfEmpty: autoSelectIfEmpty)
                self.activeNamesTask = nil

                if runQueryAfter {
                    if self.query.hasMetricName {
                        await self.executeCurrentQuery()
                    } else {
                        self.queryResult = .idle
                    }
                }
            } catch {
                guard !Task.isCancelled, self.namesGeneration == generation else {
                    return
                }
                self.activeNamesTask = nil
                if Self.isCancellation(error) {
                    return
                }
                let observeError = Self.normalizeError(error)
                self.metricNames = .failed(observeError)
                if observeError.requiresReenrollment {
                    self.onReenrollmentRequired?(observeError)
                }
            }
        }

        activeNamesTask = task
        await task.value
    }

    private func reconcileQueryWithDiscoveredMetrics(
        _ metrics: [MetricNameInfo],
        autoSelectIfEmpty: Bool
    ) {
        if query.hasMetricName {
            if let matched = selectedMetricInfo {
                query = query.reconciled(for: matched.type)
            }
            return
        }

        guard autoSelectIfEmpty,
            let first = metrics.first(where: { query.project == nil || $0.projectID == query.project })
        else {
            return
        }
        query.metricName = first.name
        query.aggregations = [MetricAggregationPolicy.defaultAggregation(for: first.type)]
    }

    private static func isCancellation(_ error: Error) -> Bool {
        if error is CancellationError {
            return true
        }
        if case ObserveError.cancelled = error {
            return true
        }
        return false
    }

    private static func normalizeError(_ error: Error) -> ObserveError {
        if let observeError = error as? ObserveError {
            return observeError
        }
        return .transport(message: error.localizedDescription)
    }
}

extension MetricQueryStore {
    /// Reference timestamp from the injectable clock.
    public var currentDate: Date {
        now()
    }

    /// Loaded metric discovery list, or empty if not yet loaded.
    public var allMetricNames: [MetricNameInfo] {
        metricNames.value ?? []
    }

    /// Only use discovery metadata belonging to the requested scope.
    private var matchingMetrics: [MetricNameInfo] {
        guard query.hasMetricName else { return [] }
        return allMetricNames.filter { metric in
            metric.name == query.metricName && (query.project == nil || metric.projectID == query.project)
        }
    }

    public var selectedMetricInfo: MetricNameInfo? {
        matchingMetrics.first
    }

    public var selectedSeriesCount: Int {
        matchingMetrics.reduce(0) { $0 + $1.seriesCount }
    }

    /// Alert rules require a single project. Never infer one from discovery order.
    public var needsAlertProject: Bool {
        query.hasMetricName && query.project == nil && Set(matchingMetrics.map(\.projectID)).count != 1
    }

    /// Metric discovery entries filtered by ``metricSearchText`` against name, type, unit, and project.
    public var filteredMetricNames: [MetricNameInfo] {
        let trimmed = metricSearchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            return allMetricNames
        }
        return allMetricNames.filter { metric in
            metric.name.localizedCaseInsensitiveContains(trimmed)
                || metric.type.rawValue.localizedCaseInsensitiveContains(trimmed)
                || (metric.unit?.localizedCaseInsensitiveContains(trimmed) ?? false)
                || metric.projectID.localizedCaseInsensitiveContains(trimmed)
        }
    }

    /// Aggregate series count across all discovered metrics (for the screen header summary).
    public var totalSeriesCount: Int {
        allMetricNames.reduce(0) { $0 + $1.seriesCount }
    }

    /// Number of discovered metric names.
    public var totalMetricNameCount: Int {
        allMetricNames.count
    }

    /// Header summary string matching the Metrics explorer layout (for example, `"214 series across 31 metric names"`).
    public var discoverySummaryText: String? {
        guard case .loaded(let names) = metricNames else {
            return nil
        }
        if names.isEmpty {
            return "No metrics reported yet"
        }
        let seriesTotal = totalSeriesCount
        let metricWord = names.count == 1 ? "metric name" : "metric names"
        return "\(seriesTotal) series across \(names.count) \(metricWord)"
    }

    /// Aggregations allowed for the currently selected metric's ``MetricType``.
    public var supportedAggregations: [MetricAggregation] {
        MetricAggregationPolicy.supportedAggregations(for: selectedMetricInfo?.type)
    }

    /// Union of reported attribute values across the selected projects.
    public var availableAttributes: [String: [String]] {
        guard query.project == nil else { return selectedMetricInfo?.attributes ?? [:] }
        var merged: [String: Set<String>] = [:]
        for metric in matchingMetrics {
            for (key, values) in metric.attributes {
                merged[key, default: []].formUnion(values)
            }
        }
        return merged.mapValues { $0.sorted() }
    }

    /// Sorted reported attribute keys available for filtering.
    public var availableAttributeKeys: [String] {
        availableAttributes.keys.sorted()
    }

    /// Sorted reported attribute keys not yet included in `query.groupBy`.
    public var availableGroupByKeys: [String] {
        availableAttributeKeys.filter { !query.groupBy.contains($0) }
    }

    /// Multi-series chart and legend presentation derived from the latest ``queryResult``.
    public var chartPresentation: MetricChartPresentation? {
        guard let result = queryResult.value else {
            return nil
        }
        return MetricChartPresentationBuilder.build(
            from: result,
            query: query,
            metricInfo: selectedMetricInfo
        )
    }
}
