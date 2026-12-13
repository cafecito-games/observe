// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Table Refresh Failures, Validation Cache & Sort-Synced Card Chrome")
@MainActor
struct DashboardTableRefreshAndChromeTests {
    private nonisolated static let baseNow = Date(timeIntervalSince1970: 1_770_000_000)
    private nonisolated static let window = DashboardAbsoluteWindow(
        from: baseNow.addingTimeInterval(-3600),
        to: baseNow
    )

    @Test("Failed column on refresh projects as error instead of stale value while healthy column updates")
    func failedRefreshProjectsColumnErrorWhileSiblingUpdates() async throws {
        let document = Self.makeTwoColumnDocument()
        let services = FakeObserveServices()
        Self.configureMetricHandler(on: services, rpsValue: 10, p99Value: 120)

        let store = await DashboardViewerTestSupport.makeStore(
            document: document,
            services: services,
            clock: DashboardTestClock(Self.baseNow)
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        let position = DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0)
        services.metrics.setMetricQueryHandler { query in
            if query.name == "http.requests" {
                throw ObserveError.serverError(statusCode: 500, message: "rps backend failed")
            }
            return Self.makeMetricResult(name: query.name, agg: "p99", series: [("api", 240)])
        }
        await store.refresh()

        guard case .executable(let afterPartialFail) = store.widgetState(at: position),
            case .loaded(.metricTable(_, let columns)) = afterPartialFail.loadState
        else {
            Issue.record("Expected loaded metricTable after partial refresh failure")
            return
        }
        #expect(columns.count == 2)
        if case .failed = columns[0].payload {
        } else {
            Issue.record("Expected column 0 to surface failure instead of stale value")
        }
        if case .metric(let updatedDuration) = columns[1].payload {
            #expect(updatedDuration.series.first?.summary["p99"] == 240)
        } else {
            Issue.record("Expected column 1 to update to new HTTP 200 payload")
        }

        services.metrics.setMetricQueryHandler { _ in
            throw ObserveError.serverError(statusCode: 500, message: "all backends down")
        }
        await store.refresh()

        guard case .executable(let afterAllFail) = store.widgetState(at: position),
            case .loaded(.metricTable(_, let recoveredColumns)) = afterAllFail.loadState
        else {
            Issue.record("Expected whole-table lastGoodWidgets fallback when every column fails")
            return
        }
        #expect(afterAllFail.refreshError != nil)
        if case .metric(let recoveredRPS) = recoveredColumns[0].payload {
            #expect(recoveredRPS.series.first?.summary["rate"] == 10)
        } else {
            Issue.record("Expected recovered last-good column 0")
        }
    }

    @Test("Malformed HTTP 200 telemetry with duplicate group keys does not overwrite clean lastGoodWidgets snapshot")
    func malformedHTTP200DoesNotOverwriteCleanLastGoodSnapshot() async throws {
        let document = Self.makeTwoColumnDocument()
        let services = FakeObserveServices()
        Self.configureMetricHandler(on: services, rpsValue: 15, p99Value: 120)

        let store = await DashboardViewerTestSupport.makeStore(
            document: document,
            services: services,
            clock: DashboardTestClock(Self.baseNow)
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        services.metrics.setMetricQueryHandler { query in
            if query.name == "http.duration" {
                return Self.makeMetricResult(
                    name: query.name,
                    agg: "p99",
                    series: [("api", 300), ("api", 450)]
                )
            }
            return Self.makeMetricResult(name: query.name, agg: "rate", series: [("api", 20)])
        }
        await store.refresh()

        services.metrics.setMetricQueryHandler { _ in
            throw ObserveError.serverError(statusCode: 500, message: "backend unavailable")
        }
        await store.refresh()

        let position = DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0)
        guard case .executable(let recovered) = store.widgetState(at: position),
            case .loaded(.metricTable(_, let columns)) = recovered.loadState
        else {
            Issue.record("Expected fallback to original clean lastGoodWidgets snapshot")
            return
        }
        #expect(recovered.refreshError != nil)
        if case .metric(let durationResult) = columns[1].payload {
            #expect(durationResult.series.count == 1)
            #expect(durationResult.series.first?.summary["p99"] == 120)
        } else {
            Issue.record("Expected clean single-series p99 column from original snapshot")
        }
    }

