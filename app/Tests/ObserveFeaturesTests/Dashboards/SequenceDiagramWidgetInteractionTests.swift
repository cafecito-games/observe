// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Sequence Diagram Accessibility, Drill-Down & iPad Editor")
@MainActor
struct SequenceDiagramWidgetInteractionTests {
    private static let baseNow = Date(timeIntervalSince1970: 1_765_274_400)

    @Test("VoiceOver summaries expose deterministic sequence order in compact and regular modes")
    func voiceOverSummariesInCompactAndRegularModes() throws {
        let fixture = try Self.makeCheckoutOverlayFixture()
        let sequence = try #require(fixture.document.sequence)
        #expect(fixture.overlay.targetOverlays.map(\.target) == ["API", "lookup"])

        for widthMode in [DashboardLayoutWidthMode.compact, .regular] {
            let layout = SequenceDiagramLayoutEngine.layout(model: sequence, widthMode: widthMode)
            let elements = SequenceDiagramCanvasView.accessibilitySummaryElements(
                layout: layout,
                overlay: fixture.overlay
            )
            #expect(elements.map(\.id) == ["sequence-header", "participant-API", "message-lookup"])
            #expect(elements[0].label.contains("Checkout Sequence"))
            #expect(elements[1].label.contains("Checkout (API)"))
            #expect(elements[1].label.contains("Critical"))
            #expect(elements[2].label.contains("API → DB: Fetch order"))
            #expect(elements[2].label.contains("260ms"))
            #expect(elements[2].label.contains("Warning"))
        }
    }

    @Test(
        "Tap hit-testing on bound participant and message triggers scoped drill-down preserving server_id and release")
    func tapHitTestingTriggersScopedDrillDown() throws {
        let fixture = try Self.makeCheckoutOverlayFixture()
        let layout = SequenceDiagramLayoutEngine.layout(
            model: try #require(fixture.document.sequence),
            widthMode: .regular
        )
        let hitAPI = try Self.hitTestTarget(id: "API", in: layout, overlay: fixture.overlay)
        let hitLookup = try Self.hitTestTarget(id: "lookup", in: layout, overlay: fixture.overlay)

        let dbTarget = try #require(layout.hitTargets.first { $0.targetID == "DB" })
        let dbCenter = CGPoint(x: dbTarget.frame.midX, y: dbTarget.frame.midY)
        #expect(SequenceDiagramCanvasView.hitTest(at: dbCenter, in: layout, overlay: fixture.overlay) == nil)

        var openedMetric: MetricScope?
        var openedLog: LogScope?
        let context = Self.makeCheckoutRenderContext(onMetric: { openedMetric = $0 }, onLog: { openedLog = $0 })
        for target in [hitAPI, hitLookup] {
            let option = try #require(DashboardDiagramNavigation.drillDownOptions(for: target, context: context).first)
            DashboardDiagramNavigation.execute(option.destination, navigation: context.navigation)
        }

        let logScope = try #require(openedLog)
        #expect(logScope.project == "checkout-api")
        #expect(logScope.serverID == "checkout-02")
        #expect(logScope.release == "2026.12.1")
        #expect(logScope.timeRange == .relative(1_800))

        let metricScope = try #require(openedMetric)
        #expect(metricScope.project == "checkout-api")
        #expect(metricScope.metricName == "orders.lookup.latency")
        #expect(metricScope.whereFilters == ["env": "prod"])
        #expect(metricScope.aggregations == [.p95])
        #expect(metricScope.timeRange == .relative(1_800))
    }

    @Test("iPad editor formats target picker labels, rejects invalid observe-id, and round-trips YAML")
    func iPadEditorTargetLabelsValidationAndYAMLRoundTrip() throws {
        let goldenData = try ObserveContractFixtures.rawDashboardData(named: "valid_diagram_sequence_bound.golden")
        let document = try DashboardDecoder.decodeDocument(from: goldenData)
        let mermaidSource = try #require(document.sections[0].rows[0].widgets[0].mermaid)

        let options = DashboardDiagramTargetFormatter.options(for: mermaidSource)
        #expect(options.map(\.id) == ["API", "DB", "lookup"])
        #expect(options[0].pickerLabel == "API — Participant (Checkout)")
        #expect(options[1].pickerLabel == "DB — Participant (Orders)")
        #expect(options[2].pickerLabel == "lookup — Message (API → DB: Fetch order)")

        let published = DashboardRuntimeTestFixtures.makePublishedRecord(document: document)
        let session = try DashboardEditSession(publishedRecord: published)
        let widgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)

        let compiled = try session.compile()
        let yamlText = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        #expect(yamlText.contains("mermaid: |\n"))
        #expect(yamlText.contains("%% observe-id: lookup"))
        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
        #expect(try DashboardDecoder.decodeDocument(from: reparsedJSON) == document)

