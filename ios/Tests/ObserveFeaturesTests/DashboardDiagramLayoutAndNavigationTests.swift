// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Diagram Layout, Accessibility & Scoped Drill-Down")
@MainActor
struct DashboardDiagramLayoutAndNavigationTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    @Test("FlowchartLayoutEngine produces deterministic coordinates invariant across metric updates and cycles")
    func deterministicLayoutInvariantAcrossRefreshesAndCycles() throws {
        let source = """
            flowchart LR
              subgraph core[Checkout Core]
                api[Checkout API] orders@--> db[(Orders)]
                db retry@--> api
              end
              client([Client]) --> api
            """
        let doc = try DashboardMermaidParser.parse(source)
        let model = try #require(doc.flowchart)

        let first = FlowchartLayoutEngine.layout(model)
        let second = FlowchartLayoutEngine.layout(model)
        #expect(first == second)
        #expect(first.nodes.count == 3)
        #expect(first.edges.count == 3)
        #expect(first.subgraphs.count == 1)

        let backEdges = first.edges.filter(\.isBackEdge)
        #expect(backEdges.count == 1)

        // Subgraph frame must enclose both api and db nodes.
        let coreFrame = try #require(first.subgraphs.first?.frame)
        let apiFrame = try #require(first.nodes.first { $0.id == "api" }?.frame)
        let dbFrame = try #require(first.nodes.first { $0.id == "db" }?.frame)
        #expect(coreFrame.contains(apiFrame))
        #expect(coreFrame.contains(dbFrame))

        // Vertical TD direction places downstream layers with greater Y.
        let tdDoc = try DashboardMermaidParser.parse("flowchart TD\n  a[Start] --> b[End]\n")
        let tdLayout = FlowchartLayoutEngine.layout(try #require(tdDoc.flowchart))
        let aFrame = try #require(tdLayout.nodes.first { $0.id == "a" }?.frame)
        let bFrame = try #require(tdLayout.nodes.first { $0.id == "b" }?.frame)
        #expect(bFrame.minY > aFrame.maxY)
    }

    @Test("Editing display labels and reordering edges preserves stable target bindings")
    func labelEditAndEdgeReorderingPreservesBindings() throws {
        let original = """
            flowchart LR
              api[Checkout API] orders@--> db[(Orders)]
              client([Client]) --> api
            """
        let edited = """
            flowchart LR
              client([Client]) --> api
              api[Checkout Service] orders@--> db[(Orders)]
            """
        let bindings = [
            DashboardDiagramBinding(target: "api", query: "checkout_p99", unit: "ms", warnAbove: 300),
            DashboardDiagramBinding(target: "orders", query: "orders_rate", unit: "req/s"),
        ]

        for source in [original, edited] {
            let doc = try DashboardMermaidParser.parse(source)
            for binding in bindings {
                #expect(doc.targets.lookup(binding.target) != nil)
            }
        }
        let editedDoc = try DashboardMermaidParser.parse(edited)
        let reading = DashboardDiagramBindingReading(
            bindingIndex: 0,
            target: "api",
            queryName: "checkout_p99",
            unit: "ms",
            status: .value(420, formatted: "420 ms", severity: .warning, isStale: false, lastSucceededAt: Self.baseNow),
            primaryRequest: .metric(
                CanonicalMetricRequest(
                    project: "checkout-api",
                    name: "checkout.latency",
                    window: DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-3_600), to: Self.baseNow),
                    step: 60,
                    aggregations: [.p99],
                    whereFilters: [DashboardCanonicalFilter(key: "env", value: "prod")],
                    groupBy: [],
                    top: nil
                )
            ),
            aggregation: .p99
        )
        let overlay = DashboardDiagramOverlayModel.build(document: editedDoc, readings: [reading])
        #expect(overlay.overlaysByTarget["api"]?.displayLabel == "Checkout Service")
        #expect(overlay.overlaysByTarget["api"]?.accessibleStatusText == "Checkout Service: 420 ms (Warning)")
    }

    @Test("Scoped drill-down preserves project, where filters, aggregation, step, and time range")
    func scopedDrillDownPreservesExactMetricAndLogScope() throws {
        let window = DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-1_800), to: Self.baseNow)
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Checkout",
            project: "checkout-api",
            range: "30m",
            mermaid: "flowchart LR\n  api[API] --> db[(DB)]\n"
        )
        var openedMetric: MetricScope?
        var openedLog: LogScope?
        let context = makeDrillDownContext(
            widget: widget,
            window: window,
            onMetric: { openedMetric = $0 },
            onLog: { openedLog = $0 }
        )

        let parsed = try DashboardMermaidParser.parse(try #require(widget.mermaid))
        let readings = [makeMetricReading(window: window), makeLogReading(window: window)]
        let overlay = DashboardDiagramOverlayModel.build(document: parsed, readings: readings)
        let apiOverlay = try #require(overlay.overlaysByTarget["api"])
        let options = DashboardDiagramNavigation.drillDownOptions(for: apiOverlay, context: context)
        #expect(options.count == 2)

        DashboardDiagramNavigation.execute(options[0].destination, navigation: context.navigation)
        DashboardDiagramNavigation.execute(options[1].destination, navigation: context.navigation)

        let metricScope = try #require(openedMetric)
        #expect(metricScope.project == "checkout-api")
        #expect(metricScope.metricName == "checkout.latency")
        #expect(metricScope.whereFilters == ["env": "prod"])
        #expect(metricScope.aggregations == [.p99])
        #expect(metricScope.stepOverride == 60)
        #expect(metricScope.timeRange == .relative(1_800))

        let logScope = try #require(openedLog)
        #expect(logScope.project == "checkout-api")
        #expect(logScope.query == "timeout")
        #expect(logScope.levels == [.error])
        #expect(logScope.service == "checkout")
        #expect(logScope.serverID == "checkout-01")
        #expect(logScope.environment == "prod")
        #expect(logScope.release == "v2")
        #expect(logScope.attributes == ["region": "us-east"])
        #expect(logScope.timeRange == .relative(1_800))

        let directLogQuery = logScope.toLogQuery()
        #expect(directLogQuery.serverID == "checkout-01")
        #expect(directLogQuery.release == "v2")
        let filterStateLogQuery = LogFilterState(scope: logScope).toLogQuery()
        #expect(filterStateLogQuery.serverID == "checkout-01")
        #expect(filterStateLogQuery.release == "v2")
    }

    private func makeDrillDownContext(
        widget: DashboardWidget,
        window: DashboardAbsoluteWindow,
        onMetric: @escaping @MainActor (MetricScope) -> Void,
        onLog: @escaping @MainActor (LogScope) -> Void
    ) -> DashboardWidgetRenderContext {
        let doc = DashboardDocument(
            dashboard: "drill",
            title: "Drill",
            project: "checkout-api",
            sections: [
                DashboardSection(id: "s", title: "S", rows: [DashboardRow(height: .tall, widgets: [widget])])
            ]
        )
        return DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: .tall,
            columnSpan: 12,
            widthMode: .regular,
            presentationMode: .viewer,
            document: doc,
            plan: nil,
            widgetPlan: nil,
            data: nil,
            isRefreshing: false,
            lastSucceededAt: nil,
            effectiveTimeRange: .relative(3_600),
            resolvedWindow: window,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(openScopedLogs: onLog, openMetricsQuery: onMetric)
        )
    }

    private func makeMetricReading(window: DashboardAbsoluteWindow) -> DashboardDiagramBindingReading {
        let metricReq = CanonicalMetricRequest(
            project: "checkout-api",
            name: "checkout.latency",
            window: window,
            step: 60,
            aggregations: [.p99],
            whereFilters: [DashboardCanonicalFilter(key: "env", value: "prod")],
            groupBy: [],
            top: nil
        )
        return DashboardDiagramBindingReading(
            bindingIndex: 0,
            target: "api",
            label: "p99",
            queryName: "checkout_p99",
            unit: "ms",
            status: .value(420, formatted: "420 ms", severity: .warning, isStale: false, lastSucceededAt: Self.baseNow),
            primaryRequest: .metric(metricReq),
            resolvedProject: "checkout-api",
            resolvedWindow: window,
            resolvedWhere: metricReq.whereFilters,
            resolvedStep: 60,
            aggregation: .p99
        )
    }

    private func makeLogReading(window: DashboardAbsoluteWindow) -> DashboardDiagramBindingReading {
        let logReq = CanonicalLogRequest(
            project: "checkout-api",
            window: window,
            search: "timeout",
            levels: [.error],
            service: "checkout",
            serverID: "checkout-01",
            environment: "prod",
            release: "v2",
            traceID: nil,
            attributes: [DashboardCanonicalFilter(key: "region", value: "us-east")],
            limit: nil
        )
        return DashboardDiagramBindingReading(
            bindingIndex: 1,
            target: "api",
            label: "errors",
            queryName: "checkout_logs",
            status: .value(4, formatted: "4", severity: .neutral, isStale: false, lastSucceededAt: Self.baseNow),
            primaryRequest: .log(logReq),
            resolvedProject: "checkout-api",
            resolvedWindow: window,
            resolvedWhere: [],
            aggregation: .count
        )
    }

    @Test(
        "Syntax renderer registry registers flowchart, architecture, sequence, and state and supports overriding"
    )
    func syntaxRendererRegistrySupportsExtensibility() {
        var registry = DashboardDiagramSyntaxRendererRegistry.default
        #expect(registry.registeredSyntaxes == [.flowchart, .architecture, .sequence, .state])
        #expect(DashboardWidgetRendererRegistry.allWidgets().hasRenderer(for: .diagram))

        struct StubSequenceRenderer: DashboardDiagramSyntaxRenderer {
            var supportedSyntax: DashboardMermaidSyntax { .sequence }
            func makeDiagramBody(
                document: DashboardMermaidDocument,
                overlay: DashboardDiagramOverlayModel,
                isInteractive: Bool,
                onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?
            ) -> AnyView {
                AnyView(EmptyView())
            }
        }
        registry.register(StubSequenceRenderer())
        #expect(registry.registeredSyntaxes.contains(.sequence))
    }
}
