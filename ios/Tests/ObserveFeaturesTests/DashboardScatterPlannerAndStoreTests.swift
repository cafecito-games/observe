// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Scatter Planner & Store")
struct DashboardScatterPlannerAndStoreTests {
    @Test("Compiles deduplicated primaryRequest and pairedSecondaryRequest with variable substitution")
    func compilesAndDeduplicatesPairedRequests() {
        let scatterPosition = Self.position(0)
        let sameQueryPosition = Self.position(1)
        let scatter = DashboardWidget(
            position: scatterPosition,
            kind: .known(.scatter),
            title: "Size vs latency",
            whereFilters: ["env": "$env"],
            step: "1m",
            xQuery: "request_size",
            yQuery: "request_latency",
            maxPoints: 500
        )
        let sameAxisScatter = DashboardWidget(
            position: sameQueryPosition,
            kind: .known(.scatter),
            title: "Self scatter",
            whereFilters: ["env": "$env"],
            step: "1m",
            xQuery: "request_size",
            yQuery: "request_size"
        )
        let plan = DashboardQueryPlanner.compile(
            document: Self.makeDocument(widgets: [scatter, sameAxisScatter]),
            now: Self.referenceNow
        )
        #expect(plan.requests.count == 2)

        guard case .executable(let execution) = plan.widgetPlan(at: scatterPosition)?.state,
            case .metric(let xRequest) = execution.primaryRequest,
            case .metric(let yRequest)? = execution.pairedSecondaryRequest
        else {
            Issue.record("Expected scatter widget to compile to primaryRequest and pairedSecondaryRequest")
            return
        }

        #expect(xRequest.name == "http.request.size_bytes" && xRequest.aggregations == [.avg])
        #expect(xRequest.groupBy == ["service"] && xRequest.top == nil && xRequest.step == 60)
        #expect(xRequest.whereFilters == [DashboardCanonicalFilter(key: "env", value: "prod")])
        #expect(yRequest.name == "http.server.duration_ms" && yRequest.aggregations == [.p99])
        #expect(yRequest.groupBy == ["service"] && yRequest.top == nil && yRequest.step == 60)

        guard case .executable(let sameExecution) = plan.widgetPlan(at: sameQueryPosition)?.state else {
            Issue.record("Expected self-paired scatter to compile")
            return
        }
        #expect(sameExecution.requestKeys.count == 1)
        #expect(sameExecution.primaryRequest == .metric(xRequest))
        #expect(sameExecution.pairedSecondaryRequest == .metric(xRequest))
    }

    @Test("Discovers from: dimension variables from both x_query and y_query metrics")
    func discoversDimensionVariablesFromBothAxes() {
        let document = Self.makeDocument(
            variables: [DashboardVariable(name: "service", from: .dimension)],
            widgets: [
                DashboardWidget(
                    position: Self.position(0),
                    kind: .known(.scatter),
                    whereFilters: ["service": "$service"],
                    xQuery: "request_size",
                    yQuery: "request_latency"
                )
            ]
        )

        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            metricNames: [
                DashboardPlannerTestFixtures.metricInfo(
                    projectID: "checkout-api",
                    name: "http.request.size_bytes",
                    attributes: ["service": ["checkout"]]
                ),
                DashboardPlannerTestFixtures.metricInfo(
                    projectID: "checkout-api",
                    name: "http.server.duration_ms",
                    attributes: ["service": ["payments"]]
                ),
            ],
            now: Self.referenceNow
        )

