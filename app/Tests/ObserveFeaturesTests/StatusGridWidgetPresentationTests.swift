// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

internal enum StatusGridTestSupport {
    static let baseNow = Date(timeIntervalSince1970: 1_750_000_000)

    static var defaultWindow: DashboardAbsoluteWindow {
        DashboardAbsoluteWindow(from: baseNow.addingTimeInterval(-3600), to: baseNow)
    }

    static var defaultThresholds: DashboardColourThresholds {
        DashboardColourThresholds(warnAbove: 80, criticalAbove: 95)
    }

    struct SampleSpec {
        let ageSeconds: TimeInterval
        let value: Double
        let count: Int

        init(ageSeconds: TimeInterval, value: Double, count: Int = 1) {
            self.ageSeconds = ageSeconds
            self.value = value
            self.count = count
        }
    }

    static func makeWidget(
        freshness: String? = "5m",
        statusSort: DashboardStatusGridSort? = nil,
        tileValues: Bool = true,
        top: Int? = nil,
        aggregation: MetricAggregation? = nil,
        whereFilters: [String: String] = ["env": "prod"],
        step: String? = nil,
        formula: String? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0),
            kind: .known(.statusGrid),
            title: "Fleet CPU",
            project: "prod-api",
            formula: formula,
            metric: formula == nil ? "host.cpu.utilization" : nil,
            whereFilters: whereFilters,
            groupBy: formula == nil ? ["server_id"] : [],
            top: top,
            aggregation: aggregation,
            step: step,
            unit: "%",
            colourBy: defaultThresholds,
            freshness: freshness,
            statusSort: statusSort,
            tileValues: tileValues
        )
    }

    static func makeDocument(widget: DashboardWidget) -> DashboardDocument {
        DashboardDocument(
            version: 1,
            dashboard: "fleet-health",
            title: "Fleet health",
            project: "prod-api",
            range: "1h",
            queries: [
                "host_errors": DashboardNamedQuery(
                    metric: "http.errors",
                    groupBy: ["server_id"],
                    aggregation: .sum
                )
            ],
            sections: [
                DashboardSection(
                    id: "fleet",
                    title: "Fleet",
                    rows: [DashboardRow(height: .medium, widgets: [widget])]
                )
            ]
        )
    }

    static func makeSeries(
        host: String,
        samples: [SampleSpec],
        summary: [String: Double] = [:]
    ) -> MetricSeries {
        MetricSeries(
            name: "host.cpu.utilization",
            type: .gauge,
            unit: "%",
            labels: ["server_id": host],
            points: samples.map { sample in
                MetricPoint(
                    timestamp: baseNow.addingTimeInterval(-sample.ageSeconds),
                    values: ["last": sample.value],
                    count: Int64(sample.count)
                )
            },
            summary: summary
        )
    }
}

@Suite("Status Grid Presentation Builder")
struct StatusGridWidgetPresentationTests {
    private typealias Support = StatusGridTestSupport

    @Test("Counts 2 healthy + 1 failed + 1 stale host accurately and replays deterministically")
    func fleetCountsAndDeterministicReplay() {
        let widget = Support.makeWidget(freshness: "5m", statusSort: nil, tileValues: true)
        let document = Support.makeDocument(widget: widget)
        let result = MetricQueryResult(
            name: "host.cpu.utilization",
            from: Support.defaultWindow.from,
            to: Support.defaultWindow.to,
            step: 60,
            series: [
                Support.makeSeries(host: "host-c", samples: [Support.SampleSpec(ageSeconds: 30, value: 97)]),
                Support.makeSeries(host: "host-a", samples: [Support.SampleSpec(ageSeconds: 60, value: 40)]),
                Support.makeSeries(host: "host-d", samples: [Support.SampleSpec(ageSeconds: 420, value: 20)]),
                Support.makeSeries(host: "host-b", samples: [Support.SampleSpec(ageSeconds: 300, value: 55)]),
            ]
        )

        let outcome = StatusGridWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded outcome, got \(outcome)")
            return
        }

        let summary = presentation.gridModel.summary
        #expect(summary.headlineText == "2 of 4 healthy")
        #expect(summary.healthyCount == 2)
        #expect(summary.degradedCount == 0)
        #expect(summary.failedCount == 1)
        #expect(summary.unknownCount == 1)
        #expect(presentation.severity == .critical)
        #expect(presentation.gridModel.tiles.map(\.label) == ["host-a", "host-b", "host-c", "host-d"])
        #expect(presentation.gridModel.tiles.map(\.status) == [.healthy, .healthy, .failed, .unknown])
        #expect(presentation.gridModel.tiles[3].isStale)
        #expect(presentation.gridModel.tiles[3].ageText.hasPrefix("Stale · "))

