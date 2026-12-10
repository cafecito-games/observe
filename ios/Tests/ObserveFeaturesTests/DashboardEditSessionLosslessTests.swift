// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("DashboardEditSession Lossless Unknown Fields & Unsupported Widgets")
@MainActor
struct DashboardEditSessionLosslessTests {
    @Test("Unknown fields at every nesting level survive sibling known-field edits verbatim")
    func unknownFieldsPreservedAtEveryNestingLevel() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownFields()
        let session = try DashboardEditSession(publishedRecord: record)

        #expect(session.draft.version == 2)
        #expect(session.draft.range == nil)
        #expect(session.draft.refresh == nil)
        #expect(try session.compile().canonicalJSON == record.rawDocumentJSON)

        try applySiblingKnownEditsAcrossAllLevels(to: session)

        let rootObject = try decodeJSONObject(from: try session.compile().canonicalJSON)
        try assertAllUnknownFieldsSurvived(in: rootObject)

        session.discard()
        #expect(try session.compile().canonicalJSON == record.rawDocumentJSON)
    }

    @Test("Unsupported widgets reject configuration and adjacent resize fail-closed")
    func unsupportedWidgetRejectsConfiguration() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let session = try DashboardEditSession(publishedRecord: record)

        let row = try #require(session.draft.sections.first?.rows.first)
        let statWidget = row.widgets[0]
        let unknownWidget = row.widgets[1]

        #expect(unknownWidget.isUnsupported)
        #expect(!unknownWidget.isConfigurable)
        #expect(unknownWidget.rawType == "service_topology")
        #expect(unknownWidget.title == "Dependency map")
        #expect(unknownWidget.span == 6)

        #expect(
            throws: DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: unknownWidget.id,
                rawType: "service_topology"
            )
        ) {
            try session.updateWidget(id: unknownWidget.id) { $0.setTitle("Should fail") }
        }
        #expect(
            throws: DashboardEditError.unsupportedWidgetNotConfigurable(
                widgetID: unknownWidget.id,
                rawType: "service_topology"
            )
        ) {
            try session.resizeAdjacentWidgets(rowID: row.id, leftWidgetID: statWidget.id, deltaColumns: 1)
        }
        #expect(!session.isDirty)
        #expect(try session.compile().canonicalJSON == record.rawDocumentJSON)
    }

    @Test("Unsupported widgets survive move, duplicate, unrelated sibling edits, delete, and discard")
    func unsupportedWidgetStructuralLifecycle() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithUnknownWidgetType()
        let session = try DashboardEditSession(publishedRecord: record)

        let row = try #require(session.draft.sections.first?.rows.first)
        let unknownWidget = row.widgets[1]
        let noteWidget = row.widgets[2]
        let originalRawObject = unknownWidget.rawObject

        try session.moveWidget(id: unknownWidget.id, toRow: row.id, at: 0)
        #expect(session.changedItemCount == 1)
        #expect(session.structuralSummary.widgetsMoved == 1)
        #expect(
            session.position(forWidgetID: unknownWidget.id)
                == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0)
        )

        try session.updateWidget(id: noteWidget.id) { $0.setMarkdown("Edited sibling note.") }
        let movedRoot = try decodeJSONObject(from: try session.compile().canonicalJSON)
        let movedWidgets = try #require(
            movedRoot["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?
                .objectValue?["widgets"]?.arrayValue
        )
        #expect(movedWidgets[0].objectValue == originalRawObject)

        let duplicated = try session.duplicateWidgetIntoNewRow(id: unknownWidget.id, height: .tall)
        #expect(duplicated.widgetID != unknownWidget.id)
        let duplicatedWidget = try #require(session.widget(id: duplicated.widgetID))
        #expect(duplicatedWidget.isUnsupported)
        #expect(duplicatedWidget.rawObject == originalRawObject)

        try session.removeWidget(id: unknownWidget.id)
        #expect(session.widget(id: unknownWidget.id) == nil)
        #expect(session.widget(id: duplicated.widgetID)?.rawObject == originalRawObject)

        session.discard()
        #expect(!session.isDirty)
        #expect(try session.compile().canonicalJSON == record.rawDocumentJSON)
    }

    @Test("Whitespace-padded board title, section title, row height, and widget type round-trip verbatim")
    func whitespacePaddedRawStringsRoundTripVerbatim() throws {
        let decodedBaseline = try DashboardDecoder.decodeDocument(from: Self.paddedRawStringsFixture)
        let session = try DashboardEditSession(document: decodedBaseline)

        #expect(session.draft.title == "Checkout health")
        #expect(session.draft.sections[0].title == "Overview")
        #expect(!session.isDirty)
        #expect(try session.compile().canonicalJSON == decodedBaseline.rawJSON)

        try session.setProject("checkout-api")
        let editedObject = try decodeJSONObject(from: try session.compile().canonicalJSON)
        #expect(editedObject["title"] == .string(" Checkout health "))
        let sectionObj = try #require(editedObject["sections"]?.arrayValue?.first?.objectValue)
        #expect(sectionObj["title"] == .string(" Overview "))
        let rowObj = try #require(sectionObj["rows"]?.arrayValue?.first?.objectValue)
        #expect(rowObj["height"] == .string(" compact "))
        let widgetObj = try #require(rowObj["widgets"]?.arrayValue?.first?.objectValue)
        #expect(widgetObj["type"] == .string(" stat "))

        try session.setTitle("Renamed board")
        let renamedObject = try decodeJSONObject(from: try session.compile().canonicalJSON)
        #expect(renamedObject["title"] == .string("Renamed board"))

        session.discard()
        #expect(!session.isDirty)
        #expect(try session.compile().canonicalJSON == decodedBaseline.rawJSON)
    }

    // MARK: - Helpers

    private static let paddedRawStringsFixture = Data(
        """
        {
          "version": 1,
          "dashboard": "padded-board",
          "title": " Checkout health ",
          "sections": [
            {
              "id": "overview",
              "title": " Overview ",
              "rows": [
                {
                  "height": " compact ",
                  "widgets": [
                    {
                      "type": " stat ",
                      "title": "Latency",
                      "metric": "api.latency"
                    }
                  ]
                }
              ]
            }
          ]
        }
        """.utf8
    )

    private func applySiblingKnownEditsAcrossAllLevels(to session: DashboardEditSession) throws {
        try session.setTitle("Edited forward compatible board")

        let envVarID = try #require(session.draft.variables.first?.id)
        try session.updateVariable(id: envVarID) { variable in
            variable.setValues(["prod", "staging"])
            variable.setDefaultValue("prod")
        }

        try session.updateGlance { glance in
            glance.setDimAfter("21:30")
            glance.setAlertTakeover(.critical)
        }

        let latencyQueryID = try #require(session.draft.queries.first?.id)
        try session.updateNamedQuery(id: latencyQueryID) { $0.setStep("5m") }

        let sectionID = try #require(session.draft.sections.first?.id)
        try session.updateSection(id: sectionID, title: "Overview edited", collapsed: true)

        let rowID = try #require(session.draft.sections.first?.rows.first?.id)
        try session.setRowHeight(rowID: rowID, height: .tall)

        let widgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)
        try session.updateWidget(id: widgetID) { widget in
            widget.setTitle("Latency edited")
            widget.setUnit("ms")
            try widget.updateColourBy { try $0.setCriticalAbove(900) }
            try widget.updateThreshold { $0.setLabel("SLO") }
        }
    }

    private func assertAllUnknownFieldsSurvived(in rootObject: [String: JSONValue]) throws {
        #expect(rootObject["version"] == .integer(2))
        #expect(rootObject["range"] == nil)
        #expect(rootObject["refresh"] == nil)
        #expect(
            rootObject["future_board_badge"]
                == .object(["priority": .integer(1), "tier": .string("gold")])
        )

        let varObj = try #require(rootObject["variables"]?.arrayValue?.first?.objectValue)
        #expect(varObj["future_multi_select"] == .bool(true))

        let glanceObj = try #require(rootObject["glance"]?.objectValue)
        #expect(glanceObj["future_rotation_seconds"] == .integer(45))

        let queryObj = try #require(rootObject["queries"]?.objectValue?["latency"]?.objectValue)
        #expect(queryObj["future_downsample"] == .string("lttb"))

        let sectionObj = try #require(rootObject["sections"]?.arrayValue?.first?.objectValue)
        #expect(sectionObj["future_icon"] == .string("bolt.fill"))

        let rowObj = try #require(sectionObj["rows"]?.arrayValue?.first?.objectValue)
        #expect(rowObj["future_sticky"] == .bool(true))

        let widgetObj = try #require(rowObj["widgets"]?.arrayValue?.first?.objectValue)
        #expect(widgetObj["future_sparkline_style"] == .string("area"))
        #expect(
            widgetObj["future_annotations"] == .array([.string("deploys"), .string("incidents")])
        )
        #expect(widgetObj["colour_by"]?.objectValue?["future_palette"] == .string("high_contrast"))
        #expect(widgetObj["threshold"]?.objectValue?["future_dashed"] == .bool(true))
    }

    private func decodeJSONObject(from data: Data) throws -> [String: JSONValue] {
        let value = try JSONDecoder().decode(JSONValue.self, from: data)
        return try #require(value.objectValue)
    }
}
