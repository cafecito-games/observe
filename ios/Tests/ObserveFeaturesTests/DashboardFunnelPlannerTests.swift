// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Funnel Planner & Store")
struct DashboardFunnelPlannerTests {
    private static let now = Date(timeIntervalSince1970: 1_700_003_600)

    private func makeCheckoutFunnelDocument(position: DashboardWidgetPosition) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "checkout-conversion",
            title: "Checkout conversion",
            project: "checkout-api",
            variables: [
                DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod"),
                DashboardVariable(name: "region", from: .dimension),
            ],
            queries: [
                "cart_q": DashboardNamedQuery(
                    metric: "checkout.stage.cart", whereFilters: ["env": "$env"], aggregation: .sum
                ),
                "ship_log": DashboardNamedQuery(
                    source: .logs, search: "event:shipping_entered", whereFilters: ["env": "$env"]
                ),
                "paid_q": DashboardNamedQuery(
                    metric: "checkout.stage.paid", whereFilters: ["env": "$env"], aggregation: .sum
                ),
            ],
            formulas: ["paid_named": "paid_q"],
            sections: [
                DashboardSection(
                    id: "conversion",
                    title: "Conversion",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: position,
                                    kind: .known(.funnel),
                                    title: "Checkout funnel",
                                    whereFilters: ["region": "$region"],
                                    unit: "users",
                                    steps: [
                                        DashboardFunnelStep(id: "cart", label: "Cart viewed", query: "cart_q"),
                                        DashboardFunnelStep(label: "Shipping log", query: "ship_log"),
                                        DashboardFunnelStep(label: "Paid", formula: "paid_named"),
                                    ],
                                    funnelLayout: .horizontal
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    @Test("Planner compiles funnel into one atomic batch request and discovers step metrics")
    func compilesAtomicBatchRequestAndDiscoversVariables() throws {
        let position = DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0)
        let document = makeCheckoutFunnelDocument(position: position)

        let referenced = DashboardVariableResolver.collectReferencedMetrics(in: document)
        #expect(Set(referenced.map(\.metricName)) == ["checkout.stage.cart", "checkout.stage.paid"])

        let discovery = DashboardMetricDiscovery(
            metricsByProject: [
                "checkout-api": [
                    MetricNameInfo(
                        projectID: "checkout-api",
                        name: "checkout.stage.cart",
                        type: .counter,
                        seriesCount: 2,
                        attributes: ["region": ["us-east", "eu-west"]]
                    )
                ]
            ]
        )
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(selectedVariables: ["env": "prod", "region": "us-east"]),
            metricDiscovery: discovery,
            now: Self.now
        )

        #expect(plan.requests.count == 1)
        let widgetPlan = try #require(plan.widgetPlan(at: position))
        guard case .executable(let execution) = widgetPlan.state,
            case .metricBatch(let batch) = execution.primaryRequest,
            let funnelTarget = execution.funnelTarget
        else {
            Issue.record("Expected executable metricBatch with funnelTarget, got \(widgetPlan.state)")
            return
        }

        #expect(execution.formulaTarget == nil)
        #expect(batch.queries.count == 3 && batch.formulas.count == 3)
        #expect(funnelTarget.layout == .horizontal && funnelTarget.unit == "users")
        #expect(funnelTarget.stages.map(\.stageID) == ["cart", "ship_log", "paid_named"])

        for (index, formula) in batch.formulas.enumerated() {
            #expect(formula.output == .scalar && formula.aggregationOrder == .before)
            #expect(formula.name == funnelTarget.stages[index].formulaName)
        }
        #expect(batch.formulas.map(\.aggregation) == [.sum, .count, .sum])

        let cartLeaf = try #require(batch.queries.first { $0.name == "cart_q" })
        #expect(cartLeaf.project == "checkout-api")
        #expect(
            cartLeaf.whereFilters == [
                DashboardCanonicalFilter(key: "env", value: "prod"),
                DashboardCanonicalFilter(key: "region", value: "us-east"),
            ]
        )
    }

    private static func makeFunnelStep(
        label: String,
        query: String? = nil,
        formula: String? = nil,
        id: String? = nil
    ) -> DashboardFunnelStep {
        DashboardFunnelStep(id: id, label: label, query: query, formula: formula)
    }

    private func makeInvalidFunnelWidgets(at position: DashboardWidgetPosition) -> [DashboardWidget] {
        [
            DashboardWidget(
                position: position, kind: .known(.funnel),
                steps: [Self.makeFunnelStep(label: "Only one", query: "cart")]
            ),
            DashboardWidget(
                position: position, kind: .known(.funnel),
                steps: [
                    Self.makeFunnelStep(label: "One", query: "cart"),
                    Self.makeFunnelStep(label: "Two", query: "paid", id: "cart"),
                ]
            ),
            DashboardWidget(
                position: position, kind: .known(.funnel),
                steps: [
                    Self.makeFunnelStep(label: "One", query: "cart"),
                    Self.makeFunnelStep(label: "Two", formula: "cart + paid"),
                ]
            ),
            DashboardWidget(
                position: position, kind: .known(.funnel),
                steps: [
                    Self.makeFunnelStep(label: "One", query: "cart"),
                    Self.makeFunnelStep(label: "Two", query: "grouped"),
                ]
            ),
            DashboardWidget(
                position: position, kind: .known(.funnel),
                steps: [
                    Self.makeFunnelStep(label: "One", query: "cart"), Self.makeFunnelStep(label: "Two", query: "avg_q"),
                ]
            ),
            DashboardWidget(
                position: position, kind: .known(.funnel),
                steps: [
                    Self.makeFunnelStep(label: "One", query: "cart"),
                    Self.makeFunnelStep(label: "Two", query: "other_window"),
                ]
            ),
            DashboardWidget(position: position, kind: .known(.serviceGraph), project: "api", funnelLayout: .horizontal),
            DashboardWidget(
                position: position, kind: .known(.diagram),
                steps: [
                    Self.makeFunnelStep(label: "One", query: "cart"), Self.makeFunnelStep(label: "Two", query: "paid"),
                ],
                mermaid: "flowchart LR\n  a --> b\n"
            ),
        ]
    }

    @Test("Planner rejects invalid funnel configurations and disallowed funnel options on sibling widgets")
    func plannerRejectsInvalidFunnelsFailClosed() {
        let position = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let baseQueries: [String: DashboardNamedQuery] = [
            "cart": DashboardNamedQuery(metric: "m.cart", aggregation: .sum),
            "paid": DashboardNamedQuery(metric: "m.paid", aggregation: .sum),
            "grouped": DashboardNamedQuery(metric: "m.g", groupBy: ["region"], aggregation: .sum),
            "avg_q": DashboardNamedQuery(metric: "m.avg", aggregation: .avg),
            "other_window": DashboardNamedQuery(metric: "m.w", aggregation: .sum, range: "24h"),
        ]

        for widget in makeInvalidFunnelWidgets(at: position) {
            let document = DashboardDocument(
                version: 1, dashboard: "bad-funnel", title: "Bad",
                queries: baseQueries,
                sections: [
                    DashboardSection(id: "s", title: "S", rows: [DashboardRow(height: .medium, widgets: [widget])])
                ]
            )
            let plan = DashboardQueryPlanner.compile(document: document, now: Self.now)
            let state = plan.widgetPlan(at: position)?.state
            guard case .failed = state else {
                Issue.record(
                    "Expected .failed state for invalid widget \(widget.rawType), got \(String(describing: state))"
                )
                continue
            }
        }
    }
}

