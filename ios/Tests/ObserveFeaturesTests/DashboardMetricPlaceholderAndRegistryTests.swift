// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveFeatures
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@Suite("Dashboard Metric Placeholders, Registry & Hosting")
struct DashboardMetricRegistryTests {
    private typealias Fixtures = DashboardMetricWidgetTestSupport

    private struct FormulaCompatBoard {
        let doc: DashboardDocument
        let formulaWidgets: [DashboardWidget]
        let histogram: DashboardWidget
    }

    @Test("Formula and histogram widgets compile to dedicated endpoints and degrade to Needs server support on 404")
    @MainActor
    func formulaAndHistogramPlaceholdersAndZeroQueries() async {
        let compat = makeFormulaAndHistogramCompatBoard()
        for widget in compat.formulaWidgets {
            #expect(MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) == nil)
        }
        #expect(MetricWidgetPlaceholderResolver.placeholderCopy(for: compat.histogram) == nil)

        let services = FakeObserveServices()
        services.metrics.setBatchMetricsHandler { _ in
            throw ObserveError.notFound(message: "POST /v1/metrics/batch not found")
        }
        services.metrics.setMetricDistributionHandler { _ in
            throw ObserveError.notFound(message: "GET /v1/metrics/distribution not found")
        }
        let clock = DashboardTestClock(Fixtures.baseNow)
        let store = await DashboardViewerTestSupport.makeStore(document: compat.doc, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()
        #expect(services.metrics.recordedMetricQueries.isEmpty)
        #expect(services.metrics.recordedBatchMetricsRequests.count == 1)
        #expect(services.metrics.recordedMetricDistributionQueries.count == 1)
        #expect(store.refreshError == nil)
        for widget in compat.formulaWidgets {
            #expect(store.widgetState(at: widget.position) == .placeholder(.serverSupportRequired(.formula)))
        }
        #expect(store.widgetState(at: compat.histogram.position) == .placeholder(.serverSupportRequired(.histogram)))
    }

    private func makeFormulaAndHistogramCompatBoard() -> FormulaCompatBoard {
        let formulaWidgets = [
            Fixtures.makeWidget(positionIndex: 0, type: .stat, title: "Error rate", formula: "errors / total * 100"),
            Fixtures.makeWidget(positionIndex: 1, type: .timeseries, title: "Formula chart", formula: "a + b"),
            Fixtures.makeWidget(positionIndex: 2, type: .meter, title: "Formula meter", formula: "a / b", of: 100),
            Fixtures.makeWidget(positionIndex: 3, type: .bar, title: "Formula bar", formula: "a / b"),
            Fixtures.makeWidget(positionIndex: 4, type: .stackedArea, title: "Formula stack", formula: "a + b"),
            Fixtures.makeWidget(positionIndex: 5, type: .heatmap, title: "Formula heatmap", formula: "a + b"),
        ]
        let histogram = Fixtures.makeWidget(
            positionIndex: 6, type: .histogram, title: "Latency dist", metric: "api.latency")
        let doc = DashboardDocument(
            dashboard: "metrics-test",
            title: "Metrics Test",
            queries: [
                "errors": DashboardNamedQuery(source: .logs, levels: [.error]),
                "total": DashboardNamedQuery(metric: "api.requests", aggregation: .sum),
                "a": DashboardNamedQuery(metric: "api.a", aggregation: .sum),
                "b": DashboardNamedQuery(metric: "api.b", aggregation: .sum),
            ],
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: (formulaWidgets + [histogram]).map { DashboardRow(height: .medium, widgets: [$0]) }
                )
            ]
        )
        return FormulaCompatBoard(doc: doc, formulaWidgets: formulaWidgets, histogram: histogram)
    }

    @Test("DashboardWidgetRendererRegistry.metricWidgets registers all metric renderers and hosts cleanly")
    @MainActor
    func metricWidgetsRegistryAndSwiftUIHosting() async {
        let registry = DashboardWidgetRendererRegistry.metricWidgets()
        let expected: Set<DashboardWidgetType> = [
            .stat, .meter, .timeseries, .quantileBand, .stackedArea, .bar, .pie, .heatmap, .calendarHeatmap,
            .statusGrid, .histogram, .boxPlot, .funnel, .geoMap, .stateTimeline, .treemap, .scatter, .table,
        ]
        #expect(registry.registeredTypes == expected)

        let doc = makeAllMetricWidgetsBoard()
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Fixtures.baseNow)
        services.metrics.setMetricQueryHandler { query in
            Self.makeSampleResult(name: query.name)
        }
        services.metrics.setMetricDistributionHandler { query in
            Self.makeSampleDistributionResult(name: query.name)
        }

        let store = await DashboardViewerTestSupport.makeStore(document: doc, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()

        let iPadHost = UIHostingController(
            rootView: DashboardViewerView(
                store: store,
                rendererRegistry: registry,
                navigation: DashboardNavigationActions(router: AppRouter())
            )
            .environment(\.horizontalSizeClass, .regular)
        )
        iPadHost.view.frame = CGRect(x: 0, y: 0, width: 1_024, height: 1_200)
        iPadHost.view.layoutIfNeeded()
        #expect(iPadHost.view.bounds.width == 1_024)

        let iPhoneHost = UIHostingController(
            rootView: DashboardViewerView(store: store, rendererRegistry: registry)
                .environment(\.horizontalSizeClass, .compact)
                .environment(\.dynamicTypeSize, .accessibility5)
        )
        iPhoneHost.view.frame = CGRect(x: 0, y: 0, width: 390, height: 1_600)
        iPhoneHost.view.layoutIfNeeded()
        #expect(iPhoneHost.view.bounds.width == 390)
    }

    @Test("Quantile band breaks band segments when an interior requested quantile is missing")
    func quantileBandMissingInteriorCreatesBandGap() {
        let t0 = Fixtures.baseNow.addingTimeInterval(-180)
        let t1 = Fixtures.baseNow.addingTimeInterval(-120)
        let t2 = Fixtures.baseNow.addingTimeInterval(-60)
        let series = MetricSeries(
            name: "api.latency_ms",
            type: .distribution,
            unit: "ms",
            points: [
                MetricPoint(timestamp: t0, values: ["p50": 40, "p90": 90, "p99": 180], count: 20),
                MetricPoint(timestamp: t1, values: ["p50": 45, "p99": 190], count: 20),
                MetricPoint(timestamp: t2, values: ["p50": 50, "p90": 100, "p99": 210], count: 20),
            ]
        )
        let widget = Fixtures.makeWidget(type: .quantileBand, metric: "api.latency_ms")
        let outcome = QuantileBandWidgetPresentationBuilder.build(
            widget: widget,
            document: Fixtures.makeDocument(widgets: [widget]),
            data: .metric(
                primary: MetricQueryResult(name: "api.latency_ms", from: t0, to: t2, step: 60, series: [series]),
                previousWindow: nil
            ),
            locale: Fixtures.posix
        )
        guard case .loaded(let model) = outcome else {
            Issue.record("Expected loaded quantile_band, got \(outcome)")
            return
        }
        #expect(model.series[0].bandSegments.count == 2)
        #expect(model.series[0].bandSegments[0].samples.map(\.timestamp) == [t0])
        #expect(model.series[0].bandSegments[1].samples.map(\.timestamp) == [t2])
    }

    @Test("Paginated log pages (hasMore == true) fail closed instead of reporting truncated counts")
    func paginatedLogPagesFailClosed() {
        let log = LogRecord(
            timestamp: Fixtures.baseNow,
            projectID: "p1",
            level: .error,
            service: "api",
            body: "boom"
        )
        let truncated = LogPage(logs: [log], nextCursor: "cur-page-2", hasMore: true)
        let complete = LogPage(logs: [log], nextCursor: nil, hasMore: false)
        let statWidget = Fixtures.makeWidget(type: .stat, compare: .previousWindow)
        let meterWidget = Fixtures.makeWidget(type: .meter, of: 10)
        let tsWidget = Fixtures.makeWidget(type: .timeseries)
        let stackWidget = Fixtures.makeWidget(type: .stackedArea)
        let barWidget = Fixtures.makeWidget(type: .bar)
        let doc = Fixtures.makeDocument(widgets: [statWidget, meterWidget, tsWidget, stackWidget, barWidget])
        let truncatedData = DashboardWidgetData.log(primary: truncated, previousWindow: complete, bucketStep: 60)

        assertIncompleteLogError(
            StatWidgetPresentationBuilder.build(widget: statWidget, document: doc, data: truncatedData))
        assertIncompleteLogError(
            MeterWidgetPresentationBuilder.build(widget: meterWidget, document: doc, data: truncatedData))
        assertIncompleteLogError(
            TimeSeriesWidgetPresentationBuilder.build(widget: tsWidget, document: doc, data: truncatedData))
        assertIncompleteLogError(
            StackedAreaWidgetPresentationBuilder.build(widget: stackWidget, document: doc, data: truncatedData)
        )
        assertIncompleteLogError(
            BarWidgetPresentationBuilder.build(widget: barWidget, document: doc, data: truncatedData))

        let priorTruncated = StatWidgetPresentationBuilder.build(
            widget: statWidget,
            document: doc,
            data: .log(primary: complete, previousWindow: truncated, bucketStep: 60)
        )
        if case .loaded(let model) = priorTruncated, case .unavailable(let label) = model.comparison {
            #expect(label == "Prior window truncated")
        } else {
            Issue.record("Expected unavailable comparison when prior log page is truncated")
        }
    }
}

