// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard Histogram Widgets — Planning, Store Execution & Live Preview")
struct DashboardHistogramPlanningAndStoreTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("Compiles histogram widgets into canonical distribution requests with variable substitution and dedupe")
    func compilesAndDeduplicatesDistributionRequests() {
        let pos0 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1)
        let pos2 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 2)
        let plan = DashboardQueryPlanner.compile(document: makePlanningDocument(pos0, pos1, pos2), now: Self.baseNow)

        #expect(plan.requests.count == 2)
        guard let req0 = distributionRequest(from: plan, at: pos0),
            let req1 = distributionRequest(from: plan, at: pos1),
            let req2 = distributionRequest(from: plan, at: pos2)
        else {
            Issue.record("Expected all histogram widgets to compile to executable metricDistribution requests")
            return
        }

        #expect(req0 == req1)
        #expect(plan.dependentsByRequest[.metricDistribution(req0)] == [pos0, pos1])
        #expect(req0.project == "uzir" && req0.name == "game.tick.duration_ms")
        #expect(req0.window == DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-3600), to: Self.baseNow))
        #expect(req0.distributionQuery.whereFilters == ["env": "prod", "service": "gameserver"])
        #expect(req0.groupBy == ["system"] && req0.top == 5)
        #expect(DashboardRequestKey.metricDistribution(req0).serverSupportFeature == .histogram)

        #expect(req2.project == "other-project")
        #expect(req2.window == DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-900), to: Self.baseNow))
        #expect(req2.distributionQuery.whereFilters == ["env": "prod", "service": "physics"])
        #expect(req2.groupBy == ["region"] && req2.top == 3)
    }

    @Test("Histogram planner rejects formula, log source, and unresolved variables fail-closed")
    func histogramPlannerValidationFailures() {
        let pos0 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let pos1 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1)
        let pos2 = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 2)
        let document = DashboardDocument(
            dashboard: "hist-invalid",
            title: "Invalid Histograms",
            queries: ["logs_q": DashboardNamedQuery(source: .logs, search: "error")],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Invalid",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(position: pos0, kind: .known(.histogram), formula: "a + b"),
                                DashboardWidget(position: pos1, kind: .known(.histogram), query: "logs_q"),
                                DashboardWidget(
                                    position: pos2,
                                    kind: .known(.histogram),
                                    metric: "api.latency",
                                    whereFilters: ["env": "$missing"]
                                ),
                            ]
                        )
                    ]
                )
            ]
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: Self.baseNow)
        #expect(plan.requests.isEmpty)
        #expect(
            plan.widgetPlan(at: pos0)?.state
                == .failed(.invalidDataSource(reason: "histogram widget does not support formula"))
        )
        #expect(
            plan.widgetPlan(at: pos1)?.state
                == .failed(.invalidDataSource(reason: "histogram widget requires a metric source, not logs"))
        )
        #expect(plan.widgetPlan(at: pos2)?.state == .failed(.undeclaredVariables(["missing"])))
    }

    @Test("DashboardStore executes distribution queries with stale-while-refresh and cache invalidation")
    @MainActor
    func storeExecutesDistributionAndPreservesStaleWhileRefresh() async throws {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        let fixture = try ObserveContractFixtures.populatedMetricDistributionResult()
        let shouldFail = LockedTestBox(false)

        services.metrics.setMetricDistributionHandler { _ in
            if shouldFail.value {
                throw ObserveError.unreachable(message: "Transient network blip")
            }
            return fixture
        }

        let pos = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let document = makeSingleHistogramBoard(position: pos, metric: "game.tick.duration_ms")
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)

        await store.refresh()
        #expect(services.metrics.fetchMetricDistributionCallCount == 1 && store.refreshError == nil)
        guard case .loaded(.metricDistribution(let loaded)) = store.widgetState(at: pos)?.loadState else {
            Issue.record("Expected loaded metricDistribution data")
            return
        }
        #expect(loaded == fixture)

        clock.advance(by: 30)
        shouldFail.value = true
        await store.refresh()
        guard case .executable(let staleExec) = store.widgetState(at: pos),
            case .loaded(.metricDistribution(let retained)) = staleExec.loadState
        else {
            Issue.record("Expected stale-while-refresh to preserve last-good distribution payload")
            return
        }
        #expect(retained == fixture && staleExec.refreshError == .unreachable(message: "Transient network blip"))

        shouldFail.value = false
        await store.manualRefresh()
        #expect(services.metrics.invalidateCacheCallCount == 1 && store.refreshError == nil)
        #expect(store.widgetState(at: pos)?.executionState?.refreshError == nil)
    }

    @Test("Unsupported distribution endpoint (404, 405, 501) degrades to neutral placeholder without board failure")
    @MainActor
    func unsupportedEndpointDegradesGracefullyWithoutReenrollment() async {
        let unsupportedErrors: [ObserveError] = [
            .notFound(message: "Route not found"),
            .badRequest(statusCode: 405, message: "Method not allowed"),
            .serverError(statusCode: 501, message: "Not implemented"),
        ]
        for error in unsupportedErrors {
            await verifyUnsupportedEndpointFallback(error: error)
        }
    }

    @Test("Editor live preview executes histogram distribution query and degrades cleanly on 404")
    @MainActor
    func editorLivePreviewSupportsHistogramAndFallback() async throws {
        let fakes = FakeObserveServices()
        let fixture = try ObserveContractFixtures.populatedMetricDistributionResult()
        fakes.metrics.setMetricDistributionResponse(.success(fixture))

        let session = try DashboardEditSession.makeNewBoard(name: "preview-hist", title: "Histogram Preview")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let histID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .histogram), intoRow: rowID)
        try session.updateWidget(id: histID) { mutation in
            mutation.setSource(.metrics)
            mutation.setMetric("game.tick.duration_ms")
            mutation.setTitle("Tick latency")
        }
        try session.select(.widget(histID))

        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: fakes.container,
            rendererRegistry: .metricWidgets(),
            debounceInterval: .zero
        )
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()

        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(fakes.metrics.fetchMetricDistributionCallCount == 1 && controller.lastGoodPreview(for: histID) != nil)
        guard case .loaded(.metricDistribution(let previewData)) = controller.currentWidgetRuntimeState?.loadState
        else {
            Issue.record("Expected live histogram preview payload")
            return
        }
        #expect(previewData == fixture)

        let host = UIHostingController(rootView: DashboardWidgetLivePreviewView(controller: controller))
        host.view.frame = CGRect(x: 0, y: 0, width: 520, height: 260)
        host.view.layoutIfNeeded()
        #expect(host.view.bounds.width == 520)

        fakes.metrics.setMetricDistributionResponse(.failure(.notFound(message: "Unsupported")))
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(controller.currentWidgetRuntimeState == .placeholder(.serverSupportRequired(.histogram)))
    }
}

