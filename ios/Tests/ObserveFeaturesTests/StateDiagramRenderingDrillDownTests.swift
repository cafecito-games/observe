// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard State Diagram Rendering, Accessibility & Drill-Down")
@MainActor
struct StateDiagramRenderingDrillDownTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_274_400)
    private static let matchmakingSource = """
        stateDiagram-v2
          accTitle: Matchmaking FSM
          accDescr: Tracks queue depth and match start rate
          [*] --> Lobby
          Lobby --> Matchmaking: queue
          Matchmaking --> Playing: matched
        """

    @Test("Renders light and dark state diagram views across compact and regular widths with accessible labels")
    func lightDarkRenderingAndAccessibilityMetadata() throws {
        let document = try DashboardMermaidParser.parse(Self.matchmakingSource)
        let stateModel = try #require(document.state)
        #expect(
            StateDiagramSyntaxRenderer.accessibilityContainerLabel(for: stateModel)
                == "Matchmaking FSM. Tracks queue depth and match start rate"
        )

        let window = DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-1_800), to: Self.baseNow)
        let readings = makeSampleReadings(window: window)
        let overlay = DashboardDiagramOverlayModel.build(document: document, readings: readings)

        let unlabeled = try #require(overlay.overlaysByTarget["[*]->Lobby"])
        #expect(unlabeled.displayLabel == "[*] to Lobby")
        #expect(unlabeled.accessibleStatusText == "[*] to Lobby: 5 players/s")
        #expect(StateDiagramCanvasView.transitionBadgeText(labelText: nil, overlay: unlabeled) == "5 players/s")

        let renderer = StateDiagramSyntaxRenderer()
        for colorScheme in [ColorScheme.light, ColorScheme.dark] {
            for width in [CGFloat(320), CGFloat(820)] {
                let canvasBody = renderer.makeDiagramBody(
                    document: document,
                    overlay: overlay,
                    isInteractive: true,
                    onSelectTarget: nil
                )
                .frame(width: width, height: 260)
                .environment(\.colorScheme, colorScheme)
                let listBody = DashboardDiagramAccessibleListView(overlay: overlay, isInteractive: true)
                    .frame(width: width, height: 220)
                    .environment(\.colorScheme, colorScheme)
                #expect(ImageRenderer(content: canvasBody).cgImage != nil)
                #expect(ImageRenderer(content: listBody).cgImage != nil)
            }
        }
    }

    @Test("Scoped drill-down preserves project, where filters, server_id, release, step, and time range")
    func scopedDrillDownPreservesMetricAndLogScope() throws {
        let document = try DashboardMermaidParser.parse(Self.matchmakingSource)
        let window = DashboardAbsoluteWindow(from: Self.baseNow.addingTimeInterval(-1_800), to: Self.baseNow)
        let readings = makeSampleReadings(window: window)
        let overlay = DashboardDiagramOverlayModel.build(document: document, readings: readings)

        var openedMetric: MetricScope?
        var openedLog: LogScope?
        let context = makeRenderContext(
            readings: readings,
            window: window,
            onMetric: { openedMetric = $0 },
            onLog: { openedLog = $0 }
        )

        let matchedTarget = try #require(overlay.overlaysByTarget["Matchmaking->Playing:matched"])
        let metricOptions = DashboardDiagramNavigation.drillDownOptions(for: matchedTarget, context: context)
        #expect(metricOptions.count == 1)
        DashboardDiagramNavigation.execute(metricOptions[0].destination, navigation: context.navigation)
        let metricScope = try #require(openedMetric)
        #expect(metricScope.project == "game-matchmaker")
        #expect(metricScope.metricName == "matchmaker.matches.started")
        #expect(metricScope.whereFilters == ["region": "us-east"])
        #expect(metricScope.aggregations == [.rate])
        #expect(metricScope.stepOverride == 60)
        #expect(metricScope.timeRange == .relative(1_800))

        let matchmakingTarget = try #require(overlay.overlaysByTarget["Matchmaking"])
        let logOptions = DashboardDiagramNavigation.drillDownOptions(for: matchmakingTarget, context: context)
        #expect(logOptions.count == 1)
        DashboardDiagramNavigation.execute(logOptions[0].destination, navigation: context.navigation)
        let logScope = try #require(openedLog)
        #expect(logScope.project == "game-matchmaker")
        #expect(logScope.serverID == "mm-01")
        #expect(logScope.release == "v4.2.0")
        #expect(logScope.environment == "prod")
        #expect(logScope.timeRange == .relative(1_800))
    }
}

