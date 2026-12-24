// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Fixture dataset shape captured from a live `observe serve` instance.
public enum ContractFixtureVariant: String, Sendable, CaseIterable {
    case populated
    case empty
    /// Superseded wire forms kept so backward-compatibility paths stay covered. Fixtures here
    /// deliberately do not match the current `api/openapi.yaml`, so they are not contract-validated.
    case legacy
}

/// Error raised when a bundled contract fixture file cannot be located in `ObserveTestKit`.
public enum ContractFixtureError: Error, Sendable, Hashable, LocalizedError {
    case missingResource(name: String, variant: ContractFixtureVariant)

    public var errorDescription: String? {
        switch self {
        case .missingResource(let name, let variant):
            return "Missing ObserveTestKit fixture '\(variant.rawValue)/\(name).json'."
        }
    }
}

/// Loads committed JSON responses captured from a live `observe serve` instance and decodes them
/// through `ObserveKit`'s real wire decoder and domain mappers with zero network I/O.
public enum ObserveContractFixtures: Sendable {
    /// Complete list of committed populated fixture basenames under `Fixtures/populated/`.
    public static let populatedFixtureNames: [String] = [
        "alerts",
        "devices",
        "enrollment_claim",
        "event",
        "event_simple",
        "feedback",
        "healthz",
        "issue_detail",
        "issue_patch",
        "issues",
        "log_facets",
        "logs",
        "logs_midnight",
        "logs_midnight_page_1",
        "logs_midnight_page_2",
        "logs_paged",
        "metric_names",
        "metrics_batch",
        "metrics_batch_grouped",
        "metrics_distribution",
        "metrics_distribution_grouped",
        "metrics_distribution_slices",
        "metrics_query",
        "metrics_query_grouped",
        "projects",
        "readyz",
        "service_graph",
        "sessions",
        "stats",
        "trace",
        "trace_facets",
        "traces",
        "transactions",
    ]

    /// Committed fixture basenames under `Fixtures/legacy/`, maintained by hand because they
    /// capture a wire form current servers no longer produce.
    public static let legacyFixtureNames: [String] = [
        "logs_paged"
    ]

    /// Complete list of committed empty fixture basenames under `Fixtures/empty/`.
    public static let emptyFixtureNames: [String] = [
        "alerts",
        "devices",
        "feedback",
        "healthz",
        "issues",
        "log_facets",
        "logs",
        "metric_names",
        "metrics_batch",
        "metrics_distribution",
        "metrics_distribution_slices",
        "metrics_query",
        "projects",
        "readyz",
        "service_graph",
        "sessions",
        "stats",
        "trace_facets",
        "traces",
        "transactions",
    ]

    /// Loads the raw JSON bytes of a committed fixture file from `Bundle.module`.
    public static func rawData(
        named name: String,
        variant: ContractFixtureVariant
    ) throws -> Data {
        guard
            let url = Bundle.module.url(
                forResource: name,
                withExtension: "json",
                subdirectory: "Fixtures/\(variant.rawValue)"
            )
        else {
            throw ContractFixtureError.missingResource(name: name, variant: variant)
        }
        return try Data(contentsOf: url)
    }

    // MARK: - Populated Decoded Domain Fixtures

    public static func populatedHealth() throws -> HealthStatus {
        try ObserveWireDecoder.decodeHealth(from: rawData(named: "healthz", variant: .populated))
    }

    public static func populatedReadiness() throws -> ReadinessStatus {
        try ObserveWireDecoder.decodeReadiness(from: rawData(named: "readyz", variant: .populated))
    }

    public static func populatedServerStats() throws -> ServerStats {
        try ObserveWireDecoder.decodeServerStats(from: rawData(named: "stats", variant: .populated))
    }

    public static func populatedProjects() throws -> [ProjectSummary] {
        try ObserveWireDecoder.decodeProjects(from: rawData(named: "projects", variant: .populated))
    }

    public static func populatedMetricNames() throws -> [MetricNameInfo] {
        try ObserveWireDecoder.decodeMetricNames(from: rawData(named: "metric_names", variant: .populated))
    }

    public static func populatedMetricQueryResult() throws -> MetricQueryResult {
        try ObserveWireDecoder.decodeMetricQueryResult(from: rawData(named: "metrics_query", variant: .populated))
    }

