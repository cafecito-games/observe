// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the executive Hero Dashboard showcase (`hero-dashboard-{dark,light}.png`).
internal enum ShowcaseHeroBoard {
    private typealias Factory = ShowcaseTelemetryFactory

    static func makeBoard() -> ShowcaseBoard {
        let slug = "hero-dashboard"
        let statEntry = makeAvailabilityStatEntry(sectionID: slug, row: 0, widgetIndex: 0, span: 4)
        let radialMeterEntry = makeRadialCPUMeterEntry(sectionID: slug, row: 0, widgetIndex: 1, span: 4)
        let statusGridEntry = makeFleetStatusGridEntry(sectionID: slug, row: 0, widgetIndex: 2, span: 4)
        let latencyEntry = makeComparedLatencyEntry(sectionID: slug, row: 1, widgetIndex: 0, span: 7)
        let topologyEntry = makeArchitectureEntry(sectionID: slug, row: 1, widgetIndex: 1, span: 5)
        let geoEntry = makeWorldGeoMapEntry(sectionID: slug, row: 2, widgetIndex: 0, span: 12)

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Observe for iOS · Live Production Board",
            title: "Checkout & Edge API Overview",
            subtitle: "Real-time availability, latency baselines, service topology, and global edge reachability",
            badgeText: "Last 1h · 30s refresh",
            queries: namedQueries(),
            rows: [
                ShowcaseRow(
                    height: .compact,
                    minimumHeightOverride: 184,
                    entries: [statEntry, radialMeterEntry, statusGridEntry]
                ),
                ShowcaseRow(
                    height: .tall,
                    minimumHeightOverride: 312,
                    entries: [latencyEntry, topologyEntry]
                ),
                ShowcaseRow(
                    height: .tall,
                    minimumHeightOverride: 320,
                    entries: [geoEntry]
                ),
            ]
        )
    }

    static func makeAvailabilityStatEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.stat),
            title: "API Availability",
            span: span,
            metric: "http.availability.pct",
            aggregation: .avg,
            unit: "%",
            compareOffset: "24h",
            compareDisplay: .both,
            trendPolarity: .higherIsBetter,
            target: 99.9,
            sparkline: true,
            colourBy: DashboardColourThresholds(warnBelow: 99.8, criticalBelow: 99.5)
        )
        let values = [99.91, 99.93, 99.95, 99.92, 99.94, 99.96, 99.95, 99.94, 99.93, 99.95, 99.94, 99.95]
        let points = values.enumerated().map { index, value in
            MetricPoint(
                timestamp: Factory.oneHourStart.addingTimeInterval(Double(index) * 300),
                values: ["avg": value],
                count: 50
            )
        }
        let current = MetricSeries(
            name: "http.availability.pct",
            type: .gauge,
            unit: "%",
            points: points,
            summary: ["avg": 99.94]
        )
        let previous = Factory.makeScalarSeries(
            name: "http.availability.pct",
            unit: "%",
            aggregation: .avg,
            value: 99.86,
            timestamp: Factory.referenceNow.addingTimeInterval(-86_400)
        )
        let data = DashboardWidgetData.metric(
            primary: Factory.makeMetricResult(name: "http.availability.pct", step: 300, series: [current]),
            previousWindow: Factory.makeMetricResult(
                name: "http.availability.pct",
                from: Factory.oneHourStart.addingTimeInterval(-86_400),
                to: Factory.referenceNow.addingTimeInterval(-86_400),
                step: 300,
                series: [previous]
            )
        )
        return ShowcaseWidgetEntry(widget: widget, data: data)
    }

    static func makeComparedLatencyEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.timeseries),
            title: "Checkout p99 Latency",
            span: span,
            metric: "http.server.duration",
            groupBy: ["region"],
            aggregation: .p99,
            step: "3m",
            unit: "ms",
            compare: .offset("24h"),
            annotations: [
                DashboardWidgetAnnotation(query: "deploys", kind: .deployment, label: "Deploys"),
                DashboardWidgetAnnotation(query: "incidents", kind: .incident, label: "Incidents"),
            ]
        )
        let usEast = [
            118.0, 122, 126, 121, 134, 146, 152, 138, 129, 131,
            136, 142, 158, 184, 196, 172, 148, 136, 128, 124,
        ]
        let euWest = [
            94.0, 96, 99, 102, 108, 114, 111, 106, 101, 104,
            107, 112, 119, 132, 138, 126, 114, 108, 103, 99,
        ]
        let primary = makeLatencyMetricResult(usValues: usEast, euValues: euWest, windowStart: Factory.oneHourStart)
        let baseline = makeLatencyMetricResult(
            usValues: usEast.map { ($0 * 0.86).rounded() },
            euValues: euWest.map { ($0 * 0.89).rounded() },
            windowStart: Factory.oneHourStart.addingTimeInterval(-86_400)
        )
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(primary: primary, previousWindow: baseline),
            annotationResults: Factory.makeLatencyAnnotations()
        )
    }

    static func makeWorldGeoMapEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.geoMap),
            title: "Global Edge p95 Latency",
            span: span,
            metric: "edge.request.duration",
            groupBy: ["country"],
            top: 8,
            aggregation: .p95,
            unit: "ms",
            mapScope: .world,
            regionDimension: "country"
        )
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(primary: Factory.makeGlobalLatencyGeoResult(), previousWindow: nil)
        )
    }
}

