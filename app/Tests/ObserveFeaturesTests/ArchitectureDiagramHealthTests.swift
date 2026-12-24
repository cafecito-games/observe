// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Architecture Diagram Group Health, Accessibility & Drill-Down")
@MainActor
struct ArchitectureDiagramHealthTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_274_400)

    private struct ReadingSpec {
        let index: Int
        let target: String
        let label: String
        let metric: String
        let formatted: String
        let severity: ObserveSeverity
    }

    @Test("Unbound group stays neutral when child service is critical; bound group displays explicit distinct health")
    func explicitGroupHealthVersusServiceHealth() throws {
        let source = """
            architecture-beta
              group prod(cloud)[Production]
              service api(server)[API] in prod
              service db(database)[Orders] in prod
              api:R -- L:db
            """
        let doc = try DashboardMermaidParser.parse(source)
        let window = DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-3_600), to: Self.baseNow)
        let criticalAPI = Self.makeMetricReading(
            ReadingSpec(
                index: 0,
                target: "api",
                label: "CPU",
                metric: "service.cpu.utilization",
                formatted: "95%",
                severity: .critical
            ),
            window: window
        )

        let unboundGroupOverlay = DashboardDiagramOverlayModel.build(document: doc, readings: [criticalAPI])
        #expect(unboundGroupOverlay.overlaysByTarget["prod"] == nil)
        let unboundGroupState = ArchitectureDiagramVisualStyle.groupState(for: "prod", in: unboundGroupOverlay)
        #expect(unboundGroupState == .unboundNeutral)
        #expect(!unboundGroupState.showsHealthBadge)

        let warningGroup = Self.makeMetricReading(
            ReadingSpec(
                index: 1,
                target: "prod",
                label: "Err",
                metric: "http.requests.errors",
                formatted: "2.4%",
                severity: .warning
            ),
            window: window
        )
        let boundGroupOverlay = DashboardDiagramOverlayModel.build(
            document: doc,
            readings: [criticalAPI, warningGroup]
        )
        let boundGroupState = ArchitectureDiagramVisualStyle.groupState(for: "prod", in: boundGroupOverlay)
        #expect(boundGroupState == .bound(effectiveSeverity: .warning, isStaleOrUnknownOnly: false))
        #expect(boundGroupState.showsHealthBadge)
        #expect(
            boundGroupOverlay.overlaysByTarget["prod"]?.accessibleStatusText
                == "Group Production: Err 2.4% (Warning)"
        )
        #expect(boundGroupOverlay.overlaysByTarget["api"]?.accessibleStatusText == "Service API: CPU 95% (Critical)")
    }

    @Test("Renaming Orders display label preserves db and connection bindings and updates accessible labels")
    func labelRenameStabilityUpdatesAccessibleText() throws {
        let renamedSource = """
            architecture-beta
              group prod(cloud)[Production]
              service api(server)[API] in prod
              service db(database)[Orders DB] in prod
              api:R -- L:db
            """
        let doc = try DashboardMermaidParser.parse(renamedSource)
        let window = DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-3_600), to: Self.baseNow)
        let dbReading = Self.makeMetricReading(
            ReadingSpec(
                index: 0,
                target: "db",
                label: "Pool",
                metric: "db.pool.utilization",
                formatted: "68%",
                severity: .healthy
            ),
            window: window
        )
        let connReading = Self.makeMetricReading(
            ReadingSpec(
                index: 1,
                target: "api:R--L:db",
                label: "QPS",
                metric: "db.queries.total",
                formatted: "145/s",
                severity: .neutral
            ),
            window: window
        )

        let overlay = DashboardDiagramOverlayModel.build(document: doc, readings: [dbReading, connReading])
        #expect(overlay.overlaysByTarget["db"]?.displayLabel == "Orders DB")
        #expect(overlay.overlaysByTarget["db"]?.accessibleStatusText == "Service Orders DB: Pool 68% (Healthy)")
        #expect(overlay.overlaysByTarget["api:R--L:db"]?.displayLabel == "API to Orders DB")
        #expect(
            overlay.overlaysByTarget["api:R--L:db"]?.accessibleStatusText
                == "Connection API to Orders DB: QPS 145/s"
        )
    }

    @Test("Scoped drill-down from architecture group and connection preserves MetricScope and LogScope")
    func scopedDrillDownPreservesMetricAndLogScope() throws {
        let source = """
            architecture-beta
              group prod(cloud)[Production]
              service api(server)[API] in prod
              service db(database)[Orders] in prod
              api:R -- L:db
            """
        let window = DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-1_800), to: Self.baseNow)
        var openedMetric: MetricScope?
        var openedLog: LogScope?
        let context = Self.makeDrillDownContext(
            source: source,
            window: window,
            onMetric: { openedMetric = $0 },
            onLog: { openedLog = $0 }
        )

        let connReading = Self.makeMetricReading(
            ReadingSpec(
                index: 0,
                target: "api:R--L:db",
                label: "QPS",
                metric: "db.queries.total",
                formatted: "120/s",
                severity: .neutral
            ),
            window: window
        )
        let overlay = DashboardDiagramOverlayModel.build(
            document: try DashboardMermaidParser.parse(source),
            readings: [connReading, Self.makeGroupLogReading(window: window)]
        )
        let connOptions = DashboardDiagramNavigation.drillDownOptions(
            for: try #require(overlay.overlaysByTarget["api:R--L:db"]),
            context: context
        )
        let groupOptions = DashboardDiagramNavigation.drillDownOptions(
            for: try #require(overlay.overlaysByTarget["prod"]),
            context: context
        )
        DashboardDiagramNavigation.execute(try #require(connOptions.first).destination, navigation: context.navigation)
        DashboardDiagramNavigation.execute(try #require(groupOptions.first).destination, navigation: context.navigation)

        let metricScope = try #require(openedMetric)
        #expect(metricScope.project == "orders-api" && metricScope.metricName == "db.queries.total")
        #expect(metricScope.whereFilters == ["env": "prod"] && metricScope.timeRange == .relative(1_800))

        let logScope = try #require(openedLog)
        #expect(logScope.project == "orders-api" && logScope.serverID == "orders-node-02")
        #expect(logScope.release == "orders@3.1.0" && logScope.timeRange == .relative(1_800))
        #expect(DashboardDiagramPresentation.chrome(for: context).subtitle == "Architecture")
    }
}

