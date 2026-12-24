// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Per-endpoint cache TTL configuration applied when constructing live Observe services.
public struct ObserveServiceCacheConfiguration: Sendable, Hashable {
    /// TTL for `GET /v1/alerts` snapshots (short seconds because alert state changes rapidly).
    public var alertsTTL: TimeInterval
    /// TTL for `GET /v1/issues` list queries.
    public var issueListTTL: TimeInterval
    /// TTL for `GET /v1/issues/{group_id}` detail reads.
    public var issueDetailTTL: TimeInterval
    /// TTL for `GET /v1/events/{event_id}` immutable event records.
    public var eventTTL: TimeInterval
    /// TTL for `GET /v1/logs` paginated log queries.
    public var logsTTL: TimeInterval
    /// TTL for `GET /v1/logs/facets` contextual facet discovery queries.
    public var logFacetsTTL: TimeInterval
    /// TTL for `GET /v1/metrics/names` discovery lists (minutes because metric catalog changes slowly).
    public var metricNamesTTL: TimeInterval
    /// TTL for `GET /v1/metrics/query` time-series queries.
    public var metricQueryTTL: TimeInterval
    /// TTL for `POST /v1/metrics/batch` batch metric and formula queries.
    public var metricBatchTTL: TimeInterval
    /// TTL for `GET /v1/metrics/distribution` adaptive histogram queries.
    public var metricDistributionTTL: TimeInterval
    /// TTL for `GET /v1/traces` aggregated trace summary pages.
    public var traceSummariesTTL: TimeInterval
    /// TTL for `GET /v1/traces/facets` contextual trace facet discovery queries.
    public var traceFacetsTTL: TimeInterval
    /// TTL for `GET /v1/traces/service-graph` directed service dependency queries.
    public var serviceGraphTTL: TimeInterval
    /// TTL for `GET /v1/traces/{trace_id}` correlated trace bundles.
    public var traceTTL: TimeInterval
    /// TTL for `GET /v1/transactions` performance queries.
    public var transactionsTTL: TimeInterval
    /// TTL for `GET /v1/sessions` hourly release-health rollups.
    public var sessionsTTL: TimeInterval
    /// TTL for `GET /v1/feedback` feedback queries.
    public var feedbackTTL: TimeInterval
    /// TTL for `GET /v1/projects` project catalog reads.
    public var projectsTTL: TimeInterval
    /// TTL for `GET /v1/stats` server self-observability snapshots.
    public var statsTTL: TimeInterval
    /// TTL for `GET /v1/healthz` and `GET /v1/readyz` probes (`0` disables caching while preserving coalescing).
    public var healthTTL: TimeInterval
    /// TTL for `GET /v1/dashboards` summary lists.
    public var dashboardListTTL: TimeInterval
    /// TTL for `GET /v1/dashboards/{name}` full records keyed by `(name, expectedRevision)`.
    public var dashboardRecordTTL: TimeInterval

    /// Recommended production cache lifetimes tailored per endpoint volatility.
    public static let `default` = ObserveServiceCacheConfiguration()

    /// Disables TTL caching across all endpoints while preserving in-flight request coalescing.
    public static let disabled = ObserveServiceCacheConfiguration(
        alertsTTL: 0,
        issueListTTL: 0,
        issueDetailTTL: 0,
        eventTTL: 0,
        logsTTL: 0,
        logFacetsTTL: 0,
        metricNamesTTL: 0,
        metricQueryTTL: 0,
        metricBatchTTL: 0,
        metricDistributionTTL: 0,
        traceSummariesTTL: 0,
        traceFacetsTTL: 0,
        serviceGraphTTL: 0,
        traceTTL: 0,
        transactionsTTL: 0,
        sessionsTTL: 0,
        feedbackTTL: 0,
        projectsTTL: 0,
        statsTTL: 0,
        healthTTL: 0,
        dashboardListTTL: 0,
        dashboardRecordTTL: 0
    )

    public init(
        alertsTTL: TimeInterval = 10,
        issueListTTL: TimeInterval = 30,
        issueDetailTTL: TimeInterval = 30,
        eventTTL: TimeInterval = 300,
        logsTTL: TimeInterval = 15,
        logFacetsTTL: TimeInterval = 15,
        metricNamesTTL: TimeInterval = 300,
        metricQueryTTL: TimeInterval = 30,
        metricBatchTTL: TimeInterval = 30,
        metricDistributionTTL: TimeInterval = 30,
        traceSummariesTTL: TimeInterval = 15,
        traceFacetsTTL: TimeInterval = 15,
        serviceGraphTTL: TimeInterval = 30,
        traceTTL: TimeInterval = 120,
        transactionsTTL: TimeInterval = 30,
        sessionsTTL: TimeInterval = 60,
        feedbackTTL: TimeInterval = 60,
        projectsTTL: TimeInterval = 300,
        statsTTL: TimeInterval = 30,
        healthTTL: TimeInterval = 0,
        dashboardListTTL: TimeInterval = 30,
        dashboardRecordTTL: TimeInterval = 300
    ) {
        self.alertsTTL = alertsTTL
        self.issueListTTL = issueListTTL
        self.issueDetailTTL = issueDetailTTL
        self.eventTTL = eventTTL
        self.logsTTL = logsTTL
        self.logFacetsTTL = logFacetsTTL
        self.metricNamesTTL = metricNamesTTL
        self.metricQueryTTL = metricQueryTTL
        self.metricBatchTTL = metricBatchTTL
        self.metricDistributionTTL = metricDistributionTTL
        self.traceSummariesTTL = traceSummariesTTL
        self.traceFacetsTTL = traceFacetsTTL
        self.serviceGraphTTL = serviceGraphTTL
        self.traceTTL = traceTTL
        self.transactionsTTL = transactionsTTL
        self.sessionsTTL = sessionsTTL
        self.feedbackTTL = feedbackTTL
        self.projectsTTL = projectsTTL
        self.statsTTL = statsTTL
        self.healthTTL = healthTTL
        self.dashboardListTTL = dashboardListTTL
        self.dashboardRecordTTL = dashboardRecordTTL
    }
}
