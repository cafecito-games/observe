// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Hand-Written Fake Services")
struct FakeServicesTests {
    private static let allObserveErrors: [ObserveError] = [
        .unreachable(message: "host down"),
        .fingerprintMismatch(expected: "aa:bb", actual: "cc:dd"),
        .unauthorized(statusCode: 401, message: "revoked token"),
        .rateLimited(retryAfter: 15, message: "slow down"),
        .badRequest(statusCode: 400, message: "invalid query"),
        .notFound(message: "missing resource"),
        .serverError(statusCode: 500, message: "internal failure"),
        .cancelled,
        .decodingFailed(message: "malformed json"),
        .mappingFailed(type: "AlertState", field: "severity", reason: "unknown value"),
        .transport(message: "socket error"),
    ]

    @Test("Triage and log fakes return populated fixtures and record parameters")
    func populatedTriageAndLogFakes() async throws {
        let fakes = try FakeObserveServices.populated()
        let container = fakes.container

        let alerts = try await container.alerts.fetchAlerts(historyLimit: 25)
        #expect(alerts.firingCount == 1)
        #expect(fakes.alerts.recordedHistoryLimits == [25])

        let issueQuery = IssueQuery(project: "game-server", status: .unresolved, level: .error, limit: 10)
        let issues = try await container.issues.fetchIssues(issueQuery)
        #expect(!issues.isEmpty)
        #expect(fakes.issues.recordedIssueQueries == [issueQuery])

        let detail = try await container.issues.fetchIssueDetail(groupID: issues[0].groupID, eventLimit: 5)
        #expect(!detail.events.isEmpty)
        #expect(
            fakes.issues.recordedDetailRequests == [
                FakeIssueService.DetailRequest(groupID: issues[0].groupID, eventLimit: 5)
            ]
        )

