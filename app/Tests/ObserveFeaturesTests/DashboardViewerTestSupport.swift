// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import SwiftUI

internal struct MixedStatePositions {
    let loaded = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0)
    let empty = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 1)
    let failed = DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 2)
    let stale = DashboardWidgetPosition(sectionID: "s1", rowIndex: 1, widgetIndex: 0)
    let formula = DashboardWidgetPosition(sectionID: "s1", rowIndex: 1, widgetIndex: 1)
    let histogram = DashboardWidgetPosition(sectionID: "s1", rowIndex: 1, widgetIndex: 2)
    let unknown = DashboardWidgetPosition(sectionID: "s1", rowIndex: 2, widgetIndex: 0)
    let slow = DashboardWidgetPosition(sectionID: "s1", rowIndex: 2, widgetIndex: 1)
}

internal struct MixedStateWidgets {
    let loaded: DashboardWidget
    let empty: DashboardWidget
    let failed: DashboardWidget
    let stale: DashboardWidget
    let formula: DashboardWidget
    let histogram: DashboardWidget
    let unknown: DashboardWidget
    let slow: DashboardWidget
}

internal struct MixedStateEnvironment {
    let store: DashboardStore
    let positions: MixedStatePositions
    let widgets: MixedStateWidgets
    let failBrokenMetric: LockedTestBox<Bool>
    let failStaleMetric: LockedTestBox<Bool>
    let pendingGate: FakeSuspensionGate
}

internal enum DashboardViewerTestSupport {
    @MainActor
    static func makeStore(
        document: DashboardDocument,
        revision: Int64 = 1,
        services: FakeObserveServices,
        clock: DashboardTestClock
    ) async -> DashboardStore {
        let record = DashboardRuntimeTestFixtures.makePublishedRecord(
            document: document,
            revision: revision,
            updatedAt: clock.now
        )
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
            now: { clock.now }
        )
    }

    static func statWidget(
        section: String,
        row: Int,
        index: Int,
        title: String,
        metric: String,
        span: Int? = nil,
        whereFilters: [String: String] = [:]
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: section, rowIndex: row, widgetIndex: index),
            kind: .known(.stat),
            title: title,
            span: span,
            metric: metric,
            whereFilters: whereFilters,
            aggregation: .p99
        )
    }

    static func singleStatBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "checkout",
            title: "Checkout health",
            range: "1h",
            refresh: "15s",
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                statWidget(
                                    section: "overview",
                                    row: 0,
                                    index: 0,
                                    title: "p99 checkout",
                                    metric: "api.latency"
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    static func variablesBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "vars-board",
            title: "Variables",
            variables: [
                DashboardVariable(name: "env", values: ["prod", "staging"], defaultValue: "prod"),
                DashboardVariable(name: "service", from: .dimension, defaultValue: "checkout-api"),
                DashboardVariable(name: "region", from: .dimension),
            ],
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                statWidget(
                                    section: "overview",
                                    row: 0,
                                    index: 0,
                                    title: "Latency",
                                    metric: "api.latency",
                                    whereFilters: ["service": "$service", "env": "$env"]
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    static func collapsibleBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "collapse-board",
            title: "Collapsible",
            sections: [
                DashboardSection(
                    id: "visible",
                    title: "Visible",
                    collapsed: false,
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                statWidget(
                                    section: "visible",
                                    row: 0,
                                    index: 0,
                                    title: "Visible metric",
                                    metric: "visible.metric"
                                )
                            ]
                        )
                    ]
                ),
                DashboardSection(
                    id: "hidden",
                    title: "Deep dive",
                    collapsed: true,
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                statWidget(
                                    section: "hidden",
                                    row: 0,
                                    index: 0,
                                    title: "Hidden metric",
                                    metric: "hidden.metric"
                                )
                            ]
                        )
                    ]
                ),
            ]
        )
    }

    static func noteBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "checkout",
            title: "Checkout",
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.note),
                                    title: "Runbook",
                                    markdown: "Check upstream payments."
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }

    static func hostedBoard() -> DashboardDocument {
        DashboardDocument(
            dashboard: "hosted-board",
            title: "Hosted board",
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [
                        DashboardRow(
                            height: .compact,
                            widgets: [
                                statWidget(
                                    section: "overview",
                                    row: 0,
                                    index: 0,
                                    title: "Latency",
                                    metric: "api.latency",
                                    span: 6
                                ),
                                DashboardWidget(
                                    position: DashboardWidgetPosition(
                                        sectionID: "overview",
                                        rowIndex: 0,
                                        widgetIndex: 1
                                    ),
                                    kind: .known(.note),
                                    title: "Context",
                                    span: 6,
                                    markdown: "All systems nominal."
                                ),
                            ]
                        )
                    ]
                )
            ]
        )
    }
}

