// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Box Plot Widgets — Planning, Deduplication & Store Execution")
struct DashboardBoxPlotPlanningAndStoreTests {
    private typealias Support = DashboardBoxPlotTestSupport

    @Test("Plans box_plot with variable/project/range/filter/group_by/top and deduplicates with sibling histogram")
    func plansAndDeduplicatesWithSiblingHistogram() {
        let boxPosition = Support.position(0)
        let histogramPosition = Support.position(1)
        let overridePosition = Support.position(2)
        let document = makeDeduplicationDocument(
            boxPosition: boxPosition,
            histogramPosition: histogramPosition,
            overridePosition: overridePosition
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: Support.baseNow)
        #expect(plan.requests.count == 2)

        guard let boxRequest = distributionRequest(from: plan, at: boxPosition),
            let histogramRequest = distributionRequest(from: plan, at: histogramPosition),
            let overrideRequest = distributionRequest(from: plan, at: overridePosition)
        else {
            Issue.record("Expected box_plot and histogram widgets to compile to metricDistribution requests")
            return
        }

        #expect(boxRequest == histogramRequest)
        #expect(plan.dependentsByRequest[.metricDistribution(boxRequest)] == [boxPosition, histogramPosition])
        #expect(boxRequest.project == "checkout-api" && boxRequest.name == "api.latency")
        #expect(
            boxRequest.window
                == DashboardAbsoluteWindow(from: Support.baseNow.addingTimeInterval(-3_600), to: Support.baseNow)
        )
        #expect(boxRequest.distributionQuery.whereFilters == ["env": "prod", "service": "checkout"])
        #expect(boxRequest.groupBy == ["release"] && boxRequest.top == 5)

        #expect(overrideRequest.project == "payments-api")
        #expect(
            overrideRequest.window
                == DashboardAbsoluteWindow(from: Support.baseNow.addingTimeInterval(-900), to: Support.baseNow)
        )
        #expect(overrideRequest.distributionQuery.whereFilters == ["env": "prod", "service": "payments"])
        #expect(overrideRequest.groupBy == ["region"] && overrideRequest.top == 3)
    }

    @Test("Box plot planner rejects formula, logs, agg, step, named query with agg/step, aggs, agg_order, q, levels")
    func plannerRejectsInvalidBoxPlotConfigurationsFailClosed() {
        let cases = makeInvalidPlannerCases()
        let document = Support.makeDocument(
            dashboard: "box-plot-invalid",
            queries: [
                "logs_q": DashboardNamedQuery(source: .logs, search: "error"),
                "metric_with_agg": DashboardNamedQuery(metric: "api.latency", aggregation: .p95),
                "metric_with_step": DashboardNamedQuery(metric: "api.latency", step: "1m"),
            ],
            widgets: cases.map(\.widget)
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: Support.baseNow)
        #expect(plan.requests.isEmpty)
        for item in cases {
            #expect(plan.widgetPlan(at: item.widget.position)?.state == .failed(item.expected))
        }
    }

    @Test("DashboardStore executes box_plot with loading, 400 error, stale-while-refresh, and cache invalidation")
    @MainActor
    func storeLoadingErrorAndStaleWhileRefresh() async throws {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Support.baseNow)
        let fixture = try ObserveContractFixtures.boxPlotSuccessDistributionResult()
        let mode = LockedTestBox<Int>(0)

        services.metrics.setMetricDistributionHandler { _ in
            switch mode.value {
            case 0: throw ObserveError.badRequest(statusCode: 400, message: "invalid 'top': \"-1\"")
            case 1: return fixture
            default: throw ObserveError.unreachable(message: "Transient offline")
            }
        }

        let position = Support.position(0)
        let document = Support.makeDocument(widgets: [Support.makeBoxPlotWidget(groupBy: ["release"])])
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)

        await store.refresh()
        guard case .failed(.badRequest(let statusCode, _)) = store.widgetState(at: position)?.loadState else {
            Issue.record("Expected 400 badRequest loadState")
            return
        }
        #expect(statusCode == 400)

        mode.value = 1
        clock.advance(by: 15)
        await store.refresh()
        guard case .loaded(.metricDistribution(let loaded)) = store.widgetState(at: position)?.loadState else {
            Issue.record("Expected loaded metricDistribution data")
            return
        }
        #expect(loaded == fixture)

        mode.value = 2
        clock.advance(by: 30)
        await store.refresh()
        guard case .executable(let staleExecution) = store.widgetState(at: position),
            case .loaded(.metricDistribution(let retained)) = staleExecution.loadState
        else {
            Issue.record("Expected stale-while-refresh to preserve last-good box plot payload")
            return
        }
        #expect(retained == fixture && staleExecution.refreshError == .unreachable(message: "Transient offline"))

        mode.value = 1
        await store.manualRefresh()
        #expect(services.metrics.invalidateCacheCallCount == 1)
        #expect(store.widgetState(at: position)?.executionState?.refreshError == nil)
    }

    @Test(
        "Unsupported distribution endpoint (404, 405, 501) degrades box_plot to box-plot-specific server support copy")
    @MainActor
    func unsupportedEndpointDegradesWithoutBoardFailureOrReenrollment() async {
        let errors: [ObserveError] = [
            .notFound(message: "Route not found"),
            .badRequest(statusCode: 405, message: "Method not allowed"),
            .serverError(statusCode: 501, message: "Not implemented"),
        ]
        for error in errors {
            await verifyUnsupportedEndpointFallback(error: error)
        }
    }

    @Test("DashboardStore discards late distribution responses after variable, range, or project scope changes")
    @MainActor
    func discardsLateDistributionResponsesAfterScopeChanges() async throws {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Support.baseNow)
        let firstGate = FakeSuspensionGate()
        let staleFixture = Support.makeDistributionResult(series: [
            Support.makeSeries(release: "stale-v1", count: 10, min: 100, max: 900, p25: 200, p50: 400, p75: 700)
        ])
        let freshFixture = try ObserveContractFixtures.boxPlotSuccessDistributionResult()

        services.metrics.setMetricDistributionHandler { query in
            if query.whereFilters["env"] == "prod" && query.project == "checkout-api" {
                try? await firstGate.wait()
                return staleFixture
            }
            return freshFixture
        }

        let position = Support.position(0)
        let document = makeScopeRaceDocument(position: position)
        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await firstGate.waitUntilArrivals(atLeast: 1)

        store.setSelectedVariable("staging", for: "env")
        store.setSelectedVariable("payments-api", for: "proj")
        store.setRangeOverride(.last15Minutes)
        await store.waitForActiveRefresh()

        firstGate.releaseAll()
        await Task.yield()
        store.onDisappear()

        guard case .loaded(.metricDistribution(let activeResult)) = store.widgetState(at: position)?.loadState else {
            Issue.record("Expected active fresh box_plot result after scope change")
            return
        }
        #expect(activeResult == freshFixture)
        #expect(!activeResult.series.contains { $0.labels["release"] == "stale-v1" })
    }
}

