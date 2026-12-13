// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import OpenAPIRuntime

extension ObserveClient {
    private static let maxEnrollmentResponseBytes = 1 << 20

    /// Performs an unauthenticated liveness check (`GET /v1/healthz`).
    public func fetchHealth() async throws -> HealthStatus {
        let response = try await getHealthz()
        return DomainMapper.mapHealth(response)
    }

    /// Performs an unauthenticated readiness check (`GET /v1/readyz`).
    public func fetchReadiness() async throws -> ReadinessStatus {
        let status = try await getReadyz()
        return DomainMapper.mapReadiness(status)
    }

    /// Fetches server ingestion statistics and SQLite partition status (`GET /v1/stats`).
    public func fetchServerStats() async throws -> ServerStats {
        let dto = try await getStats()
        return try performMapping { try DomainMapper.mapServerStats(dto) }
    }

    /// Lists configured projects (`GET /v1/projects`).
    public func fetchProjects() async throws -> [ProjectSummary] {
        let dto = try await listProjects()
        return try performMapping { try DomainMapper.mapProjects(dto) }
    }

    /// Lists distinct ingested metric names and metadata (`GET /v1/metrics/names`).
    public func fetchMetricNames(project: String? = nil) async throws -> [MetricNameInfo] {
        let dto = try await listMetricNames(
            query: Operations.listMetricNames.Input.Query(project: project)
        )
        return try performMapping { try DomainMapper.mapMetricNames(dto) }
    }

    /// Executes a metric time-series query using ``TimeRange`` to encode `from`, `to`, and `step`
    /// (`GET /v1/metrics/query`).
    public func fetchMetrics(
        _ query: MetricQuery,
        now: Date = Date()
    ) async throws -> MetricQueryResult {
        let resolvedWindow = query.timeRange.queryParameters(now: now, step: query.step)
        let aggregations =
            query.aggregations.isEmpty
            ? nil
            : query.aggregations.map(DomainMapper.mapMetricAggregationToWire)
        let wherePairs = Self.encodeKeyValuePairs(query.whereFilters)
        let groupBy = query.groupBy.isEmpty ? nil : query.groupBy

        let dto = try await queryMetrics(
            query: Operations.queryMetrics.Input.Query(
                project: query.project,
                name: query.name,
                from: resolvedWindow.from,
                to: resolvedWindow.to,
                step: resolvedWindow.stepParameter,
                agg: aggregations,
                _where: wherePairs,
                group_by: groupBy,
                top: query.top.map(Int64.init)
            )
        )
        return try performMapping { try DomainMapper.mapMetricQueryResult(dto) }
    }

    /// Executes a batch metric and arithmetic formula evaluation request (`POST /v1/metrics/batch`).
    public func fetchBatchMetrics(
        _ request: BatchMetricsRequest,
        now: Date = Date()
    ) async throws -> BatchMetricsResult {
        let wireBody = try DomainMapper.makeBatchMetricsRequestBody(request, now: now)
        let dto = try await batchQueryMetrics(body: wireBody)
        return try performMapping { try DomainMapper.mapBatchMetricsResult(dto) }
    }

    /// Queries merged adaptive DDSketch histogram distributions (`GET /v1/metrics/distribution`).
    public func fetchMetricDistribution(
        _ query: MetricDistributionQuery,
        now: Date = Date()
    ) async throws -> MetricDistributionResult {
        let wireQuery = try DomainMapper.makeMetricDistributionQueryInput(query, now: now)
        let dto = try await getMetricDistribution(query: wireQuery)
        return try performMapping { try DomainMapper.mapMetricDistributionResult(dto) }
    }

    /// Executes a single paginated log search (`GET /v1/logs`).
    public func fetchLogs(
        _ query: LogQuery = LogQuery(),
        now: Date = Date()
    ) async throws -> LogPage {
        let wireQuery = try LogQueryEncoder.makeQueryLogsInput(query, now: now)
        let dto = try await queryLogs(query: wireQuery)
        return try performMapping { try DomainMapper.mapLogPage(dto) }
    }

    /// Discovers contextual promoted and attribute log facets (`GET /v1/logs/facets`).
    public func fetchLogFacets(
        _ query: LogFacetQuery = LogFacetQuery(),
        now: Date = Date()
    ) async throws -> LogFacetsResult {
        let wireQuery = try LogQueryEncoder.makeQueryLogFacetsInput(query, now: now)
        let dto = try await queryLogFacets(query: wireQuery)
        return try performMapping { try DomainMapper.mapLogFacets(dto) }
    }

    /// Returns a lazy cursor-paginated sequence of domain ``LogPage`` values from `GET /v1/logs`.
    public nonisolated func logPages(
        for query: LogQuery = LogQuery(),
        now: Date = Date()
    ) -> ObserveLogPageSequence {
        ObserveLogPageSequence(
            client: self,
            query: LogQueryEncoder.makeQueryLogsInputUnchecked(query, now: now)
        )
    }

