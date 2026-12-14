// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Decodes raw Query API JSON payloads through the generated internal DTOs and hand-written
/// ``DomainMapper`` into public `Sendable` domain models.
///
/// Useful both internally (for non-OpenAPI endpoints such as enrollment and SSE log frames)
/// and for contract fixture tests outside `ObserveKit` without exposing generated DTOs.
public enum ObserveWireDecoder: Sendable {
    public static func decodeHealth(from data: Data) throws -> HealthStatus {
        try decodeAndMap(data, as: Components.Schemas.HealthResponse.self) { dto in
            DomainMapper.mapHealth(dto)
        }
    }

    public static func decodeReadiness(from data: Data, statusCode: Int = 200) throws -> ReadinessStatus {
        if statusCode == 503 {
            return try decodeAndMap(data, as: Components.Schemas.ErrorModel.self) { dto in
                DomainMapper.mapReadiness(.notReady(dto))
            }
        }
        return try decodeAndMap(data, as: Components.Schemas.ReadyResponse.self) { dto in
            DomainMapper.mapReadiness(.ready(dto))
        }
    }

    public static func decodeServerStats(from data: Data) throws -> ServerStats {
        try decodeAndMap(data, as: Components.Schemas.ServerStats.self, transform: DomainMapper.mapServerStats)
    }

    public static func decodeProjects(from data: Data) throws -> [ProjectSummary] {
        try decodeAndMap(data, as: Components.Schemas.ProjectListResponse.self, transform: DomainMapper.mapProjects)
    }

    public static func decodeMetricNames(from data: Data) throws -> [MetricNameInfo] {
        try decodeAndMap(
            data,
            as: Components.Schemas.MetricNameListResponse.self,
            transform: DomainMapper.mapMetricNames
        )
    }

    public static func decodeMetricQueryResult(from data: Data) throws -> MetricQueryResult {
        try decodeAndMap(
            data,
            as: Components.Schemas.MetricQueryResult.self,
            transform: DomainMapper.mapMetricQueryResult
        )
    }

    public static func decodeBatchMetricsResult(from data: Data) throws -> BatchMetricsResult {
        try decodeAndMap(
            data,
            as: Components.Schemas.BatchMetricsResult.self,
            transform: DomainMapper.mapBatchMetricsResult
        )
    }

    public static func decodeMetricDistributionResult(from data: Data) throws -> MetricDistributionResult {
        try decodeAndMap(
            data,
            as: Components.Schemas.MetricDistributionResult.self,
            transform: DomainMapper.mapMetricDistributionResult
        )
    }

    public static func decodeLogRecord(from data: Data) throws -> LogRecord {
        try decodeAndMap(data, as: Components.Schemas.LogRecord.self, transform: DomainMapper.mapLogRecord)
    }

    public static func decodeLogPage(from data: Data) throws -> LogPage {
        try decodeAndMap(
            data,
            as: Components.Schemas.LogPage.self,
            normalize: LegacyLogCursorCompatibility.normalizingLogPageCursor,
            transform: DomainMapper.mapLogPage
        )
    }

    public static func decodeLogFacets(from data: Data) throws -> LogFacetsResult {
        try decodeAndMap(data, as: Components.Schemas.LogFacetsResponse.self, transform: DomainMapper.mapLogFacets)
    }

    public static func decodeIssues(from data: Data) throws -> [IssueGroup] {
        try decodeAndMap(data, as: Components.Schemas.IssueListResponse.self, transform: DomainMapper.mapIssues)
    }

    public static func decodeIssueGroup(from data: Data) throws -> IssueGroup {
        try decodeAndMap(data, as: Components.Schemas.IssueGroup.self, transform: DomainMapper.mapIssueGroup)
    }

    public static func decodeIssueDetail(from data: Data) throws -> IssueDetail {
        try decodeAndMap(data, as: Components.Schemas.IssueDetail.self, transform: DomainMapper.mapIssueDetail)
    }

    public static func decodeEvent(from data: Data) throws -> EventRecord {
        try decodeAndMap(data, as: Components.Schemas.EventRecord.self, transform: DomainMapper.mapEventRecord)
    }

    public static func decodeFeedback(from data: Data) throws -> [FeedbackRecord] {
        try decodeAndMap(data, as: Components.Schemas.FeedbackListResponse.self, transform: DomainMapper.mapFeedback)
    }

    public static func decodeTransactions(from data: Data) throws -> [TransactionRecord] {
        try decodeAndMap(
            data,
            as: Components.Schemas.TransactionListResponse.self,
            transform: DomainMapper.mapTransactions
        )
    }

    public static func decodeTraceBundle(from data: Data) throws -> TraceBundle {
        try TraceBundleDecoder.decode(from: data)
    }

    public static func decodeServiceGraph(from data: Data) throws -> ServiceGraph {
        try decodeAndMap(
            data,
            as: Components.Schemas.ServiceGraph.self,
            transform: DomainMapper.mapServiceGraph
        )
    }

    public static func decodeSessions(from data: Data) throws -> [SessionRollup] {
        try decodeAndMap(data, as: Components.Schemas.SessionListResponse.self, transform: DomainMapper.mapSessions)
    }

    public static func decodeAlertsSnapshot(from data: Data) throws -> AlertsSnapshot {
        try decodeAndMap(data, as: Components.Schemas.AlertsSnapshot.self, transform: DomainMapper.mapAlertsSnapshot)
    }

    public static func decodeEnrollmentClaim(from data: Data) throws -> EnrollmentClaim {
        try decodeAndMap(data, as: EnrollmentClaimResponseDTO.self, transform: DomainMapper.mapEnrollmentClaim)
    }

