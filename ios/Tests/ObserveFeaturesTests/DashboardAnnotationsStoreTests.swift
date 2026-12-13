// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Annotations — Store Isolation, Replay Idempotency & Stale Generation Discard")
struct DashboardAnnotationsStoreTests {
    private nonisolated static let now = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Annotation failure leaves primary metric lines loaded while marking annotation source failed")
    func annotationFailureIsolatesFromPrimarySeriesAndSupportsTruncatedPage() async throws {
        let services = FakeObserveServices()
        let pos0 = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1)

        Self.configurePartialFailureHandlers(on: services)
        let doc = Self.makePartialFailureBoard(pos0: pos0, pos1: pos1)
        let store = await DashboardStoreTestBoards.makeStore(for: doc, services: services)
        await store.refresh()

        #expect(services.logs.fetchLogsCallCount == 2)
        let execState = try #require(store.widgetState(at: pos0)?.executionState)
        #expect(execState.isLoaded)
        #expect(execState.effectiveError == nil)
        #expect(execState.annotationResults.count == 2)

        let window = Self.now.addingTimeInterval(-3_600)...Self.now
        let overlay = TimeSeriesAnnotationBuilder.build(
            from: execState.annotationResults,
            window: window,
            isCompactLayout: false
        )
        #expect(overlay.events.count == 1)
        #expect(overlay.unavailableLabels == ["Incidents"])
        #expect(overlay.isTruncated)