    public static func populatedGroupedMetricQueryResult() throws -> MetricQueryResult {
        try ObserveWireDecoder.decodeMetricQueryResult(
            from: rawData(named: "metrics_query_grouped", variant: .populated)
        )
    }

    public static func populatedBatchMetricsResult() throws -> BatchMetricsResult {
        try ObserveWireDecoder.decodeBatchMetricsResult(
            from: rawData(named: "metrics_batch", variant: .populated)
        )
    }

    public static func populatedGroupedBatchMetricsResult() throws -> BatchMetricsResult {
        try ObserveWireDecoder.decodeBatchMetricsResult(
            from: rawData(named: "metrics_batch_grouped", variant: .populated)
        )
    }

    public static func populatedMetricDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawData(named: "metrics_distribution", variant: .populated)
        )
    }

    public static func populatedGroupedMetricDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawData(named: "metrics_distribution_grouped", variant: .populated)
        )
    }

    public static func populatedLogs() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs", variant: .populated))
    }

    public static func populatedPagedLogs() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs_paged", variant: .populated))
    }

    /// Loads the v0.13.0 paged log response whose `next_cursor` is a Unix-nanosecond integer.
    public static func legacyPagedLogs() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs_paged", variant: .legacy))
    }

    public static func populatedLogFacets() throws -> LogFacetsResult {
        try ObserveWireDecoder.decodeLogFacets(from: rawData(named: "log_facets", variant: .populated))
    }

    public static func populatedIssues() throws -> [IssueGroup] {
        try ObserveWireDecoder.decodeIssues(from: rawData(named: "issues", variant: .populated))
    }

    public static func populatedIssueDetail() throws -> IssueDetail {
        try ObserveWireDecoder.decodeIssueDetail(from: rawData(named: "issue_detail", variant: .populated))
    }

    public static func populatedPatchedIssue() throws -> IssueGroup {
        try ObserveWireDecoder.decodeIssueGroup(from: rawData(named: "issue_patch", variant: .populated))
    }

    public static func populatedEvent() throws -> EventRecord {
        try ObserveWireDecoder.decodeEvent(from: rawData(named: "event", variant: .populated))
    }

    public static func populatedSimpleEvent() throws -> EventRecord {
        try ObserveWireDecoder.decodeEvent(from: rawData(named: "event_simple", variant: .populated))
    }

    public static func populatedFeedback() throws -> [FeedbackRecord] {
        try ObserveWireDecoder.decodeFeedback(from: rawData(named: "feedback", variant: .populated))
    }

    public static func populatedTransactions() throws -> [TransactionRecord] {
        try ObserveWireDecoder.decodeTransactions(from: rawData(named: "transactions", variant: .populated))
    }

    public static func populatedTrace() throws -> TraceBundle {
        try ObserveWireDecoder.decodeTraceBundle(from: rawData(named: "trace", variant: .populated))
    }

    public static func populatedTraces() throws -> TracePage {
        try ObserveWireDecoder.decodeTracePage(from: rawData(named: "traces", variant: .populated))
    }

    public static func populatedTraceFacets() throws -> TraceFacetsResult {
        try ObserveWireDecoder.decodeTraceFacets(from: rawData(named: "trace_facets", variant: .populated))
    }

    public static func populatedSessions() throws -> [SessionRollup] {
        try ObserveWireDecoder.decodeSessions(from: rawData(named: "sessions", variant: .populated))
    }

    public static func populatedAlerts() throws -> AlertsSnapshot {
        try ObserveWireDecoder.decodeAlertsSnapshot(from: rawData(named: "alerts", variant: .populated))
    }

    public static func populatedEnrollmentClaim() throws -> EnrollmentClaim {
        try ObserveWireDecoder.decodeEnrollmentClaim(from: rawData(named: "enrollment_claim", variant: .populated))
    }

    public static func populatedEnrolledDevices() throws -> [EnrolledDevice] {
        try ObserveWireDecoder.decodeEnrolledDevices(from: rawData(named: "devices", variant: .populated))
    }

    /// Sample populated binary attachment payload matching the seeded minidump fixture.
    public static func populatedAttachmentDownload() -> AttachmentDownload {
        AttachmentDownload(
            data: Data([0x4D, 0x44, 0x4D, 0x50, 0x00, 0x0A, 0xFF, 0xFE, 0x10, 0x20, 0x0A, 0x7F, 0x80]),
            filename: "event.minidump",
            contentType: "application/octet-stream",
            sha256: nil,
            attachmentType: "event.minidump"
        )
    }

    // MARK: - Empty Decoded Domain Fixtures

    public static func emptyHealth() throws -> HealthStatus {
        try ObserveWireDecoder.decodeHealth(from: rawData(named: "healthz", variant: .empty))
    }

    public static func emptyReadiness() throws -> ReadinessStatus {
        try ObserveWireDecoder.decodeReadiness(from: rawData(named: "readyz", variant: .empty))
    }

    public static func emptyServerStats() throws -> ServerStats {
        try ObserveWireDecoder.decodeServerStats(from: rawData(named: "stats", variant: .empty))
    }

    public static func emptyProjects() throws -> [ProjectSummary] {
        try ObserveWireDecoder.decodeProjects(from: rawData(named: "projects", variant: .empty))
    }

    public static func emptyMetricNames() throws -> [MetricNameInfo] {
        try ObserveWireDecoder.decodeMetricNames(from: rawData(named: "metric_names", variant: .empty))
    }

    public static func emptyMetricQueryResult() throws -> MetricQueryResult {
        try ObserveWireDecoder.decodeMetricQueryResult(from: rawData(named: "metrics_query", variant: .empty))
    }

    public static func emptyBatchMetricsResult() throws -> BatchMetricsResult {
        try ObserveWireDecoder.decodeBatchMetricsResult(from: rawData(named: "metrics_batch", variant: .empty))
    }

    public static func emptyMetricDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawData(named: "metrics_distribution", variant: .empty)
        )
    }

    public static func emptyLogs() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs", variant: .empty))
    }

    public static func emptyLogFacets() throws -> LogFacetsResult {
        try ObserveWireDecoder.decodeLogFacets(from: rawData(named: "log_facets", variant: .empty))
    }

    public static func emptyIssues() throws -> [IssueGroup] {
        try ObserveWireDecoder.decodeIssues(from: rawData(named: "issues", variant: .empty))
    }

    public static func emptyFeedback() throws -> [FeedbackRecord] {
        try ObserveWireDecoder.decodeFeedback(from: rawData(named: "feedback", variant: .empty))
    }

    public static func emptyTransactions() throws -> [TransactionRecord] {
        try ObserveWireDecoder.decodeTransactions(from: rawData(named: "transactions", variant: .empty))
    }

    public static func emptyTraces() throws -> TracePage {
        try ObserveWireDecoder.decodeTracePage(from: rawData(named: "traces", variant: .empty))
    }

    public static func emptyTraceFacets() throws -> TraceFacetsResult {
        try ObserveWireDecoder.decodeTraceFacets(from: rawData(named: "trace_facets", variant: .empty))
    }

    public static func emptySessions() throws -> [SessionRollup] {
        try ObserveWireDecoder.decodeSessions(from: rawData(named: "sessions", variant: .empty))
    }

    public static func emptyAlerts() throws -> AlertsSnapshot {
        try ObserveWireDecoder.decodeAlertsSnapshot(from: rawData(named: "alerts", variant: .empty))
    }

    public static func emptyEnrolledDevices() throws -> [EnrolledDevice] {
        try ObserveWireDecoder.decodeEnrolledDevices(from: rawData(named: "devices", variant: .empty))
    }

    /// Empty binary attachment download fixture.
    public static func emptyAttachmentDownload() -> AttachmentDownload {
        AttachmentDownload(
            data: Data(),
            filename: nil,
            contentType: "application/octet-stream",
            sha256: nil,
            attachmentType: nil
        )
    }
}

extension ObserveContractFixtures {
    public static func populatedSlicedMetricDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawData(named: "metrics_distribution_slices", variant: .populated)
        )
    }

    public static func emptySlicedMetricDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawData(named: "metrics_distribution_slices", variant: .empty)
        )
    }

    public static func populatedServiceGraph() throws -> ServiceGraph {
        try ObserveWireDecoder.decodeServiceGraph(from: rawData(named: "service_graph", variant: .populated))
    }

    public static func emptyServiceGraph() throws -> ServiceGraph {
        try ObserveWireDecoder.decodeServiceGraph(from: rawData(named: "service_graph", variant: .empty))
    }
}
