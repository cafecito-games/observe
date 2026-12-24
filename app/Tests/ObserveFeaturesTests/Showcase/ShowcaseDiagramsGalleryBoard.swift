// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the Mermaid Diagrams & Trace Topology gallery sheet (`gallery-diagrams-{dark,light}.png`).
internal enum ShowcaseDiagramsGalleryBoard {
    private typealias Factory = ShowcaseTelemetryFactory

    private struct ServiceEdgeSpec {
        let source: String
        let target: String
        let calls: Int
        let callsPerSecond: Double
        let errors: Int
        let errorFraction: Double
        let p95: Double
        let traceID: String
    }

    static func makeBoard() -> ShowcaseBoard {
        let slug = "gallery-diagrams"
        let flowchart = makeFlowchartDiagram(sectionID: slug, row: 0, widgetIndex: 0, span: 6)
        let architecture = makeArchitectureDiagram(sectionID: slug, row: 0, widgetIndex: 1, span: 6)
        let sequence = makeSequenceDiagram(sectionID: slug, row: 1, widgetIndex: 0, span: 6)
        let stateMachine = makeStateDiagram(sectionID: slug, row: 1, widgetIndex: 1, span: 6)
        let serviceGraph = makeServiceGraph(sectionID: slug, row: 2, widgetIndex: 0, span: 12)

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Widget Gallery · 05",
            title: "Mermaid Diagrams & Trace Topology",
            subtitle: "diagram (flowchart · architecture-beta · sequenceDiagram · stateDiagram-v2) · service_graph",
            badgeText: "Live Metric Overlays",
            queries: namedQueries(),
            rows: [
                ShowcaseRow(height: .tall, minimumHeightOverride: 300, entries: [flowchart, architecture]),
                ShowcaseRow(height: .tall, minimumHeightOverride: 320, entries: [sequence, stateMachine]),
                ShowcaseRow(height: .tall, minimumHeightOverride: 324, entries: [serviceGraph]),
            ]
        )
    }

    private static func makeFlowchartDiagram(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let mermaid = """
            flowchart LR
              edge[Edge Gateway] req@--> api[Checkout API]
              api pay@--> stripe[Payments]
              api inv@--> stock[(Inventory)]
            """
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.diagram),
            title: "Checkout Pipeline (flowchart)",
            span: span,
            mermaid: mermaid,
            bindings: [
                DashboardDiagramBinding(target: "edge", query: "edge_p95", unit: "ms", warnAbove: 60),
                DashboardDiagramBinding(target: "api", query: "checkout_p99", unit: "ms", warnAbove: 140),
                DashboardDiagramBinding(target: "req", query: "checkout_rps", unit: "req/s"),
                DashboardDiagramBinding(target: "stripe", query: "pay_err", unit: "%", warnAbove: 1.0),
            ]
        )
        let readings = [
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 0, target: "edge", queryName: "edge_p95", value: 19,
                    formatted: "19ms", unit: "ms", severity: .healthy)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 1, target: "api", queryName: "checkout_p99", value: 158,
                    formatted: "158ms", unit: "ms", severity: .warning)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 2, target: "req", queryName: "checkout_rps", value: 1_340,
                    formatted: "1.3k/s", unit: "req/s", severity: .neutral)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 3, target: "stripe", queryName: "pay_err", value: 1.74,
                    formatted: "1.7%", unit: "%", severity: .warning)),
        ]
        return ShowcaseWidgetEntry(widget: widget, data: .diagram(DashboardDiagramData(readings: readings)))
    }

    private static func makeArchitectureDiagram(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let mermaid = """
            architecture-beta
              group edge(cloud)[Edge]
              group core(cloud)[Core Cluster]
              service cdn(internet)[CDN] in edge
              service api(server)[Checkout] in core
              service cache(disk)[Redis] in core
              service db(database)[Postgres] in core
              cdn:R -- L:api
              api:R -- L:cache
              api:B -- T:db
            """
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.diagram),
            title: "Cloud Infrastructure (architecture-beta)",
            span: span,
            mermaid: mermaid,
            bindings: [
                DashboardDiagramBinding(target: "cdn", query: "edge_p95", unit: "ms", warnAbove: 60),
                DashboardDiagramBinding(target: "api", query: "checkout_p99", unit: "ms", warnAbove: 140),
                DashboardDiagramBinding(target: "cache", query: "cache_hit", unit: "%", warnBelow: 95),
                DashboardDiagramBinding(target: "db", query: "db_p95", unit: "ms", warnAbove: 30),
            ]
        )
        let readings = [
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 0, target: "cdn", queryName: "edge_p95", value: 16,
                    formatted: "16ms", unit: "ms", severity: .healthy)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 1, target: "api", queryName: "checkout_p99", value: 158,
                    formatted: "158ms", unit: "ms", severity: .warning)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 2, target: "cache", queryName: "cache_hit", value: 98.4,
                    formatted: "98.4%", unit: "%", severity: .healthy)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 3, target: "db", queryName: "db_p95", value: 14,
                    formatted: "14ms", unit: "ms", severity: .healthy)),
        ]
        return ShowcaseWidgetEntry(widget: widget, data: .diagram(DashboardDiagramData(readings: readings)))
    }

    private static func makeSequenceDiagram(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let mermaid = """
            sequenceDiagram
              participant API as Checkout
              participant Pay as Stripe
              participant DB as Ledger
              %% observe-id: authorize
              API->>Pay: Authorize Card
              Pay-->>API: Approved
              %% observe-id: commit
              API->>DB: Write Order
              DB-->>API: Committed
            """
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.diagram),
            title: "Payment Authorization (sequenceDiagram)",
            span: span,
            mermaid: mermaid,
            bindings: [
                DashboardDiagramBinding(target: "API", query: "checkout_p99", unit: "ms", warnAbove: 140),
                DashboardDiagramBinding(target: "authorize", query: "stripe_p95", unit: "ms", warnAbove: 180),
                DashboardDiagramBinding(target: "commit", query: "db_p95", unit: "ms", warnAbove: 30),
            ]
        )
        let readings = [
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 0, target: "API", queryName: "checkout_p99", value: 158,
                    formatted: "158ms", unit: "ms", severity: .warning)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 1, target: "authorize", queryName: "stripe_p95", value: 214,
                    formatted: "214ms", unit: "ms", severity: .warning)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 2, target: "commit", queryName: "db_p95", value: 14,
                    formatted: "14ms", unit: "ms", severity: .healthy)),
        ]
        return ShowcaseWidgetEntry(widget: widget, data: .diagram(DashboardDiagramData(readings: readings)))
    }

    private static func makeStateDiagram(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let mermaid = """
            stateDiagram-v2
              direction LR
              [*] --> Cart
              Cart --> Pending: submit
              Pending --> Authorized: approve
              Authorized --> Captured: settle
              Pending --> Failed: decline
            """
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.diagram),
            title: "Order Lifecycle (stateDiagram-v2)",
            span: span,
            mermaid: mermaid,
            bindings: [
                DashboardDiagramBinding(target: "Cart", query: "orders_cart", unit: "orders"),
                DashboardDiagramBinding(target: "Pending", query: "orders_pending", unit: "orders", warnAbove: 120),
                DashboardDiagramBinding(target: "Captured", query: "orders_captured", unit: "orders"),
                DashboardDiagramBinding(target: "Pending->Authorized:approve", query: "approve_rate", unit: "/s"),
            ]
        )
        let readings = [
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 0, target: "Cart", queryName: "orders_cart", value: 412,
                    formatted: "412", unit: "orders", severity: .neutral)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 1, target: "Pending", queryName: "orders_pending", value: 138,
                    formatted: "138", unit: "orders", severity: .warning)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 2, target: "Captured", queryName: "orders_captured", value: 1_840,
                    formatted: "1.8k", unit: "orders", severity: .healthy)),
            Factory.makeDiagramReading(
                ShowcaseDiagramReadingSpec(
                    index: 3, target: "Pending->Authorized:approve", queryName: "approve_rate", value: 46,
                    formatted: "46/s", unit: "/s", severity: .healthy)),
        ]
        return ShowcaseWidgetEntry(widget: widget, data: .diagram(DashboardDiagramData(readings: readings)))
    }
}

