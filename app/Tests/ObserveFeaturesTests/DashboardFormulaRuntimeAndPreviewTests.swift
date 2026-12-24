// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@MainActor
@Suite("Dashboard Formula Runtime Execution, 404/405/501 Fallback & Live Preview (#323)")
struct DashboardFormulaRuntimeAndPreviewTests {
    @Test("Executes coalesced formula batch, preserves last-good across section expansion, and invalidates on variable")
    func executesCoalescedBatchAndPreservesStaleWhileRefresh() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        Self.installEchoBatchHandler(on: services, clock: clock, value: 2.5)

        let statPos = DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        let extraPos = DashboardWidgetPosition(sectionID: "details", rowIndex: 0, widgetIndex: 0)
        let store = await DashboardViewerTestSupport.makeStore(
            document: Self.makeRuntimeBoard(statPos: statPos, extraPos: extraPos),
            services: services,
            clock: clock
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        #expect(services.metrics.recordedBatchMetricsRequests.count == 1)
        if case .loaded(.formula(let formulaData)) = store.widgetState(at: statPos)?.loadState {
            #expect(formulaData.primary.series.first?.value == 2.5)
            #expect(formulaData.sparkline?.series.first?.points.first?.value == 2.5)
        } else {
            Issue.record("Expected loaded formula stat")
        }
        #expect(store.widgetState(at: extraPos) == .collapsed)

        let gate = FakeSuspensionGate()
        Self.installEchoBatchHandler(on: services, clock: clock, value: 7.0, gate: gate)
        store.setSectionExpanded(true, for: "details")
        await gate.waitUntilArrivals(atLeast: 1)

        #expect(store.widgetState(at: statPos)?.loadState?.isLoaded == true)
        #expect(store.widgetState(at: statPos)?.executionState?.isRefreshing == true)
        #expect(store.widgetState(at: extraPos)?.loadState?.isLoading == true)

        gate.releaseAll()
        await store.waitForActiveRefresh()
        #expect(services.metrics.recordedBatchMetricsRequests.count == 2)
        #expect(store.widgetState(at: extraPos)?.loadState?.isLoaded == true)

        let varGate = FakeSuspensionGate()
        services.metrics.setBatchMetricsHandler { _ in
            try await varGate.wait()
            throw ObserveError.cancelled
        }
        store.setSelectedVariable("staging", for: "env")
        await varGate.waitUntilArrivals(atLeast: 1)
        #expect(store.widgetState(at: statPos)?.loadState?.isLoading == true)
        varGate.releaseAll()
        await store.waitForActiveRefresh()
    }

    @Test("HTTP 404, 405, and 501 degrade formula widgets to Needs server support without board error or re-enrolment")
    func unsupportedEndpointDegradesGracefully() async {
        let unsupportedErrors: [ObserveError] = [
            .notFound(message: "POST /v1/metrics/batch not found"),
            .badRequest(statusCode: 405, message: "Method Not Allowed"),
            .serverError(statusCode: 501, message: "Not Implemented"),
        ]
        for error in unsupportedErrors {
            await verifyUnsupportedEndpointFallback(error: error)
        }
    }

    @Test("iPad DashboardLivePreviewController executes formula live, dims on invalid edits, and degrades on 501")
    func livePreviewExecutesFormulaAndDegradesOnUnsupportedServer() async throws {
        let fakes = FakeObserveServices()
        let now = Date(timeIntervalSince1970: 1_765_200_000)
        Self.installEchoBatchHandler(on: fakes, clock: DashboardTestClock(now), value: 4.2)

        let (session, statID) = try Self.makeFormulaPreviewSession()
        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: fakes.container,
            debounceInterval: .zero,
            now: { now }
        )
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()

        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(fakes.metrics.recordedBatchMetricsRequests.count == 1)
        if case .loaded(.formula(let formulaData)) = controller.currentWidgetRuntimeState?.loadState {
            #expect(formulaData.primary.series.first?.value == 4.2)
        } else {
            Issue.record("Expected loaded formula live preview")
        }
        #expect(controller.lastGoodPreview(for: statID) != nil)

        try session.updateWidget(id: statID) { $0.setFormula("errors / unknown_query") }
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        if case .dimmedLastGood = controller.phase {
            #expect(fakes.metrics.recordedBatchMetricsRequests.count == 1)
        } else {
            Issue.record("Expected dimmedLastGood on invalid formula edit, got \(controller.phase)")
        }

        fakes.metrics.setBatchMetricsHandler { _ in
            throw ObserveError.serverError(statusCode: 501, message: "Not Implemented")
        }
        try session.updateWidget(id: statID) { $0.setFormula("errors / total") }
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(controller.currentWidgetRuntimeState == .placeholder(.serverSupportRequired(.formula)))
    }
}