    public static func decodeEnrolledDevices(from data: Data) throws -> [EnrolledDevice] {
        try decodeAndMap(data, as: DeviceListResponseDTO.self, transform: DomainMapper.mapEnrolledDevices)
    }

    public static func decodeGitHubStatus(from data: Data) throws -> ObserveGitHubStatus {
        try decodeAndMap(data, as: Components.Schemas.GitHubStatus.self, transform: DomainMapper.mapGitHubStatus)
    }

    public static func decodeGitHubConnectSession(from data: Data) throws -> ObserveGitHubConnectSession {
        try decodeAndMap(
            data,
            as: Components.Schemas.GitHubConnectResponse.self,
            transform: DomainMapper.mapGitHubConnectSession
        )
    }

    public static func decodeGitHubRepositories(from data: Data) throws -> [ObserveGitHubRepository] {
        try decodeAndMap(
            data,
            as: Components.Schemas.GithubRepositoryListResponse.self,
            transform: DomainMapper.mapGitHubRepositories
        )
    }

    public static func decodeProjectGitHubLink(from data: Data) throws -> ObserveProjectGitHubLink {
        try decodeAndMap(
            data,
            as: Components.Schemas.ProjectGitHubLink.self,
            transform: DomainMapper.mapProjectGitHubLink
        )
    }

    public static func decodeDiagnosticBundlePreview(from data: Data) throws -> ObserveDiagnosticBundlePreview {
        try decodeAndMap(
            data,
            as: Components.Schemas.IssueDiagnosticBundle.self,
            transform: DomainMapper.mapDiagnosticBundlePreview
        )
    }

    public static func decodeCreateGitHubIssueResult(from data: Data) throws -> ObserveCreateGitHubIssueResult {
        try decodeAndMap(
            data,
            as: Components.Schemas.CreateIssueGitHubIssueResponse.self,
            transform: DomainMapper.mapCreateGitHubIssueResult
        )
    }

    public static func decodeDashboardSummaries(from data: Data) throws -> [DashboardSummary] {
        try decodeAndMap(
            data,
            as: Components.Schemas.DashboardListResponse.self,
            transform: DomainMapper.mapDashboardSummaries
        )
    }

    public static func decodeDashboardRecord(
        from data: Data,
        expectedName: String? = nil,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) throws -> DashboardRecord {
        try DashboardDecoder.decodeRecord(
            from: data,
            expectedName: expectedName,
            maxBytes: maxBytes
        )
    }

    public static func decodeDashboardDocument(
        from data: Data,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) throws -> DashboardDocument {
        try DashboardDecoder.decodeDocument(from: data, maxBytes: maxBytes)
    }

    public static func decodeDashboardSubmissionOutcome(
        from data: Data,
        expectedName: String? = nil,
        expectedDryRun: Bool? = nil,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) throws -> DashboardSubmissionOutcome {
        try DashboardWriteDecoder.decodeSubmissionOutcome(
            from: data,
            expectedName: expectedName,
            expectedDryRun: expectedDryRun,
            maxBytes: maxBytes
        )
    }

    public static func decodeDashboardDeleteConfirmation(
        from data: Data,
        expectedName: String? = nil,
        maxBytes: Int = DashboardDecoder.defaultMaxResponseBytes
    ) throws -> DashboardDeleteConfirmation {
        try DashboardWriteDecoder.decodeDeleteConfirmation(
            from: data,
            expectedName: expectedName,
            maxBytes: maxBytes
        )
    }

    public static func decodeDashboardConflictMetadata(from data: Data) -> DashboardConflictMetadata {
        DashboardWriteDecoder.decodeConflictMetadata(from: data)
    }

    public static func decodeDashboardValidationFailure(from data: Data) -> DashboardValidationFailure {
        DashboardWriteDecoder.decodeValidationFailure(from: data)
    }

    internal static func makeJSONDecoder() -> JSONDecoder {
        let decoder = JSONDecoder()
        let transcoder = ObserveDateTranscoder()
        decoder.dateDecodingStrategy = .custom { nestedDecoder in
            let container = try nestedDecoder.singleValueContainer()
            if let dateString = try? container.decode(String.self) {
                return try transcoder.decode(dateString)
            }
            if let numericSeconds = try? container.decode(Double.self), numericSeconds.isFinite {
                return Date(timeIntervalSince1970: numericSeconds)
            }
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Expected RFC 3339 timestamp string or numeric epoch seconds"
            )
        }
        return decoder
    }

    private static func decodeAndMap<DTO: Decodable, Domain>(
        _ data: Data,
        as dtoType: DTO.Type,
        normalize: (Data) throws -> Data = { $0 },
        transform: (DTO) throws -> Domain
    ) throws -> Domain {
        do {
            let dto = try makeJSONDecoder().decode(dtoType, from: normalize(data))
            return try transform(dto)
        } catch {
            throw ObserveError.classify(error)
        }
    }
}

extension ObserveWireDecoder {
    public static func decodeTracePage(
        from data: Data,
        allowPartial: Bool = true
    ) throws -> TracePage {
        try decodeAndMap(data, as: Components.Schemas.TracePage.self) { dto in
            let rawCoverage = try DomainMapper.decodeRawTraceCoverage(from: data)
            return try DomainMapper.mapTracePage(
                dto,
                rawCoverage: rawCoverage,
                allowPartial: allowPartial
            )
        }
    }

    public static func decodeTraceFacets(
        from data: Data,
        allowPartial: Bool = true
    ) throws -> TraceFacetsResult {
        try decodeAndMap(data, as: Components.Schemas.TraceFacetsResponse.self) { dto in
            let rawEnvelope = try DomainMapper.decodeRawTraceFacetsCoverage(from: data)
            return try DomainMapper.mapTraceFacets(
                dto,
                rawEnvelope: rawEnvelope,
                allowPartial: allowPartial
            )
        }
    }
}