extension ShowcaseHeroBoard {
    private static func makeRadialCPUMeterEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.meter),
            title: "Edge Cluster CPU",
            span: span,
            metric: "cluster.cpu.utilization",
            aggregation: .avg,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 75, criticalAbove: 90),
            of: 100,
            style: .radial
        )
        let series = Factory.makeScalarSeries(name: "cluster.cpu.utilization", unit: "%", value: 68.4)
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "cluster.cpu.utilization", series: [series]),
                previousWindow: nil
            )
        )
    }

    private static func makeFleetStatusGridEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.statusGrid),
            title: "Fleet Service Health",
            span: span,
            metric: "service.cpu.utilization",
            groupBy: ["service"],
            aggregation: .last,
            unit: "%",
            colourBy: DashboardColourThresholds(warnAbove: 75, criticalAbove: 90),
            freshness: "5m",
            statusSort: .severity,
            tileValues: true
        )
        let readings: [(String, Double)] = [
            ("payments", 82.4), ("checkout", 64.1), ("edge-gw", 48.2),
            ("inventory", 41.8), ("auth", 36.5), ("search", 29.0),
        ]
        let series = readings.map { service, value in
            Factory.makeScalarSeries(
                name: "service.cpu.utilization",
                unit: "%",
                labels: ["service": service],
                aggregation: .last,
                value: value,
                timestamp: Factory.referenceNow.addingTimeInterval(-30)
            )
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "service.cpu.utilization", series: series),
                previousWindow: nil
            )
        )
    }

    private static func makeArchitectureEntry(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let mermaid = """
            architecture-beta
              group prod(cloud)[Production]
              service edge(internet)[Edge CDN] in prod
              service api(server)[Checkout] in prod
              service pay(server)[Payments] in prod
              service db(database)[Orders DB] in prod
              edge:R -- L:api
              api:R -- L:pay
              api:B -- T:db
            """
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.diagram),
            title: "Live Service Topology",
            span: span,
            mermaid: mermaid,
            bindings: [
                DashboardDiagramBinding(target: "edge", query: "edge_p95", unit: "ms", warnAbove: 80),
                DashboardDiagramBinding(target: "api", query: "checkout_p99", unit: "ms", warnAbove: 140),
                DashboardDiagramBinding(target: "pay", query: "pay_ok", unit: "%", warnBelow: 99.5),
                DashboardDiagramBinding(target: "db", query: "db_p95", unit: "ms", warnAbove: 30),
            ]
        )
        let readings = [
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 0, target: "edge", queryName: "edge_p95", value: 18,
                    formatted: "18ms", unit: "ms", severity: .healthy)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 1, target: "api", queryName: "checkout_p99", value: 154,
                    formatted: "154ms", unit: "ms", severity: .warning)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 2, target: "pay", queryName: "pay_ok", value: 99.94,
                    formatted: "99.9%", unit: "%", severity: .healthy)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 3, target: "db", queryName: "db_p95", value: 14,
                    formatted: "14ms", unit: "ms", severity: .healthy)),
        ]
        return ShowcaseWidgetEntry(widget: widget, data: .diagram(DashboardDiagramData(readings: readings)))
    }

    private static func makeLatencyMetricResult(
        usValues: [Double],
        euValues: [Double],
        windowStart: Date
    ) -> MetricQueryResult {
        Factory.makeMetricResult(
            name: "http.server.duration",
            from: windowStart,
            to: windowStart.addingTimeInterval(3_600),
            series: [
                Factory.makeSeries(
                    name: "http.server.duration",
                    type: .distribution,
                    unit: "ms",
                    labels: ["region": "us-east"],
                    aggregation: .p99,
                    values: usValues,
                    windowStart: windowStart
                ),
                Factory.makeSeries(
                    name: "http.server.duration",
                    type: .distribution,
                    unit: "ms",
                    labels: ["region": "eu-west"],
                    aggregation: .p99,
                    values: euValues,
                    windowStart: windowStart
                ),
            ]
        )
    }

    private static func namedQueries() -> [String: DashboardNamedQuery] {
        [
            "deploys": DashboardNamedQuery(source: .logs, search: "deploy"),
            "incidents": DashboardNamedQuery(source: .logs, search: "incident", levels: [.error]),
            "edge_p95": DashboardNamedQuery(metric: "edge.request.duration", aggregation: .p95),
            "checkout_p99": DashboardNamedQuery(metric: "http.server.duration", aggregation: .p99),
            "pay_ok": DashboardNamedQuery(metric: "payments.availability", aggregation: .avg),
            "db_p95": DashboardNamedQuery(metric: "db.query.duration", aggregation: .p95),
        ]
    }
}