extension DashboardMetricRegistryTests {
    private func assertIncompleteLogError<T: Sendable & Equatable>(_ outcome: MetricWidgetOutcome<T>) {
        if case .dataError(let title, _) = outcome {
            #expect(title == "Incomplete log window")
        } else {
            Issue.record("Expected Incomplete log window dataError, got \(outcome)")
        }
    }

    private func makeAllMetricWidgetsBoard() -> DashboardDocument {
        let widgets: [DashboardWidget] = [
            Fixtures.makeWidget(
                positionIndex: 0, type: .stat, title: "p99", metric: "api.latency", aggregation: .p99, sparkline: true
            ),
            Fixtures.makeWidget(
                positionIndex: 1, type: .meter, title: "Budget", metric: "api.latency", aggregation: .p99, of: 500
            ),
            Fixtures.makeWidget(
                positionIndex: 2, type: .timeseries, title: "Latency", metric: "api.latency", aggregation: .p99
            ),
            Fixtures.makeWidget(positionIndex: 3, type: .quantileBand, title: "Quantiles", metric: "api.latency"),
            Fixtures.makeWidget(
                positionIndex: 4, type: .stackedArea, title: "Traffic", metric: "http.requests", aggregation: .sum
            ),
            Fixtures.makeWidget(
                positionIndex: 5, type: .bar, title: "Top", metric: "api.latency", aggregation: .p99
            ),
            Fixtures.makeWidget(
                positionIndex: 6, type: .pie, title: "Share", metric: "http.requests", aggregation: .sum
            ),
            Fixtures.makeWidget(
                positionIndex: 7, type: .heatmap, title: "Heat", metric: "api.latency", aggregation: .p99
            ),
            Fixtures.makeWidget(
                positionIndex: 8, type: .calendarHeatmap, title: "Daily", metric: "http.requests", aggregation: .sum
            ),
            Fixtures.makeWidget(
                positionIndex: 9, type: .statusGrid, title: "Fleet", metric: "api.latency", groupBy: ["service"],
                aggregation: .last, colourBy: DashboardColourThresholds(warnAbove: 200, criticalAbove: 500)
            ),
            Fixtures.makeWidget(positionIndex: 10, type: .histogram, title: "Dist", metric: "api.latency"),
            Fixtures.makeWidget(positionIndex: 11, type: .boxPlot, title: "Spread", metric: "api.latency"),
            Fixtures.makeWidget(
                positionIndex: 12, type: .geoMap, title: "Geo", metric: "api.latency", groupBy: ["country"],
                aggregation: .p95
            ),
        ]
        return Fixtures.makeDocument(widgets: widgets)
    }

