// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Dashboard Service Graph Widget View, Scoped Trace Drill-Down & TraceStore Scoping")
@MainActor
struct DashboardServiceGraphWidgetTests {
    private struct LayoutCase {
        let presentation: DashboardServiceGraphPresentation
        let widthMode: DashboardLayoutWidthMode
        let span: Int
        let mode: DashboardPresentationMode
        let width: CGFloat
    }

    @Test("Renders regular, compact, Glance, and empty views cleanly through UIHostingController")
    func rendersWidgetLayoutsWithoutCrashing() throws {
        let populated = DashboardServiceGraphBuilder.build(from: try ObserveContractFixtures.populatedServiceGraph())
        let empty = DashboardServiceGraphBuilder.build(from: try ObserveContractFixtures.emptyServiceGraph())

        let configurations: [LayoutCase] = [
            LayoutCase(presentation: populated, widthMode: .regular, span: 12, mode: .viewer, width: 920),
            LayoutCase(presentation: populated, widthMode: .compact, span: 12, mode: .viewer, width: 375),
            LayoutCase(presentation: populated, widthMode: .regular, span: 6, mode: .glance, width: 540),
            LayoutCase(presentation: empty, widthMode: .compact, span: 12, mode: .viewer, width: 375),
        ]

        for config in configurations {
            let view = DashboardServiceGraphWidgetView(
                presentation: config.presentation,
                widthMode: config.widthMode,
                columnSpan: config.span,
                presentationMode: config.mode,
                onOpenExample: { _ in }
            )
            let host = UIHostingController(rootView: view)
            host.view.frame = CGRect(x: 0, y: 0, width: config.width, height: 420)
            host.view.layoutIfNeeded()
            #expect(host.view.bounds.width == config.width)
        }
    }

    @Test("Registered telemetry widget routes example trace taps via TraceScope into AppRouter")
    func registryRoutesExampleTracesViaTraceScope() throws {
        let graph = try ObserveContractFixtures.populatedServiceGraph()
        let router = AppRouter()
        let navigation = DashboardNavigationActions(router: router)
        let registry = DashboardWidgetRendererRegistry.telemetryWidgets()

        #expect(registry.hasRenderer(for: .serviceGraph))
        let registration = try #require(registry.registration(for: .known(.serviceGraph)))

        let context = makeRenderContext(graph: graph, navigation: navigation)
        let chrome = registration.chrome?(context)
        #expect(chrome?.subtitle == "2 edges · 2 services")
        #expect(chrome?.severity == .critical)
        #expect(chrome?.accessibilityValue?.contains("2 directed dependencies") == true)

        let example = try #require(graph.edges.first?.examples.first)
        let expectedScope = TraceScope(
            traceID: example.traceID,
            projectID: example.projectID,
            timeRange: graph.timeRange
        )
        navigation.openScopedTrace?(expectedScope)

        #expect(router.selectedTab == .traces)
        #expect(router.tracesPath == [.scopedTraceDetail(expectedScope)])
    }

    @Test("TraceStore filters TraceBundle records to projectID and forwards projectID into LogScope")
    func traceStoreScopesBundleAndLogDrilldownsToProjectID() async throws {
        let baseTimestamp = Date(timeIntervalSince1970: 1_765_238_405)
        let targetTraceID = "4f2a91be000000000000000000000001"
        let collidingBundle = makeCollidingTraceBundle(traceID: targetTraceID, at: baseTimestamp)
        let traceService = FakeTraceService(traceResponse: .success(collidingBundle))
        let windowRange = TimeRange.absolute(
            from: baseTimestamp.addingTimeInterval(-5),
            to: baseTimestamp.addingTimeInterval(5)
        )
        let store = TraceStore(
            traceID: targetTraceID,
            timeRange: windowRange,
            projectID: "proj-1",
            traceService: traceService
        )

        await store.load()
        let waterfall = try #require(store.waterfall)
        #expect(waterfall.rows.count == 1 && waterfall.rows.first?.serviceName == "checkout")
        #expect(waterfall.totalLogCount == 1 && waterfall.totalEventCount == 1)

        let row = try #require(waterfall.rows.first)
        let spanLogScope = store.logScope(for: row)
        #expect(spanLogScope.project == "proj-1" && spanLogScope.traceID == targetTraceID)

        let router = AppRouter()
        store.openTraceLogs(using: router)
        #expect(router.selectedTab == .logs)
        guard case .scoped(let traceLogScope) = router.logsPath.last else {
            Issue.record("Expected scoped log route")
            return
        }
        #expect(traceLogScope.project == "proj-1")
        #expect(traceLogScope.traceID == targetTraceID)
        #expect(traceLogScope.timeRange == windowRange)
    }

