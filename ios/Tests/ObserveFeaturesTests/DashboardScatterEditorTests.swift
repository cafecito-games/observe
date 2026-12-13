// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Scatter Editor, Inspector, Refactoring & YAML")
@MainActor
struct DashboardScatterEditorTests {
    private static let sampleScatterYAML = """
        version: 1
        dashboard: payload-vs-latency
        title: Request size vs latency
        project: checkout-api
        range: 1h
        queries:
          request_size:
            metric: http.request.size_bytes
            agg: avg
            group_by:
              - service
          request_latency:
            metric: http.server.duration_ms
            agg: p99
            group_by:
              - service
        sections:
          - id: correlation
            title: Payload and latency
            rows:
              - height: tall
                widgets:
                  - type: scatter
                    title: Request size vs p99 latency
                    x_query: request_size
                    y_query: request_latency
                    x_label: Request size
                    y_label: p99 latency
                    x_unit: bytes
                    y_unit: ms
                    step: 1m
                    max_points: 500
        """

    @Test("Palette seed requires both x_query and y_query before configuration readiness is ready")
    func paletteSeedAndConfigurationReadiness() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "scatter-edit", title: "Scatter Edit")
        let widgetID = try session.tapAddPaletteWidget(.scatter)
        let seed = try #require(session.widget(id: widgetID))

        #expect(seed.kind == .known(.scatter))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(seed).needsConfiguration)
        #expect(DashboardWidgetDescriptorMatrix.needsDataSource(seed))

        try session.updateWidget(id: widgetID) { $0.setXQuery("request_size") }
        let onlyX = try #require(session.widget(id: widgetID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(onlyX).needsConfiguration)
        #expect(DashboardWidgetDescriptorMatrix.needsDataSource(onlyX))

        try session.updateWidget(id: widgetID) { $0.setYQuery("request_latency") }
        let bothAxes = try #require(session.widget(id: widgetID))
        #expect(DashboardWidgetConfigurationReadiness.evaluate(bothAxes) == .ready)
        #expect(!DashboardWidgetDescriptorMatrix.needsDataSource(bothAxes))
    }

    @Test("Inspector mutations update all seven scatter fields and enforce max_points bounds")
    func inspectorMutationsAndBounds() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "scatter-fields", title: "Scatter Fields")
        let widgetID = try session.tapAddPaletteWidget(.scatter)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setXQuery("request_size")
            mutation.setYQuery("request_latency")
            mutation.setXLabel("Payload bytes")
            mutation.setYLabel("p99 duration")
            mutation.setXUnit("bytes")
            mutation.setYUnit("ms")
            try mutation.setMaxPoints(1_250)
        }

        let updated = try #require(session.widget(id: widgetID))
        #expect(updated.xQuery == "request_size")
        #expect(updated.yQuery == "request_latency")
        #expect(updated.xLabel == "Payload bytes")
        #expect(updated.yLabel == "p99 duration")
        #expect(updated.xUnit == "bytes")
        #expect(updated.yUnit == "ms")
        #expect(updated.maxPoints == 1_250)

        let compiled = try session.compile()
        let compiledPosition = try #require(compiled.widgetPositionsByID[widgetID])
        let decodedWidget = try #require(
            compiled.document.sections
                .first { $0.id == compiledPosition.sectionID }?
                .rows[compiledPosition.rowIndex]
                .widgets[compiledPosition.widgetIndex]
        )
        #expect(decodedWidget.kind == .known(.scatter))
        #expect(decodedWidget.xQuery == "request_size")
        #expect(decodedWidget.yQuery == "request_latency")
        #expect(decodedWidget.xLabel == "Payload bytes")
        #expect(decodedWidget.yLabel == "p99 duration")
        #expect(decodedWidget.xUnit == "bytes")
        #expect(decodedWidget.yUnit == "ms")
        #expect(decodedWidget.maxPoints == 1_250)

        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: widgetID) { try $0.setMaxPoints(0) }
        }
        #expect(throws: DashboardEditError.self) {
            try session.updateWidget(id: widgetID) { try $0.setMaxPoints(5_001) }
        }
    }

    @Test("Named-query rename refactoring atomically rewrites both x_query and y_query and tracks impact")
    func namedQueryRenameRewritesBothScatterAxes() throws {
        let canonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(Self.sampleScatterYAML)
        let session = try DashboardEditSession(rawJSON: canonicalJSON, origin: .newBoard)

        let xQueryID = try #require(session.draft.queries.first { $0.name == "request_size" }?.id)
        let yQueryID = try #require(session.draft.queries.first { $0.name == "request_latency" }?.id)

        let xImpact = try #require(session.namedQueryRefactorImpact(id: xQueryID))
        #expect(xImpact.references.contains { $0.field == "x_query" })
        let yImpact = try #require(session.namedQueryRefactorImpact(id: yQueryID))
        #expect(yImpact.references.contains { $0.field == "y_query" })

        try session.renameNamedQuerySafely(id: xQueryID, to: "payload_bytes")
        try session.renameNamedQuerySafely(id: yQueryID, to: "server_p99_ms")

        let widget = try #require(session.draft.sections.first?.rows.first?.widgets.first)
        #expect(widget.xQuery == "payload_bytes")
        #expect(widget.yQuery == "server_p99_ms")
    }

    @Test("Type switch between scatter and timeseries discloses and clears incompatible fields cleanly")
    func typeSwitchClearsIncompatibleScatterFields() throws {
        let canonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(Self.sampleScatterYAML)
        let session = try DashboardEditSession(rawJSON: canonicalJSON, origin: .newBoard)
        let widgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)

        let planToTimeseries = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .timeseries))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.xQuery))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.yQuery))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.xLabel))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.maxPoints))

        try session.switchWidgetType(id: widgetID, to: .timeseries, unknownFieldsPolicy: .preserveUnknown)
        let switchedToTimeseries = try #require(session.widget(id: widgetID))
        #expect(switchedToTimeseries.kind == .known(.timeseries))
        #expect(switchedToTimeseries.xQuery == nil)
        #expect(switchedToTimeseries.yQuery == nil)
        #expect(switchedToTimeseries.xLabel == nil)
        #expect(switchedToTimeseries.yLabel == nil)
        #expect(switchedToTimeseries.xUnit == nil)
        #expect(switchedToTimeseries.yUnit == nil)
        #expect(switchedToTimeseries.maxPoints == nil)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setQuery("request_size")
            mutation.setUnit("bytes")
        }
        let planToScatter = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .scatter))
        #expect(planToScatter.knownFieldsToRemove.contains(.query))
        #expect(planToScatter.knownFieldsToRemove.contains(.unit))

        try session.switchWidgetType(id: widgetID, to: .scatter, unknownFieldsPolicy: .preserveUnknown)
        let switchedBack = try #require(session.widget(id: widgetID))
        #expect(switchedBack.kind == .known(.scatter))
        #expect(switchedBack.query == nil)
        #expect(switchedBack.unit == nil)
    }

    @Test("YAML emit and parse round-trip preserves all scatter fields in deterministic order")
    func yamlRoundTripPreservesAllScatterFields() throws {
        let canonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(Self.sampleScatterYAML)
        let session = try DashboardEditSession(rawJSON: canonicalJSON, origin: .newBoard)

        let emittedYAML = try DashboardYAMLCodec.emitYAML(
            fromJSONData: session.lastCompiledSnapshot.canonicalJSON
        )
        #expect(emittedYAML.contains("type: scatter"))
        #expect(emittedYAML.contains("x_query: request_size"))
        #expect(emittedYAML.contains("y_query: request_latency"))
        #expect(emittedYAML.contains("x_label: Request size"))
        #expect(emittedYAML.contains("y_label: p99 latency"))
        #expect(emittedYAML.contains("x_unit: bytes"))
        #expect(emittedYAML.contains("y_unit: ms"))
        #expect(emittedYAML.contains("max_points: 500"))

        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
        #expect(reparsedJSON == canonicalJSON)
    }
}