extension ArchitectureDiagramHealthTests {

    private static func makeDrillDownContext(
        source: String,
        window: DashboardAbsoluteWindow,
        onMetric: @escaping @MainActor (MetricScope) -> Void,
        onLog: @escaping @MainActor (LogScope) -> Void
    ) -> DashboardWidgetRenderContext {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "deployment", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Orders deployment",
            project: "orders-api",
            range: "30m",
            mermaid: source
        )
        let document = DashboardDocument(
            dashboard: "prod-arch",
            title: "Prod Arch",
            project: "orders-api",
            sections: [
                DashboardSection(
                    id: "deployment",
                    title: "Deployment",
                    rows: [DashboardRow(height: .tall, widgets: [widget])]
                )
            ]
        )
        return DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: .tall,
            columnSpan: 12,
            widthMode: .compact,
            presentationMode: .viewer,
            document: document,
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

    private static func makeMetricReading(
        _ spec: ReadingSpec,
        window: DashboardAbsoluteWindow
    ) -> DashboardDiagramBindingReading {
        let request = CanonicalMetricRequest(
            project: "orders-api",
            name: spec.metric,
            window: window,
            step: 60,
            aggregations: [.avg],
            whereFilters: [DashboardCanonicalFilter(key: "env", value: "prod")],
            groupBy: [],
            top: nil
        )
        return DashboardDiagramBindingReading(
            bindingIndex: spec.index,
            target: spec.target,
            label: spec.label,
            queryName: spec.metric,
            unit: "%",
            status: .value(
                1,
                formatted: spec.formatted,
                severity: spec.severity,
                isStale: false,
                lastSucceededAt: Self.baseNow
            ),
            primaryRequest: .metric(request),
            resolvedProject: "orders-api",
            resolvedWindow: window,
            resolvedWhere: request.whereFilters,
            resolvedStep: 60,
            aggregation: .avg
        )
    }

    private static func makeGroupLogReading(window: DashboardAbsoluteWindow) -> DashboardDiagramBindingReading {
        DashboardDiagramBindingReading(
            bindingIndex: 1,
            target: "prod",
            label: "Errors",
            queryName: "prod_logs",
            status: .value(7, formatted: "7", severity: .warning, isStale: false, lastSucceededAt: Self.baseNow),
            primaryRequest: .log(
                CanonicalLogRequest(
                    project: "orders-api",
                    window: window,
                    search: "connection reset",
                    levels: [.error],
                    service: "api",
                    serverID: "orders-node-02",
                    environment: "prod",
                    release: "orders@3.1.0",
                    traceID: nil,
                    attributes: [DashboardCanonicalFilter(key: "region", value: "us-east")],
                    limit: nil
                )
            ),
            resolvedProject: "orders-api",
            resolvedWindow: window,
            resolvedWhere: [],
            aggregation: .count
        )
    }
}
