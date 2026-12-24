// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Aggregates every Observe service protocol behind a single `Sendable` container so stores and
/// app shells can inject live or fake dependencies and wipe all service caches atomically
/// (for example, when switching active server profiles).
public struct ObserveServiceContainer: Sendable {
    public let alerts: any AlertService
    public let alertRules: any AlertRuleService
    public let issues: any IssueService
    public let logs: any LogService
    public let metrics: any MetricService
    public let traces: any TraceService
    public let sessions: any SessionService
    public let system: any SystemService
    public let dashboards: any DashboardService
    public let enrollment: any EnrollmentService
    public let push: any PushRegistrationService
    public let github: any GitHubIntegrationService

    public init(
        alerts: any AlertService,
        alertRules: any AlertRuleService,
        issues: any IssueService,
        logs: any LogService,
        metrics: any MetricService,
        traces: any TraceService,
        sessions: any SessionService,
        system: any SystemService,
        dashboards: any DashboardService,
        enrollment: any EnrollmentService,
        push: any PushRegistrationService,
        github: any GitHubIntegrationService
    ) {
        self.alerts = alerts
        self.alertRules = alertRules
        self.issues = issues
        self.logs = logs
        self.metrics = metrics
        self.traces = traces
        self.sessions = sessions
        self.system = system
        self.dashboards = dashboards
        self.enrollment = enrollment
        self.push = push
        self.github = github
    }

    /// Creates a container wired to live service implementations sharing one ``ObserveClient``.
    public static func live(
        client: ObserveClient,
        cacheConfiguration: ObserveServiceCacheConfiguration = .default,
        now: @escaping ObserveClock = { Date() }
    ) -> ObserveServiceContainer {
        ObserveServiceContainer(
            alerts: LiveAlertService(client: client, alertsTTL: cacheConfiguration.alertsTTL, now: now),
            alertRules: LiveAlertRuleService(client: client),
            issues: LiveIssueService(
                client: client,
                issueListTTL: cacheConfiguration.issueListTTL,
                issueDetailTTL: cacheConfiguration.issueDetailTTL,
                eventTTL: cacheConfiguration.eventTTL,
                now: now
            ),
            logs: makeLiveLogService(client: client, cacheConfiguration: cacheConfiguration, now: now),
            metrics: makeLiveMetricService(client: client, cacheConfiguration: cacheConfiguration, now: now),
            traces: LiveTraceService(
                client: client,
                traceSummariesTTL: cacheConfiguration.traceSummariesTTL,
                traceFacetsTTL: cacheConfiguration.traceFacetsTTL,
                serviceGraphTTL: cacheConfiguration.serviceGraphTTL,
                traceTTL: cacheConfiguration.traceTTL,
                transactionsTTL: cacheConfiguration.transactionsTTL,
                eventTTL: cacheConfiguration.eventTTL,
                now: now
            ),
            sessions: LiveSessionService(
                client: client,
                sessionsTTL: cacheConfiguration.sessionsTTL,
                feedbackTTL: cacheConfiguration.feedbackTTL,
                now: now
            ),
            system: LiveSystemService(
                client: client,
                projectsTTL: cacheConfiguration.projectsTTL,
                statsTTL: cacheConfiguration.statsTTL,
                healthTTL: cacheConfiguration.healthTTL,
                now: now
            ),
            dashboards: LiveDashboardService(
                client: client,
                dashboardListTTL: cacheConfiguration.dashboardListTTL,
                dashboardRecordTTL: cacheConfiguration.dashboardRecordTTL,
                now: now
            ),
            enrollment: LiveEnrollmentService(client: client),
            push: LivePushRegistrationService(client: client),
            github: LiveGitHubIntegrationService(client: client)
        )
    }

    /// Clears every cached read service in the container.
    public func invalidateAllCaches() async {
        await alerts.invalidateCache()
        await issues.invalidateCache()
        await logs.invalidateCache()
        await metrics.invalidateCache()
        await traces.invalidateCache()
        await sessions.invalidateCache()
        await system.invalidateCache()
        await dashboards.invalidateCache()
    }

    private static func makeLiveLogService(
        client: ObserveClient,
        cacheConfiguration: ObserveServiceCacheConfiguration,
        now: @escaping ObserveClock
    ) -> LiveLogService {
        LiveLogService(
            client: client,
            logsTTL: cacheConfiguration.logsTTL,
            logFacetsTTL: cacheConfiguration.logFacetsTTL,
            now: now
        )
    }

    private static func makeLiveMetricService(
        client: ObserveClient,
        cacheConfiguration: ObserveServiceCacheConfiguration,
        now: @escaping ObserveClock
    ) -> LiveMetricService {
        LiveMetricService(
            client: client,
            metricNamesTTL: cacheConfiguration.metricNamesTTL,
            metricQueryTTL: cacheConfiguration.metricQueryTTL,
            metricBatchTTL: cacheConfiguration.metricBatchTTL,
            metricDistributionTTL: cacheConfiguration.metricDistributionTTL,
            now: now
        )
    }
}
