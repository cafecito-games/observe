// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Architecture Diagram Planner & Live Runtime")
@MainActor
struct ArchitectureDiagramRuntimeTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_274_400)  // 2025-12-09T10:00:00Z

    private static let epicArchitectureMermaid = """
        architecture-beta
          group prod(cloud)[Production]
          service api(server)[API] in prod
          service db(database)[Orders] in prod
          api:R -- L:db

        """

    private struct InvalidArchitectureCase {
        let label: String
        let source: String
        let bindings: [DashboardDiagramBinding]
    }

    @Test("Static architecture diagram plans to noRequest with zero telemetry queries")
    func staticArchitecturePlansToNoRequest() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "deployment", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Deployment topology",
            mermaid: Self.epicArchitectureMermaid
        )
        let plan = DashboardQueryPlanner.compile(document: Self.makeDocument(widgets: [widget]), now: Self.baseNow)
        #expect(plan.requests.isEmpty)
        let widgetPlan = try #require(plan.widgetPlan(at: widget.position))
        #expect(widgetPlan.state == .noRequest)
    }

    @Test("Bound architecture diagram deduplicates shared queries and coalesces formula bindings")
    func boundArchitectureDeduplicatesAndCoalesces() throws {
        let diagram = Self.makeBoundArchitectureWidget(includeGroupFormula: true)
        let siblingCPUStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "deployment", rowIndex: 0, widgetIndex: 1),
            kind: .known(.stat),
            title: "API CPU",
            query: "api_cpu",
            unit: "%"
        )
        let siblingErrorStat = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "deployment", rowIndex: 0, widgetIndex: 2),
            kind: .known(.stat),
            title: "Prod error rate",
            formula: "prod_error_rate",
            unit: "%"
        )

        let plan = DashboardQueryPlanner.compile(
            document: Self.makeDocument(widgets: [diagram, siblingCPUStat, siblingErrorStat]),
            now: Self.baseNow
        )

        #expect(plan.requests.count == 4)
        let cpuRequests = plan.requests.filter {
            if case .metric(let req) = $0 { return req.name == "service.cpu.utilization" }
            return false
        }
        #expect(cpuRequests.count == 1)
        let cpuKey = try #require(cpuRequests.first)
        #expect(plan.dependentsByRequest[cpuKey] == [diagram.position, siblingCPUStat.position])

        let batchRequests = plan.requests.compactMap { req -> CanonicalMetricBatchRequest? in
            if case .metricBatch(let batch) = req { return batch }
            return nil
        }
        #expect(batchRequests.count == 1)
        #expect(batchRequests[0].queries.map(\.name) == ["prod_errors", "prod_total"])
    }

    @Test("Fails closed on invalid architecture syntax, ambiguous connections, junctions, and bad selectors")
    func failsClosedOnInvalidArchitectureDiagrams() throws {
        for testCase in Self.invalidArchitectureCases() {
            let widget = DashboardWidget(
                position: DashboardWidgetPosition(sectionID: "deployment", rowIndex: 0, widgetIndex: 0),
                kind: .known(.diagram),
                mermaid: testCase.source,
                bindings: testCase.bindings
            )
            let plan = DashboardQueryPlanner.compile(document: Self.makeDocument(widgets: [widget]), now: Self.baseNow)
            let state = try #require(plan.widgetPlan(at: widget.position)?.state)
            guard case .failed = state else {
                Issue.record("Expected .failed for '\(testCase.label)', got \(state)")
                continue
            }
            #expect(plan.requests.isEmpty, "Failed architecture diagram '\(testCase.label)' must issue zero requests")
        }
    }

    @Test("Stale refresh on db isolates staleness to db only and clears on variable scope switch")
    func staleIsolationOnDBAndScopeSwitchClear() async throws {
        let services = FakeObserveServices()
        let failDBPool = LockedTestBox(false)
        Self.installArchitectureMetricHandler(on: services, failDBPool: failDBPool)

        let diagram = Self.makeBoundArchitectureWidget(includeGroupFormula: false)
        let document = Self.makeDocument(widgets: [diagram])
        let clock = DashboardTestClock(Self.baseNow)
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = diagram.position

        store.onAppear()
        let initialData = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(Self.epicArchitectureMermaid)
        let initialOverlay = DashboardDiagramOverlayModel.build(document: parsed, readings: initialData.readings)
        try Self.assertInitialOverlay(initialOverlay)

        failDBPool.value = true
        clock.advance(by: 300)
        await store.refresh()

        let partialData = try Self.loadedDiagramData(store: store, at: position)
        let partialOverlay = DashboardDiagramOverlayModel.build(document: parsed, readings: partialData.readings)
        try Self.assertStaleDBIsolation(partialOverlay)

        store.setSelectedVariable("staging", for: "env")
        await DashboardRuntimeTestFixtures.waitUntil {
            guard let data = try? Self.loadedDiagramData(store: store, at: position),
                case .executable(let exec) = store.widgetState(at: position),
                !exec.isRefreshing
            else { return false }
            if case .failed = data.readings[1].status { return true }
            return false
        }
        let stagingData = try Self.loadedDiagramData(store: store, at: position)
        guard case .failed = stagingData.readings[1].status else {
            Issue.record("Expected db binding to clear stale cache to .failed on scope change")
            return
        }
    }
}

