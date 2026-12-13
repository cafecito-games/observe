// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Service Graph Runtime Execution, Degradation & Stale Guards")
@MainActor
struct DashboardServiceGraphRuntimeTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Executes one aggregate request per unique scope with zero trace/transaction fetches and stale-while-refresh")
    func singleAggregateRequestZeroEagerTraceFetchesAndStaleRefresh() async throws {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        let fixture = try ObserveContractFixtures.populatedServiceGraph()
        let shouldFail = LockedTestBox(false)

        services.traces.setServiceGraphHandler { _ in
            if shouldFail.value {
                throw ObserveError.unreachable(message: "Temporary outage")
            }
            return fixture
        }

        let pos0 = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1)
        let document = makeBoard(
            widgets: [
                DashboardWidget(position: pos0, kind: .known(.serviceGraph), limit: nil),
                DashboardWidget(position: pos1, kind: .known(.serviceGraph), limit: 0),
            ]
        )
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)

        await store.refresh()
        #expect(services.traces.fetchServiceGraphCallCount == 1)
        #expect(services.traces.fetchTraceCallCount == 0)
        #expect(services.traces.fetchTracesCallCount == 0)
        #expect(services.traces.fetchTransactionsCallCount == 0)

        guard
            case .loaded(.serviceGraph(let loaded0)) = store.widgetState(at: pos0)?.loadState,
            case .loaded(.serviceGraph(let loaded1)) = store.widgetState(at: pos1)?.loadState
        else {
            Issue.record("Expected both deduplicated service_graph widgets to receive loaded ServiceGraph")
            return
        }
        #expect(loaded0 == fixture && loaded1 == fixture)

        // Stale-while-refresh preserves last-good graph on transient refresh failure.
        clock.advance(by: 30)
        shouldFail.value = true
        await store.refresh()
        guard case .executable(let staleExec) = store.widgetState(at: pos0),
            case .loaded(.serviceGraph(let retained)) = staleExec.loadState
        else {
            Issue.record("Expected stale-while-refresh to retain last-good service graph")
            return
        }
        #expect(retained == fixture && staleExec.refreshError == .unreachable(message: "Temporary outage"))

        shouldFail.value = false
        await store.manualRefresh()
        #expect(services.traces.invalidateCacheCallCount == 1)
        #expect(store.widgetState(at: pos0)?.executionState?.refreshError == nil)
    }

    @Test("Late response from earlier variable/project scope is discarded after scope change")
    func discardsLateResponseAfterScopeChange() async throws {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        let gate = FakeSuspensionGate()
        let firstGraph = Self.makeGraph(projectID: "proj-a", source: "api", target: "db-a")
        let secondGraph = Self.makeGraph(projectID: "proj-b", source: "api", target: "db-b")

        services.traces.setServiceGraphHandler { query in
            if query.project == "proj-a" {
                try await gate.wait()
                return firstGraph
            }
            return secondGraph
        }

        let pos = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let document = DashboardDocument(
            dashboard: "sg-var-switch",
            title: "Scope Switch",
            project: "$proj",
            range: "1h",
            variables: [
                DashboardVariable(name: "proj", values: ["proj-a", "proj-b"], defaultValue: "proj-a")
            ],
            sections: [
                DashboardSection(
                    id: "s",
                    title: "S",
                    rows: [
                        DashboardRow(
                            height: .tall, widgets: [DashboardWidget(position: pos, kind: .known(.serviceGraph))])
                    ]
                )
            ]
        )
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)

        let slowTask = Task { await store.refresh() }
        await gate.waitUntilArrivals(atLeast: 1)

        // Switch variable scope before the first request completes.
        store.setSelectedVariable("proj-b", for: "proj")
        gate.releaseAll()
        await slowTask.value
        await store.refresh()

        guard case .loaded(.serviceGraph(let active)) = store.widgetState(at: pos)?.loadState else {
            Issue.record("Expected active service graph for proj-b")
            return
        }
        #expect(active.projectID == "proj-b")
        #expect(active.edges.first?.target == "db-b")
    }

    @Test("Older server 404, 405, and 501 degrade to serverSupportRequired without failing siblings or re-enrolling")
    func olderServerUnsupportedStatusDegradesGracefully() async {
        let unsupportedErrors: [ObserveError] = [
            .notFound(message: "404 Not Found"),
            .badRequest(statusCode: 405, message: "405 Method Not Allowed"),
            .serverError(statusCode: 501, message: "501 Not Implemented"),
        ]

        for error in unsupportedErrors {
            await verifyUnsupportedFallback(error: error)
        }
    }

    @Test(
        "HTTP 403 renders access-denied failure without triggering re-enrollment while HTTP 401 triggers re-enrollment")
    func forbiddenDoesNotReenrollWhileUnauthorizedDoes() async {
        let pos = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let document = makeBoard(widgets: [DashboardWidget(position: pos, kind: .known(.serviceGraph))])

        let forbiddenServices = FakeObserveServices()
        forbiddenServices.traces.setServiceGraphResponse(.failure(.unauthorized(statusCode: 403, message: "Forbidden")))
        let forbiddenReenroll = LockedTestBox(false)
        let forbiddenStore = await makeStoreWithReenrollmentCallback(
            document: document,
            services: forbiddenServices,
            onReenroll: { forbiddenReenroll.value = true }
        )
        await forbiddenStore.refresh()
        #expect(!forbiddenReenroll.value && !forbiddenStore.isReenrollmentBlocked)
        guard case .failed(let forbiddenError) = forbiddenStore.widgetState(at: pos)?.loadState else {
            Issue.record("Expected failed load state for 403")
            return
        }
        #expect(forbiddenError.isForbidden && !forbiddenError.requiresReenrollment)

        let unauthServices = FakeObserveServices()
        unauthServices.traces.setServiceGraphResponse(.failure(.unauthorized(statusCode: 401, message: "Revoked")))
        let unauthReenroll = LockedTestBox(false)
        let unauthStore = await makeStoreWithReenrollmentCallback(
            document: document,
            services: unauthServices,
            onReenroll: { unauthReenroll.value = true }
        )
        await unauthStore.refresh()
        #expect(unauthReenroll.value && unauthStore.isReenrollmentBlocked)
    }
}

