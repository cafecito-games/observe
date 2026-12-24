// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Live ``AlertService`` backed by ``ObserveClient`` with per-endpoint TTL caching and
/// in-flight request coalescing.
public final class LiveAlertService: AlertService, Sendable {
    private let client: ObserveClient
    private let alertsCache: CoalescingTTLCache<Int?, AlertsSnapshot>

    /// Configurable TTL (in seconds) for `GET /v1/alerts` snapshots.
    public var alertsTTL: TimeInterval {
        get { alertsCache.ttl }
        set { alertsCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        alertsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.alertsTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.alertsCache = CoalescingTTLCache(ttl: alertsTTL, now: now)
    }

    public func fetchAlerts(historyLimit: Int?) async throws -> AlertsSnapshot {
        try await alertsCache.value(for: historyLimit) {
            try await self.client.fetchAlerts(historyLimit: historyLimit)
        }
    }

    public func invalidateCache() async {
        alertsCache.invalidateAll()
    }
}

/// Live alert rule management backed by the authenticated Observe client.
public final class LiveAlertRuleService: AlertRuleService, Sendable {
    private let client: ObserveClient

    public init(client: ObserveClient) {
        self.client = client
    }

    public func listAlertDestinations() async throws -> [AlertDestination] {
        try await client.listAlertDestinations()
    }

    public func createMetricAlert(_ request: MetricAlertRuleRequest) async throws -> AlertRuleCreationResult {
        try await client.createMetricAlert(request)
    }
}

/// Live ``IssueService`` backed by ``ObserveClient`` with per-endpoint TTL caching,
/// in-flight request coalescing, and automatic cache invalidation on status updates.
public final class LiveIssueService: IssueService, Sendable {
    private struct IssueDetailKey: Hashable, Sendable {
        let groupID: String
        let eventLimit: Int?
    }

    private struct AttachmentKey: Hashable, Sendable {
        let eventID: String
        let name: String
        let maxBytes: Int
    }

    private let client: ObserveClient
    private let issueListCache: CoalescingTTLCache<IssueQuery, [IssueGroup]>
    private let issueDetailCache: CoalescingTTLCache<IssueDetailKey, IssueDetail>
    private let eventCache: CoalescingTTLCache<String, EventRecord>
    private let attachmentCoalescer: CoalescingTTLCache<AttachmentKey, AttachmentDownload>