    @Test("Card chrome severity tracks active user sort override after row capping")
    func cardChromeSeverityTracksActiveSortOverrideAfterRowCap() async throws {
        let document = Self.makeCappedSeverityDocument()
        let services = FakeObserveServices()
        services.metrics.setMetricQueryHandler { query in
            Self.makeMetricResult(
                name: query.name,
                agg: "p99",
                series: [("critical-svc", 600), ("healthy-svc", 50)]
            )
        }

        let store = await DashboardViewerTestSupport.makeStore(
            document: document,
            services: services,
            clock: DashboardTestClock(Self.baseNow)
        )
        store.onAppear()
        await store.waitForActiveRefresh()

        let position = DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0)
        let widget = document.sections[0].rows[0].widgets[0]
        guard case .executable(let execState) = store.widgetState(at: position),
            case .loaded(let data) = execState.loadState
        else {
            Issue.record("Expected loaded capped table data")
            return
        }

        let registration = try #require(
            DashboardWidgetRendererRegistry.metricWidgets().registration(for: .known(.table))
        )
        let chromeProvider = try #require(registration.chrome)

        let defaultChrome = chromeProvider(
            Self.makeContext(widget: widget, position: position, document: document, store: store, data: data)
        )
        #expect(defaultChrome.severity == .critical)

        store.setTableSortOverride(TableSortState(key: .column("p99"), direction: .asc), at: position)
        let ascendingChrome = chromeProvider(
            Self.makeContext(widget: widget, position: position, document: document, store: store, data: data)
        )
        #expect(ascendingChrome.severity == .healthy)
    }
}

extension DashboardTableRefreshAndChromeTests {
    private static func makeTwoColumnDocument() -> DashboardDocument {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.table),
            title: "Services",
            columns: [
                DashboardTableColumn(id: "rps", label: "RPS", query: "rps"),
                DashboardTableColumn(id: "p99", label: "p99", query: "p99"),
            ]
        )
        return DashboardDocument(
            dashboard: "refresh-table",
            title: "Refresh Table",
            project: "checkout-api",
            queries: [
                "rps": DashboardNamedQuery(metric: "http.requests", groupBy: ["service"], aggregation: .rate),
                "p99": DashboardNamedQuery(metric: "http.duration", groupBy: ["service"], aggregation: .p99),
            ],
            sections: [
                DashboardSection(id: "main", title: "Main", rows: [DashboardRow(height: .tall, widgets: [widget])])
            ]
        )
    }

    private static func makeCappedSeverityDocument() -> DashboardDocument {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
            kind: .known(.table),
            title: "Capped Latency",
            limit: 1,
            columns: [
                DashboardTableColumn(
                    id: "p99",
                    label: "p99",
                    query: "p99",
                    unit: "ms",
                    colourBy: DashboardColourThresholds(warnAbove: 200, criticalAbove: 500)
                )
            ],
            sort: DashboardTableSort(column: "p99", direction: .desc)
        )
        return DashboardDocument(
            dashboard: "capped-severity",
            title: "Capped Severity",
            project: "checkout-api",
            queries: [
                "p99": DashboardNamedQuery(metric: "http.duration", groupBy: ["service"], aggregation: .p99)
            ],
            sections: [
                DashboardSection(id: "main", title: "Main", rows: [DashboardRow(height: .tall, widgets: [widget])])
            ]
        )
    }

    private static func configureMetricHandler(
        on services: FakeObserveServices,
        rpsValue: Double,
        p99Value: Double
    ) {
        services.metrics.setMetricQueryHandler { query in
            if query.name == "http.duration" {
                return makeMetricResult(name: query.name, agg: "p99", series: [("api", p99Value)])
            }
            return makeMetricResult(name: query.name, agg: "rate", series: [("api", rpsValue)])
        }
    }

    private nonisolated static func makeMetricResult(
        name: String,
        agg: String,
        series: [(String, Double)]
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: name,
            from: window.from,
            to: window.to,
            step: 60,
            series: series.map { service, value in
                MetricSeries(
                    name: name,
                    type: .counter,
                    labels: ["service": service],
                    points: [MetricPoint(timestamp: baseNow, values: [agg: value], count: 1)],
                    summary: [agg: value]
                )
            }
        )
    }

    private static func makeContext(
        widget: DashboardWidget,
        position: DashboardWidgetPosition,
        document: DashboardDocument,
        store: DashboardStore,
        data: DashboardWidgetData
    ) -> DashboardWidgetRenderContext {
        DashboardWidgetRenderContext(
            widget: widget,
            position: position,
            rowHeight: .tall,
            columnSpan: 12,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: store.plan,
            widgetPlan: store.plan?.widgetPlan(at: position),
            data: data,
            isRefreshing: false,
            lastSucceededAt: baseNow,
            effectiveTimeRange: .last1Hour,
            resolvedWindow: window,
            issueSparkline: { _ in nil },
            tableSortOverride: store.tableSortOverride(at: position),
            onChangeTableSort: { store.setTableSortOverride($0, at: position) },
            navigation: DashboardNavigationActions()
        )
    }
}
