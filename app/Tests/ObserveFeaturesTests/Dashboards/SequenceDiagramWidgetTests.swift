// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Sequence Diagram Planning & Runtime Overlays")
@MainActor
struct SequenceDiagramWidgetTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_274_400)

    private enum LookupResponseMode: Sendable {
        case normal(Double)
        case missing
        case ambiguous
    }

    @Test("Static sequence diagram plans as .noRequest with zero telemetry requests")
    func staticSequenceDiagramPlansNoRequest() throws {
        let raw = try ObserveContractFixtures.rawDashboardData(named: "valid_diagram_sequence_static.golden")
        let document = try DashboardDecoder.decodeDocument(from: raw)
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)

        #expect(plan.requests.isEmpty)
        let position = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let widgetPlan = try #require(plan.widgetPlan(at: position))
        #expect(widgetPlan.state == .noRequest)
    }

    @Test("Bound sequence overlays API error rate and lookup p95, and isolates missing/zero/ambiguous states")
    func boundSequenceOverlaysAndEdgeStates() async throws {
        let services = FakeObserveServices()
        let document = Self.makeCheckoutSequenceDocument(includeDuplicateUnannotatedCall: true)
        let clock = DashboardTestClock(Self.baseNow)
        let lookupMode = LockedTestBox(LookupResponseMode.normal(185.0))
        let failLookup = LockedTestBox(false)
        Self.installMetricHandler(on: services, lookupMode: lookupMode, failLookup: failLookup)

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "request-flow", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        let initialData = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))

        let initialOverlay = DashboardDiagramOverlayModel.build(document: parsed, readings: initialData.readings)
        #expect(initialOverlay.targetOverlays.map(\.target) == ["API", "lookup"])
        #expect(initialOverlay.overlaysByTarget["DB"] == nil)
        #expect(initialOverlay.overlaysByTarget["API"]?.displayLabel == "Checkout (API)")
        #expect(initialOverlay.overlaysByTarget["API"]?.worstKnownSeverity == .warning)
        #expect(initialOverlay.overlaysByTarget["lookup"]?.displayLabel == "API → DB: Fetch order")
        #expect(initialOverlay.overlaysByTarget["lookup"]?.primaryPillText == "185ms")

        lookupMode.value = .missing
        clock.advance(by: 60)
        await store.refresh()
        let missingOverlay = try Self.buildOverlay(store: store, position: position, parsed: parsed)
        #expect(missingOverlay.overlaysByTarget["lookup"]?.primaryPillText == "No data")
        #expect(missingOverlay.overlaysByTarget["API"]?.worstKnownSeverity == .warning)

        lookupMode.value = .normal(0.0)
        clock.advance(by: 60)
        await store.refresh()
        let zeroOverlay = try Self.buildOverlay(store: store, position: position, parsed: parsed)
        #expect(zeroOverlay.overlaysByTarget["lookup"]?.primaryPillText == "0s")
        #expect(zeroOverlay.overlaysByTarget["lookup"]?.primaryPillText != "No data")
        #expect(zeroOverlay.overlaysByTarget["lookup"]?.worstKnownSeverity == .healthy)

        lookupMode.value = .ambiguous
        clock.advance(by: 60)
        await store.refresh()
        let ambiguousOverlay = try Self.buildOverlay(store: store, position: position, parsed: parsed)
        #expect(ambiguousOverlay.overlaysByTarget["lookup"]?.primaryPillText == "Ambiguous (2)")
    }

    @Test("Failed refresh marks only failed binding Stale with timestamp and clears on $variable change")
    func failedRefreshMarksOnlyFailedBindingStaleAndClearsOnVariableChange() async throws {
        let services = FakeObserveServices()
        let document = Self.makeCheckoutSequenceDocument(includeDuplicateUnannotatedCall: true)
        let clock = DashboardTestClock(Self.baseNow)
        let lookupMode = LockedTestBox(LookupResponseMode.normal(185.0))
        let failLookup = LockedTestBox(false)
        Self.installMetricHandler(on: services, lookupMode: lookupMode, failLookup: failLookup)

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        let position = DashboardWidgetPosition(sectionID: "request-flow", rowIndex: 0, widgetIndex: 0)
        store.onAppear()
        _ = try await Self.waitForDiagramData(store: store, at: position)
        let parsed = try DashboardMermaidParser.parse(try #require(document.sections[0].rows[0].widgets[0].mermaid))

        failLookup.value = true
        clock.advance(by: 120)
        await store.refresh()

        let staleOverlay = try Self.buildOverlay(store: store, position: position, parsed: parsed)
        #expect(staleOverlay.overlaysByTarget["lookup"]?.hasStaleData == true)
        #expect(staleOverlay.overlaysByTarget["lookup"]?.primaryPillText == "Stale (185ms · 10:00)")
        #expect(staleOverlay.overlaysByTarget["API"]?.hasStaleData == false)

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
            Issue.record("Expected lookup binding to clear stale value on variable change")
            return
        }
    }
}