extension ArchitectureDiagramRuntimeTests {
    private static func assertInitialOverlay(_ overlay: DashboardDiagramOverlayModel) throws {
        let apiInitial = try #require(overlay.overlaysByTarget["api"])
        let dbInitial = try #require(overlay.overlaysByTarget["db"])
        let connInitial = try #require(overlay.overlaysByTarget["api:R--L:db"])
        #expect(apiInitial.worstKnownSeverity == .warning)
        #expect(dbInitial.worstKnownSeverity == .healthy)
        #expect(connInitial.worstKnownSeverity == .neutral)
        #expect(apiInitial.accessibleStatusText.hasPrefix("Service API: CPU "))
        #expect(dbInitial.accessibleStatusText.hasPrefix("Service Orders: Pool "))
        #expect(connInitial.accessibleStatusText.hasPrefix("Connection API to Orders: QPS "))
    }

    private static func assertStaleDBIsolation(_ overlay: DashboardDiagramOverlayModel) throws {
        let apiFresh = try #require(overlay.overlaysByTarget["api"])
        let dbStale = try #require(overlay.overlaysByTarget["db"])
        let connFresh = try #require(overlay.overlaysByTarget["api:R--L:db"])

        #expect(!apiFresh.hasStaleData)
        #expect(apiFresh.worstKnownSeverity == .warning)
        #expect(!connFresh.hasStaleData)
        #expect(dbStale.hasStaleData)
        #expect(dbStale.readings[0].status.lastSucceededAt == Self.baseNow)
        #expect(apiFresh.readings[0].status.lastSucceededAt == Self.baseNow.addingTimeInterval(300))
        #expect(dbStale.primaryPillText.contains("Stale"))
        #expect(dbStale.accessibleStatusText.contains("as of 10:00:00 UTC"))

        let dbVisual = ArchitectureDiagramVisualStyle.targetState(for: "db", in: overlay)
        #expect(dbVisual == .bound(effectiveSeverity: .neutral, isStaleOrUnknownOnly: true))
        let apiVisual = ArchitectureDiagramVisualStyle.targetState(for: "api", in: overlay)
        #expect(apiVisual == .bound(effectiveSeverity: .warning, isStaleOrUnknownOnly: false))
    }

