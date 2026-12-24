// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import HTTPTypes
import ObserveTestKit
import OpenAPIRuntime
import Testing

@testable import ObserveKit

private final class ServiceTestClock: Sendable {
    private let currentDate: LockedValue<Date>

    init(_ initial: Date = Date(timeIntervalSince1970: 1_765_100_000)) {
        self.currentDate = LockedValue(initial)
    }

    var now: Date {
        currentDate.withLock { $0 }
    }

    func advance(by seconds: TimeInterval) {
        currentDate.withLock { $0 = $0.addingTimeInterval(seconds) }
    }
}

private let operationFixtureMap: [String: String] = [
    "getAlerts": "alerts",
    "listIssues": "issues",
    "getIssue": "issue_detail",
    "patchIssue": "issue_patch",
    "getEvent": "event",
    "queryLogs": "logs",
    "listMetricNames": "metric_names",
    "queryMetrics": "metrics_query",
    "batchQueryMetrics": "metrics_batch",
    "getMetricDistribution": "metrics_distribution",
    "getTrace": "trace",
    "queryTransactions": "transactions",
    "querySessions": "sessions",
    "queryFeedback": "feedback",
    "getHealthz": "healthz",
    "getReadyz": "readyz",
    "getStats": "stats",
    "listProjects": "projects",
    "claimEnrollment": "enrollment_claim",
]

private func fixtureHTTPResponse(
    named fixtureName: String,
    variant: ContractFixtureVariant = .populated,
    status: Int = 200
) throws -> (HTTPResponse, HTTPBody?) {
    let data = try ObserveContractFixtures.rawData(named: fixtureName, variant: variant)
    var headers = HTTPFields()
    headers[.contentType] = "application/json"
    let response = HTTPResponse(status: HTTPResponse.Status(code: status), headerFields: headers)
    return (response, HTTPBody(data))
}

private func makeFixtureClient(
    onRequest: (@Sendable (HTTPRequest, String) async throws -> Void)? = nil
) -> (ObserveClient, StubClientTransport) {
    let transport = StubClientTransport { request, _, operationID in
        if let onRequest {
            try await onRequest(request, operationID)
        }
        guard let fixtureName = operationFixtureMap[operationID] else {
            throw ObserveError.notFound(message: "Unexpected operation \(operationID)")
        }
        return try fixtureHTTPResponse(named: fixtureName)
    }
    let client = ObserveClient(
        baseURL: ObserveTestFixtures.baseURL,
        bearerToken: "test-token",
        retryPolicy: .disabled,
        transport: transport
    )
    return (client, transport)
}

private func exerciseEveryCachedService(_ container: ObserveServiceContainer) async throws {
    _ = try await container.alerts.fetchAlerts()
    _ = try await container.issues.fetchIssues()
    _ = try await container.logs.fetchLogs()
    _ = try await container.metrics.fetchMetricNames()
    _ = try await container.metrics.fetchBatchMetrics(
        BatchMetricsRequest(
            queries: [BatchMetricQuery(name: "players", metric: "game.players")],
            formulas: [BatchMetricFormula(name: "errors_per_player", expression: "players")]
        )
    )
    _ = try await container.metrics.fetchMetricDistribution(
        MetricDistributionQuery(name: "game.tick.duration_ms")
    )
    _ = try await container.traces.fetchTrace(traceID: "trace-1")
    _ = try await container.traces.fetchTransactions()
    _ = try await container.sessions.fetchSessions()
    _ = try await container.sessions.fetchFeedback()
    _ = try await container.system.fetchHealth()
    _ = try await container.system.fetchReadiness()
    _ = try await container.system.fetchServerStats()
    _ = try await container.system.fetchProjects()
}

@Suite("Live Services")
struct LiveServicesTests {
    @Test("LiveAlertService caches inside configurable TTL and refetches after expiry")
    func alertServiceTTLCaching() async throws {
        let clock = ServiceTestClock()
        let (client, transport) = makeFixtureClient()
        let service = LiveAlertService(client: client, alertsTTL: 10, now: { clock.now })
        #expect(service.alertsTTL == 10)

        let first = try await service.fetchAlerts()
        let second = try await service.fetchAlerts()
        #expect(first == second)
        #expect(first.firingCount == 1)
        #expect(transport.attemptCount == 1)

        _ = try await service.fetchAlerts(historyLimit: 5)
        #expect(transport.attemptCount == 2)

        clock.advance(by: 9)
        _ = try await service.fetchAlerts()
        #expect(transport.attemptCount == 2)

        clock.advance(by: 2)
        _ = try await service.fetchAlerts()
        #expect(transport.attemptCount == 3)
    }