    private func makeCollidingTraceBundle(traceID: String, at timestamp: Date) -> TraceBundle {
        TraceBundle(
            traceID: traceID,
            transactions: [
                makeTransaction(
                    eventID: "tx-p1", traceID: traceID, projectID: "proj-1", service: "checkout", at: timestamp),
                makeTransaction(
                    eventID: "tx-p2", traceID: traceID, projectID: "proj-2", service: "other-svc", at: timestamp),
            ],
            logs: [
                makeLog(
                    traceID: traceID, projectID: "proj-1", service: "checkout", spanID: "span-tx-p1", at: timestamp),
                makeLog(
                    traceID: traceID, projectID: "proj-2", service: "other-svc", spanID: "span-tx-p2", at: timestamp),
            ],
            events: [
                makeEvent(eventID: "evt-p1", traceID: traceID, projectID: "proj-1", service: "checkout", at: timestamp),
                makeEvent(
                    eventID: "evt-p2", traceID: traceID, projectID: "proj-2", service: "other-svc", at: timestamp),
            ]
        )
    }

    private func makeLog(
        traceID: String,
        projectID: String,
        service: String,
        spanID: String,
        at timestamp: Date
    ) -> LogRecord {
        LogRecord(
            timestamp: timestamp,
            projectID: projectID,
            level: .info,
            service: service,
            traceID: traceID,
            spanID: spanID,
            body: "\(projectID) log"
        )
    }

    private func makeEvent(
        eventID: String,
        traceID: String,
        projectID: String,
        service: String,
        at timestamp: Date
    ) -> EventRecord {
        EventRecord(
            eventID: eventID,
            groupID: "g-\(projectID)",
            timestamp: timestamp,
            projectID: projectID,
            level: .error,
            service: service,
            title: "\(projectID) err",
            traceID: traceID
        )
    }

    private func makeRenderContext(
        graph: ServiceGraph,
        navigation: DashboardNavigationActions
    ) -> DashboardWidgetRenderContext {
        let position = DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0)
        let widget = DashboardWidget(
            position: position,
            kind: .known(.serviceGraph),
            title: "Service dependencies",
            project: graph.projectID,
            range: "1h",
            limit: 50
        )
        let document = DashboardDocument(
            dashboard: "sg-view",
            title: "Service Graph",
            project: graph.projectID,
            sections: [DashboardSection(id: "s", title: "S", rows: [DashboardRow(height: .tall, widgets: [widget])])]
        )
        let plan = DashboardQueryPlanner.compile(document: document, now: graph.to)
        return DashboardWidgetRenderContext(
            widget: widget,
            position: position,
            rowHeight: .tall,
            columnSpan: 12,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan.widgetPlan(at: position),
            data: .serviceGraph(graph),
            isRefreshing: false,
            lastSucceededAt: graph.to,
            effectiveTimeRange: graph.timeRange,
            resolvedWindow: DashboardAbsoluteWindow(from: graph.from, to: graph.to),
            issueSparkline: { _ in nil },
            navigation: navigation,
            now: { graph.to }
        )
    }

    private func makeTransaction(
        eventID: String,
        traceID: String,
        projectID: String,
        service: String,
        at timestamp: Date
    ) -> TransactionRecord {
        TransactionRecord(
            eventID: eventID,
            traceID: traceID,
            spanID: "span-\(eventID)",
            timestamp: timestamp,
            projectID: projectID,
            name: "GET /\(service)",
            operation: "http.server",
            status: .ok,
            durationMilliseconds: 25,
            service: service,
            spanCount: 1
        )
    }
}
