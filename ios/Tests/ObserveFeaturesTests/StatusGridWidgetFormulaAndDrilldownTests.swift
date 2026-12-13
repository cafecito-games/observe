// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Status Grid Edge Cases, Formula Series & Scoped Drill-Down")
struct StatusGridWidgetFormulaAndDrilldownTests {
    private typealias Support = StatusGridTestSupport

    @Test("Empty series, non-finite values, and missing aggregations fail closed")
    func metricEdgeCasesFailClosed() {
        let widget = Support.makeWidget(freshness: "5m")
        let document = Support.makeDocument(widget: widget)

        let emptyResult = MetricQueryResult(
            name: "host.cpu.utilization", from: Support.defaultWindow.from, to: Support.defaultWindow.to,
            step: 60, series: []
        )
        if case .empty(let title, _) = StatusGridWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: emptyResult, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        ) {
            #expect(title == "No host data")
        } else {
            Issue.record("Expected .empty for empty series")
        }

        let nanResult = MetricQueryResult(
            name: "host.cpu.utilization", from: Support.defaultWindow.from, to: Support.defaultWindow.to,
            step: 60,
            series: [Support.makeSeries(host: "host-nan", samples: [Support.SampleSpec(ageSeconds: 10, value: .nan)])]
        )
        if case .dataError(let title, _) = StatusGridWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: nanResult, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        ) {
            #expect(title == "Invalid metric data")
        } else {
            Issue.record("Expected .dataError for NaN")
        }

        let wrongAggResult = MetricQueryResult(
            name: "host.cpu.utilization", from: Support.defaultWindow.from, to: Support.defaultWindow.to,
            step: 60,
            series: [
                MetricSeries(
                    name: "host.cpu.utilization", type: .gauge, labels: ["server_id": "host-a"],
                    points: [
                        MetricPoint(timestamp: Support.baseNow.addingTimeInterval(-30), values: ["avg": 42], count: 1)
                    ]
                )
            ]
        )
        if case .dataError(let title, _) = StatusGridWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: wrongAggResult, previousWindow: nil),
            resolvedWindow: Support.defaultWindow
        ) {
            #expect(title == "Missing aggregation")
        } else {
            Issue.record("Expected .dataError for missing aggregation")
        }
    }

    @Test("Formula series treats nil gaps as unknown and disables single-metric tile drill-down")
    func formulaSeriesNilGapsAndNonInteractiveDrilldown() {
        let formulaWidget = Support.makeWidget(freshness: "5m", formula: "host_errors * 1")
        let formulaDoc = Support.makeDocument(widget: formulaWidget)
        let formulaData = DashboardFormulaWidgetData(
            from: Support.defaultWindow.from,
            to: Support.defaultWindow.to,
            step: 60,
            primary: BatchFormulaResult(
                name: "formula_1",
                output: .series,
                series: [
                    BatchMetricSeries(
                        labels: ["server_id": "api-1"],
                        points: [BatchMetricPoint(timestamp: Support.baseNow.addingTimeInterval(-30), value: 40)]
                    ),
                    BatchMetricSeries(
                        labels: ["server_id": "api-2"],
                        points: [BatchMetricPoint(timestamp: Support.baseNow.addingTimeInterval(-30), value: nil)]
                    ),
                ]
            )
        )
        let outcome = StatusGridWidgetPresentationBuilder.build(
            widget: formulaWidget,
            document: formulaDoc,
            data: .formula(formulaData),
            resolvedWindow: Support.defaultWindow
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded formula presentation, got \(outcome)")
            return
        }
        #expect(!presentation.supportsTileDrilldown)
        #expect(presentation.gridModel.tiles.map(\.status) == [.healthy, .unknown])
        #expect(presentation.gridModel.summary.headlineText == "1 of 2 healthy")
    }

    @Test("Tile drill-down builds single-host MetricScope while card chrome onTap remains nil")
    @MainActor
    func singleHostDrilldownAndNilCardChromeOnTap() throws {
        let widget = Support.makeWidget(
            freshness: "5m",
            whereFilters: ["env": "prod", "region": "us-east"],
            step: "1m"
        )
        let document = Support.makeDocument(widget: widget)
        let result = MetricQueryResult(
            name: "host.cpu.utilization",
            from: Support.defaultWindow.from,
            to: Support.defaultWindow.to,
            step: 60,
            series: [Support.makeSeries(host: "web-01", samples: [Support.SampleSpec(ageSeconds: 20, value: 42)])]
        )

        var openedScopes: [MetricScope] = []
        let context = makeRenderContext(widget: widget, document: document, result: result) {
            openedScopes.append($0)
        }

        let registry = DashboardWidgetRendererRegistry.metricWidgets()
        let chrome = registry.registration(for: widget.kind)?.chrome?(context)
        #expect(chrome != nil)
        #expect(chrome?.onTap == nil)

        let tile = ObserveStatusGridTile(
            id: "web-01", label: "web-01", status: .healthy, formattedValue: "42%",
            ageText: "20s ago", drilldownLabels: ["server_id": "web-01"]
        )
        let scope = try #require(
            StatusGridTileDrilldown.resolveScope(for: tile, context: context, presentationMode: .viewer)
        )
        #expect(scope.project == "prod-api")
        #expect(scope.metricName == "host.cpu.utilization")
        #expect(scope.aggregations == [MetricAggregation.last])
        #expect(scope.groupBy.isEmpty)
        #expect(scope.topK == nil)
        #expect(scope.stepOverride == 60)
        #expect(scope.whereFilters == ["env": "prod", "region": "us-east", "server_id": "web-01"])
        #expect(StatusGridTileDrilldown.resolveScope(for: tile, context: context, presentationMode: .glance) == nil)
        #expect(openedScopes.isEmpty)
    }

    @MainActor
    private func makeRenderContext(
        widget: DashboardWidget,
        document: DashboardDocument,
        result: MetricQueryResult,
        onOpen: @escaping @MainActor (MetricScope) -> Void
    ) -> DashboardWidgetRenderContext {
        DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: .medium,
            columnSpan: 12,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: nil,
            widgetPlan: nil,
            data: .metric(primary: result, previousWindow: nil),
            isRefreshing: false,
            lastSucceededAt: Support.baseNow,
            effectiveTimeRange: Support.defaultWindow.timeRange,
            resolvedWindow: Support.defaultWindow,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(openMetricsQuery: onOpen),
            now: { Support.baseNow }
        )
    }
}
