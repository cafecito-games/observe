// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the Core KPIs & Breakdowns gallery sheet (`gallery-core-{dark,light}.png`).
internal enum ShowcaseCoreGalleryBoard {
    private typealias Factory = ShowcaseTelemetryFactory

    private struct RegionStatusSample {
        let region: String
        let status: String
        let rate: Double
    }

    static func makeBoard() -> ShowcaseBoard {
        let slug = "gallery-core"
        let statEntry = ShowcaseHeroBoard.makeAvailabilityStatEntry(
            sectionID: slug, row: 0, widgetIndex: 0, span: 4
        )
        let linearMeter = makeLinearMemoryMeter(sectionID: slug, row: 0, widgetIndex: 1, span: 4)
        let radialMeter = makeRadialPoolMeter(sectionID: slug, row: 0, widgetIndex: 2, span: 4)
        let pieEntry = makeTrafficPie(sectionID: slug, row: 1, widgetIndex: 0, span: 5)
        let barEntry = makeGroupedRegionBar(sectionID: slug, row: 1, widgetIndex: 1, span: 7)
        let tableEntry = makeServiceSLOTable(sectionID: slug, row: 2, widgetIndex: 0, span: 12)

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Widget Gallery · 01",
            title: "Core KPIs & Breakdowns",
            subtitle: "stat · meter (linear & radial) · pie (donut) · bar (grouped) · table (sparklines)",
            badgeText: "Last 1h",
            queries: [
                "svc_rps": DashboardNamedQuery(
                    metric: "http.server.rps", groupBy: ["service"], aggregation: .rate),
                "svc_p99": DashboardNamedQuery(
                    metric: "http.server.duration", groupBy: ["service"], aggregation: .p99),
                "svc_err": DashboardNamedQuery(
                    metric: "http.server.error_pct", groupBy: ["service"], aggregation: .avg),
            ],
            rows: [
                ShowcaseRow(
                    height: .compact,
                    minimumHeightOverride: 176,
                    entries: [statEntry, linearMeter, radialMeter]
                ),
                ShowcaseRow(
                    height: .medium,
                    minimumHeightOverride: 276,
                    entries: [pieEntry, barEntry]
                ),
                ShowcaseRow(
                    height: .medium,
                    minimumHeightOverride: 256,
                    entries: [tableEntry]
                ),
            ]
        )
    }

    private static func makeLinearMemoryMeter(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.meter),
            title: "Checkout Memory",
            span: span,
            metric: "runtime.memory.used_gb",
            aggregation: .avg,
            unit: "GB",
            colourBy: DashboardColourThresholds(warnAbove: 50, criticalAbove: 60),
            of: 64,
            style: .linear
        )
        let series = Factory.makeScalarSeries(name: "runtime.memory.used_gb", unit: "GB", value: 52.4)
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "runtime.memory.used_gb", series: [series]),
                previousWindow: nil
            )
        )
    }

    private static func makeRadialPoolMeter(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.meter),
            title: "DB Connection Pool",
            span: span,
            metric: "pg.pool.utilization",
            aggregation: .avg,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 75, criticalAbove: 90),
            of: 100,
            style: .radial
        )
        let series = Factory.makeScalarSeries(name: "pg.pool.utilization", unit: "%", value: 64.0)
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "pg.pool.utilization", series: [series]),
                previousWindow: nil
            )
        )
    }

    private static func makeTrafficPie(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.pie),
            title: "Requests by Service",
            span: span,
            metric: "http.requests.total",
            groupBy: ["service"],
            aggregation: .sum,
            unit: "req",
            pieStyle: .donut,
            showTotal: true
        )
        let shares: [(String, Double)] = [
            ("edge-gateway", 42_800),
            ("checkout-api", 28_400),
            ("catalog", 19_600),
            ("payments", 12_900),
            ("auth", 8_300),
        ]
        let series = shares.map { service, count in
            Factory.makeScalarSeries(
                name: "http.requests.total",
                type: .counter,
                unit: "req",
                labels: ["service": service],
                aggregation: .sum,
                value: count
            )
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "http.requests.total", series: series),
                previousWindow: nil
            )
        )
    }

    private static func makeGroupedRegionBar(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.bar),
            title: "Throughput by Region & Status",
            span: span,
            metric: "http.responses.rate",
            groupBy: ["region", "status"],
            aggregation: .avg,
            unit: "req/s",
            orientation: .vertical,
            barMode: .grouped,
            categoryBy: "region",
            seriesBy: "status"
        )
        let samples: [RegionStatusSample] = [
            RegionStatusSample(region: "us-east", status: "2xx", rate: 1_420),
            RegionStatusSample(region: "us-east", status: "4xx", rate: 145),
            RegionStatusSample(region: "us-east", status: "5xx", rate: 18),
            RegionStatusSample(region: "eu-west", status: "2xx", rate: 1_080),
            RegionStatusSample(region: "eu-west", status: "4xx", rate: 98),
            RegionStatusSample(region: "eu-west", status: "5xx", rate: 11),
            RegionStatusSample(region: "us-west", status: "2xx", rate: 890),
            RegionStatusSample(region: "us-west", status: "4xx", rate: 74),
            RegionStatusSample(region: "us-west", status: "5xx", rate: 9),
            RegionStatusSample(region: "ap-south", status: "2xx", rate: 640),
            RegionStatusSample(region: "ap-south", status: "4xx", rate: 62),
            RegionStatusSample(region: "ap-south", status: "5xx", rate: 14),
        ]
        let series = samples.map { sample in
            Factory.makeScalarSeries(
                name: "http.responses.rate",
                unit: "req/s",
                labels: ["region": sample.region, "status": sample.status],
                aggregation: .avg,
                value: sample.rate
            )
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "http.responses.rate", series: series),
                previousWindow: nil
            )
        )
    }

    private static func makeServiceSLOTable(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let p99Thresholds = DashboardColourThresholds(warnAbove: 150, criticalAbove: 250)
        let errorThresholds = DashboardColourThresholds(warnAbove: 0.5, criticalAbove: 1.5)
        let columns = [
            DashboardTableColumn(id: "rps", label: "Throughput", query: "svc_rps", unit: "req/s", sparkline: true),
            DashboardTableColumn(
                id: "p99", label: "p99 Latency", query: "svc_p99", unit: "ms",
                sparkline: true, colourBy: p99Thresholds
            ),
            DashboardTableColumn(
                id: "err", label: "Error Rate", query: "svc_err", unit: "%", colourBy: errorThresholds
            ),
        ]
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.table),
            title: "Service SLO Breakdown",
            span: span,
            limit: 5,
            columns: columns,
            sort: DashboardTableSort(column: "rps", direction: .desc)
        )
        let rpsExecution = makeColumnExecution(id: "rps", label: "Throughput", metric: "http.server.rps", agg: .rate)
        let p99Execution = makeColumnExecution(
            id: "p99", label: "p99 Latency", metric: "http.server.duration", agg: .p99, thresholds: p99Thresholds
        )
        let errExecution = makeColumnExecution(
            id: "err", label: "Error Rate", metric: "http.server.error_pct", agg: .avg,
            sparkline: false, thresholds: errorThresholds
        )
        let data = makeServiceSLOTableData(
            rpsExecution: rpsExecution,
            p99Execution: p99Execution,
            errExecution: errExecution
        )
        return ShowcaseWidgetEntry(widget: widget, data: data)
    }
}