extension SequenceDiagramWidgetTests {
    private static func installMetricHandler(
        on services: FakeObserveServices,
        lookupMode: LockedTestBox<LookupResponseMode>,
        failLookup: LockedTestBox<Bool>
    ) {
        let now = Self.baseNow
        services.metrics.setMetricQueryHandler { query in
            if query.name == "checkout.error_rate" {
                let value = query.whereFilters["env"] == "staging" ? 0.5 : 2.4
                return DashboardMetricWidgetTestSupport.makeScalarResult(name: query.name, agg: .avg, value: value)
            }
            if query.name == "orders.lookup.latency" {
                if failLookup.value {
                    throw ObserveError.transport(message: "lookup timeout")
                }
                return Self.makeLookupResult(name: query.name, mode: lookupMode.value, now: now)
            }
            throw ObserveError.notFound(message: query.name)
        }
    }

    nonisolated private static func makeLookupResult(
        name: String,
        mode: LookupResponseMode,
        now: Date
    ) -> MetricQueryResult {
        switch mode {
        case .normal(let value):
            return DashboardMetricWidgetTestSupport.makeScalarResult(name: name, agg: .p95, value: value)
        case .missing:
            return MetricQueryResult(
                name: name,
                from: now.addingTimeInterval(-3_600),
                to: now,
                step: 60,
                series: []
            )
        case .ambiguous:
            return MetricQueryResult(
                name: name,
                from: now.addingTimeInterval(-3_600),
                to: now,
                step: 60,
                series: [
                    MetricSeries(name: name, type: .gauge, labels: ["shard": "a"], points: [], summary: ["p95": 100]),
                    MetricSeries(name: name, type: .gauge, labels: ["shard": "b"], points: [], summary: ["p95": 250]),
                ]
            )
        }
    }

    private static func buildOverlay(
        store: DashboardStore,
        position: DashboardWidgetPosition,
        parsed: DashboardMermaidDocument
    ) throws -> DashboardDiagramOverlayModel {
        let data = try loadedDiagramData(store: store, at: position)
        return DashboardDiagramOverlayModel.build(document: parsed, readings: data.readings)
    }

    private static func makeCheckoutSequenceDocument(
        includeDuplicateUnannotatedCall: Bool
    ) -> DashboardDocument {
        let duplicateLine = includeDuplicateUnannotatedCall ? "  API->>DB: Fetch order\n" : ""
        let mermaid =
            "sequenceDiagram\n"
            + "  participant API as Checkout\n"
            + "  participant DB as Orders\n"
            + duplicateLine
            + "  %% observe-id: lookup\n"
            + "  API->>DB: Fetch order\n"
            + "  DB-->>API: Result\n"

        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "request-flow", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Checkout request sequence",
            mermaid: mermaid,
            bindings: [
                DashboardDiagramBinding(
                    target: "API", query: "checkout_error_rate", unit: "%", warnAbove: 1, criticalAbove: 5
                ),
                DashboardDiagramBinding(
                    target: "lookup", query: "orders_lookup_p95", unit: "ms", warnAbove: 200, criticalAbove: 500
                ),
            ]
        )
        return DashboardDocument(
            dashboard: "checkout-sequence-diagram",
            title: "Checkout request sequence",
            project: "checkout-api",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "checkout_error_rate": DashboardNamedQuery(
                    metric: "checkout.error_rate", whereFilters: ["env": "$env"], aggregation: .avg
                ),
                "orders_lookup_p95": DashboardNamedQuery(
                    metric: "orders.lookup.latency", whereFilters: ["env": "$env"], aggregation: .p95
                ),
            ],
            sections: [
                DashboardSection(
                    id: "request-flow",
                    title: "Request flow",
                    rows: [DashboardRow(height: .tall, widgets: [widget])]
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
        return try Self.loadedDiagramData(store: store, at: position)
    }

    private static func loadedDiagramData(
        store: DashboardStore,
        at position: DashboardWidgetPosition
    ) throws -> DashboardDiagramData {
        guard case .executable(let exec) = store.widgetState(at: position),
            case .loaded(.diagram(let data)) = exec.loadState
        else {
            throw ObserveError.transport(message: "diagram data not loaded yet")
        }
        return data
    }
}