extension DashboardServiceGraphRuntimeTests {
    private func verifyUnsupportedFallback(error: ObserveError) async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        let reenrollTriggered = LockedTestBox(false)
        services.traces.setServiceGraphResponse(.failure(error))
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42, at: clock.now)
        }

        let posGraph = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let posStat = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 1)
        let document = makeBoard(
            widgets: [
                DashboardWidget(position: posGraph, kind: .known(.serviceGraph)),
                DashboardWidget(position: posStat, kind: .known(.stat), metric: "http.requests"),
            ]
        )
        let store = await makeStoreWithReenrollmentCallback(
            document: document,
            services: services,
            clock: clock,
            onReenroll: { reenrollTriggered.value = true }
        )

        await store.refresh()
        #expect(store.widgetState(at: posGraph) == .placeholder(.serverSupportRequired(.serviceGraph)))
        #expect(store.widgetState(at: posStat)?.loadState?.isLoaded == true)
        #expect(store.refreshError == nil && !store.isReenrollmentBlocked && !reenrollTriggered.value)

        let card = DashboardWidgetCardPresentation.make(
            widget: document.sections[0].rows[0].widgets[0],
            runtimeState: store.widgetState(at: posGraph),
            hasConcreteRenderer: true
        )
        #expect(card.phase == .serverSupportRequired(.serviceGraph) && !card.canRetry)
        #expect(card.placeholderCopy?.title == "Needs server support")
        #expect(card.placeholderCopy?.message.contains("/v1/traces/service-graph") == true)
    }

    private func makeStoreWithReenrollmentCallback(
        document: DashboardDocument,
        services: FakeObserveServices,
        clock: DashboardTestClock = DashboardTestClock(baseNow),
        onReenroll: @escaping @Sendable () -> Void
    ) async -> DashboardStore {
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(document: document, updatedAt: clock.now)
        let catalog = await DashboardRuntimeTestFixtures.makePublishedCatalog(
            records: [record],
            services: services,
            now: clock.now
        )
        return DashboardStore(
            boardID: DashboardCatalogID(source: .published, stableID: document.dashboard),
            catalogStore: catalog,
            services: services.container,
            refreshPolicy: .manualOnly,
            now: { clock.now },
            onReenrollmentRequired: { _ in onReenroll() }
        )
    }

    private func makeBoard(widgets: [DashboardWidget]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "sg-runtime",
            title: "Service Graph Runtime",
            project: "checkout-api",
            range: "1h",
            sections: [
                DashboardSection(
                    id: "s",
                    title: "S",
                    rows: [DashboardRow(height: .tall, widgets: widgets)]
                )
            ]
        )
    }

    private static func makeGraph(projectID: String, source: String, target: String) -> ServiceGraph {
        ServiceGraph(
            projectID: projectID,
            from: baseNow.addingTimeInterval(-60),
            to: baseNow,
            edges: [
                ServiceGraphEdge(
                    source: source,
                    target: target,
                    calls: 5,
                    callsPerSecond: 5.0 / 60.0,
                    errors: 0,
                    unknownOutcomes: 0,
                    errorFraction: 0,
                    missingDurations: 0,
                    p95Milliseconds: 25,
                    examples: [ServiceGraphExample(projectID: projectID, traceID: "trace-1")],
                    examplesTruncated: false
                )
            ],
            samplingUnknown: true,
            truncated: false,
            coverage: ServiceGraphCoverage(
                scannedSpans: 10,
                duplicates: 0,
                invalidSpans: 0,
                ambiguousSpans: 0,
                orphans: 0,
                ambiguousParents: 0,
                missingService: 0,
                sameService: 0,
                scanTruncated: false,
                edgesTruncated: false
            )
        )
    }
}