extension DashboardHistogramPlanningAndStoreTests {
    @MainActor
    private func verifyUnsupportedEndpointFallback(error: ObserveError) async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.baseNow)
        let reenrollmentTriggered = LockedTestBox(false)
        services.metrics.setMetricDistributionResponse(.failure(error))
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42, at: clock.now)
        }

        let posHist = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
        let posStat = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1)
        let document = makeCompatBoard(posHist: posHist, posStat: posStat)
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(document: document, updatedAt: clock.now)
        let catalog = await DashboardRuntimeTestFixtures.makePublishedCatalog(
            records: [record],
            services: services,
            now: clock.now
        )
        let store = DashboardStore(
            boardID: DashboardCatalogID(source: .published, stableID: "compat-board"),
            catalogStore: catalog,
            services: services.container,
            refreshPolicy: .manualOnly,
            now: { clock.now },
            onReenrollmentRequired: { _ in reenrollmentTriggered.value = true }
        )

        await store.refresh()
        #expect(store.widgetState(at: posHist) == .placeholder(.serverSupportRequired(.histogram)))
        #expect(store.widgetState(at: posStat)?.loadState?.isLoaded == true)
        #expect(store.refreshError == nil && !store.isReenrollmentBlocked && !reenrollmentTriggered.value)

        let card = DashboardWidgetCardPresentation.make(
            widget: document.sections[0].rows[0].widgets[0],
            runtimeState: store.widgetState(at: posHist),
            hasConcreteRenderer: true
        )
        #expect(card.phase == .serverSupportRequired(.histogram) && !card.canRetry)
        #expect(card.placeholderCopy?.title == "Needs server support")

        await store.retryWidget(at: posStat)
        #expect(store.refreshError == nil)
    }

    private func distributionRequest(
        from plan: DashboardQueryPlan,
        at position: DashboardWidgetPosition
    ) -> CanonicalMetricDistributionRequest? {
        guard case .executable(let execution) = plan.widgetPlan(at: position)?.state,
            case .metricDistribution(let request) = execution.primaryRequest
        else {
            return nil
        }
        return request
    }

    private func makePlanningDocument(
        _ pos0: DashboardWidgetPosition,
        _ pos1: DashboardWidgetPosition,
        _ pos2: DashboardWidgetPosition
    ) -> DashboardDocument {
        let namedQuery = DashboardNamedQuery(
            source: .metrics,
            metric: "game.tick.duration_ms",
            whereFilters: ["env": "$env", "service": "gameserver"],
            groupBy: ["system"],
            top: 5
        )
        return DashboardDocument(
            dashboard: "hist-plan",
            title: "Histogram Plan",
            project: "uzir",
            range: "1h",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: ["tick_dist": namedQuery],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Latency",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: pos0, kind: .known(.histogram), title: "A", query: "tick_dist"),
                                DashboardWidget(
                                    position: pos1,
                                    kind: .known(.histogram),
                                    title: "B",
                                    metric: "game.tick.duration_ms",
                                    whereFilters: ["service": "gameserver", "env": "$env"],
                                    groupBy: ["system"],
                                    top: 5
                                ),
                                DashboardWidget(
                                    position: pos2,
                                    kind: .known(.histogram),
                                    title: "C",
                                    project: "other-project",
                                    range: "15m",
                                    query: "tick_dist",
                                    whereFilters: ["service": "physics"],
                                    groupBy: ["region"],
                                    top: 3
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func makeCompatBoard(
        posHist: DashboardWidgetPosition,
        posStat: DashboardWidgetPosition
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "compat-board",
            title: "Compat",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: posHist, kind: .known(.histogram), title: "Latency", metric: "api.latency"
                                ),
                                DashboardWidget(
                                    position: posStat, kind: .known(.stat), title: "Avg", metric: "api.latency"
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func makeSingleHistogramBoard(position: DashboardWidgetPosition, metric: String) -> DashboardDocument {
        DashboardDocument(
            dashboard: "hist-board",
            title: "Histogram Board",
            range: "1h",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Latency",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: position, kind: .known(.histogram), title: "Distribution", metric: metric
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }
}