        await store.refresh()
        let refreshedExec = try #require(store.widgetState(at: pos0)?.executionState)
        let refreshedOverlay = TimeSeriesAnnotationBuilder.build(
            from: refreshedExec.annotationResults,
            window: window,
            isCompactLayout: false
        )
        #expect(refreshedOverlay.events == overlay.events)
        #expect(refreshedOverlay.clusters == overlay.clusters)
    }

    @Test("Late annotation responses from superseded refresh generations are discarded")
    func discardsLateAnnotationResponseFromSupersededGeneration() async throws {
        let services = FakeObserveServices()
        let firstRefreshGate = FakeSuspensionGate()
        let pos = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)

        Self.configureGenerationRaceHandlers(on: services, gate: firstRefreshGate)
        let doc = DashboardAnnotationsPlanningTests.makeAnnotatedDocument(
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            widgets: [
                DashboardWidget(
                    position: pos,
                    kind: .known(.timeseries),
                    query: "latency",
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
                )
            ]
        )

        let store = await DashboardStoreTestBoards.makeStore(for: doc, services: services)
        let firstTask = Task { await store.refresh() }
        await firstRefreshGate.waitUntilArrivals(atLeast: 1)

        store.setSelectedVariable("staging", for: "env")
        await store.refresh()
        firstRefreshGate.releaseAll()
        await firstTask.value

        let execState = try #require(store.widgetState(at: pos)?.executionState)
        #expect(execState.annotationResults.count == 1)
        if case .loaded(let page) = execState.annotationResults[0].state {
            #expect(page.logs.map(\.release) == ["fresh-staging-release"])
        } else {
            Issue.record("Expected fresh staging annotation page")
        }
    }

    private static func configurePartialFailureHandlers(on services: FakeObserveServices) {
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42)
        }
        services.logs.setHandler { query in
            if query.attributes["event_type"] == "incident" {
                throw ObserveError.serverError(statusCode: 503, message: "logs unavailable")
            }
            return LogPage(
                logs: [
                    LogRecord(
                        recordID: 101,
                        timestamp: now.addingTimeInterval(-600),
                        projectID: "prod-api",
                        level: .info,
                        severity: 9,
                        service: "api",
                        release: "v2.4.0",
                        body: "Deployed v2.4.0",
                        attributes: ["event_type": .string("deployment")]
                    )
                ],
                hasMore: true
            )
        }
    }

    @Test("Preserves annotations alongside timeseries compare baseline overlays and degraded baselines")
    func preservesAnnotationsAlongsideCompareBaselineOverlay() async throws {
        let position = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let document = DashboardAnnotationsPlanningTests.makeAnnotatedDocument(
            queries: [
                "latency": DashboardNamedQuery(source: .metrics, metric: "http.server.duration", aggregation: .p99),
                "deploys": DashboardNamedQuery(source: .logs, whereFilters: ["event_type": "deployment"]),
            ],
            widgets: [
                DashboardWidget(
                    position: position,
                    kind: .known(.timeseries),
                    title: "Latency",
                    query: "latency",
                    compare: .previousWindow,
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
                )
            ]
        )
        let clock = DashboardTestClock(Self.now)
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            if case .absolute(_, let end) = query.timeRange, end < Self.now.addingTimeInterval(-60) {
                throw ObserveError.serverError(statusCode: 503, message: "baseline unavailable")
            }
            return DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42, at: Self.now)
        }
        services.logs.setHandler { _ in
            LogPage(
                logs: [
                    LogRecord(
                        recordID: 99, timestamp: Self.now.addingTimeInterval(-300), projectID: "prod-api",
                        level: .info, severity: 9, release: "v4.0.0", body: "deploy"
                    )
                ],
                hasMore: false
            )
        }
        let store = await DashboardStoreTestBoards.makeStore(for: document, services: services, clock: clock)
        await store.refresh()
        let execState = try #require(store.widgetState(at: position)?.executionState)
        #expect(execState.isLoaded)
        #expect(execState.baselineError != nil)
        #expect(execState.annotationResults.count == 1)
        if case .loaded(let page) = execState.annotationResults[0].state {
            #expect(page.logs.first?.release == "v4.0.0")
        } else {
            Issue.record("Expected loaded annotation page alongside degraded baseline")
        }
    }

    private static func makePartialFailureBoard(
        pos0: DashboardWidgetPosition,
        pos1: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardAnnotationsPlanningTests.makeAnnotatedDocument(
            queries: [
                "latency": DashboardNamedQuery(source: .metrics, metric: "http.server.duration", aggregation: .p99),
                "deploys": DashboardNamedQuery(source: .logs, whereFilters: ["event_type": "deployment"]),
                "incidents": DashboardNamedQuery(source: .logs, whereFilters: ["event_type": "incident"]),
            ],
            widgets: [
                DashboardWidget(
                    position: pos0,
                    kind: .known(.timeseries),
                    title: "Latency",
                    query: "latency",
                    annotations: [
                        DashboardWidgetAnnotation(query: "deploys", kind: .deployment),
                        DashboardWidgetAnnotation(query: "incidents", kind: .incident),
                    ]
                ),
                DashboardWidget(
                    position: pos1,
                    kind: .known(.timeseries),
                    title: "Latency Copy",
                    query: "latency",
                    annotations: [DashboardWidgetAnnotation(query: "deploys", kind: .deployment)]
                ),
            ]
        )
    }

    private static func configureGenerationRaceHandlers(
        on services: FakeObserveServices,
        gate: FakeSuspensionGate
    ) {
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 15)
        }
        services.logs.setHandler { query in
            if query.environment == "prod" {
                try await gate.wait()
                return LogPage(
                    logs: [
                        LogRecord(
                            recordID: 1,
                            timestamp: now.addingTimeInterval(-120),
                            projectID: "prod-api",
                            level: .info,
                            severity: 9,
                            release: "stale-prod-release",
                            body: "stale"
                        )
                    ],
                    hasMore: false
                )
            }
            return LogPage(
                logs: [
                    LogRecord(
                        recordID: 2,
                        timestamp: now.addingTimeInterval(-60),
                        projectID: "prod-api",
                        level: .info,
                        severity: 9,
                        release: "fresh-staging-release",
                        body: "fresh"
                    )
                ],
                hasMore: false
            )
        }
    }
}
