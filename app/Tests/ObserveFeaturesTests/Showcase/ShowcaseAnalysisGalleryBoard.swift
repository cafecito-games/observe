// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Builder for the Analysis, Geography & Notes gallery sheet (`gallery-analysis-{dark,light}.png`).
internal enum ShowcaseAnalysisGalleryBoard {
    private typealias Factory = ShowcaseTelemetryFactory

    private struct PodMemorySample {
        let service: String
        let pod: String
        let gigabytes: Double
    }

    private struct FunnelStageSpec {
        let id: String
        let label: String
        let query: String
        let count: Double
    }

    static func makeBoard() -> ShowcaseBoard {
        let slug = "gallery-analysis"
        let treemap = makeMemoryTreemap(sectionID: slug, row: 0, widgetIndex: 0, span: 6)
        let funnel = makeCheckoutFunnel(sectionID: slug, row: 0, widgetIndex: 1, span: 6)
        let geoMap = ShowcaseHeroBoard.makeWorldGeoMapEntry(sectionID: slug, row: 1, widgetIndex: 0, span: 8)
        let note = makeRunbookNote(sectionID: slug, row: 1, widgetIndex: 1, span: 4)

        return ShowcaseBoard(
            slug: slug,
            eyebrow: "Widget Gallery · 06",
            title: "Analysis, Geography & Notes",
            subtitle: "treemap (hierarchical) · funnel (conversion) · geo_map (Natural Earth) · note (Markdown)",
            badgeText: "Last 1h",
            queries: [
                "stage_cart": DashboardNamedQuery(metric: "checkout.funnel.cart", aggregation: .sum),
                "stage_shipping": DashboardNamedQuery(metric: "checkout.funnel.shipping", aggregation: .sum),
                "stage_payment": DashboardNamedQuery(metric: "checkout.funnel.payment", aggregation: .sum),
                "stage_confirmed": DashboardNamedQuery(metric: "checkout.funnel.confirmed", aggregation: .sum),
            ],
            rows: [
                ShowcaseRow(height: .tall, minimumHeightOverride: 308, entries: [treemap, funnel]),
                ShowcaseRow(height: .tall, minimumHeightOverride: 332, entries: [geoMap, note]),
            ]
        )
    }

    private static func makeMemoryTreemap(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.treemap),
            title: "Cluster Memory by Service & Pod",
            span: span,
            metric: "k8s.pod.memory.used_bytes",
            groupBy: ["service", "pod"],
            aggregation: .sum,
            unit: "bytes",
            treemapColour: .parent
        )
        let gigabyte = 1_073_741_824.0
        let samples = [
            PodMemorySample(service: "checkout-api", pod: "checkout-a", gigabytes: 14.2),
            PodMemorySample(service: "checkout-api", pod: "checkout-b", gigabytes: 12.8),
            PodMemorySample(service: "checkout-api", pod: "checkout-c", gigabytes: 9.6),
            PodMemorySample(service: "payments", pod: "pay-worker-1", gigabytes: 10.4),
            PodMemorySample(service: "payments", pod: "pay-worker-2", gigabytes: 8.2),
            PodMemorySample(service: "catalog", pod: "catalog-idx-1", gigabytes: 11.6),
            PodMemorySample(service: "catalog", pod: "catalog-idx-2", gigabytes: 7.4),
            PodMemorySample(service: "edge-gateway", pod: "edge-pop-1", gigabytes: 6.2),
            PodMemorySample(service: "edge-gateway", pod: "edge-pop-2", gigabytes: 5.8),
            PodMemorySample(service: "fraud-ml", pod: "scorer-1", gigabytes: 8.8),
        ]
        let series = samples.map { sample in
            Factory.makeScalarSeries(
                name: "k8s.pod.memory.used_bytes",
                unit: "bytes",
                labels: ["service": sample.service, "pod": sample.pod],
                aggregation: .sum,
                value: sample.gigabytes * gigabyte
            )
        }
        return ShowcaseWidgetEntry(
            widget: widget,
            data: .metric(
                primary: Factory.makeMetricResult(name: "k8s.pod.memory.used_bytes", series: series),
                previousWindow: nil
            )
        )
    }

    private static func makeCheckoutFunnel(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let specs = [
            FunnelStageSpec(id: "cart", label: "Cart Viewed", query: "stage_cart", count: 12_480),
            FunnelStageSpec(id: "shipping", label: "Shipping Entered", query: "stage_shipping", count: 8_940),
            FunnelStageSpec(id: "payment", label: "Payment Attempted", query: "stage_payment", count: 6_120),
            FunnelStageSpec(id: "confirmed", label: "Order Confirmed", query: "stage_confirmed", count: 5_410),
        ]
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.funnel),
            title: "Checkout Conversion Funnel",
            span: span,
            unit: "sessions",
            steps: specs.map { DashboardFunnelStep(id: $0.id, label: $0.label, query: $0.query) },
            funnelLayout: .vertical
        )
        let stages = specs.map { spec in
            DashboardFunnelStageResult(
                stageID: spec.id,
                label: spec.label,
                formulaName: spec.query,
                effectiveAggregation: .sum,
                sourceQueryName: spec.query,
                formulaResult: BatchFormulaResult(
                    name: spec.query,
                    output: .scalar,
                    series: [BatchMetricSeries(value: spec.count)]
                )
            )
        }
        let data = DashboardFunnelWidgetData(
            from: Factory.oneHourStart,
            to: Factory.referenceNow,
            step: 60,
            unit: "sessions",
            layout: .vertical,
            stages: stages
        )
        return ShowcaseWidgetEntry(widget: widget, data: .funnel(data))
    }

    private static func makeRunbookNote(
        sectionID: String,
        row: Int,
        widgetIndex: Int,
        span: Int
    ) -> ShowcaseWidgetEntry {
        let markdown = """
            ### On-Call Runbook · `checkout-api`

            Check **Stripe retry rate** before scaling `payments` workers:

            - Verify `payments/stripe-5xx` alert status
            - Compare `us-east` vs `eu-west` p99 latency
            - Inspect live trace spans in **Slowest Endpoints**

            | Severity | Target SLO | Escalation |
            | --- | --- | --- |
            | Warning | `p99 > 150ms` | `#checkout-ops` |
            | Critical | `p99 > 250ms` | PagerDuty Primary |
            """
        let widget = DashboardWidget(
            position: Factory.position(sectionID, row: row, widget: widgetIndex),
            kind: .known(.note),
            title: "Checkout Runbook",
            span: span,
            markdown: markdown
        )
        return ShowcaseWidgetEntry(widget: widget, data: nil)
    }
}
