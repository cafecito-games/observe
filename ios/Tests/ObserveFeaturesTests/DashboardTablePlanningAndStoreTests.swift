// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Table Planning, Coalescing & Runtime Store")
struct DashboardTablePlanningAndStoreTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_770_000_000)

    @Test("Deduplicates identical column requests, coalesces formula columns, and discovers variable dimensions")
    func planningDeduplicationCoalescingAndDiscovery() throws {
        let document = Self.makeCoalescingDocument()
        let discovery = DashboardMetricDiscovery(
            metricsByProject: [
                "checkout-api": [
                    MetricNameInfo(
                        projectID: "checkout-api",
                        name: "http.requests",
                        type: .counter,
                        seriesCount: 2,
                        attributes: ["env": ["prod", "staging"]]
                    )
                ]
            ]
        )
        let plan = DashboardQueryPlanner.compile(
            document: document,
            viewerState: DashboardViewerState(),
            metricDiscovery: discovery,
            now: Self.baseNow
        )

        #expect(plan.selectedVariables["env"] == "prod")
        let widgetPlan = try #require(plan.allWidgets.first)
        guard case .executable(let execution) = widgetPlan.state, let tablePlan = execution.tablePlan else {
            Issue.record("Expected executable table plan, got \(String(describing: widgetPlan.state))")
            return
        }

        #expect(tablePlan.groupDimensions == ["service", "region"])
        #expect(tablePlan.defaultSortColumnID == "err_rate")
        #expect(tablePlan.defaultSortDirection == DashboardTableSortDirection.desc)
        #expect(tablePlan.rowLimit == 20)
        #expect(tablePlan.columns[0].explicitStep == 60)

        #expect(execution.requestKeys.count == 2)
        #expect(plan.requests.count == 2)
        let batchCount = execution.requestKeys.filter {
            if case .metricBatch = $0 { return true }
            return false
        }.count
        #expect(batchCount == 1)
        #expect(tablePlan.columns[2].requestKey == tablePlan.columns[3].requestKey)
        #expect(tablePlan.columns[2].formulaTarget?.sparklineFormulaName != nil)
        #expect(tablePlan.columns[3].formulaTarget?.sparklineFormulaName == nil)
    }

    @Test("Rejects incompatible group keys, duplicate IDs, log queries, top > 0, and invalid sort fail-closed")
    func planningRejectsInvalidTableConfigurations() {
        for (label, widget) in Self.invalidTableWidgets() {
            let doc = DashboardDocument(
                dashboard: "invalid-table",
                title: "Invalid Table",
                queries: Self.invalidValidationQueries,
                sections: [
                    DashboardSection(id: "s", title: "S", rows: [DashboardRow(height: .tall, widgets: [widget])])
                ]
            )
            let plan = DashboardQueryPlanner.compile(document: doc, now: Self.baseNow)
            if case .failed = plan.allWidgets.first?.state {
                // Expected fail-closed rejection.
            } else {
                Issue.record(
                    "Expected planning failure for \(label), got \(String(describing: plan.allWidgets.first?.state))")
            }
        }
    }

    @Test("Projects partial column failures distinctly and invalidates stale last-good cache on scope change")
    @MainActor
    func partialColumnFailureAndLastGoodInvalidation() async throws {
        let document = Self.makeRuntimeDocument()
        let services = FakeObserveServices()
        Self.configurePartialFailureHandler(on: services)

        let store = await DashboardViewerTestSupport.makeStore(
            document: document,
            services: services,
            clock: DashboardTestClock(Self.baseNow)
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        let position = DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0)
        guard case .executable(let execState) = store.widgetState(at: position),
            case .loaded(.metricTable(_, let columns)) = execState.loadState
        else {
            Issue.record("Expected loaded metricTable with partial failure")
            return
        }
        #expect(columns.count == 2)
        if case .metric = columns[0].payload {} else { Issue.record("Expected healthy column 0") }
        if case .failed = columns[1].payload {} else { Issue.record("Expected failed column 1") }

        Self.configureAllSuccessHandler(on: services)
        await store.refresh()

        services.metrics.setMetricQueryHandler { _ in
            throw ObserveError.serverError(statusCode: 500, message: "backend down")
        }
        store.setSelectedVariable("staging", for: "env")
        await store.waitForActiveRefresh()

        guard case .executable(let afterScopeChange) = store.widgetState(at: position),
            case .failed = afterScopeChange.loadState
        else {
            Issue.record("Expected stale lastGoodWidgets to invalidate on variable change")
            return
        }
    }
}

extension DashboardTablePlanningAndStoreTests {
    private static let invalidValidationQueries: [String: DashboardNamedQuery] = [
        "svc_region": DashboardNamedQuery(metric: "http.requests", groupBy: ["service", "region"], aggregation: .rate),
        "svc_only": DashboardNamedQuery(metric: "http.errors", groupBy: ["service"], aggregation: .rate),
        "ungrouped": DashboardNamedQuery(metric: "http.requests", aggregation: .sum),
        "top_query": DashboardNamedQuery(metric: "http.requests", groupBy: ["service", "region"], top: 5),
        "log_query": DashboardNamedQuery(source: .logs, levels: [.error]),
    ]