    /// Returns a lazy cursor-paginated sequence of domain ``LogRecord`` values from `GET /v1/logs`.
    public nonisolated func logRecords(
        for query: LogQuery = LogQuery(),
        now: Date = Date()
    ) -> ObserveLogRecordSequence {
        ObserveLogRecordSequence(
            client: self,
            query: LogQueryEncoder.makeQueryLogsInputUnchecked(query, now: now)
        )
    }

    /// Lists fingerprinted error issue groups (`GET /v1/issues`).
    public func fetchIssues(_ query: IssueQuery = IssueQuery()) async throws -> [IssueGroup] {
        let dto = try await listIssues(
            query: Operations.listIssues.Input.Query(
                project: query.project,
                status: query.status.map(DomainMapper.mapIssueListStatusToWire),
                level: query.level?.rawValue,
                service: query.service,
                q: query.search,
                limit: query.limit.map(Int64.init)
            )
        )
        return try performMapping { try DomainMapper.mapIssues(dto) }
    }

    /// Fetches a single issue group and its recent events (`GET /v1/issues/{group_id}`).
    public func fetchIssueDetail(
        groupID: String,
        eventLimit: Int? = nil
    ) async throws -> IssueDetail {
        let dto = try await getIssue(groupID: groupID, limit: eventLimit)
        return try performMapping { try DomainMapper.mapIssueDetail(dto) }
    }

    /// Updates an issue group's triage lifecycle status (`PATCH /v1/issues/{group_id}`).
    public func updateIssueStatus(
        groupID: String,
        status: IssueStatus
    ) async throws -> IssueGroup {
        let dto = try await patchIssue(
            groupID: groupID,
            status: DomainMapper.mapUpdateIssueStatusToWire(status)
        )
        return try performMapping { try DomainMapper.mapIssueGroup(dto) }
    }

    /// Fetches a single decompressed event record (`GET /v1/events/{event_id}`).
    public func fetchEvent(eventID: String) async throws -> EventRecord {
        let dto = try await getEvent(eventID: eventID)
        return try performMapping { try DomainMapper.mapEventRecord(dto) }
    }