extension ShowcaseCoreGalleryBoard {
    private static func makeServiceSLOTableData(
        rpsExecution: DashboardTableColumnExecution,
        p99Execution: DashboardTableColumnExecution,
        errExecution: DashboardTableColumnExecution
    ) -> DashboardWidgetData {
        let plan = DashboardTableExecutionPlan(
            groupDimensions: ["service"],
            columns: [rpsExecution, p99Execution, errExecution],
            defaultSortColumnID: "rps",
            defaultSortDirection: .desc,
            rowLimit: 5
        )
        return .metricTable(
            plan: plan,
            columns: [
                DashboardTableColumnData(
                    column: rpsExecution, payload: .metric(makeTableThroughputResult()),
                    lastSucceededAt: Factory.referenceNow
                ),
                DashboardTableColumnData(
                    column: p99Execution, payload: .metric(makeTableLatencyResult()),
                    lastSucceededAt: Factory.referenceNow
                ),
                DashboardTableColumnData(
                    column: errExecution, payload: .metric(makeTableErrorResult()),
                    lastSucceededAt: Factory.referenceNow
                ),
            ]
        )
    }

    private static func makeColumnExecution(
        id: String,
        label: String,
        metric: String,
        agg: MetricAggregation,
        sparkline: Bool = true,
        thresholds: DashboardColourThresholds? = nil
    ) -> DashboardTableColumnExecution {
        let unit = id == "rps" ? "req/s" : (id == "p99" ? "ms" : "%")
        let key = DashboardRequestKey.metric(
            CanonicalMetricRequest(
                project: "observe-prod",
                name: metric,
                window: Factory.oneHourWindow,
                step: 180,
                aggregations: [agg],
                whereFilters: [],
                groupBy: ["service"],
                top: nil
            )
        )
        return DashboardTableColumnExecution(
            id: id,
            label: label,
            requestKey: key,
            effectiveAggregation: agg,
            unit: unit,
            sparkline: sparkline,
            colourBy: thresholds
        )
    }

