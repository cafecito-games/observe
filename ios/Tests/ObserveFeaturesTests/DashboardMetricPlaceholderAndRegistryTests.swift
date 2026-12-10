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

    @Test("Formula-backed widgets and histogram always render Needs server support with zero fallback queries")
    @MainActor
    func formulaAndHistogramPlaceholdersAndZeroQueries() async {
        let formulaStat = Fixtures.makeWidget(type: .stat, title: "Error rate", formula: "errors / total * 100")
        let formulaSeries = Fixtures.makeWidget(type: .timeseries, title: "Formula chart", formula: "a + b")
        let formulaMeter = Fixtures.makeWidget(type: .meter, title: "Formula meter", formula: "a / b", of: 100)
        let formulaBar = Fixtures.makeWidget(type: .bar, title: "Formula bar", formula: "a / b")
        let formulaStacked = Fixtures.makeWidget(type: .stackedArea, title: "Formula stack", formula: "a + b")
        let formulaHeatmap = Fixtures.makeWidget(type: .heatmap, title: "Formula heatmap", formula: "a + b")
        let histogram = Fixtures.makeWidget(type: .histogram, title: "Latency dist", metric: "api.latency")

        let doc = Fixtures.makeDocument(
            widgets: [
                formulaStat, formulaSeries, formulaMeter, formulaBar, formulaStacked, formulaHeatmap, histogram,
            ]
        )
        let dummyData = DashboardWidgetData.metric(
            primary: Fixtures.makeScalarResult(name: "ignored", agg: .avg, value: 99),
            previousWindow: nil
        )

        Fixtures.verifyServerSupport(
            StatWidgetPresentationBuilder.build(widget: formulaStat, document: doc, data: dummyData)
        )
        Fixtures.verifyServerSupport(
            TimeSeriesWidgetPresentationBuilder.build(widget: formulaSeries, document: doc, data: dummyData)
        )
        Fixtures.verifyServerSupport(
            MeterWidgetPresentationBuilder.build(widget: formulaMeter, document: doc, data: dummyData)
        )
        Fixtures.verifyServerSupport(
            BarWidgetPresentationBuilder.build(widget: formulaBar, document: doc, data: dummyData)
        )
        Fixtures.verifyServerSupport(
            StackedAreaWidgetPresentationBuilder.build(widget: formulaStacked, document: doc, data: dummyData)
        )
        Fixtures.verifyServerSupport(
            HeatmapWidgetPresentationBuilder.build(widget: formulaHeatmap, document: doc, data: dummyData)
        )
        let histCopy = MetricWidgetPlaceholderResolver.placeholderCopy(for: histogram)
        #expect(histCopy?.title == "Needs server support" && histCopy?.message.contains("#200") == false)

        let services = FakeObserveServices()
        let clock = DashboardTestClock(Fixtures.baseNow)
        let store = await DashboardViewerTestSupport.makeStore(document: doc, services: services, clock: clock)
        store.onAppear()
        await store.waitForActiveRefresh()
        #expect(services.metrics.recordedMetricQueries.isEmpty)
    }

    @Test("DashboardWidgetRendererRegistry.metricWidgets registers all metric renderers and hosts cleanly")
    @MainActor
    func metricWidgetsRegistryAndSwiftUIHosting() async {
        let registry = DashboardWidgetRendererRegistry.metricWidgets()
        let expected: Set<DashboardWidgetType> = [
            .stat, .meter, .timeseries, .quantileBand, .stackedArea, .bar, .heatmap, .histogram,
        ]
        #expect(registry.registeredTypes == expected)

        let doc = makeAllMetricWidgetsBoard()
        let services = FakeObserveServices()
        let clock = DashboardTestClock(Fixtures.baseNow)
        services.metrics.setMetricQueryHandler { query in
            Self.makeSampleResult(name: query.name)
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

    private func makeAllMetricWidgetsBoard() -> DashboardDocument {
        Fixtures.makeDocument(
            widgets: [
                Fixtures.makeWidget(
                    positionIndex: 0,
                    type: .stat,
                    title: "p99",
                    metric: "api.latency",
                    aggregation: .p99,
                    sparkline: true
                ),
                Fixtures.makeWidget(
                    positionIndex: 1,
                    type: .meter,
                    title: "Budget",
                    metric: "api.latency",
                    aggregation: .p99,
                    of: 500
                ),
                Fixtures.makeWidget(
                    positionIndex: 2,
                    type: .timeseries,
                    title: "Latency",
                    metric: "api.latency",
                    aggregation: .p99
                ),
                Fixtures.makeWidget(positionIndex: 3, type: .quantileBand, title: "Quantiles", metric: "api.latency"),
                Fixtures.makeWidget(
                    positionIndex: 4,
                    type: .stackedArea,
                    title: "Traffic",
                    metric: "http.requests",
                    aggregation: .sum
                ),
                Fixtures.makeWidget(
                    positionIndex: 5,
                    type: .bar,
                    title: "Top",
                    metric: "api.latency",
                    aggregation: .p99
                ),
                Fixtures.makeWidget(
                    positionIndex: 6,
                    type: .heatmap,
                    title: "Heat",
                    metric: "api.latency",
                    aggregation: .p99
                ),
                Fixtures.makeWidget(positionIndex: 7, type: .histogram, title: "Dist", metric: "api.latency"),
            ]
        )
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
                            values: ["avg": 100, "sum": 100, "p50": 60, "p90": 150, "p99": 320],
                            count: 10
                        ),
                        MetricPoint(
                            timestamp: t1,
                            values: ["avg": 120, "sum": 140, "p50": 70, "p90": 180, "p99": 410],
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
}