    /// Configurable TTL (in seconds) for `GET /v1/issues` list queries.
    public var issueListTTL: TimeInterval {
        get { issueListCache.ttl }
        set { issueListCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/issues/{group_id}` detail reads.
    public var issueDetailTTL: TimeInterval {
        get { issueDetailCache.ttl }
        set { issueDetailCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/events/{event_id}` reads.
    public var eventTTL: TimeInterval {
        get { eventCache.ttl }
        set { eventCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        issueListTTL: TimeInterval = ObserveServiceCacheConfiguration.default.issueListTTL,
        issueDetailTTL: TimeInterval = ObserveServiceCacheConfiguration.default.issueDetailTTL,
        eventTTL: TimeInterval = ObserveServiceCacheConfiguration.default.eventTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.issueListCache = CoalescingTTLCache(ttl: issueListTTL, now: now)
        self.issueDetailCache = CoalescingTTLCache(ttl: issueDetailTTL, now: now)
        self.eventCache = CoalescingTTLCache(ttl: eventTTL, now: now)
        self.attachmentCoalescer = CoalescingTTLCache(ttl: 0, now: now)
    }

    public func fetchIssues(_ query: IssueQuery) async throws -> [IssueGroup] {
        try await issueListCache.value(for: query) {
            try await self.client.fetchIssues(query)
        }
    }

    public func fetchIssueDetail(groupID: String, eventLimit: Int?) async throws -> IssueDetail {
        let key = IssueDetailKey(groupID: groupID, eventLimit: eventLimit)
        return try await issueDetailCache.value(for: key) {
            try await self.client.fetchIssueDetail(groupID: groupID, eventLimit: eventLimit)
        }
    }

    public func updateIssueStatus(groupID: String, status: IssueStatus) async throws -> IssueGroup {
        let updated = try await client.updateIssueStatus(groupID: groupID, status: status)
        issueListCache.invalidateAll()
        issueDetailCache.invalidate { $0.groupID == groupID }
        return updated
    }

    public func fetchEvent(eventID: String) async throws -> EventRecord {
        try await eventCache.value(for: eventID) {
            try await self.client.fetchEvent(eventID: eventID)
        }
    }

    public func downloadAttachment(
        eventID: String,
        name: String,
        maxBytes: Int
    ) async throws -> AttachmentDownload {
        let key = AttachmentKey(eventID: eventID, name: name, maxBytes: maxBytes)
        return try await attachmentCoalescer.value(for: key) {
            try await self.client.downloadAttachment(eventID: eventID, name: name, maxBytes: maxBytes)
        }
    }

    public func fetchDiagnosticBundle(
        groupID: String,
        additionalNotes: String?
    ) async throws -> ObserveDiagnosticBundlePreview {
        try await client.fetchDiagnosticBundle(groupID: groupID, additionalNotes: additionalNotes)
    }

    public func createGitHubIssue(
        groupID: String,
        request: ObserveCreateGitHubIssueRequest
    ) async throws -> ObserveCreateGitHubIssueResult {
        do {
            let result = try await client.createGitHubIssue(groupID: groupID, request: request)
            issueListCache.invalidateAll()
            issueDetailCache.invalidate { $0.groupID == groupID }
            return result
        } catch let error as ObserveError where error.isConflict {
            issueListCache.invalidateAll()
            issueDetailCache.invalidate { $0.groupID == groupID }
            throw error
        }
    }

    public func invalidateCache() async {
        issueListCache.invalidateAll()
        issueDetailCache.invalidateAll()
        eventCache.invalidateAll()
        attachmentCoalescer.invalidateAll()
    }
}

/// Live ``LogService`` backed by ``ObserveClient`` with per-endpoint TTL caching and
/// in-flight request coalescing.
public final class LiveLogService: LogService, Sendable {
    private let client: ObserveClient
    private let clock: ObserveClock
    private let logsCache: CoalescingTTLCache<LogQuery, LogPage>
    private let facetsCache: CoalescingTTLCache<LogFacetQuery, LogFacetsResult>

    /// Configurable TTL (in seconds) for `GET /v1/logs` queries.
    public var logsTTL: TimeInterval {
        get { logsCache.ttl }
        set { logsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/logs/facets` discovery queries.
    public var logFacetsTTL: TimeInterval {
        get { facetsCache.ttl }
        set { facetsCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        logsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.logsTTL,
        logFacetsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.logFacetsTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.clock = now
        self.logsCache = CoalescingTTLCache(ttl: logsTTL, now: now)
        self.facetsCache = CoalescingTTLCache(ttl: logFacetsTTL, now: now)
    }

    public func fetchLogs(_ query: LogQuery) async throws -> LogPage {
        try await logsCache.value(for: query) {
            try await self.client.fetchLogs(query, now: self.clock())
        }
    }

    public func fetchLogFacets(_ query: LogFacetQuery) async throws -> LogFacetsResult {
        try await facetsCache.value(for: query) {
            try await self.client.fetchLogFacets(query, now: self.clock())
        }
    }

    public func tailLogs(_ query: LogQuery) -> AsyncThrowingStream<LogRecord, any Error> {
        client.tailLogs(query, now: clock())
    }

    public func invalidateCache() async {
        logsCache.invalidateAll()
        facetsCache.invalidateAll()
    }
}

/// Live ``MetricService`` backed by ``ObserveClient`` with distinct configurable TTLs for
/// metric discovery, time-series, batch formula, and adaptive distribution queries, plus
/// in-flight request coalescing.
public final class LiveMetricService: MetricService, Sendable {
    private let client: ObserveClient
    private let clock: ObserveClock
    private let metricNamesCache: CoalescingTTLCache<String?, [MetricNameInfo]>
    private let metricQueryCache: CoalescingTTLCache<MetricQuery, MetricQueryResult>
    private let batchMetricsCache: CoalescingTTLCache<BatchMetricsRequest, BatchMetricsResult>
    private let metricDistributionCache: CoalescingTTLCache<MetricDistributionQuery, MetricDistributionResult>

    /// Configurable TTL (in seconds) for `GET /v1/metrics/names` discovery requests.
    public var metricNamesTTL: TimeInterval {
        get { metricNamesCache.ttl }
        set { metricNamesCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/metrics/query` time-series requests.
    public var metricQueryTTL: TimeInterval {
        get { metricQueryCache.ttl }
        set { metricQueryCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `POST /v1/metrics/batch` batch metric and formula requests.
    public var metricBatchTTL: TimeInterval {
        get { batchMetricsCache.ttl }
        set { batchMetricsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/metrics/distribution` histogram distribution requests.
    public var metricDistributionTTL: TimeInterval {
        get { metricDistributionCache.ttl }
        set { metricDistributionCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        metricNamesTTL: TimeInterval = ObserveServiceCacheConfiguration.default.metricNamesTTL,
        metricQueryTTL: TimeInterval = ObserveServiceCacheConfiguration.default.metricQueryTTL,
        metricBatchTTL: TimeInterval = ObserveServiceCacheConfiguration.default.metricBatchTTL,
        metricDistributionTTL: TimeInterval = ObserveServiceCacheConfiguration.default.metricDistributionTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.clock = now
        self.metricNamesCache = CoalescingTTLCache(ttl: metricNamesTTL, now: now)
        self.metricQueryCache = CoalescingTTLCache(ttl: metricQueryTTL, now: now)
        self.batchMetricsCache = CoalescingTTLCache(ttl: metricBatchTTL, now: now)
        self.metricDistributionCache = CoalescingTTLCache(ttl: metricDistributionTTL, now: now)
    }

    public func fetchMetricNames(project: String?) async throws -> [MetricNameInfo] {
        try await metricNamesCache.value(for: project) {
            try await self.client.fetchMetricNames(project: project)
        }
    }

    public func fetchMetrics(_ query: MetricQuery) async throws -> MetricQueryResult {
        try await metricQueryCache.value(for: query) {
            try await self.client.fetchMetrics(query, now: self.clock())
        }
    }

    public func fetchBatchMetrics(_ request: BatchMetricsRequest) async throws -> BatchMetricsResult {
        try await batchMetricsCache.value(for: request) {
            try await self.client.fetchBatchMetrics(request, now: self.clock())
        }
    }

    public func fetchMetricDistribution(_ query: MetricDistributionQuery) async throws -> MetricDistributionResult {
        try await metricDistributionCache.value(for: query) {
            try await self.client.fetchMetricDistribution(query, now: self.clock())
        }
    }

    public func invalidateCache() async {
        metricNamesCache.invalidateAll()
        metricQueryCache.invalidateAll()
        batchMetricsCache.invalidateAll()
        metricDistributionCache.invalidateAll()
    }
}