    private static func installArchitectureMetricHandler(
        on services: FakeObserveServices,
        failDBPool: LockedTestBox<Bool>
    ) {
        services.metrics.setMetricQueryHandler { query in
            switch query.name {
            case "service.cpu.utilization":
                let value = query.whereFilters["env"] == "staging" ? 30.0 : 82.0
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .avg, value: value)
            case "db.pool.utilization":
                if failDBPool.value {
                    throw ObserveError.transport(message: "db pool collector timeout")
                }
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .avg, value: 45.0)
            default:
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .rate, value: 120.0)
            }
        }
    }

    private static func makeBoundArchitectureWidget(includeGroupFormula: Bool) -> DashboardWidget {
        var bindings: [DashboardDiagramBinding] = [
            DashboardDiagramBinding(
                target: "api",
                label: "CPU",
                query: "api_cpu",
                unit: "%",
                warnAbove: 70,
                criticalAbove: 90
            ),
            DashboardDiagramBinding(
                target: "db",
                label: "Pool",
                query: "db_pool_util",
                unit: "%",
                warnAbove: 75,
                criticalAbove: 90
            ),
            DashboardDiagramBinding(target: "api:R--L:db", label: "QPS", query: "api_db_rps", unit: "req/s"),
        ]
        if includeGroupFormula {
            bindings.append(
                DashboardDiagramBinding(
                    target: "prod",
                    label: "Err",
                    formula: "prod_error_rate",
                    unit: "%",
                    warnAbove: 1,
                    criticalAbove: 5
                )
            )
        }
        return DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "deployment", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Orders deployment",
            mermaid: Self.epicArchitectureMermaid,
            bindings: bindings
        )
    }

    private static func invalidArchitectureCases() -> [InvalidArchitectureCase] {
        let parallelSource =
            "architecture-beta\n  service api(server)[API]\n  service db(database)[Orders]\n"
            + "  api:R -- L:db\n  api:R --> L:db\n"
        return [
            InvalidArchitectureCase(
                label: "unknown parent group",
                source: "architecture-beta\n  service api(server)[API] in missing\n",
                bindings: []
            ),
            InvalidArchitectureCase(
                label: "invalid port",
                source:
                    "architecture-beta\n  service api(server)[API]\n  service db(database)[Orders]\n  api:X -- L:db\n",
                bindings: []
            ),
            InvalidArchitectureCase(
                label: "external icon URL",
                source: "architecture-beta\n  service api(https://example.com/icon.svg)[API]\n",
                bindings: []
            ),
            InvalidArchitectureCase(
                label: "ambiguous connection binding",
                source: parallelSource,
                bindings: [DashboardDiagramBinding(target: "api:R--L:db", query: "api_db_rps")]
            ),
            InvalidArchitectureCase(
                label: "junction binding",
                source: "architecture-beta\n  service api(server)[API]\n  junction split\n  api:R -- L:split\n",
                bindings: [DashboardDiagramBinding(target: "split", query: "api_cpu")]
            ),
            InvalidArchitectureCase(
                label: "reversed connection selector",
                source: Self.epicArchitectureMermaid,
                bindings: [DashboardDiagramBinding(target: "db:L--R:api", query: "api_db_rps")]
            ),
            InvalidArchitectureCase(
                label: "whitespace-padded connection selector",
                source: Self.epicArchitectureMermaid,
                bindings: [DashboardDiagramBinding(target: "api:R -- L:db", query: "api_db_rps")]
            ),
        ]
    }

    private static func makeDocument(widgets: [DashboardWidget]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "prod-architecture",
            title: "Production architecture",
            project: "orders-api",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "api_cpu": DashboardNamedQuery(
                    metric: "service.cpu.utilization",
                    whereFilters: ["env": "$env", "service": "api"],
                    aggregation: .avg
                ),
                "db_pool_util": DashboardNamedQuery(
                    metric: "db.pool.utilization",
                    whereFilters: ["env": "$env", "service": "orders-db"],
                    aggregation: .avg
                ),
                "api_db_rps": DashboardNamedQuery(
                    metric: "db.queries.total",
                    whereFilters: ["env": "$env", "service": "api"],
                    aggregation: .rate
                ),
                "prod_errors": DashboardNamedQuery(
                    metric: "http.requests.errors",
                    whereFilters: ["env": "$env"],
                    aggregation: .sum
                ),
                "prod_total": DashboardNamedQuery(
                    metric: "http.requests.total",
                    whereFilters: ["env": "$env"],
                    aggregation: .sum
                ),
            ],
            formulas: ["prod_error_rate": "prod_errors / prod_total * 100"],
            sections: [
                DashboardSection(
                    id: "deployment",
                    title: "Production deployment",
                    rows: [DashboardRow(height: .tall, widgets: widgets)]
                )
            ]
        )
    }

    private static func waitForDiagramData(
        store: DashboardStore,
        at position: DashboardWidgetPosition
    ) async throws -> DashboardDiagramData {
        await DashboardRuntimeTestFixtures.waitUntil {
            guard case .executable(let exec) = store.widgetState(at: position),
                case .loaded(.diagram) = exec.loadState,
                !exec.isRefreshing
            else { return false }
            return true
        }
        return try loadedDiagramData(store: store, at: position)
    }

    private static func loadedDiagramData(
        store: DashboardStore,
        at position: DashboardWidgetPosition
    ) throws -> DashboardDiagramData {
        guard case .executable(let exec) = store.widgetState(at: position),
            case .loaded(.diagram(let data)) = exec.loadState
        else {
            throw ObserveError.transport(message: "Expected loaded diagram data")
        }
        return data
    }
}
