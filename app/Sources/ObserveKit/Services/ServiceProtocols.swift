// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Cache invalidation contract shared by all cached Observe read services.
public protocol CacheInvalidatingService: Sendable {
    /// Discards all cached responses so subsequent reads fetch fresh data from the server.
    func invalidateCache() async
}

/// Service interface for reading live alert states and state transition history (`GET /v1/alerts`).
public protocol AlertService: CacheInvalidatingService {
    func fetchAlerts(historyLimit: Int?) async throws -> AlertsSnapshot
}

extension AlertService {
    public func fetchAlerts() async throws -> AlertsSnapshot {
        try await fetchAlerts(historyLimit: nil)
    }
}

/// Service interface for discovering notification destinations and creating metric alert rules.
public protocol AlertRuleService: Sendable {
    func listAlertDestinations() async throws -> [AlertDestination]
    func createMetricAlert(_ request: MetricAlertRuleRequest) async throws -> AlertRuleCreationResult
}

/// Service interface for listing issues, inspecting issue/event details, downloading attachments,
/// updating issue triage status, and filing GitHub issues (`GET/PATCH /v1/issues*`, `GET /v1/events*`).
public protocol IssueService: CacheInvalidatingService {
    func fetchIssues(_ query: IssueQuery) async throws -> [IssueGroup]
    func fetchIssueDetail(groupID: String, eventLimit: Int?) async throws -> IssueDetail
    func updateIssueStatus(groupID: String, status: IssueStatus) async throws -> IssueGroup
    func fetchEvent(eventID: String) async throws -> EventRecord
    func downloadAttachment(eventID: String, name: String, maxBytes: Int) async throws -> AttachmentDownload
    func fetchDiagnosticBundle(groupID: String, additionalNotes: String?) async throws -> ObserveDiagnosticBundlePreview
    func createGitHubIssue(
        groupID: String,
        request: ObserveCreateGitHubIssueRequest
    ) async throws -> ObserveCreateGitHubIssueResult
}

extension IssueService {
    public func fetchIssues() async throws -> [IssueGroup] {
        try await fetchIssues(IssueQuery())
    }

    public func fetchIssueDetail(groupID: String) async throws -> IssueDetail {
        try await fetchIssueDetail(groupID: groupID, eventLimit: nil)
    }

    public func downloadAttachment(eventID: String, name: String) async throws -> AttachmentDownload {
        try await downloadAttachment(eventID: eventID, name: name, maxBytes: 50 * 1024 * 1024)
    }

    public func fetchDiagnosticBundle(groupID: String) async throws -> ObserveDiagnosticBundlePreview {
        try await fetchDiagnosticBundle(groupID: groupID, additionalNotes: nil)
    }
}

/// Service interface for paginated structured log queries (`GET /v1/logs`), contextual facet
/// discovery (`GET /v1/logs/facets`), and live SSE tailing (`GET /v1/logs/tail`).
public protocol LogService: CacheInvalidatingService {
    func fetchLogs(_ query: LogQuery) async throws -> LogPage
    func fetchLogFacets(_ query: LogFacetQuery) async throws -> LogFacetsResult
    func tailLogs(_ query: LogQuery) -> AsyncThrowingStream<LogRecord, any Error>
}

extension LogService {
    public func fetchLogs() async throws -> LogPage {
        try await fetchLogs(LogQuery())
    }

    public func fetchLogFacets() async throws -> LogFacetsResult {
        try await fetchLogFacets(LogFacetQuery())
    }

    public func tailLogs() -> AsyncThrowingStream<LogRecord, any Error> {
        tailLogs(LogQuery())
    }
}

/// Service interface for metric discovery, time-series queries, batch formula evaluation,
/// and adaptive distribution queries (`GET /v1/metrics/*`, `POST /v1/metrics/batch`).
public protocol MetricService: CacheInvalidatingService {
    func fetchMetricNames(project: String?) async throws -> [MetricNameInfo]
    func fetchMetrics(_ query: MetricQuery) async throws -> MetricQueryResult
    func fetchBatchMetrics(_ request: BatchMetricsRequest) async throws -> BatchMetricsResult
    func fetchMetricDistribution(_ query: MetricDistributionQuery) async throws -> MetricDistributionResult
}

extension MetricService {
    public func fetchMetricNames() async throws -> [MetricNameInfo] {
        try await fetchMetricNames(project: nil)
    }
}

/// Service interface for aggregated trace summary lists, contextual trace facets, directed
/// service dependency graphs, correlated trace bundles, performance transactions, and event lookups
/// (`GET /v1/traces`, `GET /v1/traces/facets`, `GET /v1/traces/service-graph`,
/// `GET /v1/traces/{trace_id}`, `GET /v1/transactions`, `GET /v1/events/{event_id}`).
public protocol TraceService: CacheInvalidatingService {
    func fetchTraces(_ query: TraceSummaryQuery) async throws -> TracePage
    func fetchTraceFacets(_ query: TraceFacetQuery) async throws -> TraceFacetsResult
    func fetchServiceGraph(_ query: ServiceGraphQuery) async throws -> ServiceGraph
    func fetchTrace(traceID: String) async throws -> TraceBundle
    func fetchTransactions(_ query: TransactionQuery) async throws -> [TransactionRecord]
    func fetchEvent(eventID: String) async throws -> EventRecord
    /// Discards cached trace summary pages and trace facets together without evicting cached
    /// trace-detail bundles or immutable event records.
    func invalidateTraceListCaches() async
}

extension TraceService {
    public func fetchTraces() async throws -> TracePage {
        try await fetchTraces(TraceSummaryQuery())
    }