    private static func makeTableThroughputResult() -> MetricQueryResult {
        let rows: [(String, [Double])] = [
            ("edge-gateway", [2_120, 2_240, 2_310, 2_280, 2_390, 2_440, 2_410, 2_480]),
            ("checkout-api", [1_140, 1_190, 1_240, 1_290, 1_320, 1_360, 1_310, 1_340]),
            ("catalog", [860, 890, 910, 905, 920, 940, 930, 945]),
            ("payments", [480, 495, 512, 530, 548, 520, 510, 525]),
            ("auth", [390, 405, 412, 418, 410, 422, 415, 420]),
        ]
        return Factory.makeMetricResult(
            name: "http.server.rps",
            series: rows.map { service, values in
                Factory.makeSeries(
                    name: "http.server.rps", unit: "req/s", labels: ["service": service],
                    aggregation: .rate, values: values
                )
            }
        )
    }

    private static func makeTableLatencyResult() -> MetricQueryResult {
        let rows: [(String, [Double])] = [
            ("edge-gateway", [28, 31, 29, 32, 34, 30, 29, 31]),
            ("checkout-api", [142, 148, 156, 162, 174, 168, 159, 164]),
            ("catalog", [54, 58, 56, 61, 59, 57, 55, 58]),
            ("payments", [218, 234, 248, 268, 282, 274, 261, 266]),
            ("auth", [42, 44, 41, 45, 43, 42, 40, 43]),
        ]
        return Factory.makeMetricResult(
            name: "http.server.duration",
            series: rows.map { service, values in
                Factory.makeSeries(
                    name: "http.server.duration", type: .distribution, unit: "ms",
                    labels: ["service": service], aggregation: .p99, values: values
                )
            }
        )
    }

    private static func makeTableErrorResult() -> MetricQueryResult {
        let rows: [(String, Double)] = [
            ("edge-gateway", 0.04),
            ("checkout-api", 0.62),
            ("catalog", 0.08),
            ("payments", 1.74),
            ("auth", 0.02),
        ]
        return Factory.makeMetricResult(
            name: "http.server.error_pct",
            series: rows.map { service, value in
                Factory.makeScalarSeries(
                    name: "http.server.error_pct", unit: "%",
                    labels: ["service": service], aggregation: .avg, value: value
                )
            }
        )
    }
}