        let updated = try await container.issues.updateIssueStatus(groupID: issues[0].groupID, status: .ignored)
        #expect(updated.status == .ignored)
        #expect(
            fakes.issues.recordedStatusUpdates == [
                FakeIssueService.StatusUpdateRequest(groupID: issues[0].groupID, status: .ignored)
            ]
        )

        #expect(!(try await container.issues.fetchEvent(eventID: "event-1")).eventID.isEmpty)
        #expect(
            !(try await container.issues.downloadAttachment(eventID: "event-1", name: "event.minidump")).data.isEmpty)

        let logQuery = LogQuery(project: "game-server", levels: [.warn, .error], limit: 50)
        let logPage = try await container.logs.fetchLogs(logQuery)
        #expect(logPage.logs.count == 2)
        #expect(fakes.logs.recordedLogQueries == [logQuery])
    }

    @Test("Metrics, trace, session, system, and enrollment fakes return fixtures and track invalidations")
    func populatedExplorerSystemAndEnrollmentFakes() async throws {
        let fakes = try FakeObserveServices.populated()
        let container = fakes.container

        #expect(!(try await container.metrics.fetchMetricNames(project: "game-server")).isEmpty)
        #expect(fakes.metrics.recordedMetricNameProjects == ["game-server"])

        let metricQuery = MetricQuery(project: "game-server", name: "game.tick.duration_ms", timeRange: .last1Hour)
        #expect(!(try await container.metrics.fetchMetrics(metricQuery)).series.isEmpty)
        #expect(fakes.metrics.recordedMetricQueries == [metricQuery])

        #expect(!(try await container.traces.fetchTrace(traceID: "trace-abc")).allSpans.isEmpty)
        #expect(fakes.traces.recordedTraceIDs == ["trace-abc"])

        let txQuery = TransactionQuery(project: "game-server", operation: "game.tick", limit: 10)
        #expect(!(try await container.traces.fetchTransactions(txQuery)).isEmpty)
        #expect(fakes.traces.recordedTransactionQueries == [txQuery])
        _ = try await container.traces.fetchEvent(eventID: "event-2")
        #expect(fakes.traces.recordedEventIDs == ["event-2"])

        let sessionQuery = SessionQuery(project: "game-client", release: "game-client@0.9.0")
        #expect(!(try await container.sessions.fetchSessions(sessionQuery)).isEmpty)
        #expect(fakes.sessions.recordedSessionQueries == [sessionQuery])

        let feedbackQuery = FeedbackQuery(project: "game-client", search: "fountain")
        #expect(!(try await container.sessions.fetchFeedback(feedbackQuery)).isEmpty)
        #expect(fakes.sessions.recordedFeedbackQueries == [feedbackQuery])

        #expect(try await container.system.fetchHealth() == .ok)
        #expect(try await container.system.fetchReadiness() == .ready)
        #expect(try await container.system.fetchServerStats().metricsIngested > 0)
        #expect(try await container.system.fetchProjects().count == 3)

        let claim = try await container.enrollment.claimEnrollment(code: "enroll-123", displayName: "On-Call iPhone")
        #expect(claim.token.hasPrefix("obs_dev_"))
        #expect(
            fakes.enrollment.recordedClaims == [
                FakeEnrollmentService.ClaimRequest(code: "enroll-123", displayName: "On-Call iPhone")
            ]
        )

        let pushRegistered = try await container.push.registerPushToken("aabbcc", environment: .sandbox)
        #expect(pushRegistered.isRegistered)
        #expect(pushRegistered.environment == .sandbox)
        #expect(
            fakes.push.recordedRegisterRequests == [
                FakePushRegistrationService.RegisterRequest(token: "aabbcc", environment: .sandbox)
            ]
        )
        let pushCleared = try await container.push.clearPushToken()
        #expect(!pushCleared.isRegistered)
        #expect(fakes.push.clearPushTokenCallCount == 1)

        await container.invalidateAllCaches()
        #expect(fakes.alerts.invalidateCacheCallCount == 1)
        #expect(fakes.system.invalidateCacheCallCount == 1)

        fakes.resetRecordedCalls()
        #expect(fakes.alerts.invalidateCacheCallCount == 0)
        #expect(fakes.enrollment.claimEnrollmentCallCount == 0)
        #expect(fakes.push.registerPushTokenCallCount == 0)
        #expect(fakes.push.clearPushTokenCallCount == 0)
    }

    @Test("FakeTraceService records and stubs fetchServiceGraph queries across populated and empty fixtures")
    func fakeTraceServiceRecordsAndStubsServiceGraph() async throws {
        let populated = try FakeTraceService.populated()
        let query = ServiceGraphQuery(project: "1", timeRange: .last1Hour, limit: 25)
        let graph = try await populated.fetchServiceGraph(query)
        #expect(graph.edges.count == 2)
        #expect(populated.fetchServiceGraphCallCount == 1)
        #expect(populated.recordedServiceGraphQueries == [query])

        let empty = try FakeTraceService.empty()
        #expect((try await empty.fetchServiceGraph(query)).edges.isEmpty)

        populated.resetRecordedCalls()
        #expect(populated.fetchServiceGraphCallCount == 0 && populated.recordedServiceGraphQueries.isEmpty)
    }

    @Test("All fakes support empty results")
    func emptyFakesReturnEmptyPayloads() async throws {
        let fakes = try FakeObserveServices.empty()
        let container = fakes.container

        let alerts = try await container.alerts.fetchAlerts()
        #expect(alerts.states.isEmpty)
        #expect(alerts.history.isEmpty)

        #expect(try await container.issues.fetchIssues().isEmpty)
        #expect(try await container.issues.downloadAttachment(eventID: "e", name: "a").data.isEmpty)

        let logs = try await container.logs.fetchLogs()
        #expect(logs.logs.isEmpty)
        #expect(!logs.hasMore)

        #expect(try await container.metrics.fetchMetricNames().isEmpty)
        #expect(try await container.metrics.fetchMetrics(MetricQuery(name: "x")).series.isEmpty)

        let trace = try await container.traces.fetchTrace(traceID: "0000")
        #expect(trace.allSpans.isEmpty)
        #expect(try await container.traces.fetchTransactions().isEmpty)

        #expect(try await container.sessions.fetchSessions().isEmpty)
        #expect(try await container.sessions.fetchFeedback().isEmpty)

        #expect(try await container.system.fetchProjects().isEmpty)
        #expect(try await container.system.fetchServerStats().partitions.isEmpty)
        #expect(try await container.dashboards.listDashboards().isEmpty)

        let emptyClaim = try await container.enrollment.claimEnrollment(code: "c", displayName: "d")
        #expect(emptyClaim.grants.isEmpty)
    }

    @Test("Every fake can throw every ObserveError case")
    func everyFakeThrowsEveryObserveError() async {
        for expectedError in Self.allObserveErrors {
            let container = FakeObserveServices.failing(with: expectedError).container
            await verifyCoreReadErrors(container: container, expectedError: expectedError)
            await verifyTraceSessionSystemAndEnrollmentErrors(container: container, expectedError: expectedError)
        }
    }

    @Test("Fakes support sequential queued responses for retry flows")
    func queuedResponsesSupportRetryFlows() async throws {
        let fake = try FakeAlertService.populated()
        fake.enqueueResponse(.failure(.serverError(statusCode: 503, message: "restarting")))
        fake.enqueueResponse(.success(try ObserveContractFixtures.emptyAlerts()))

        await #expect(throws: ObserveError.serverError(statusCode: 503, message: "restarting")) {
            _ = try await fake.fetchAlerts()
        }
        let empty = try await fake.fetchAlerts()
        #expect(empty.states.isEmpty)

        let populated = try await fake.fetchAlerts()
        #expect(populated.firingCount == 1)
        #expect(fake.fetchAlertsCallCount == 3)
    }

    @Test("Controllable suspension gate holds loading state and supports deterministic release and cancellation")
    func suspensionGateReleaseAndCancellation() async throws {
        let gate = FakeSuspensionGate()
        let fake = try FakeLogService.populated(delay: .gate(gate))

        let releasedTask = Task { try await fake.fetchLogs() }
        await gate.waitUntilArrivals(atLeast: 1)
        #expect(gate.waitingCount == 1)
        #expect(fake.fetchLogsCallCount == 1)

        gate.releaseNext()
        let page = try await releasedTask.value
        #expect(page.logs.count == 2)
        #expect(gate.waitingCount == 0)

        let cancelledTask = Task { try await fake.fetchLogs() }
        await gate.waitUntilArrivals(atLeast: 2)
        cancelledTask.cancel()

        await #expect(throws: ObserveError.cancelled) {
            _ = try await cancelledTask.value
        }
        #expect(gate.waitingCount == 0)
    }

    @Test("Timed FakeDelay suspends and maps task cancellation to ObserveError.cancelled")
    func timedDelayAndCancellation() async throws {
        let fake = try FakeMetricService.populated(delay: .duration(.milliseconds(5)))
        let names = try await fake.fetchMetricNames()
        #expect(!names.isEmpty)

        fake.setDelay(.duration(.seconds(30)))
        let slowTask = Task { try await fake.fetchMetricNames() }
        try await Task.sleep(for: .milliseconds(10))
        slowTask.cancel()

        await #expect(throws: ObserveError.cancelled) {
            _ = try await slowTask.value
        }
    }

    @Test("Rapid waitUntilArrivals followed immediately by releaseNext never loses a release")
    func suspensionGateRapidReleaseDoesNotStrandWaiters() async throws {
        let gate = FakeSuspensionGate()
        let fake = try FakeAlertService.populated(delay: .gate(gate))

        for iteration in 1...50 {
            let task = Task { try await fake.fetchAlerts() }
            await gate.waitUntilArrivals(atLeast: iteration)
            #expect(gate.waitingCount == 1)
            gate.releaseNext()
            let snapshot = try await task.value
            #expect(snapshot.firingCount == 1)
        }
        #expect(gate.waitingCount == 0)
        #expect(gate.totalArrivals == 50)
    }

    private func verifyCoreReadErrors(
        container: ObserveServiceContainer,
        expectedError: ObserveError
    ) async {
        await #expect(throws: expectedError) { _ = try await container.alerts.fetchAlerts() }
        await #expect(throws: expectedError) { _ = try await container.issues.fetchIssues() }
        await #expect(throws: expectedError) { _ = try await container.issues.fetchIssueDetail(groupID: "g1") }
        await #expect(throws: expectedError) {
            _ = try await container.issues.updateIssueStatus(groupID: "g1", status: .resolved)
        }
        await #expect(throws: expectedError) { _ = try await container.issues.fetchEvent(eventID: "e1") }
        await #expect(throws: expectedError) {
            _ = try await container.issues.downloadAttachment(eventID: "e1", name: "f.bin")
        }
        await #expect(throws: expectedError) { _ = try await container.logs.fetchLogs() }
        await #expect(throws: expectedError) { _ = try await container.metrics.fetchMetricNames() }
        await #expect(throws: expectedError) {
            _ = try await container.metrics.fetchMetrics(MetricQuery(name: "cpu"))
        }
    }

    private func verifyTraceSessionSystemAndEnrollmentErrors(
        container: ObserveServiceContainer,
        expectedError: ObserveError
    ) async {
        await #expect(throws: expectedError) { _ = try await container.traces.fetchTrace(traceID: "t1") }
        await #expect(throws: expectedError) { _ = try await container.traces.fetchTransactions() }
        await #expect(throws: expectedError) { _ = try await container.traces.fetchEvent(eventID: "e1") }
        await #expect(throws: expectedError) { _ = try await container.sessions.fetchSessions() }
        await #expect(throws: expectedError) { _ = try await container.sessions.fetchFeedback() }
        await #expect(throws: expectedError) { _ = try await container.system.fetchHealth() }
        await #expect(throws: expectedError) { _ = try await container.system.fetchReadiness() }
        await #expect(throws: expectedError) { _ = try await container.system.fetchServerStats() }
        await #expect(throws: expectedError) { _ = try await container.system.fetchProjects() }
        await #expect(throws: expectedError) {
            _ = try await container.enrollment.claimEnrollment(code: "c1", displayName: "Phone")
        }
    }
}