extension StateDiagramRenderingDrillDownTests {
    private func makeSampleReadings(window: DashboardAbsoluteWindow) -> [DashboardDiagramBindingReading] {
        let metricReq = makeSampleMetricRequest(window: window)
        let logReq = makeSampleLogRequest(window: window)
        return [
            DashboardDiagramBindingReading(
                bindingIndex: 0,
                target: "Matchmaking->Playing:matched",
                queryName: "matchmaking_matched_rate",
                unit: "matches/s",
                status: .value(
                    3,
                    formatted: "3 matches/s",
                    severity: .healthy,
                    isStale: false,
                    lastSucceededAt: Self.baseNow
                ),
                primaryRequest: .metric(metricReq),
                resolvedProject: "game-matchmaker",
                resolvedWindow: window,
                resolvedWhere: metricReq.whereFilters,
                resolvedStep: 60,
                aggregation: .rate
            ),
            DashboardDiagramBindingReading(
                bindingIndex: 1,
                target: "Matchmaking",
                queryName: "matchmaker_errors",
                status: .value(2, formatted: "2", severity: .warning, isStale: false, lastSucceededAt: Self.baseNow),
                primaryRequest: .log(logReq),
                resolvedProject: "game-matchmaker",
                resolvedWindow: window,
                resolvedWhere: [],
                aggregation: .count
            ),
            DashboardDiagramBindingReading(
                bindingIndex: 2,
                target: "[*]->Lobby",
                queryName: "lobby_entry",
                unit: "players/s",
                status: .value(
                    5,
                    formatted: "5 players/s",
                    severity: .neutral,
                    isStale: false,
                    lastSucceededAt: Self.baseNow
                ),
                primaryRequest: .metric(metricReq),
                aggregation: .rate
            ),
        ]
    }

    private func makeSampleMetricRequest(window: DashboardAbsoluteWindow) -> CanonicalMetricRequest {
        CanonicalMetricRequest(
            project: "game-matchmaker",
            name: "matchmaker.matches.started",
            window: window,
            step: 60,
            aggregations: [.rate],
            whereFilters: [DashboardCanonicalFilter(key: "region", value: "us-east")],
            groupBy: [],
            top: nil
        )
    }

    private func makeSampleLogRequest(window: DashboardAbsoluteWindow) -> CanonicalLogRequest {
        CanonicalLogRequest(
            project: "game-matchmaker",
            window: window,
            search: "queue_timeout",
            levels: [.error],
            service: "matchmaker",
            serverID: "mm-01",
            environment: "prod",
            release: "v4.2.0",
            traceID: nil,
            attributes: [DashboardCanonicalFilter(key: "region", value: "us-east")],
            limit: nil
        )
    }

    private func makeRenderContext(
        readings: [DashboardDiagramBindingReading],
        window: DashboardAbsoluteWindow,
        onMetric: @escaping @MainActor (MetricScope) -> Void,
        onLog: @escaping @MainActor (LogScope) -> Void
    ) -> DashboardWidgetRenderContext {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Matchmaking",
            project: "game-matchmaker",
            range: "30m",
            mermaid: Self.matchmakingSource
        )
        let board = DashboardDocument(
            dashboard: "drill",
            title: "Drill",
            project: "game-matchmaker",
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
            document: board,
            plan: nil,
            widgetPlan: nil,
            data: .diagram(DashboardDiagramData(readings: readings)),
            isRefreshing: false,
            lastSucceededAt: Self.baseNow,
            effectiveTimeRange: .relative(3_600),
            resolvedWindow: window,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(openScopedLogs: onLog, openMetricsQuery: onMetric)
        )
    }
}