    @Test("LiveMetricService enforces distinct per-endpoint TTLs for names vs queries")
    func metricServicePerEndpointTTLs() async throws {
        let clock = ServiceTestClock()
        let (client, transport) = makeFixtureClient()
        let service = LiveMetricService(
            client: client,
            metricNamesTTL: 300,
            metricQueryTTL: 15,
            now: { clock.now }
        )
        #expect(service.metricNamesTTL == 300)
        #expect(service.metricQueryTTL == 15)

        let query = MetricQuery(
            project: "game-server",
            name: "game.tick.duration_ms",
            timeRange: .last1Hour,
            aggregations: [.p50, .p95, .p99]
        )

        let names = try await service.fetchMetricNames(project: "game-server")
        let result = try await service.fetchMetrics(query)
        #expect(!names.isEmpty)
        #expect(!result.series.isEmpty)
        #expect(transport.attemptCount == 2)

        clock.advance(by: 20)
        _ = try await service.fetchMetricNames(project: "game-server")
        #expect(transport.attemptCount == 2)

        _ = try await service.fetchMetrics(query)
        #expect(transport.attemptCount == 3)
    }

    @Test("LiveMetricService coalesces concurrent identical queries and isolates partial cancellation")
    func metricServiceCoalescingAndPartialCancellation() async throws {
        let clock = ServiceTestClock()
        let gate = FakeSuspensionGate()
        let (client, transport) = makeFixtureClient { _, _ in
            try await gate.wait()
        }
        let service = LiveMetricService(client: client, metricQueryTTL: 30, now: { clock.now })
        let query = MetricQuery(name: "game.tick.duration_ms", timeRange: .last1Hour)

        let cancelledCaller = Task { try await service.fetchMetrics(query) }
        await gate.waitUntilArrivals(atLeast: 1)

        let survivingCaller = Task { try await service.fetchMetrics(query) }
        try await Task.sleep(for: .milliseconds(20))
        #expect(transport.attemptCount == 1)

        cancelledCaller.cancel()
        await #expect(throws: ObserveError.cancelled) {
            _ = try await cancelledCaller.value
        }

        gate.releaseAll()
        let survivingResult = try await survivingCaller.value
        #expect(survivingResult.name == "game.tick.duration_ms")
        #expect(transport.attemptCount == 1)
    }

    @Test("LiveIssueService invalidates cached issue lists and target issue detail on status update")
    func issueServiceUpdateInvalidatesCaches() async throws {
        let clock = ServiceTestClock()
        let targetGroupID = try ObserveContractFixtures.populatedIssueDetail().issue.groupID
        let (client, transport) = makeFixtureClient { request, operationID in
            if operationID == "patchIssue" {
                #expect(request.method == .patch)
            }
        }
        let service = LiveIssueService(
            client: client,
            issueListTTL: 60,
            issueDetailTTL: 60,
            eventTTL: 300,
            now: { clock.now }
        )

        _ = try await service.fetchIssues()
        _ = try await service.fetchIssueDetail(groupID: targetGroupID)
        _ = try await service.fetchIssueDetail(groupID: "other-group")
        _ = try await service.fetchEvent(eventID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
        #expect(transport.attemptCount == 4)

        let updated = try await service.updateIssueStatus(groupID: targetGroupID, status: .resolved)
        #expect(updated.status == .resolved)
        #expect(transport.attemptCount == 5)

        _ = try await service.fetchIssueDetail(groupID: "other-group")
        _ = try await service.fetchEvent(eventID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
        #expect(transport.attemptCount == 5)

        _ = try await service.fetchIssues()
        _ = try await service.fetchIssueDetail(groupID: targetGroupID)
        #expect(transport.attemptCount == 7)
    }

    @Test("LiveEnrollmentService does not cache or coalesce single-use enrollment claims")
    func enrollmentServiceDoesNotCache() async throws {
        let (client, transport) = makeFixtureClient { request, operationID in
            #expect(operationID == "claimEnrollment")
            #expect(request.method == .post)
        }
        let service = LiveEnrollmentService(client: client)

        let first = try await service.claimEnrollment(code: "code-1", displayName: "On-Call iPhone")
        let second = try await service.claimEnrollment(code: "code-1", displayName: "On-Call iPhone")
        #expect(first.displayName == "On-Call iPhone")
        #expect(second.displayName == "On-Call iPhone")
        #expect(transport.attemptCount == 2)
    }

    @Test("ObserveServiceContainer routes every read service and invalidates all caches atomically")
    func serviceContainerEndToEndAndAtomicInvalidation() async throws {
        let clock = ServiceTestClock()
        let (client, transport) = makeFixtureClient()
        let container = ObserveServiceContainer.live(
            client: client,
            cacheConfiguration: ObserveServiceCacheConfiguration(
                alertsTTL: 60,
                issueListTTL: 60,
                logsTTL: 60,
                metricNamesTTL: 60,
                traceTTL: 60,
                transactionsTTL: 60,
                sessionsTTL: 60,
                feedbackTTL: 60,
                projectsTTL: 60,
                statsTTL: 60,
                healthTTL: 60
            ),
            now: { clock.now }
        )

        try await exerciseEveryCachedService(container)
        #expect(transport.attemptCount == 14)

        try await exerciseEveryCachedService(container)
        #expect(transport.attemptCount == 14)

        await container.invalidateAllCaches()
        try await exerciseEveryCachedService(container)
        #expect(transport.attemptCount == 28)
    }
}