    private static func makeSampleResult(name: String) -> MetricQueryResult {
        let t0 = Fixtures.baseNow.addingTimeInterval(-300)
        let t1 = Fixtures.baseNow.addingTimeInterval(-180)
        let t2 = Fixtures.baseNow.addingTimeInterval(-60)
        return MetricQueryResult(
            name: name,
            from: t0,
            to: t2,
            step: 60,
            series: [
                MetricSeries(
                    name: name,
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "checkout-api"],
                    points: [
                        MetricPoint(
                            timestamp: t0,
                            values: ["avg": 100, "sum": 100, "last": 100, "p50": 60, "p90": 150, "p99": 320],
                            count: 10
                        ),
                        MetricPoint(
                            timestamp: t1,
                            values: ["avg": 120, "sum": 140, "last": 120, "p50": 70, "p90": 180, "p99": 410],
                            count: 10
                        ),
                        MetricPoint(
                            timestamp: t2,
                            values: ["avg": 110, "sum": 130, "p50": 65, "p90": 170, "p99": 380],
                            count: 10
                        ),
                    ],
                    summary: ["avg": 110, "sum": 370, "p50": 65, "p90": 170, "p99": 410]
                )
            ]
        )
    }

    private static func makeSampleDistributionResult(name: String) -> MetricDistributionResult {
        let t0 = Fixtures.baseNow.addingTimeInterval(-300)
        let t2 = Fixtures.baseNow.addingTimeInterval(-60)
        return MetricDistributionResult(
            name: name,
            from: t0,
            to: t2,
            series: [
                MetricDistributionSeries(
                    type: .distribution,
                    unit: "ms",
                    labels: ["service": "checkout-api"],
                    count: 30,
                    min: 10,
                    max: 410,
                    relativeAccuracy: 0.01,
                    buckets: [
                        MetricDistributionBucket(lower: 10, upper: 100, count: 15),
                        MetricDistributionBucket(lower: 100, upper: 250, count: 10),
                        MetricDistributionBucket(lower: 250, upper: 410, count: 5),
                    ],
                    p25: 55,
                    p50: 100,
                    p75: 210
                )
            ]
        )
    }
}