    private static func invalidTableWidgets() -> [(String, DashboardWidget)] {
        [
            (
                "incompatible group keys",
                makeTableWidget(columns: [
                    DashboardTableColumn(id: "a", query: "svc_region"),
                    DashboardTableColumn(id: "b", query: "svc_only"),
                ])
            ),
            (
                "duplicate column IDs",
                makeTableWidget(columns: [
                    DashboardTableColumn(id: "a", query: "svc_region"),
                    DashboardTableColumn(id: "a", query: "svc_region"),
                ])
            ),
            ("empty columns", makeTableWidget(columns: [])),
            ("ungrouped query", makeTableWidget(columns: [DashboardTableColumn(id: "a", query: "ungrouped")])),
            ("log query", makeTableWidget(columns: [DashboardTableColumn(id: "a", query: "log_query")])),
            ("top > 0 on query", makeTableWidget(columns: [DashboardTableColumn(id: "a", query: "top_query")])),
            (
                "invalid sort column",
                makeTableWidget(
                    columns: [DashboardTableColumn(id: "a", query: "svc_region")],
                    sort: DashboardTableSort(column: "missing")
                )
            ),
        ]
    }

    private static func makeTableWidget(
        columns: [DashboardTableColumn],
        sort: DashboardTableSort? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.table),
            title: "Test",
            columns: columns,
            sort: sort
        )
    }

    private static func makeCoalescingDocument() -> DashboardDocument {
        DashboardDocument(
            dashboard: "table-plan",
            title: "Table Plan",
            project: "checkout-api",
            variables: [DashboardVariable(name: "env", from: .dimension, defaultValue: "prod")],
            queries: [
                "rps": DashboardNamedQuery(
                    metric: "http.requests", whereFilters: ["env": "$env"],
                    groupBy: ["service", "region"], aggregation: .rate
                ),
                "errors": DashboardNamedQuery(
                    metric: "http.errors", whereFilters: ["env": "$env"],
                    groupBy: ["region", "service"], aggregation: .rate
                ),
            ],
            formulas: ["err_rate": "(errors / rps) * 100", "ok_rate": "100 - err_rate"],
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.table),
                                    title: "Services",
                                    step: "1m",
                                    limit: 20,
                                    columns: [
                                        DashboardTableColumn(id: "rps", label: "RPS", query: "rps", sparkline: true),
                                        DashboardTableColumn(id: "rps_dup", label: "RPS 2", query: "rps"),
                                        DashboardTableColumn(
                                            id: "err_rate", label: "Error %", formula: "err_rate",
                                            aggregation: .sum, aggregationOrder: .before, unit: "%", sparkline: true
                                        ),
                                        DashboardTableColumn(
                                            id: "ok_rate", label: "Success %", formula: "ok_rate", unit: "%"),
                                    ],
                                    sort: DashboardTableSort(column: "err_rate", direction: .desc)
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private static func makeRuntimeDocument() -> DashboardDocument {
        DashboardDocument(
            dashboard: "table-runtime",
            title: "Table Runtime",
            project: "checkout-api",
            variables: [DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod")],
            queries: [
                "rps": DashboardNamedQuery(
                    metric: "http.requests", whereFilters: ["env": "$env"],
                    groupBy: ["service"], aggregation: .rate
                ),
                "p99": DashboardNamedQuery(
                    metric: "http.duration", whereFilters: ["env": "$env"],
                    groupBy: ["service"], aggregation: .p99
                ),
            ],
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: [
                        DashboardRow(
                            height: .tall,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.table),
                                    title: "Services",
                                    columns: [
                                        DashboardTableColumn(id: "rps", label: "RPS", query: "rps", unit: "req/s"),
                                        DashboardTableColumn(id: "p99", label: "p99", query: "p99", unit: "ms"),
                                    ]
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    private static func configurePartialFailureHandler(on services: FakeObserveServices) {
        services.metrics.setMetricQueryHandler { query in
            if query.name == "http.duration" {
                throw ObserveError.serverError(statusCode: 503, message: "p99 unavailable")
            }
            return MetricQueryResult(
                name: query.name,
                from: baseNow.addingTimeInterval(-3600),
                to: baseNow,
                step: 60,
                series: [
                    MetricSeries(
                        name: query.name,
                        type: .counter,
                        unit: "req/s",
                        labels: ["service": "api"],
                        points: [MetricPoint(timestamp: baseNow, values: ["rate": 42], count: 1)],
                        summary: ["rate": 42]
                    )
                ]
            )
        }
    }

    private static func configureAllSuccessHandler(on services: FakeObserveServices) {
        services.metrics.setMetricQueryHandler { query in
            let aggKey = query.aggregations.first?.rawValue ?? "avg"
            return MetricQueryResult(
                name: query.name,
                from: baseNow.addingTimeInterval(-3600),
                to: baseNow,
                step: 60,
                series: [
                    MetricSeries(
                        name: query.name,
                        type: .counter,
                        unit: nil,
                        labels: ["service": "api"],
                        points: [MetricPoint(timestamp: baseNow, values: [aggKey: 15], count: 1)],
                        summary: [aggKey: 15]
                    )
                ]
            )
        }
    }
}