        #expect(plan.variables.first?.candidates == ["checkout", "payments"])
        #expect(plan.variables.first?.selectedValue == "checkout")
    }

    @Test("Named-query range and step take precedence over widget defaults and catch mismatched query ranges")
    func namedQueryRangeAndStepPrecedence() {
        let queries: [String: DashboardNamedQuery] = [
            "x_30m_1m": DashboardNamedQuery(
                metric: "http.request.size_bytes", groupBy: ["service"], aggregation: .avg, step: "1m", range: "30m"
            ),
            "y_30m_1m": DashboardNamedQuery(
                metric: "http.server.duration_ms", groupBy: ["service"], aggregation: .p99, step: "1m", range: "30m"
            ),
            "y_2h_1m": DashboardNamedQuery(
                metric: "http.server.duration_ms", groupBy: ["service"], aggregation: .p99, step: "1m", range: "2h"
            ),
        ]
        let alignedPosition = Self.position(0)
        let mismatchedPosition = Self.position(1)
        let document = Self.makeDocument(
            queries: queries,
            widgets: [
                DashboardWidget(
                    position: alignedPosition,
                    kind: .known(.scatter),
                    range: "1h",
                    step: "5m",
                    xQuery: "x_30m_1m",
                    yQuery: "y_30m_1m"
                ),
                DashboardWidget(
                    position: mismatchedPosition,
                    kind: .known(.scatter),
                    range: "1h",
                    step: "5m",
                    xQuery: "x_30m_1m",
                    yQuery: "y_2h_1m"
                ),
            ]
        )

        let plan = DashboardQueryPlanner.compile(document: document, now: Self.referenceNow)
        guard case .executable(let execution) = plan.widgetPlan(at: alignedPosition)?.state,
            case .metric(let xRequest) = execution.primaryRequest,
            case .metric(let yRequest)? = execution.pairedSecondaryRequest
        else {
            Issue.record("Expected aligned scatter widget to compile using named-query range and step")
            return
        }
        let expectedFrom = Self.referenceNow.addingTimeInterval(-1_800)
        #expect(xRequest.window.from == expectedFrom && xRequest.window.to == Self.referenceNow)
        #expect(yRequest.window.from == expectedFrom && yRequest.window.to == Self.referenceNow)
        #expect(xRequest.step == 60 && yRequest.step == 60)

        guard case .failed = plan.widgetPlan(at: mismatchedPosition)?.state else {
            Issue.record("Expected scatter widget with mismatched named-query ranges (30m vs 2h) to fail closed")
            return
        }
    }

    @Test("Mirrors Go fail-closed rejections for scatter queries, compatibility, disallowed fields, and service_graph")
    func rejectsInvalidScatterConfigurationsFailClosed() {
        let invalidWidgets = Self.makeInvalidScatterWidgets()
        let document = Self.makeDocument(queries: Self.makeInvalidScatterQueries(), widgets: invalidWidgets)
        let plan = DashboardQueryPlanner.compile(document: document, now: Self.referenceNow)
        #expect(plan.requests.isEmpty)
        for widget in invalidWidgets {
            guard case .failed = plan.widgetPlan(at: widget.position)?.state else {
                Issue.record("Expected planning failure for widget at \(widget.position)")
                continue
            }
        }
    }

    @Test("DashboardStore waits for both requests, surfaces secondary errors, and discards stale variable responses")
    @MainActor
    func storeWaitsForPairAndDiscardsStaleResponses() async {
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.referenceNow)
        let failY = LockedTestBox<Bool>(false)
        services.metrics.setMetricQueryHandler { query in
            if query.name == "http.server.duration_ms" && failY.value {
                throw ObserveError.unreachable(message: "Y axis unavailable")
            }
            return Self.makeStoreMetricResult(for: query)
        }

        let position = Self.position(0)
        let document = Self.makeDocument(
            widgets: [
                DashboardWidget(
                    position: position,
                    kind: .known(.scatter),
                    whereFilters: ["env": "$env"],
                    step: "1m",
                    xQuery: "request_size",
                    yQuery: "request_latency"
                )
            ]
        )

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        defer { store.onDisappear() }
        await store.waitForActiveRefresh()
        guard case .loaded(.metricPair(let xResult, let yResult)) = store.widgetState(at: position)?.loadState else {
            Issue.record("Expected .loaded(.metricPair) state")
            return
        }
        #expect(xResult.series.first?.points.first?.values["avg"] == 42)
        #expect(yResult.series.first?.points.first?.values["p99"] == 42)

        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()
        guard case .loaded(.metricPair(let updatedX, let updatedY)) = store.widgetState(at: position)?.loadState else {
            Issue.record("Expected updated .metricPair after variable change")
            return
        }
        #expect(updatedX.series.first?.points.first?.values["avg"] == 999)
        #expect(updatedY.series.first?.points.first?.values["p99"] == 999)

        failY.value = true
        clock.advance(by: 30)
        await store.refresh()
        guard case .executable(let staleState) = store.widgetState(at: position) else {
            Issue.record("Expected executable state on secondary refresh failure")
            return
        }
        #expect(staleState.refreshError != nil && staleState.isLoaded)
    }
}

extension DashboardScatterPlannerAndStoreTests {
    private static let referenceNow = Date(timeIntervalSince1970: 1_770_003_600)

    private static func position(_ index: Int) -> DashboardWidgetPosition {
        DashboardWidgetPosition(sectionID: "correlation", rowIndex: 0, widgetIndex: index)
    }

