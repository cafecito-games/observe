// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@MainActor
internal struct PopulatedLogsVisualFixture {
    let harness: ShellTestHarness
    let context: ObserveShellContext
    let logStore: LogTailStore

    func cleanup() {
        logStore.stop()
        harness.cleanup()
    }
}

@MainActor
internal struct PopulatedIssuesVisualFixture {
    let harness: ShellTestHarness
    let context: ObserveShellContext
    let issueStore: IssueStore
}

@MainActor
internal struct PopulatedTraceVisualFixture {
    let harness: ShellTestHarness
    let context: ObserveShellContext
    let traceStore: TraceStore
    let traceID: String
}

@MainActor
internal struct IPadShellVisualFixture {
    let harness: ShellTestHarness
    let shellStore: ObserveAppShellStore
}

internal struct VisualIssueTemplate: Sendable {
    let groupID: String
    let projectID: String
    let level: EventLevel
    let title: String
    let culprit: String
    let service: String
    let firstSeenAgo: TimeInterval
    let lastSeenAgo: TimeInterval
    let eventCount: Int64
    let release: String
}

internal struct VisualLogTemplate: Sendable {
    let offsetSeconds: TimeInterval
    let level: LogLevel
    let service: String
    let body: String
    let attributes: [String: JSONValue]
}

internal struct VisualSpanTemplate: Sendable {
    let spanID: String
    let parentSpanID: String
    let operation: String
    let description: String
    let status: SpanStatus
    let startMs: Double
    let endMs: Double
    let service: String
    let attributes: [String: JSONValue]
}

@MainActor
internal enum MacOSVisualVerificationFixtures {
    nonisolated static let fixedNow = Date(timeIntervalSince1970: 1_765_200_000)

    static func makeMacHeroBoard() -> ShowcaseBoard {
        let baseBoard = ShowcaseHeroBoard.makeBoard()
        return ShowcaseBoard(
            slug: baseBoard.slug,
            eyebrow: "Observe for macOS · Live Production Board",
            title: baseBoard.title,
            subtitle: baseBoard.subtitle,
            badgeText: baseBoard.badgeText,
            queries: baseBoard.document.queries,
            rows: baseBoard.rows
        )
    }

    static func makePopulatedLogsFixture() async throws -> PopulatedLogsVisualFixture {
        let harness = try ShellTestHarness()
        let records = makeRichLogsFixture()
        let page = LogPage(logs: records, nextCursor: nil, hasMore: false)
        let facets = try ObserveContractFixtures.populatedLogFacets()
        harness.sessionFactory.setSessionConfigurator { _, fakes in
            fakes.logs.setResponse(.success(page))
            fakes.logs.setFacetsResponse(.success(facets))
        }
        try enrollProductionServer(in: harness)
        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())