        let replayed = StatusGridWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        )
        #expect(replayed == outcome)
    }

    @Test("Default name sort preserves exact tile indices across status and value refreshes")
    func defaultNameSortPreservesTilePositionsAcrossRefresh() {
        let widget = Support.makeWidget(freshness: "5m", statusSort: .name)
        let document = Support.makeDocument(widget: widget)
        let refreshedResult = MetricQueryResult(
            name: "host.cpu.utilization",
            from: Support.defaultWindow.from,
            to: Support.defaultWindow.to,
            step: 60,
            series: [
                Support.makeSeries(host: "host-d", samples: [Support.SampleSpec(ageSeconds: 10, value: 85)]),
                Support.makeSeries(host: "host-b", samples: [Support.SampleSpec(ageSeconds: 20, value: 99)]),
                Support.makeSeries(host: "host-a", samples: [Support.SampleSpec(ageSeconds: 10, value: 42)]),
                Support.makeSeries(host: "host-c", samples: [Support.SampleSpec(ageSeconds: 30, value: 50)]),
            ]
        )
        let outcome = StatusGridWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: refreshedResult, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        )
        guard case .loaded(let refreshed) = outcome else {
            Issue.record("Expected loaded refreshed outcome")
            return
        }
        #expect(refreshed.gridModel.tiles.map(\.label) == ["host-a", "host-b", "host-c", "host-d"])
        #expect(refreshed.gridModel.tiles.map(\.status) == [.healthy, .failed, .healthy, .degraded])
    }

    @Test("Exact freshness boundary treats age == freshness as fresh and age > freshness or missing points as unknown")
    func freshnessBoundaryAndNoSummaryFallback() {
        let widget = Support.makeWidget(freshness: "5m")
        let document = Support.makeDocument(widget: widget)
        let result = MetricQueryResult(
            name: "host.cpu.utilization",
            from: Support.defaultWindow.from,
            to: Support.defaultWindow.to,
            step: 60,
            series: [
                Support.makeSeries(host: "at-boundary", samples: [Support.SampleSpec(ageSeconds: 300, value: 50)]),
                Support.makeSeries(host: "past-boundary", samples: [Support.SampleSpec(ageSeconds: 301, value: 50)]),
                Support.makeSeries(host: "no-points-with-summary", samples: [], summary: ["last": 10]),
                Support.makeSeries(
                    host: "zero-count",
                    samples: [Support.SampleSpec(ageSeconds: 10, value: 10, count: 0)]
                ),
            ]
        )

        let outcome = StatusGridWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded outcome, got \(outcome)")
            return
        }

        let byLabel = Dictionary(uniqueKeysWithValues: presentation.gridModel.tiles.map { ($0.label, $0) })
        #expect(byLabel["at-boundary"]?.status == .healthy)
        #expect(byLabel["past-boundary"]?.status == .unknown)
        #expect(byLabel["past-boundary"]?.isStale == true)
        #expect(byLabel["no-points-with-summary"]?.status == .unknown)
        #expect(byLabel["no-points-with-summary"]?.ageText == "No sample")
        #expect(byLabel["zero-count"]?.status == .unknown)
        #expect(byLabel["zero-count"]?.ageText == "No sample")
    }

    @Test("Severity sort orders failed -> degraded -> unknown -> healthy and top emits partial coverage")
    func severitySortAndPartialCoverage() {
        let widget = Support.makeWidget(freshness: "5m", statusSort: .severity, top: 2)
        let document = Support.makeDocument(widget: widget)
        let result = MetricQueryResult(
            name: "host.cpu.utilization",
            from: Support.defaultWindow.from,
            to: Support.defaultWindow.to,
            step: 60,
            series: [
                Support.makeSeries(host: "host-healthy", samples: [Support.SampleSpec(ageSeconds: 30, value: 30)]),
                Support.makeSeries(host: "host-unknown", samples: [Support.SampleSpec(ageSeconds: 600, value: 10)]),
                Support.makeSeries(host: "host-degraded", samples: [Support.SampleSpec(ageSeconds: 30, value: 85)]),
                Support.makeSeries(host: "host-failed", samples: [Support.SampleSpec(ageSeconds: 30, value: 99)]),
            ]
        )

        let outcome = StatusGridWidgetPresentationBuilder.build(
            widget: widget,
            document: document,
            data: .metric(primary: result, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded outcome, got \(outcome)")
            return
        }

        #expect(presentation.gridModel.tiles.map(\.label) == ["host-failed", "host-degraded"])
        #expect(presentation.gridModel.summary.discoveredCount == 4)
        #expect(presentation.gridModel.summary.displayedCount == 2)
        #expect(presentation.gridModel.summary.omittedCount == 2)
        #expect(presentation.gridModel.summary.isPartialCoverage)
        #expect(presentation.gridModel.summary.hasHiddenUnhealthy)
        #expect(presentation.gridModel.summary.headlineText == "0 of 2 shown healthy")
        #expect(presentation.gridModel.summary.partialCoverageText == "Partial coverage · showing 2 of 4")
    }
}