extension DashboardFormulaRuntimeAndPreviewTests {
    private static func installEchoBatchHandler(
        on services: FakeObserveServices,
        clock: DashboardTestClock,
        value: Double,
        gate: FakeSuspensionGate? = nil
    ) {
        services.metrics.setBatchMetricsHandler { request in
            if let gate {
                try await gate.wait()
            }
            let from = clock.now.addingTimeInterval(-3_600)
            let to = clock.now
            let formulas = request.formulas.map { formula in
                formula.output == .scalar
                    ? BatchFormulaResult(
                        name: formula.name,
                        output: .scalar,
                        series: [BatchMetricSeries(value: value, previousValue: 1.0)],
                        previousFrom: from.addingTimeInterval(-3_600),
                        previousTo: from
                    )
                    : BatchFormulaResult(
                        name: formula.name,
                        output: .series,
                        series: [BatchMetricSeries(points: [BatchMetricPoint(timestamp: to, value: value)])]
                    )
            }
            return BatchMetricsResult(from: from, to: to, step: 60, formulas: formulas)
        }
    }

    private func verifyUnsupportedEndpointFallback(error: ObserveError) async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        var reenrollmentTriggered = false

        services.metrics.setBatchMetricsHandler { _ in throw error }
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 99, at: clock.now)
        }

        let formulaPos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let healthyPos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1)
        let formulaWidget = DashboardWidget(
            position: formulaPos,
            kind: .known(.stat),
            title: "Error rate",
            formula: "errors / total"
        )
        let document = Self.makeCompatBoard(formulaWidget: formulaWidget, healthyPos: healthyPos)
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onReenrollmentObserver = { _ in reenrollmentTriggered = true }

        store.onAppear()
        await store.waitForActiveRefresh()

        #expect(!reenrollmentTriggered && !store.isReenrollmentBlocked && store.refreshError == nil)
        #expect(store.widgetState(at: formulaPos) == .placeholder(.serverSupportRequired(.formula)))
        #expect(store.widgetState(at: healthyPos)?.loadState?.isLoaded == true)

        let card = DashboardWidgetCardPresentation.make(
            widget: formulaWidget,
            runtimeState: store.widgetState(at: formulaPos),
            hasConcreteRenderer: true
        )
        #expect(card.phase == .serverSupportRequired(.formula) && !card.canRetry)
        #expect(card.placeholderCopy?.title == "Needs server support")

        await store.retryWidget(at: healthyPos)
        #expect(store.refreshError == nil)
    }

    private static func makeRuntimeBoard(
        statPos: DashboardWidgetPosition,
        extraPos: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "formula-runtime",
            title: "Formula Runtime",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "errors": DashboardNamedQuery(source: .logs, levels: [.error], whereFilters: ["env": "$env"]),
                "total": DashboardNamedQuery(metric: "api.requests", whereFilters: ["env": "$env"]),
            ],
            formulas: ["error_rate": "errors / total * 100"],
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                DashboardWidget(
                                    position: statPos,
                                    kind: .known(.stat),
                                    title: "Error rate",
                                    formula: "error_rate",
                                    compare: .previousWindow,
                                    sparkline: true
                                )
                            ]
                        )
                    ]
                ),
                DashboardSection(
                    id: "details",
                    title: "Details",
                    collapsed: true,
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: extraPos,
                                    kind: .known(.timeseries),
                                    title: "Error trend",
                                    formula: "error_rate * 2"
                                )
                            ]
                        )
                    ]
                ),
            ]
        )
    }

    private static func makeCompatBoard(
        formulaWidget: DashboardWidget,
        healthyPos: DashboardWidgetPosition
    ) -> DashboardDocument {
        let healthyWidget = DashboardWidget(
            position: healthyPos,
            kind: .known(.stat),
            title: "Requests",
            metric: "api.requests"
        )
        return DashboardDocument(
            dashboard: "compat-board",
            title: "Compat",
            queries: [
                "errors": DashboardNamedQuery(source: .logs, levels: [.error]),
                "total": DashboardNamedQuery(metric: "api.requests"),
            ],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Main",
                    rows: [DashboardRow(height: .compact, widgets: [formulaWidget, healthyWidget])]
                )
            ]
        )
    }

    private static func makeFormulaPreviewSession() throws -> (DashboardEditSession, UUID) {
        let session = try DashboardEditSession.makeNewBoard(name: "formula-preview", title: "Formula Preview")
        try session.addNamedQuery(name: "errors") { query in
            query.setSource(.logs)
            query.setLevels([.error])
        }
        try session.addNamedQuery(name: "total") { query in
            query.setSource(.metrics)
            query.setMetric("api.requests")
        }
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let statID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .stat), intoRow: rowID)
        try session.updateWidget(id: statID) { mutation in
            mutation.setFormula("errors / total * 100")
            mutation.setUnit("%")
        }
        try session.select(.widget(statID))
        return (session, statID)
    }
}
