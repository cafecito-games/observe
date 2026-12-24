// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Live ``TraceService`` backed by ``ObserveClient`` with per-endpoint TTL caching and
/// in-flight request coalescing.
public final class LiveTraceService: TraceService, Sendable {
    private let client: ObserveClient
    private let clock: ObserveClock
    private let traceSummariesCache: CoalescingTTLCache<TraceSummaryQuery, TracePage>
    private let traceFacetsCache: CoalescingTTLCache<TraceFacetQuery, TraceFacetsResult>
    private let serviceGraphCache: CoalescingTTLCache<ServiceGraphQuery, ServiceGraph>
    private let traceCache: CoalescingTTLCache<String, TraceBundle>
    private let transactionsCache: CoalescingTTLCache<TransactionQuery, [TransactionRecord]>
    private let eventCache: CoalescingTTLCache<String, EventRecord>

    /// Configurable TTL (in seconds) for `GET /v1/traces` aggregated summary pages.
    public var traceSummariesTTL: TimeInterval {
        get { traceSummariesCache.ttl }
        set { traceSummariesCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/traces/facets` contextual discovery queries.
    public var traceFacetsTTL: TimeInterval {
        get { traceFacetsCache.ttl }
        set { traceFacetsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/traces/service-graph` directed dependency graphs.
    public var serviceGraphTTL: TimeInterval {
        get { serviceGraphCache.ttl }
        set { serviceGraphCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/traces/{trace_id}` bundles.
    public var traceTTL: TimeInterval {
        get { traceCache.ttl }
        set { traceCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/transactions` queries.
    public var transactionsTTL: TimeInterval {
        get { transactionsCache.ttl }
        set { transactionsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/events/{event_id}` lookups.
    public var eventTTL: TimeInterval {
        get { eventCache.ttl }
        set { eventCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        traceSummariesTTL: TimeInterval = ObserveServiceCacheConfiguration.default.traceSummariesTTL,
        traceFacetsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.traceFacetsTTL,
        serviceGraphTTL: TimeInterval = ObserveServiceCacheConfiguration.default.serviceGraphTTL,
        traceTTL: TimeInterval = ObserveServiceCacheConfiguration.default.traceTTL,
        transactionsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.transactionsTTL,
        eventTTL: TimeInterval = ObserveServiceCacheConfiguration.default.eventTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.clock = now
        self.traceSummariesCache = CoalescingTTLCache(ttl: traceSummariesTTL, now: now)
        self.traceFacetsCache = CoalescingTTLCache(ttl: traceFacetsTTL, now: now)
        self.serviceGraphCache = CoalescingTTLCache(ttl: serviceGraphTTL, now: now)
        self.traceCache = CoalescingTTLCache(ttl: traceTTL, now: now)
        self.transactionsCache = CoalescingTTLCache(ttl: transactionsTTL, now: now)
        self.eventCache = CoalescingTTLCache(ttl: eventTTL, now: now)
    }

    public func fetchTraces(_ query: TraceSummaryQuery) async throws -> TracePage {
        try await traceSummariesCache.value(for: query) {
            try await self.client.fetchTraces(query, now: self.clock())
        }
    }

    public func fetchTraceFacets(_ query: TraceFacetQuery) async throws -> TraceFacetsResult {
        try await traceFacetsCache.value(for: query) {
            try await self.client.fetchTraceFacets(query, now: self.clock())
        }
    }

    public func fetchServiceGraph(_ query: ServiceGraphQuery) async throws -> ServiceGraph {
        try await serviceGraphCache.value(for: query) {
            try await self.client.fetchServiceGraph(query, now: self.clock())
        }
    }

    public func fetchTrace(traceID: String) async throws -> TraceBundle {
        try await traceCache.value(for: traceID) {
            try await self.client.fetchTrace(traceID: traceID)
        }
    }

    public func fetchTransactions(_ query: TransactionQuery) async throws -> [TransactionRecord] {
        try await transactionsCache.value(for: query) {
            try await self.client.fetchTransactions(query, now: self.clock())
        }
    }

    public func fetchEvent(eventID: String) async throws -> EventRecord {
        try await eventCache.value(for: eventID) {
            try await self.client.fetchEvent(eventID: eventID)
        }
    }

    public func invalidateTraceListCaches() async {
        traceSummariesCache.invalidateAll()
        traceFacetsCache.invalidateAll()
    }

    public func invalidateCache() async {
        traceSummariesCache.invalidateAll()
        traceFacetsCache.invalidateAll()
        serviceGraphCache.invalidateAll()
        traceCache.invalidateAll()
        transactionsCache.invalidateAll()
        eventCache.invalidateAll()
    }
}

/// Live ``SessionService`` backed by ``ObserveClient`` with per-endpoint TTL caching and
/// in-flight request coalescing.
public final class LiveSessionService: SessionService, Sendable {
    private let client: ObserveClient
    private let clock: ObserveClock
    private let sessionsCache: CoalescingTTLCache<SessionQuery, [SessionRollup]>
    private let feedbackCache: CoalescingTTLCache<FeedbackQuery, [FeedbackRecord]>

    /// Configurable TTL (in seconds) for `GET /v1/sessions` queries.
    public var sessionsTTL: TimeInterval {
        get { sessionsCache.ttl }
        set { sessionsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/feedback` queries.
    public var feedbackTTL: TimeInterval {
        get { feedbackCache.ttl }
        set { feedbackCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        sessionsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.sessionsTTL,
        feedbackTTL: TimeInterval = ObserveServiceCacheConfiguration.default.feedbackTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.clock = now
        self.sessionsCache = CoalescingTTLCache(ttl: sessionsTTL, now: now)
        self.feedbackCache = CoalescingTTLCache(ttl: feedbackTTL, now: now)
    }

    public func fetchSessions(_ query: SessionQuery) async throws -> [SessionRollup] {
        try await sessionsCache.value(for: query) {
            try await self.client.fetchSessions(query, now: self.clock())
        }
    }

    public func fetchFeedback(_ query: FeedbackQuery) async throws -> [FeedbackRecord] {
        try await feedbackCache.value(for: query) {
            try await self.client.fetchFeedback(query, now: self.clock())
        }
    }

    public func invalidateCache() async {
        sessionsCache.invalidateAll()
        feedbackCache.invalidateAll()
    }
}

/// Live ``SystemService`` backed by ``ObserveClient`` with per-endpoint TTL caching and
/// in-flight request coalescing.
public final class LiveSystemService: SystemService, Sendable {
    private let client: ObserveClient
    private let healthCache: CoalescingTTLCache<Int, HealthStatus>
    private let readinessCache: CoalescingTTLCache<Int, ReadinessStatus>
    private let statsCache: CoalescingTTLCache<Int, ServerStats>
    private let projectsCache: CoalescingTTLCache<Int, [ProjectSummary]>

    /// Configurable TTL (in seconds) for `GET /v1/projects`.
    public var projectsTTL: TimeInterval {
        get { projectsCache.ttl }
        set { projectsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/stats`.
    public var statsTTL: TimeInterval {
        get { statsCache.ttl }
        set { statsCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/healthz` and `GET /v1/readyz`.
    public var healthTTL: TimeInterval {
        get { healthCache.ttl }
        set {
            healthCache.ttl = newValue
            readinessCache.ttl = newValue
        }
    }

    public init(
        client: ObserveClient,
        projectsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.projectsTTL,
        statsTTL: TimeInterval = ObserveServiceCacheConfiguration.default.statsTTL,
        healthTTL: TimeInterval = ObserveServiceCacheConfiguration.default.healthTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.healthCache = CoalescingTTLCache(ttl: healthTTL, now: now)
        self.readinessCache = CoalescingTTLCache(ttl: healthTTL, now: now)
        self.statsCache = CoalescingTTLCache(ttl: statsTTL, now: now)
        self.projectsCache = CoalescingTTLCache(ttl: projectsTTL, now: now)
    }

    public func fetchHealth() async throws -> HealthStatus {
        try await healthCache.value(for: 0) {
            try await self.client.fetchHealth()
        }
    }

    public func fetchReadiness() async throws -> ReadinessStatus {
        try await readinessCache.value(for: 0) {
            try await self.client.fetchReadiness()
        }
    }

    public func fetchServerStats() async throws -> ServerStats {
        try await statsCache.value(for: 0) {
            try await self.client.fetchServerStats()
        }
    }

    public func fetchProjects() async throws -> [ProjectSummary] {
        try await projectsCache.value(for: 0) {
            try await self.client.fetchProjects()
        }
    }

    public func invalidateCache() async {
        healthCache.invalidateAll()
        readinessCache.invalidateAll()
        statsCache.invalidateAll()
        projectsCache.invalidateAll()
    }
}

/// Live ``EnrollmentService`` backed directly by ``ObserveClient``.
///
/// Enrollment claims consume a single-use code (`POST /v1/enroll/claim`) and are intentionally
/// neither cached nor coalesced.
public final class LiveEnrollmentService: EnrollmentService, Sendable {
    private let client: ObserveClient

    public init(client: ObserveClient) {
        self.client = client
    }

    public func claimEnrollment(code: String, displayName: String) async throws -> EnrollmentClaim {
        try await client.claimEnrollment(code: code, displayName: displayName)
    }
}

/// Live ``PushRegistrationService`` backed directly by ``ObserveClient``.
///
/// Push token registration and clearing are write operations (`POST`/`DELETE /v1/devices/push`)
/// and are intentionally neither cached nor coalesced.
public final class LivePushRegistrationService: PushRegistrationService, Sendable {
    private let client: ObserveClient

    public init(client: ObserveClient) {
        self.client = client
    }

    public func registerPushToken(
        _ token: String,
        environment: PushEnvironment,
        platform: PushPlatform = .current
    ) async throws -> DevicePushRegistrationStatus {
        try await client.registerDevicePushToken(
            token: token,
            environment: environment,
            platform: platform
        )
    }

    public func clearPushToken() async throws -> DevicePushRegistrationStatus {
        try await client.clearDevicePushToken()
    }
}
