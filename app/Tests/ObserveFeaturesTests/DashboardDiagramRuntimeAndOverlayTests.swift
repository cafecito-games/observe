// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Diagram Store & Overlay States")
@MainActor
struct DashboardDiagramRuntimeAndOverlayTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Checkout path scenario highlights warning on api only, 80 req/s on orders edge, db unbound")
    func checkoutPathScenarioHighlightsExpectedTargets() async throws {
        let services = FakeObserveServices()
        let document = Self.makeCheckoutDiagramDocument()
        let clock = DashboardTestClock(Self.baseNow)
        let failLatency = LockedTestBox(false)
        Self.installCheckoutMetricHandler(on: services, failLatency: failLatency)

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "topology", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        let diagramData = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))
        let overlay = DashboardDiagramOverlayModel.build(document: parsed, readings: diagramData.readings)

        let apiOverlay = try #require(overlay.overlaysByTarget["api"])
        let ordersOverlay = try #require(overlay.overlaysByTarget["orders"])
        #expect(overlay.overlaysByTarget["db"] == nil)
        #expect(apiOverlay.worstKnownSeverity == .warning)
        #expect(apiOverlay.primaryPillText == "420ms")
        #expect(apiOverlay.accessibleStatusText == "Checkout API: 420ms (Warning)")
        #expect(ordersOverlay.worstKnownSeverity == .neutral)
        #expect(ordersOverlay.primaryPillText == "80/s")
        #expect(overlay.worstKnownSeverity == .warning)
        #expect(!overlay.hasPartialData)
    }

    @Test("Partial failure preserves stale value on failed binding only and clears on variable change")
    func partialRefreshStaleAndVariableScopeClear() async throws {
        let services = FakeObserveServices()
        let document = Self.makeCheckoutDiagramDocument()
        let clock = DashboardTestClock(Self.baseNow)
        let failLatency = LockedTestBox(false)
        Self.installCheckoutMetricHandler(on: services, failLatency: failLatency)

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "topology", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        _ = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))

        failLatency.value = true
        clock.advance(by: 30)
        await store.refresh()

        let partialData = try Self.loadedDiagramData(store: store, at: position)
        let partialOverlay = DashboardDiagramOverlayModel.build(document: parsed, readings: partialData.readings)
        let staleAPI = try #require(partialOverlay.overlaysByTarget["api"])
        let freshOrders = try #require(partialOverlay.overlaysByTarget["orders"])
        #expect(staleAPI.hasStaleData)
        #expect(staleAPI.primaryPillText.hasPrefix("Stale (420ms · "))
        #expect(!freshOrders.hasStaleData)
        #expect(freshOrders.primaryPillText == "80/s")
        #expect(partialOverlay.hasPartialData)

        store.setSelectedVariable("staging", for: "env")
        await DashboardRuntimeTestFixtures.waitUntil {
            guard let data = try? Self.loadedDiagramData(store: store, at: position),
                case .executable(let exec) = store.widgetState(at: position),
                !exec.isRefreshing
            else { return false }
            if case .failed = data.readings[0].status { return true }
            return false
        }
        let stagingData = try Self.loadedDiagramData(store: store, at: position)
        guard case .failed = stagingData.readings[0].status else {
            Issue.record("Expected staging binding 0 to be .failed, got: \(stagingData.readings[0].status)")
            return
        }
    }

    @Test("Distinguishes valid zero, missing No data, multi-series Ambiguous, and multi-binding worst severity")
    func edgeStatesAndMultiBindingOverlayAggregation() async throws {
        let services = FakeObserveServices()
        let document = Self.makeEdgeStatesDocument()
        let clock = DashboardTestClock(Self.baseNow)
        let now = Self.baseNow

        services.metrics.setMetricQueryHandler { query in
            Self.makeEdgeStateMetricResult(for: query.name, at: now)
        }

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        let data = try await Self.waitForDiagramData(store: store, at: position)

        let parsed = try DashboardMermaidParser.parse("flowchart LR\n  a[Node A] --> b[Node B]\n")
        let overlay = DashboardDiagramOverlayModel.build(document: parsed, readings: data.readings)

        let nodeA = try #require(overlay.overlaysByTarget["a"])
        #expect(nodeA.worstKnownSeverity == .healthy)
        #expect(nodeA.hasPartialData)
        #expect(nodeA.accessibleStatusText == "Node A: errors 0 (Healthy), lat No data")

        let nodeB = try #require(overlay.overlaysByTarget["b"])
        #expect(nodeB.accessibleStatusText == "Node B: Ambiguous (3 series)")
        #expect(nodeB.primaryPillText == "Ambiguous (3)")
    }

    @Test("Stale binding exposes its own last successful timestamp distinctly from fresher sibling")
    func staleBindingExposesOwnLastSucceededTimestamp() async throws {
        let services = FakeObserveServices()
        let document = Self.makeCheckoutDiagramDocument()
        let startAt1000 = Date(timeIntervalSince1970: 1_765_274_400)  // 2025-12-09T10:00:00Z
        let clock = DashboardTestClock(startAt1000)
        let failLatency = LockedTestBox(false)
        Self.installCheckoutMetricHandler(on: services, failLatency: failLatency)

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "topology", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        _ = try await Self.waitForDiagramData(store: store, at: position)

        failLatency.value = true
        clock.advance(by: 300)  // 10:05:00Z
        await store.refresh()

        let partialData = try Self.loadedDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))
        let overlay = DashboardDiagramOverlayModel.build(document: parsed, readings: partialData.readings)

        let staleAPI = try #require(overlay.overlaysByTarget["api"])
        let freshOrders = try #require(overlay.overlaysByTarget["orders"])
        #expect(staleAPI.readings[0].status.lastSucceededAt == startAt1000)
        #expect(freshOrders.readings[0].status.lastSucceededAt == startAt1000.addingTimeInterval(300))
        #expect(staleAPI.primaryPillText == "Stale (420ms · 10:00)")
        #expect(staleAPI.accessibleStatusText == "Checkout API: Stale (420ms, Warning, as of 10:00:00 UTC)")
        #expect(freshOrders.accessibleStatusText == "orders: 80/s")
    }
}