    private static func makeDocument(
        variables: [DashboardVariable] = [
            DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")
        ],
        queries: [String: DashboardNamedQuery] = [
            "request_size": DashboardNamedQuery(
                metric: "http.request.size_bytes",
                groupBy: ["service"],
                aggregation: .avg
            ),
            "request_latency": DashboardNamedQuery(
                metric: "http.server.duration_ms",
                groupBy: ["service"],
                aggregation: .p99
            ),
        ],
        formulas: [String: String] = ["ratio": "request_latency / request_size"],
        widgets: [DashboardWidget]
    ) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "payload-vs-latency",
            title: "Request size vs latency",
            project: "checkout-api",
            range: "1h",
            variables: variables,
            queries: queries,
            formulas: formulas,
            sections: [
                DashboardSection(
                    id: "correlation",
                    title: "Correlation",
                    rows: [DashboardRow(height: .tall, widgets: widgets)]
                )
            ]
        )
    }

    private static func makeInvalidScatterQueries() -> [String: DashboardNamedQuery] {
        [
            "x_grouped": DashboardNamedQuery(
                metric: "http.request.size_bytes", groupBy: ["service"], aggregation: .avg),
            "y_grouped": DashboardNamedQuery(
                metric: "http.server.duration_ms", groupBy: ["service"], aggregation: .p99),
            "y_ungrouped": DashboardNamedQuery(metric: "http.server.duration_ms", aggregation: .p99),
            "y_other": DashboardNamedQuery(metric: "http.server.duration_ms", groupBy: ["region"], aggregation: .p99),
            "logs_q": DashboardNamedQuery(source: .logs, levels: [.error]),
            "top_q": DashboardNamedQuery(metric: "http.server.duration_ms", groupBy: ["service"], top: 5),
            "step_1m": DashboardNamedQuery(metric: "http.request.size_bytes", groupBy: ["service"], step: "1m"),
            "step_5m": DashboardNamedQuery(metric: "http.server.duration_ms", groupBy: ["service"], step: "5m"),
            "range_30m": DashboardNamedQuery(metric: "http.request.size_bytes", groupBy: ["service"], range: "30m"),
            "range_2h": DashboardNamedQuery(metric: "http.server.duration_ms", groupBy: ["service"], range: "2h"),
        ]
    }

    private static func makeInvalidScatterWidgets() -> [DashboardWidget] {
        [
            DashboardWidget(position: position(0), kind: .known(.scatter), yQuery: "y_grouped"),
            DashboardWidget(position: position(1), kind: .known(.scatter), xQuery: "missing", yQuery: "y_grouped"),
            DashboardWidget(position: position(2), kind: .known(.scatter), xQuery: "ratio", yQuery: "y_grouped"),
            DashboardWidget(position: position(3), kind: .known(.scatter), xQuery: "logs_q", yQuery: "y_grouped"),
            DashboardWidget(position: position(4), kind: .known(.scatter), xQuery: "top_q", yQuery: "y_grouped"),
            DashboardWidget(position: position(5), kind: .known(.scatter), xQuery: "step_1m", yQuery: "step_5m"),
            DashboardWidget(position: position(6), kind: .known(.scatter), xQuery: "step_1m", yQuery: "y_grouped"),
            DashboardWidget(position: position(7), kind: .known(.scatter), xQuery: "range_30m", yQuery: "range_2h"),
            DashboardWidget(position: position(8), kind: .known(.scatter), xQuery: "x_grouped", yQuery: "y_ungrouped"),
            DashboardWidget(position: position(9), kind: .known(.scatter), xQuery: "x_grouped", yQuery: "y_other"),
            DashboardWidget(
                position: position(10),
                kind: .known(.scatter),
                aggregation: .avg,
                xQuery: "x_grouped",
                yQuery: "y_grouped"
            ),
            DashboardWidget(
                position: position(11),
                kind: .known(.scatter),
                xQuery: "x_grouped",
                yQuery: "y_grouped",
                maxPoints: 0
            ),
            DashboardWidget(
                position: position(12),
                kind: .known(.timeseries),
                query: "x_grouped",
                xLabel: "Not allowed"
            ),
            DashboardWidget(
                position: position(13),
                kind: .known(.serviceGraph),
                project: "checkout-api",
                maxPoints: 100
            ),
            DashboardWidget(
                position: position(14),
                kind: .known(.diagram),
                xQuery: "x_grouped",
                mermaid: "flowchart LR\n  A --> B"
            ),
        ]
    }

    private static func makeStoreMetricResult(for query: MetricQuery) -> MetricQueryResult {
        let value: Double = (query.whereFilters["env"] == "staging") ? 999 : 42
        let agg = query.aggregations.first ?? .avg
        return MetricQueryResult(
            name: query.name,
            from: referenceNow.addingTimeInterval(-3_600),
            to: referenceNow,
            step: 60,
            series: [
                MetricSeries(
                    name: query.name,
                    type: .distribution,
                    labels: ["service": "checkout"],
                    points: [
                        MetricPoint(
                            timestamp: referenceNow.addingTimeInterval(-60),
                            values: [agg.rawValue: value],
                            count: 5
                        )
                    ]
                )
            ]
        )
    }
}
