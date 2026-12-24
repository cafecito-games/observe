// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Service Graph Editor, Validation, Live Preview & Authoring Round Trip")
@MainActor
struct DashboardServiceGraphEditorTests {
    @Test("Inspector validation catches missing project, limit > 200, and disallowed fields")
    func inspectorValidationMirrorsGoSchemaRules() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "sg-val", title: "SG Validation")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let widgetID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .serviceGraph), intoRow: rowID)

        // Missing project on both widget and board -> diagnostic + needsConfiguration.
        let initialWidget = try #require(session.widget(id: widgetID))
        #expect(
            DashboardWidgetConfigurationReadiness.evaluate(initialWidget, boardProject: session.draft.project)
                .needsConfiguration)
        let missingProjectDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            initialWidget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(missingProjectDiags.contains { $0.field == "project" })

        // Board project satisfies project requirement; limit > 200 and disallowed options still fail.
        try session.setProject("checkout-api")
        try session.updateWidget(id: widgetID) { mutation in
            try mutation.setLimit(201)
            mutation.setService("payments")
        }
        let invalidWidget = try #require(session.widget(id: widgetID))
        #expect(
            DashboardWidgetConfigurationReadiness.evaluate(invalidWidget, boardProject: session.draft.project) == .ready
        )
        let diags = DashboardWidgetDescriptorMatrix.validateWidget(
            invalidWidget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(diags.contains { $0.field == "limit" })
        #expect(diags.contains { $0.field == "service" })

        // Fixing limit and removing disallowed field clears all diagnostics.
        try session.updateWidget(id: widgetID) { mutation in
            try mutation.setLimit(50)
            mutation.setService(nil)
        }
        let validWidget = try #require(session.widget(id: widgetID))
        let cleanDiags = DashboardWidgetDescriptorMatrix.validateWidget(
            validWidget,
            in: session.draft,
            referenceIndex: session.makeReferenceIndex()
        )
        #expect(cleanDiags.isEmpty)
    }

    @Test("Live preview gates invalid service_graph widgets and runs a single fetchServiceGraph when valid")
    func livePreviewGatingAndExecution() async throws {
        let fakes = FakeObserveServices()
        let fixture = try ObserveContractFixtures.populatedServiceGraph()
        fakes.traces.setServiceGraphResponse(.success(fixture))

        let session = try DashboardEditSession.makeNewBoard(name: "sg-preview", title: "SG Preview")
        let rowID = session.draft.sections[0].rows[0].id
        let starterID = session.draft.sections[0].rows[0].widgets[0].id
        try session.setRowSpans(rowID: rowID, spans: [starterID: nil])
        let widgetID = try session.insertWidget(DashboardWidgetDraft.makeKnown(type: .serviceGraph), intoRow: rowID)
        try session.select(.widget(widgetID))

        let controller = DashboardLivePreviewController(
            dashboardName: session.dashboardName,
            services: fakes.container,
            rendererRegistry: .telemetryWidgets(),
            debounceInterval: .zero
        )

        // Missing project -> gated with zero network requests.
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(fakes.traces.fetchServiceGraphCallCount == 0)

        // Setting project enables live preview with a single aggregate fetch.
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setProject("checkout-api")
            try mutation.setLimit(50)
        }
        controller.schedulePreview(for: session)
        await controller.waitForPendingPreview()
        #expect(controller.phase == .live && controller.lastPreviewError == nil)
        #expect(fakes.traces.fetchServiceGraphCallCount == 1)
        #expect(fakes.traces.fetchTraceCallCount == 0)
        guard case .loaded(.serviceGraph(let previewGraph)) = controller.currentWidgetRuntimeState?.loadState else {
            Issue.record("Expected loaded serviceGraph preview payload")
            return
        }
        #expect(previewGraph == fixture)
    }

    @Test("YAML import -> save -> dry-run -> publish -> reopen -> edit round trip protects saved revision on failure")
    func fullAuthoringRoundTripAndFailurePreservation() async throws {
        let importedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(Self.sampleServiceGraphYAML)
        let session = try DashboardEditSession(rawJSON: importedJSON, origin: .newBoard)
        let repository = InMemoryLocalDashboardRepository()

        let compiledV1 = try session.compile()
        let savedLocal = try repository.upsertDashboard(
            serverProfileID: "server-prod",
            stableID: "local-topology-ops",
            rawJSON: compiledV1.canonicalJSON,
            isBuiltInOverride: false,
            now: Date(timeIntervalSince1970: 1_765_200_000)
        )
        #expect(savedLocal.rawJSON == importedJSON)

        let fakes = FakeObserveServices()
        let dryRun = try await fakes.container.dashboards.dryRunDashboard(
            name: "topology-ops",
            revision: nil,
            document: compiledV1.canonicalJSON
        )
        let published = try await fakes.container.dashboards.publishDashboard(
            name: "topology-ops",
            revision: nil,
            document: compiledV1.canonicalJSON
        )
        #expect(dryRun.isDryRun && !published.isDryRun)

        let reopenedSession = try DashboardEditSession(rawJSON: compiledV1.canonicalJSON, origin: .newBoard)
        let sgWidget = try #require(
            reopenedSession.draft.sections[0].rows[0].widgets.first(where: { $0.kind == .known(.serviceGraph) })
        )
        #expect(sgWidget.title == "Checkout call graph" && sgWidget.span == 8)
        #expect(sgWidget.project == "checkout-api" && sgWidget.range == "1h" && sgWidget.limit == 75)

        try reopenedSession.updateWidget(id: sgWidget.id) { try $0.setLimit(250) }
        let blockingIssues = DashboardGlobalLocalValidator.blockingIssues(for: reopenedSession)
        #expect(!blockingIssues.isEmpty)
        let persisted = try #require(
            try repository.fetchDashboard(
                serverProfileID: "server-prod",
                stableID: "local-topology-ops",
                isBuiltInOverride: false
            )
        )
        #expect(persisted.rawJSON == importedJSON)
    }

    private static let sampleServiceGraphYAML = """
        version: 1
        dashboard: topology-ops
        title: Topology Ops
        project: checkout-api
        range: 6h
        sections:
          - id: deps
            title: Dependencies
            rows:
              - height: tall
                widgets:
                  - type: service_graph
                    title: Checkout call graph
                    span: 8
                    project: checkout-api
                    range: 1h
                    limit: 75
                  - type: note
                    title: Notes
                    span: 4
                    markdown: Keep latency under 100ms.
        """
}