    /// Downloads raw attachment bytes and response header metadata (`GET /v1/events/{event_id}/attachments/{name}`).
    public func downloadAttachment(
        eventID: String,
        name: String,
        maxBytes: Int = 50 * 1024 * 1024
    ) async throws -> AttachmentDownload {
        let trimmedEventID = eventID.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedEventID.isEmpty, !trimmedName.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "event_id and attachment name are required")
        }

        let pathAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
        guard
            let encodedEventID = trimmedEventID.addingPercentEncoding(withAllowedCharacters: pathAllowed),
            let encodedName = trimmedName.addingPercentEncoding(withAllowedCharacters: pathAllowed)
        else {
            throw ObserveError.badRequest(statusCode: 400, message: "Invalid event_id or attachment name.")
        }

        let request = HTTPRequest(
            method: .get,
            scheme: nil,
            authority: nil,
            path: "/v1/events/\(encodedEventID)/attachments/\(encodedName)"
        )
        let (response, responseBody) = try await sendRaw(
            request: request,
            body: nil,
            operationID: Operations.getEventAttachment.id
        )
        return try await perform {
            let data: Data
            if let responseBody {
                data = try await Data(collecting: responseBody, upTo: maxBytes)
            } else {
                data = Data()
            }
            let headers = response.headerFields
            let contentType =
                DomainMapper.optionalNonEmpty(headers[.contentType]) ?? "application/octet-stream"
            let observeSHA256Header = HTTPField.Name("X-Observe-SHA256").flatMap { headers[$0] }
            let attachmentSHA256Header = HTTPField.Name("X-Attachment-SHA256").flatMap { headers[$0] }
            let attachmentTypeHeader = HTTPField.Name("X-Attachment-Type").flatMap { headers[$0] }
            let sha256 =
                DomainMapper.optionalNonEmpty(observeSHA256Header)
                ?? DomainMapper.optionalNonEmpty(attachmentSHA256Header)
            return AttachmentDownload(
                data: data,
                filename: DomainMapper.parseContentDispositionFilename(headers[.contentDisposition]),
                contentType: contentType,
                sha256: sha256,
                attachmentType: DomainMapper.optionalNonEmpty(attachmentTypeHeader)
            )
        }
    }

    /// Queries player feedback and legacy user reports (`GET /v1/feedback`).
    public func fetchFeedback(
        _ query: FeedbackQuery = FeedbackQuery(),
        now: Date = Date()
    ) async throws -> [FeedbackRecord] {
        let window = query.timeRange?.queryParameters(now: now)
        let dto = try await queryFeedback(
            query: Operations.queryFeedback.Input.Query(
                project: query.project,
                from: window?.from,
                to: window?.to,
                q: query.search,
                limit: query.limit.map(Int64.init)
            )
        )
        return try performMapping { try DomainMapper.mapFeedback(dto) }
    }

    /// Queries performance transactions (`GET /v1/transactions`).
    public func fetchTransactions(
        _ query: TransactionQuery = TransactionQuery(),
        now: Date = Date()
    ) async throws -> [TransactionRecord] {
        let window = query.timeRange?.queryParameters(now: now)
        let dto = try await queryTransactions(
            query: Operations.queryTransactions.Input.Query(
                project: query.project,
                from: window?.from,
                to: window?.to,
                op: query.operation,
                name: query.name,
                service: query.service,
                server_id: query.serverID,
                min_ms: query.minimumDurationMilliseconds,
                limit: query.limit.map(Int64.init)
            )
        )
        return try performMapping { try DomainMapper.mapTransactions(dto) }
    }

    /// Queries aggregated distributed trace summaries (`GET /v1/traces`).
    public func fetchTraces(
        _ query: TraceSummaryQuery = TraceSummaryQuery(),
        now: Date = Date()
    ) async throws -> TracePage {
        let wireQuery = try TraceQueryEncoder.makeQueryTracesInput(query, now: now)
        let dto = try await queryTraces(query: wireQuery)
        return try performMapping { try DomainMapper.mapTracePage(dto) }
    }

    /// Discovers contextual promoted and transaction tag facets (`GET /v1/traces/facets`).
    public func fetchTraceFacets(
        _ query: TraceFacetQuery = TraceFacetQuery(),
        now: Date = Date()
    ) async throws -> TraceFacetsResult {
        let wireQuery = try TraceQueryEncoder.makeQueryTraceFacetsInput(query, now: now)
        let dto = try await queryTraceFacets(query: wireQuery)
        return try performMapping { try DomainMapper.mapTraceFacets(dto) }
    }

    /// Aggregates directed inter-service dependencies from retained trace spans (`GET /v1/traces/service-graph`).
    public func fetchServiceGraph(
        _ query: ServiceGraphQuery,
        now: Date = Date()
    ) async throws -> ServiceGraph {
        let wireQuery = try DomainMapper.makeServiceGraphQueryInput(query, now: now)
        let dto = try await queryServiceGraph(query: wireQuery)
        return try performMapping { try DomainMapper.mapServiceGraph(dto) }
    }

    /// Returns a lazy cursor-paginated sequence of domain ``TracePage`` values from `GET /v1/traces`.
    public nonisolated func tracePages(
        for query: TraceSummaryQuery = TraceSummaryQuery(),
        now: Date = Date()
    ) -> ObserveTracePageSequence {
        ObserveTracePageSequence(client: self, query: query, now: now)
    }

    /// Returns a lazy cursor-paginated sequence of domain ``TraceSummary`` values from `GET /v1/traces`.
    public nonisolated func traceSummaries(
        for query: TraceSummaryQuery = TraceSummaryQuery(),
        now: Date = Date()
    ) -> ObserveTraceSummarySequence {
        ObserveTraceSummarySequence(client: self, query: query, now: now)
    }

    /// Queries hourly release-health session rollups (`GET /v1/sessions`).
    public func fetchSessions(
        _ query: SessionQuery = SessionQuery(),
        now: Date = Date()
    ) async throws -> [SessionRollup] {
        let window = query.timeRange?.queryParameters(now: now)
        let dto = try await querySessions(
            query: Operations.querySessions.Input.Query(
                project: query.project,
                from: window?.from,
                to: window?.to,
                release: query.release,
                env: query.environment
            )
        )
        return try performMapping { try DomainMapper.mapSessions(dto) }
    }

    /// Fetches live alert states and recent state transition history (`GET /v1/alerts`).
    public func fetchAlerts(historyLimit: Int? = nil) async throws -> AlertsSnapshot {
        let dto = try await getAlerts(limit: historyLimit)
        return try performMapping { try DomainMapper.mapAlertsSnapshot(dto) }
    }

    /// Redeems a single-use enrollment code for a scoped device bearer token (`POST /v1/enroll/claim`).
    public func claimEnrollment(
        code: String,
        displayName: String
    ) async throws -> EnrollmentClaim {
        let trimmedCode = code.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedCode.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "code is required")
        }
        let trimmedName = displayName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedName.isEmpty else {
            throw ObserveError.badRequest(statusCode: 400, message: "display_name is required")
        }

        let payloadData = try JSONEncoder().encode(
            EnrollmentClaimRequestDTO(code: trimmedCode, displayName: trimmedName)
        )
        var request = HTTPRequest(method: .post, scheme: nil, authority: nil, path: "/v1/enroll/claim")
        request.headerFields[.contentType] = "application/json"
        request.headerFields[.accept] = "application/json"

        let (_, responseBody) = try await sendRaw(
            request: request,
            body: HTTPBody(payloadData),
            operationID: "claimEnrollment"
        )
        guard let responseBody else {
            throw ObserveError.decodingFailed(message: "Empty enrollment claim response body.")
        }
        let data = try await Data(collecting: responseBody, upTo: Self.maxEnrollmentResponseBytes)
        return try ObserveWireDecoder.decodeEnrollmentClaim(from: data)
    }

    private func performMapping<T>(_ map: () throws -> T) throws -> T {
        do {
            return try map()
        } catch {
            throw ObserveError.classify(error)
        }
    }

    private static func encodeKeyValuePairs(_ pairs: [String: String]) -> [String]? {
        guard !pairs.isEmpty else {
            return nil
        }
        return pairs.keys.sorted().map { key in
            "\(key)=\(pairs[key] ?? "")"
        }
    }
}