extension DashboardViewerTestSupport {
    @MainActor
    static func makeMixedStatesEnvironment(blockSlowMetric: Bool = true) async -> MixedStateEnvironment {
        let services = FakeObserveServices()
        let clock = DashboardTestClock()
        let failBroken = LockedTestBox(true)
        let failStale = LockedTestBox(false)
        let gate = FakeSuspensionGate()
        configureMixedMetricHandler(
            services: services,
            clock: clock,
            failBroken: failBroken,
            failStale: failStale,
            gate: blockSlowMetric ? gate : nil
        )

        let pos = MixedStatePositions()
        let widgets = makeMixedWidgets(pos: pos)
        let document = DashboardDocument(
            dashboard: "mixed-states",
            title: "Mixed states",
            queries: [
                "errors": DashboardNamedQuery(source: .logs, levels: [.error]),
                "total": DashboardNamedQuery(metric: "ok.metric"),
            ],
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "All states",
                    rows: [
                        DashboardRow(height: .compact, widgets: [widgets.loaded, widgets.empty, widgets.failed]),
                        DashboardRow(height: .medium, widgets: [widgets.stale, widgets.formula, widgets.histogram]),
                        DashboardRow(height: .tall, widgets: [widgets.unknown, widgets.slow]),
                    ]
                )
            ]
        )
        let store = await makeStore(document: document, services: services, clock: clock)
        return MixedStateEnvironment(
            store: store,
            positions: pos,
            widgets: widgets,
            failBrokenMetric: failBroken,
            failStaleMetric: failStale,
            pendingGate: gate
        )
    }

    private static func makeMixedWidgets(pos: MixedStatePositions) -> MixedStateWidgets {
        MixedStateWidgets(
            loaded: statWidget(section: "s1", row: 0, index: 0, title: "Loaded", metric: "ok.metric"),
            empty: statWidget(section: "s1", row: 0, index: 1, title: "Empty", metric: "empty.metric"),
            failed: statWidget(section: "s1", row: 0, index: 2, title: "Broken", metric: "broken.metric"),
            stale: statWidget(section: "s1", row: 1, index: 0, title: "Stale", metric: "stale.metric"),
            formula: DashboardWidget(
                position: pos.formula,
                kind: .known(.stat),
                title: "Error rate",
                formula: "errors / total * 100"
            ),
            histogram: DashboardWidget(
                position: pos.histogram,
                kind: .known(.histogram),
                title: "Distribution",
                metric: "ok.metric"
            ),
            unknown: DashboardWidget(
                position: pos.unknown,
                kind: .unsupported(type: "sankey_flow", rawObject: ["type": .string("sankey_flow")]),
                title: "Future chart"
            ),
            slow: statWidget(section: "s1", row: 2, index: 1, title: "Slow", metric: "slow.metric")
        )
    }

    private static func configureMixedMetricHandler(
        services: FakeObserveServices,
        clock: DashboardTestClock,
        failBroken: LockedTestBox<Bool>,
        failStale: LockedTestBox<Bool>,
        gate: FakeSuspensionGate?
    ) {
        services.metrics.setMetricDistributionResponse(
            .failure(.notFound(message: "Unsupported endpoint"))
        )
        services.metrics.setBatchMetricsHandler { _ in
            throw ObserveError.notFound(message: "Batch metrics endpoint not supported")
        }
        services.metrics.setMetricQueryHandler { request in
            switch request.name {
            case "empty.metric":
                return MetricQueryResult(
                    name: request.name,
                    from: clock.now.addingTimeInterval(-3_600),
                    to: clock.now,
                    step: 60,
                    series: []
                )
            case "broken.metric" where failBroken.value:
                throw ObserveError.serverError(statusCode: 503, message: "Upstream timeout")
            case "stale.metric" where failStale.value:
                throw ObserveError.unreachable(message: "Temporary disconnect")
            case "slow.metric":
                if let gate {
                    try await gate.wait()
                }
                return DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: 12, at: clock.now)
            default:
                return DashboardRuntimeTestFixtures.makeMetricResult(name: request.name, value: 100, at: clock.now)
            }
        }
    }

    @MainActor
    static func makeSampleRegistry() -> DashboardWidgetRendererRegistry {
        var metrics = DashboardWidgetRendererRegistry()
        metrics.register(
            .stat,
            registration: DashboardWidgetRegistration(
                chrome: { context in
                    DashboardWidgetCardChrome(
                        subtitle: context.widget.metric,
                        severity: .healthy,
                        accessibilityValue: "321 ms"
                    )
                },
                makeBody: { context in
                    Text("Rendered \(context.widget.title ?? "")")
                }
            )
        )
        var operational = DashboardWidgetRendererRegistry()
        operational.register(.note) { context in
            Text(context.widget.markdown ?? "")
        }
        return DashboardWidgetRendererRegistry.combining([metrics, operational])
    }
}