@Suite("Fake Dashboard Service")
struct FakeDashboardServiceTests {
    @Test("FakeDashboardService supports populated, empty, failing, recording, and invalidation flows")
    func fakeDashboardServiceEndToEnd() async throws {
        let fakes = try FakeObserveServices.populated()
        let container = fakes.container

        let summaries = try await container.dashboards.listDashboards()
        #expect(summaries.count == 2)
        #expect(fakes.dashboards.listDashboardsCallCount == 1)

        let record = try await container.dashboards.getDashboard(name: "checkout-health", expectedRevision: 3)
        #expect(record.name == "checkout-health")
        #expect(
            fakes.dashboards.recordedRecordRequests == [
                FakeDashboardService.RecordRequest(name: "checkout-health", expectedRevision: 3)
            ]
        )

        await container.invalidateAllCaches()
        #expect(fakes.dashboards.invalidateCacheCallCount == 1)

        fakes.resetRecordedCalls()
        #expect(fakes.dashboards.invalidateCacheCallCount == 0)
        #expect(fakes.dashboards.listDashboardsCallCount == 0)
        #expect(fakes.dashboards.getDashboardCallCount == 0)

        let emptyFakes = try FakeObserveServices.empty()
        #expect(try await emptyFakes.container.dashboards.listDashboards().isEmpty)

        let failing = FakeObserveServices.failing(with: .unauthorized(statusCode: 401, message: "revoked"))
        await #expect(throws: ObserveError.unauthorized(statusCode: 401, message: "revoked")) {
            _ = try await failing.container.dashboards.listDashboards()
        }
        await #expect(throws: ObserveError.unauthorized(statusCode: 401, message: "revoked")) {
            _ = try await failing.container.dashboards.getDashboard(name: "checkout-health", expectedRevision: 3)
        }
    }
}