    public func fetchTraceFacets() async throws -> TraceFacetsResult {
        try await fetchTraceFacets(TraceFacetQuery())
    }

    public func fetchTransactions() async throws -> [TransactionRecord] {
        try await fetchTransactions(TransactionQuery())
    }

    public func invalidateTraceListCaches() async {
        await invalidateCache()
    }
}

/// Service interface for release-health session rollups and player feedback
/// (`GET /v1/sessions`, `GET /v1/feedback`).
public protocol SessionService: CacheInvalidatingService {
    func fetchSessions(_ query: SessionQuery) async throws -> [SessionRollup]
    func fetchFeedback(_ query: FeedbackQuery) async throws -> [FeedbackRecord]
}

extension SessionService {
    public func fetchSessions() async throws -> [SessionRollup] {
        try await fetchSessions(SessionQuery())
    }

    public func fetchFeedback() async throws -> [FeedbackRecord] {
        try await fetchFeedback(FeedbackQuery())
    }
}

/// Service interface for server health, readiness, ingestion stats, and project metadata
/// (`GET /v1/healthz`, `GET /v1/readyz`, `GET /v1/stats`, `GET /v1/projects`).
public protocol SystemService: CacheInvalidatingService {
    func fetchHealth() async throws -> HealthStatus
    func fetchReadiness() async throws -> ReadinessStatus
    func fetchServerStats() async throws -> ServerStats
    func fetchProjects() async throws -> [ProjectSummary]
}

/// Service interface for listing stored dashboard summaries, retrieving full lossless
/// dashboard records, and performing dry-run, publish, and delete operations
/// (`GET /v1/dashboards`, `GET/PUT/DELETE /v1/dashboards/{name}`).
public protocol DashboardService: CacheInvalidatingService {
    func listDashboards() async throws -> [DashboardSummary]
    func getDashboard(name: String, expectedRevision: Int64?) async throws -> DashboardRecord
    func dryRunDashboard(
        name: String,
        revision: Int64?,
        document: Data
    ) async throws -> DashboardSubmissionOutcome
    func publishDashboard(
        name: String,
        revision: Int64?,
        document: Data
    ) async throws -> DashboardSubmissionOutcome
    func deleteDashboard(name: String) async throws -> DashboardDeleteConfirmation
}

extension DashboardService {
    public func getDashboard(name: String) async throws -> DashboardRecord {
        try await getDashboard(name: name, expectedRevision: nil)
    }

    public func dryRunDashboard(
        name: String,
        intent: DashboardSubmissionIntent,
        document: Data
    ) async throws -> DashboardSubmissionOutcome {
        let revision = try ObserveClient.resolveSubmissionRevision(for: intent)
        return try await dryRunDashboard(name: name, revision: revision, document: document)
    }

    public func publishDashboard(
        name: String,
        intent: DashboardSubmissionIntent,
        document: Data
    ) async throws -> DashboardSubmissionOutcome {
        let revision = try ObserveClient.resolveSubmissionRevision(for: intent)
        return try await publishDashboard(name: name, revision: revision, document: document)
    }

    public func dryRunDashboard(
        name: String,
        revision: Int64?,
        document: DashboardDocument
    ) async throws -> DashboardSubmissionOutcome {
        try await dryRunDashboard(name: name, revision: revision, document: document.rawJSON)
    }

    public func publishDashboard(
        name: String,
        revision: Int64?,
        document: DashboardDocument
    ) async throws -> DashboardSubmissionOutcome {
        try await publishDashboard(name: name, revision: revision, document: document.rawJSON)
    }
}

/// Service interface for redeeming single-use device enrollment codes (`POST /v1/enroll/claim`).
public protocol EnrollmentService: Sendable {
    func claimEnrollment(code: String, displayName: String) async throws -> EnrollmentClaim
}

/// Service interface for registering and clearing APNs device push tokens
/// (`POST /v1/devices/push`, `DELETE /v1/devices/push`).
public protocol PushRegistrationService: Sendable {
    func registerPushToken(
        _ token: String,
        environment: PushEnvironment,
        platform: PushPlatform
    ) async throws -> DevicePushRegistrationStatus
    func clearPushToken() async throws -> DevicePushRegistrationStatus
}

extension PushRegistrationService {
    /// Registers an APNs push token using the current build target's ``PushPlatform``.
    public func registerPushToken(
        _ token: String,
        environment: PushEnvironment
    ) async throws -> DevicePushRegistrationStatus {
        try await registerPushToken(token, environment: environment, platform: .current)
    }
}

/// Service interface for GitHub App OAuth connection status, repository discovery, and per-project
/// repository bindings (`/v1/integrations/github/*`, `/v1/projects/{project}/github`).
public protocol GitHubIntegrationService: Sendable {
    func fetchGitHubStatus() async throws -> ObserveGitHubStatus
    func startGitHubConnect(
        returnURI: String?,
        mode: ObserveGitHubConnectMode?
    ) async throws -> ObserveGitHubConnectSession
    @discardableResult
    func disconnectGitHub() async throws -> Bool
    func listGitHubRepositories() async throws -> [ObserveGitHubRepository]
    func fetchProjectGitHubLink(project: String) async throws -> ObserveProjectGitHubLink
    func updateProjectGitHubLink(
        project: String,
        update: ObserveProjectGitHubLinkUpdate
    ) async throws -> ObserveProjectGitHubLink
    @discardableResult
    func deleteProjectGitHubLink(project: String) async throws -> Bool
}

extension GitHubIntegrationService {
    public func startGitHubConnect(returnURI: String?) async throws -> ObserveGitHubConnectSession {
        try await startGitHubConnect(returnURI: returnURI, mode: nil)
    }
}