extension ShowcaseDiagramsGalleryBoard {
    private static func makeServiceGraph(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.serviceGraph),
            title: "Trace-Derived Service Dependencies",
            span: span,
            project: "observe-prod",
            limit: 12
        )
        let specs = [
            ServiceEdgeSpec(
                source: "edge-gateway", target: "checkout-api", calls: 48_200, callsPerSecond: 13.4,
                errors: 96, errorFraction: 0.002, p95: 148, traceID: "tr-edge-01"),
            ServiceEdgeSpec(
                source: "edge-gateway", target: "catalog", calls: 34_600, callsPerSecond: 9.6,
                errors: 14, errorFraction: 0.0004, p95: 42, traceID: "tr-edge-02"),
            ServiceEdgeSpec(
                source: "checkout-api", target: "payments", calls: 18_400, callsPerSecond: 5.1,
                errors: 320, errorFraction: 0.0174, p95: 266, traceID: "tr-pay-01"),
            ServiceEdgeSpec(
                source: "checkout-api", target: "inventory", calls: 18_250, callsPerSecond: 5.07,
                errors: 36, errorFraction: 0.002, p95: 38, traceID: "tr-inv-01"),
            ServiceEdgeSpec(
                source: "checkout-api", target: "fraud-ml", calls: 14_100, callsPerSecond: 3.92,
                errors: 28, errorFraction: 0.002, p95: 64, traceID: "tr-ml-01"),
            ServiceEdgeSpec(
                source: "payments", target: "postgres-orders", calls: 18_100, callsPerSecond: 5.03,
                errors: 0, errorFraction: 0.0, p95: 14, traceID: "tr-db-01"),
        ]
        let graph = ServiceGraph(
            projectID: "observe-prod",
            from: Factory.oneHourStart,
            to: Factory.referenceNow,
            edges: specs.map(makeServiceEdge),
            samplingUnknown: false,
            truncated: false,
            coverage: ServiceGraphCoverage(
                scannedSpans: 151_650, duplicates: 0, invalidSpans: 0, ambiguousSpans: 0,
                orphans: 0, ambiguousParents: 0, missingService: 0, sameService: 0,
                scanTruncated: false, edgesTruncated: false
            )
        )
        return ShowcaseWidgetEntry(widget: widget, data: .serviceGraph(graph))
    }

    private static func makeServiceEdge(_ spec: ServiceEdgeSpec) -> ServiceGraphEdge {
        ServiceGraphEdge(
            source: spec.source,
            target: spec.target,
            calls: spec.calls,
            callsPerSecond: spec.callsPerSecond,
            errors: spec.errors,
            unknownOutcomes: 0,
            errorFraction: spec.errorFraction,
            missingDurations: 0,
            p95Milliseconds: spec.p95,
            examples: [ServiceGraphExample(projectID: "observe-prod", traceID: spec.traceID)],
            examplesTruncated: false
        )
    }

    private static func namedQueries() -> [String: DashboardNamedQuery] {
        [
            "edge_p95": DashboardNamedQuery(metric: "edge.request.duration", aggregation: .p95),
            "checkout_p99": DashboardNamedQuery(metric: "http.server.duration", aggregation: .p99),
            "checkout_rps": DashboardNamedQuery(metric: "http.server.rps", aggregation: .rate),
            "pay_err": DashboardNamedQuery(metric: "payments.error_pct", aggregation: .avg),
            "cache_hit": DashboardNamedQuery(metric: "redis.cache.hit_pct", aggregation: .avg),
            "db_p95": DashboardNamedQuery(metric: "db.query.duration", aggregation: .p95),
            "stripe_p95": DashboardNamedQuery(metric: "stripe.authorize.duration", aggregation: .p95),
            "orders_cart": DashboardNamedQuery(metric: "orders.state.cart", aggregation: .last),
            "orders_pending": DashboardNamedQuery(metric: "orders.state.pending", aggregation: .last),
            "orders_captured": DashboardNamedQuery(metric: "orders.state.captured", aggregation: .last),
            "approve_rate": DashboardNamedQuery(metric: "orders.approve.rate", aggregation: .rate),
        ]
    }
}