extension DashboardDiagramRuntimeAndOverlayTests {
    private static func installCheckoutMetricHandler(
        on services: FakeObserveServices,
        failLatency: LockedTestBox<Bool>
    ) {
        services.metrics.setMetricQueryHandler { query in
            if query.name == "checkout.latency" {
                if failLatency.value {
                    throw ObserveError.transport(message: "temporary timeout")
                }
                let val = query.whereFilters["env"] == "staging" ? 120.0 : 420.0
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .p99, value: val)
            }
            return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .rate, value: 80.0)
        }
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

    private static func makeCheckoutDiagramDocument() -> DashboardDocument {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "topology", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Checkout path",
            mermaid: "flowchart LR\n  api[Checkout API] orders@--> db[(Orders)]\n",
            bindings: [
                DashboardDiagramBinding(target: "api", query: "checkout_p99", unit: "ms", warnAbove: 300),
                DashboardDiagramBinding(target: "orders", query: "orders_rate", unit: "req/s"),
            ]
        )
        return DashboardDocument(
            dashboard: "checkout-diagram",
            title: "Checkout Topology",
            project: "checkout-api",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "checkout_p99": DashboardNamedQuery(
                    metric: "checkout.latency",
                    whereFilters: ["env": "$env"],
                    aggregation: .p99
                ),
                "orders_rate": DashboardNamedQuery(
                    metric: "orders.requests",
                    whereFilters: ["env": "$env"],
                    aggregation: .rate
                ),
            ],
            sections: [
                DashboardSection(
                    id: "topology",
                    title: "Topology",
                    rows: [DashboardRow(height: .tall, widgets: [widget])]
                )
            ]
        )
    }

    private static func makeEdgeStatesDocument() -> DashboardDocument {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            mermaid: "flowchart LR\n  a[Node A] --> b[Node B]\n",
            bindings: [
                DashboardDiagramBinding(target: "a", label: "errors", query: "zero_metric", warnAbove: 1),
                DashboardDiagramBinding(target: "a", label: "lat", query: "empty_metric", unit: "ms"),
                DashboardDiagramBinding(target: "b", query: "multi_metric", unit: "ms"),
            ]
        )
        return DashboardDocument(
            dashboard: "edge-states",
            title: "Edge States",
            project: "api",
            queries: [
                "zero_metric": DashboardNamedQuery(metric: "m.zero", aggregation: .sum),
                "empty_metric": DashboardNamedQuery(metric: "m.empty", aggregation: .avg),
                "multi_metric": DashboardNamedQuery(metric: "m.multi", groupBy: ["host"], aggregation: .avg),
            ],
            sections: [
                DashboardSection(id: "s1", title: "S1", rows: [DashboardRow(height: .tall, widgets: [widget])])
            ]
        )
    }

    nonisolated private static func makeEdgeStateMetricResult(
        for metricName: String,
        at now: Date
    ) -> MetricQueryResult {
        switch metricName {
        case "m.zero":
            return DashboardMetricWidgetTestSupport.makeScalarResult(name: metricName, agg: .sum, value: 0)
        case "m.empty":
            return MetricQueryResult(
                name: metricName,
                from: now.addingTimeInterval(-3_600),
                to: now,
                step: 60,
                series: []
            )
        default:
            return MetricQueryResult(
                name: metricName,
                from: now.addingTimeInterval(-3_600),
                to: now,
                step: 60,
                series: [
                    MetricSeries(
                        name: metricName,
                        type: .gauge,
                        labels: ["host": "a"],
                        points: [],
                        summary: ["avg": 10]
                    ),
                    MetricSeries(
                        name: metricName,
                        type: .gauge,
                        labels: ["host": "b"],
                        points: [],
                        summary: ["avg": 20]
                    ),
                    MetricSeries(
                        name: metricName,
                        type: .gauge,
                        labels: ["host": "c"],
                        points: [],
                        summary: ["avg": 30]
                    ),
                ]
            )
        }
    }
}