extension DashboardBoxPlotPlanningAndStoreTests {
    @MainActor
    private func verifyUnsupportedEndpointFallback(error: ObserveError) async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Support.baseNow)
        let reenrollmentTriggered = LockedTestBox(false)
        services.metrics.setMetricDistributionResponse(.failure(error))
        services.metrics.setMetricQueryHandler { query in
            DashboardRuntimeTestFixtures.makeMetricResult(name: query.name, value: 42, at: clock.now)
        }

        let boxPosition = Support.position(0)
        let statPosition = Support.position(1)
        let document = Support.makeDocument(
            dashboard: "box-compat",
            widgets: [
                DashboardWidget(position: boxPosition, kind: .known(.boxPlot), title: "Spread", metric: "api.latency"),
                DashboardWidget(position: statPosition, kind: .known(.stat), title: "Avg", metric: "api.latency"),
            ]
        )
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(document: document, updatedAt: clock.now)
        let catalog = await DashboardRuntimeTestFixtures.makePublishedCatalog(
            records: [record], services: services, now: clock.now
        )
        let store = DashboardStore(
            boardID: DashboardCatalogID(source: .published, stableID: "box-compat"),
            catalogStore: catalog,
            services: services.container,
            refreshPolicy: .manualOnly,
            now: { clock.now },
            onReenrollmentRequired: { _ in reenrollmentTriggered.value = true }
        )

        await store.refresh()
        #expect(store.widgetState(at: boxPosition) == .placeholder(.serverSupportRequired(.histogram)))
        #expect(store.widgetState(at: statPosition)?.loadState?.isLoaded == true)
        #expect(store.refreshError == nil && !store.isReenrollmentBlocked && !reenrollmentTriggered.value)

        let card = DashboardWidgetCardPresentation.make(
            widget: document.sections[0].rows[0].widgets[0],
            runtimeState: store.widgetState(at: boxPosition),
            hasConcreteRenderer: true
        )
        #expect(card.phase == .serverSupportRequired(.histogram) && !card.canRetry)
        #expect(card.placeholderCopy?.title == "Needs server support")
        #expect(card.placeholderCopy?.systemImage == "slider.horizontal.below.rectangle")
        #expect(card.placeholderCopy?.message.contains("Box plots require server distribution quartile") == true)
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

    private func makeDeduplicationDocument(
        boxPosition: DashboardWidgetPosition,
        histogramPosition: DashboardWidgetPosition,
        overridePosition: DashboardWidgetPosition
    ) -> DashboardDocument {
        let namedQuery = DashboardNamedQuery(
            source: .metrics,
            metric: "api.latency",
            whereFilters: ["env": "$env", "service": "checkout"],
            groupBy: ["release"],
            top: 5
        )
        return Support.makeDocument(
            dashboard: "box-plot-plan",
            project: "checkout-api",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: ["latency_dist": namedQuery],
            widgets: [
                DashboardWidget(position: boxPosition, kind: .known(.boxPlot), title: "Spread", query: "latency_dist"),
                DashboardWidget(
                    position: histogramPosition,
                    kind: .known(.histogram),
                    title: "Distribution",
                    metric: "api.latency",
                    whereFilters: ["service": "checkout", "env": "$env"],
                    groupBy: ["release"],
                    top: 5
                ),
                DashboardWidget(
                    position: overridePosition,
                    kind: .known(.boxPlot),
                    title: "Regional Spread",
                    project: "payments-api",
                    range: "15m",
                    query: "latency_dist",
                    whereFilters: ["service": "payments"],
                    groupBy: ["region"],
                    top: 3
                ),
            ]
        )
    }

    private func makeScopeRaceDocument(position: DashboardWidgetPosition) -> DashboardDocument {
        Support.makeDocument(
            dashboard: "box-scope-race",
            project: "$proj",
            variables: [
                DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod"),
                DashboardVariable(
                    name: "proj", values: ["checkout-api", "payments-api"], defaultValue: "checkout-api"),
            ],
            widgets: [
                DashboardWidget(
                    position: position,
                    kind: .known(.boxPlot),
                    title: "Spread",
                    metric: "api.latency",
                    whereFilters: ["env": "$env"],
                    groupBy: ["release"]
                )
            ]
        )
    }

    private func makeInvalidPlannerCases() -> [(widget: DashboardWidget, expected: DashboardPlanningError)] {
        makeInvalidSourcePlannerCases() + makeInvalidOptionPlannerCases()
    }

    private func makeInvalidSourcePlannerCases() -> [(widget: DashboardWidget, expected: DashboardPlanningError)] {
        [
            (
                DashboardWidget(position: Support.position(0), kind: .known(.boxPlot), formula: "a + b"),
                .invalidDataSource(reason: "box_plot widget does not support formula")
            ),
            (
                DashboardWidget(position: Support.position(1), kind: .known(.boxPlot), source: .logs),
                .invalidDataSource(reason: "box_plot widget requires a metric source, not logs")
            ),
            (
                DashboardWidget(position: Support.position(2), kind: .known(.boxPlot), query: "logs_q"),
                .invalidDataSource(reason: "box_plot widget requires a metric source, not logs")
            ),
            (
                DashboardWidget(position: Support.position(5), kind: .known(.boxPlot), query: "metric_with_agg"),
                .invalidWidgetConfiguration(
                    reason: "box_plot requires a metric query without agg or step, check 'metric_with_agg'"
                )
            ),
            (
                DashboardWidget(position: Support.position(6), kind: .known(.boxPlot), query: "metric_with_step"),
                .invalidWidgetConfiguration(
                    reason: "box_plot requires a metric query without agg or step, check 'metric_with_step'"
                )
            ),
        ]
    }

    private func makeInvalidOptionPlannerCases() -> [(widget: DashboardWidget, expected: DashboardPlanningError)] {
        [
            (
                DashboardWidget(
                    position: Support.position(3), kind: .known(.boxPlot), metric: "api.latency", aggregation: .p99
                ),
                .invalidAggregation(reason: "box_plot uses the full distribution and does not accept agg")
            ),
            (
                DashboardWidget(
                    position: Support.position(4), kind: .known(.boxPlot), metric: "api.latency", step: "1m"
                ),
                .invalidWidgetConfiguration(reason: "box_plot uses the whole window and does not accept step")
            ),
            (
                DashboardWidget(
                    position: Support.position(7), kind: .known(.boxPlot), metric: "api.latency",
                    aggregations: [.p50, .p99]
                ),
                .invalidAggregation(reason: "aggs is only supported on quantile_band widgets")
            ),
            (
                DashboardWidget(
                    position: Support.position(8), kind: .known(.boxPlot), metric: "api.latency",
                    aggregationOrder: .after
                ),
                .invalidWidgetConfiguration(reason: "agg_order only applies to stat and meter widgets")
            ),
            (
                DashboardWidget(
                    position: Support.position(9), kind: .known(.boxPlot), metric: "api.latency", search: "timeout"
                ),
                .invalidWidgetConfiguration(reason: "box_plot does not support log search")
            ),
            (
                DashboardWidget(
                    position: Support.position(10), kind: .known(.boxPlot), metric: "api.latency", levels: [.error]
                ),
                .invalidWidgetConfiguration(reason: "box_plot does not support log levels")
            ),
        ]
    }
}