@Suite("Dashboard Funnel Store Runtime")
struct DashboardFunnelStoreTests {
    private static let now = Date(timeIntervalSince1970: 1_700_003_600)

    private func makeStoreTestDocument(position: DashboardWidgetPosition) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "checkout-conversion",
            title: "Checkout conversion",
            project: "checkout-api",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "cart": DashboardNamedQuery(metric: "m.cart", whereFilters: ["env": "$env"], aggregation: .sum),
                "paid": DashboardNamedQuery(metric: "m.paid", whereFilters: ["env": "$env"], aggregation: .sum),
            ],
            sections: [
                DashboardSection(
                    id: "conversion",
                    title: "Conversion",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: position,
                                    kind: .known(.funnel),
                                    title: "Checkout funnel",
                                    steps: [
                                        DashboardFunnelStep(id: "cart", label: "Cart", query: "cart"),
                                        DashboardFunnelStep(id: "paid", label: "Paid", query: "paid"),
                                    ]
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private func configureBatchHandler(
        services: FakeObserveServices,
        valuesProvider: @escaping @Sendable () -> Result<[Double], ObserveError>
    ) {
        services.metrics.setBatchMetricsHandler { request in
            let values = try valuesProvider().get()
            let formulas = request.formulas.enumerated().map { index, formula in
                BatchFormulaResult(
                    name: formula.name,
                    output: .scalar,
                    series: [BatchMetricSeries(value: values[min(index, values.count - 1)])]
                )
            }
            return BatchMetricsResult(
                from: Self.now.addingTimeInterval(-3600), to: Self.now, step: 60, formulas: formulas
            )
        }
    }

    @Test("DashboardStore retains valid funnel with refreshError and invalidates on scope change")
    @MainActor
    func storeRetainsValidFunnelWithRefreshErrorAndInvalidatesOnScopeChange() async throws {
        let position = DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0)
        let document = makeStoreTestDocument(position: position)
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.now)
        let shouldFail = LockedTestBox(false)
        configureBatchHandler(services: services) {
            shouldFail.withLock { $0 }
                ? .failure(.serverError(statusCode: 500, message: "upstream failure"))
                : .success([100, 40])
        }

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        guard case .executable(let initialState) = store.widgetState(at: position),
            case .loaded(.funnel(let funnelData)) = initialState.loadState
        else {
            Issue.record("Expected loaded funnel data")
            return
        }
        #expect(funnelData.stages.map(\.stageID) == ["cart", "paid"] && funnelData.hasValidRuntimeTelemetry)

        shouldFail.withLock { $0 = true }
        await store.refresh()
        if case .executable(let retainedState) = store.widgetState(at: position) {
            #expect(retainedState.refreshError != nil)
            guard case .loaded(.funnel(let retained)) = retainedState.loadState else {
                Issue.record("Expected valid funnel data retained alongside refreshError")
                return
            }
            #expect(retained.hasValidRuntimeTelemetry)
        }

        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()
        if case .executable(let stagingState) = store.widgetState(at: position), case .loaded = stagingState.loadState {
            Issue.record("Expected last-good prod funnel cache to be invalidated on env=staging change")
        }
    }

    @Test("DashboardStore refuses caching invalid negative funnel telemetry into lastGood")
    @MainActor
    func storeRefusesCachingInvalidNegativeFunnelTelemetry() async throws {
        let position = DashboardWidgetPosition(sectionID: "conversion", rowIndex: 0, widgetIndex: 0)
        let document = makeStoreTestDocument(position: position)
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Self.now)
        let shouldFail = LockedTestBox(false)
        configureBatchHandler(services: services) {
            shouldFail.withLock { $0 }
                ? .failure(.serverError(statusCode: 500, message: "upstream failure"))
                : .success([100, -5])
        }

        let store = await DashboardViewerTestSupport.makeStore(document: document, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        shouldFail.withLock { $0 = true }
        await store.refresh()
        if case .executable(let afterNegativeFail) = store.widgetState(at: position) {
            if case .loaded(.funnel(let retained)) = afterNegativeFail.loadState {
                #expect(
                    retained.hasValidRuntimeTelemetry,
                    "Invalid negative funnel data must never be cached as lastGood"
                )
            }
        }
    }
}