        let savedStore = InMemorySavedLogFilterStore(
            initialRecords: makeSavedLogFilterRecords(serverID: context.activeServer.id)
        )
        let logStore = LogTailStore(
            logService: context.services.logs,
            initialFilter: LogFilterState(timeRange: .last1Hour),
            isScoped: false,
            serverID: context.activeServer.id,
            savedFilterStore: savedStore,
            now: { fixedNow }
        )
        logStore.loadSavedFilters()
        logStore.entries = records.enumerated().map { index, record in
            LogEntry(id: "log-\(index)", record: record, arrivalSequence: UInt64(index + 1))
        }
        logStore.loadState = .loaded(records)
        logStore.streamState = .connected
        logStore.lastUpdatedAt = fixedNow
        return PopulatedLogsVisualFixture(harness: harness, context: context, logStore: logStore)
    }

    static func makePopulatedIssuesFixture() async throws -> PopulatedIssuesVisualFixture {
        let harness = try ShellTestHarness()
        let issues = makeRichIssuesFixture()
        harness.sessionFactory.setSessionConfigurator { _, fakes in
            fakes.issues.setIssuesResponse(.success(issues))
        }
        try enrollProductionServer(in: harness)
        let shellStore = harness.makeShellStore()
        shellStore.setSelectedTimeRange(.last24Hours)
        let context = try #require(shellStore.makeShellContext())

        let issueStore = IssueStore(
            issueService: context.services.issues,
            initialQuery: IssueListQuery(search: "timeout", timeRange: .last24Hours),
            serverURL: context.activeServer.baseURL,
            now: { fixedNow }
        )
        await issueStore.loadIfNeeded()
        populateSparklines(for: issues, on: issueStore)
        return PopulatedIssuesVisualFixture(harness: harness, context: context, issueStore: issueStore)
    }

    static func makePopulatedTraceFixture() async throws -> PopulatedTraceVisualFixture {
        let harness = try ShellTestHarness()
        let bundle = makeRichTraceFixture()
        harness.sessionFactory.setSessionConfigurator { _, fakes in
            fakes.traces.setTraceResponse(.success(bundle))
        }
        try enrollProductionServer(in: harness)
        let shellStore = harness.makeShellStore()
        let context = try #require(shellStore.makeShellContext())

        let traceStore = TraceStore(
            traceID: bundle.traceID,
            timeRange: .last1Hour,
            traceService: context.services.traces,
            serverURL: context.activeServer.baseURL
        )
        await traceStore.loadIfNeeded()
        if let errorSpan = traceStore.waterfall?.rows.first(where: { $0.isError }) {
            traceStore.selectSpan(errorSpan.spanID)
        }
        return PopulatedTraceVisualFixture(
            harness: harness,
            context: context,
            traceStore: traceStore,
            traceID: bundle.traceID
        )
    }

    static func makeIPadShellFixture() async throws -> IPadShellVisualFixture {
        let harness = try ShellTestHarness()
        let alerts = try ObserveContractFixtures.populatedAlerts()
        let issues = try ObserveContractFixtures.populatedIssues()
        let metrics = try ObserveContractFixtures.populatedMetricQueryResult()
        let batch = try ObserveContractFixtures.populatedBatchMetricsResult()
        let summaries = try ObserveContractFixtures.populatedDashboardSummaries()
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        harness.sessionFactory.setSessionConfigurator { _, fakes in
            fakes.dashboards.setListResponse(.success(summaries))
            fakes.dashboards.setRecordResponse(.success(record))
            fakes.alerts.setResponse(.success(alerts))
            fakes.issues.setIssuesResponse(.success(issues))
            fakes.metrics.setMetricQueryHandler { _ in metrics }
            fakes.metrics.setBatchMetricsHandler { _ in batch }
        }
        try enrollProductionServer(in: harness)
        let shellStore = harness.makeShellStore()
        shellStore.router.selectedTab = .dashboards
        if let session = shellStore.dashboardSession {
            await session.refreshCatalog()
            if let firstID = session.catalogStore.entries.first?.id {
                shellStore.router.selectDashboard(firstID)
                let boardStore = session.boardStore(for: firstID)
                boardStore.onAppear()
                await boardStore.refresh()
            }
        }
        return IPadShellVisualFixture(harness: harness, shellStore: shellStore)
    }

    private static func enrollProductionServer(in harness: ShellTestHarness) throws {
        _ = try harness.enrollServer(
            displayName: "prod",
            url: ShellTestHarness.prodURL,
            token: "obs_dev_prod_token_1111111111",
            fingerprintHex: EnrollmentTestFixtures.prodFingerprintHex
        )
    }

    private static func populateSparklines(for issues: [IssueGroup], on issueStore: IssueStore) {
        let start = fixedNow.addingTimeInterval(-24 * 3_600)
        for (index, issue) in issues.enumerated() {
            let points = (0..<24).map { hour in
                ObserveChartPoint(
                    timestamp: start.addingTimeInterval(Double(hour) * 3_600),
                    value: Double(max(1, ((index + 3) * ((hour + index) % 7 + 1)) % 23))
                )
            }
            let total = points.reduce(0) { $0 + Int($1.value) }
            let series = IssueSparklineSeries(
                points: points,
                timeRange: start...fixedNow,
                totalEventsIn24Hours: total
            )
            issueStore.sparklines[issue.groupID] = .loaded(series)
        }
    }

    private static func makeSavedLogFilterRecords(serverID: String) -> [SavedLogFilterRecord] {
        [
            SavedLogFilterRecord(
                id: "saved-checkout-5xx",
                serverID: serverID,
                title: "Checkout 5xx Errors",
                snapshot: SavedLogFilterSnapshot(
                    queryText: "status=5",
                    levels: [.error, .fatal],
                    timeRange: .last1Hour,
                    predicates: [.matches(.promoted(.service), "checkout-*")]
                ),
                createdAt: fixedNow,
                updatedAt: fixedNow
            ),
            SavedLogFilterRecord(
                id: "saved-payments-timeout",
                serverID: serverID,
                title: "Payments Timeouts (15m)",
                snapshot: SavedLogFilterSnapshot(
                    queryText: "timeout",
                    levels: [.warn, .error],
                    timeRange: .last15Minutes,
                    predicates: [
                        .equals(.promoted(.service), "payments-api"),
                        .isNot(.attribute("region"), "staging"),
                    ]
                ),
                createdAt: fixedNow,
                updatedAt: fixedNow
            ),
            SavedLogFilterRecord(
                id: "saved-auth-revocations",
                serverID: serverID,
                title: "Auth Token Revocations",
                snapshot: SavedLogFilterSnapshot(
                    queryText: "revoked",
                    levels: [.warn],
                    timeRange: .last24Hours,
                    predicates: [.equals(.promoted(.service), "auth-gateway")]
                ),
                createdAt: fixedNow,
                updatedAt: fixedNow
            ),
        ]
    }
}
