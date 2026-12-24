// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Live ``DashboardService`` backed by ``ObserveClient`` with per-endpoint TTL caching,
/// `(name, expectedRevision)` full-record keying, and in-flight request coalescing.
public final class LiveDashboardService: DashboardService, Sendable {
    private struct DashboardRecordCacheKey: Hashable, Sendable {
        let name: String
        let expectedRevision: Int64?
    }

    private let client: ObserveClient
    private let dashboardListCache: CoalescingTTLCache<Int, [DashboardSummary]>
    private let dashboardRecordCache: CoalescingTTLCache<DashboardRecordCacheKey, DashboardRecord>

    /// Configurable TTL (in seconds) for `GET /v1/dashboards` summary lists.
    public var dashboardListTTL: TimeInterval {
        get { dashboardListCache.ttl }
        set { dashboardListCache.ttl = newValue }
    }

    /// Configurable TTL (in seconds) for `GET /v1/dashboards/{name}` full records keyed by `(name, expectedRevision)`.
    public var dashboardRecordTTL: TimeInterval {
        get { dashboardRecordCache.ttl }
        set { dashboardRecordCache.ttl = newValue }
    }

    public init(
        client: ObserveClient,
        dashboardListTTL: TimeInterval = ObserveServiceCacheConfiguration.default.dashboardListTTL,
        dashboardRecordTTL: TimeInterval = ObserveServiceCacheConfiguration.default.dashboardRecordTTL,
        now: @escaping ObserveClock = { Date() }
    ) {
        self.client = client
        self.dashboardListCache = CoalescingTTLCache(ttl: dashboardListTTL, now: now)
        self.dashboardRecordCache = CoalescingTTLCache(ttl: dashboardRecordTTL, now: now)
    }

    public func listDashboards() async throws -> [DashboardSummary] {
        try await dashboardListCache.value(for: 0) {
            try await self.client.listDashboards()
        }
    }

    public func getDashboard(name: String, expectedRevision: Int64?) async throws -> DashboardRecord {
        let normalizedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let key = DashboardRecordCacheKey(name: normalizedName, expectedRevision: expectedRevision)
        return try await dashboardRecordCache.value(for: key) {
            try await self.client.getDashboard(name: normalizedName)
        }
    }

    public func dryRunDashboard(
        name: String,
        revision: Int64?,
        document: Data
    ) async throws -> DashboardSubmissionOutcome {
        // Dry-run is side-effect free and must never invalidate cached summaries or records.
        try await client.dryRunDashboard(name: name, revision: revision, document: document)
    }

    public func publishDashboard(
        name: String,
        revision: Int64?,
        document: Data
    ) async throws -> DashboardSubmissionOutcome {
        let outcome = try await client.publishDashboard(name: name, revision: revision, document: document)
        invalidateCachesAfterMutation(for: outcome.name)
        return outcome
    }

    public func deleteDashboard(name: String) async throws -> DashboardDeleteConfirmation {
        let confirmation = try await client.deleteDashboard(name: name)
        invalidateCachesAfterMutation(for: confirmation.name)
        return confirmation
    }

    public func invalidateCache() async {
        dashboardListCache.invalidateAll()
        dashboardRecordCache.invalidateAll()
    }

    private func invalidateCachesAfterMutation(for name: String) {
        dashboardListCache.invalidateAll()
        dashboardRecordCache.invalidate { key in
            key.name == name
        }
    }
}