        let badSources = [
            "sequenceDiagram\n  API->>DB: Fetch\n  %% observe-id: dangling\n",
            "sequenceDiagram\n  %% observe-id: bad_note\n  Note over API,DB: Bad\n",
            "sequenceDiagram\n  %% observe-id: 123invalid\n  API->>DB: Fetch\n",
            "sequenceDiagram\n  %% observe-id: dup\n  API->>DB: A\n  %% observe-id: dup\n  API->>DB: B\n",
        ]
        for badSource in badSources {
            try session.updateWidget(id: widgetID) { $0.setMermaid(badSource) }
            let widget = try #require(session.widget(id: widgetID))
            let diagnostics = DashboardWidgetDescriptorMatrix.validateWidget(
                widget,
                in: session.draft,
                referenceIndex: session.makeReferenceIndex()
            )
            #expect(diagnostics.contains { $0.field == "mermaid" })
            #expect(session.baselineRevision == published.revision)
        }
    }

    @Test("Bundled sequence fixtures are byte-identical to Go sdk/go/dashboard/testdata")
    func bundledSequenceFixturesMatchGoTestdata() throws {
        let repoRoot = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let goTestdata = repoRoot.appendingPathComponent("sdk/go/dashboard/testdata")

        for baseName in ["valid_diagram_sequence_static", "valid_diagram_sequence_bound"] {
            let bundledYAML = try ObserveContractFixtures.rawDashboardData(named: baseName, extension: "yaml")
            let goYAML = try Data(contentsOf: goTestdata.appendingPathComponent("\(baseName).yaml"))
            #expect(bundledYAML == goYAML)

            let bundledGolden = try ObserveContractFixtures.rawDashboardData(named: "\(baseName).golden")
            let goGolden = try Data(contentsOf: goTestdata.appendingPathComponent("\(baseName).golden.json"))
            #expect(bundledGolden == goGolden)
        }
    }
}

extension SequenceDiagramWidgetInteractionTests {
    private static let checkoutMermaid = """
        sequenceDiagram
          title Checkout Sequence
          accDescr: Checkout request latency and errors
          participant API as Checkout
          participant DB as Orders
          %% observe-id: lookup
          API->>DB: Fetch order
          DB-->>API: Result
        """

    private static func hitTestTarget(
        id: String,
        in layout: SequenceDiagramLayout,
        overlay: DashboardDiagramOverlayModel
    ) throws -> DashboardDiagramTargetOverlay {
        let hitTarget = try #require(layout.hitTargets.first { $0.targetID == id })
        let center = CGPoint(x: hitTarget.frame.midX, y: hitTarget.frame.midY)
        return try #require(SequenceDiagramCanvasView.hitTest(at: center, in: layout, overlay: overlay))
    }

    private struct CheckoutOverlayFixture {
        let document: DashboardMermaidDocument
        let overlay: DashboardDiagramOverlayModel
    }

    private static func makeCheckoutOverlayFixture() throws -> CheckoutOverlayFixture {
        let parsed = try DashboardMermaidParser.parse(checkoutMermaid)
        let window = DashboardAbsoluteWindow(from: baseNow.addingTimeInterval(-1_800), to: baseNow)
        let readings = [makeLookupMetricReading(window: window), makeAPILogReading(window: window)]
        return CheckoutOverlayFixture(
            document: parsed,
            overlay: DashboardDiagramOverlayModel.build(document: parsed, readings: readings)
        )
    }

    private static func makeLookupMetricReading(window: DashboardAbsoluteWindow) -> DashboardDiagramBindingReading {
        let metricReq = CanonicalMetricRequest(
            project: "checkout-api",
            name: "orders.lookup.latency",
            window: window,
            step: 60,
            aggregations: [.p95],
            whereFilters: [DashboardCanonicalFilter(key: "env", value: "prod")],
            groupBy: [],
            top: nil
        )
        return DashboardDiagramBindingReading(
            bindingIndex: 0,
            target: "lookup",
            queryName: "orders_lookup_p95",
            unit: "ms",
            status: .value(260, formatted: "260ms", severity: .warning, isStale: false, lastSucceededAt: baseNow),
            primaryRequest: .metric(metricReq),
            resolvedProject: "checkout-api",
            resolvedWindow: window,
            resolvedWhere: metricReq.whereFilters,
            resolvedStep: 60,
            aggregation: .p95
        )
    }

    private static func makeAPILogReading(window: DashboardAbsoluteWindow) -> DashboardDiagramBindingReading {
        let logReq = CanonicalLogRequest(
            project: "checkout-api",
            window: window,
            search: "timeout",
            levels: [.error],
            service: "checkout",
            serverID: "checkout-02",
            environment: "prod",
            release: "2026.12.1",
            traceID: nil,
            attributes: [DashboardCanonicalFilter(key: "region", value: "us-east")],
            limit: nil
        )
        return DashboardDiagramBindingReading(
            bindingIndex: 1,
            target: "API",
            queryName: "checkout_logs",
            status: .value(7, formatted: "7", severity: .critical, isStale: false, lastSucceededAt: baseNow),
            primaryRequest: .log(logReq),
            resolvedProject: "checkout-api",
            resolvedWindow: window,
            resolvedWhere: [],
            aggregation: .count
        )
    }

    private static func makeCheckoutRenderContext(
        onMetric: @escaping @MainActor (MetricScope) -> Void,
        onLog: @escaping @MainActor (LogScope) -> Void
    ) -> DashboardWidgetRenderContext {
        let window = DashboardAbsoluteWindow(from: baseNow.addingTimeInterval(-1_800), to: baseNow)
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "s", rowIndex: 0, widgetIndex: 0),
            kind: .known(.diagram),
            title: "Checkout Sequence",
            project: "checkout-api",
            range: "30m",
            mermaid: checkoutMermaid
        )
        let doc = DashboardDocument(
            dashboard: "seq-drill",
            title: "Sequence Drill",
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
}
