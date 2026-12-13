// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveFeatures

@Suite("Calendar Heatmap Editor, Inspector, Type-Switching & YAML Round-Trip")
struct CalendarHeatmapEditorTests {
    @Test("Calendar heatmap YAML fixture matches golden canonical JSON and round-trips through editor")
    @MainActor
    func yamlFixtureAndEditorRoundTrip() throws {
        let fixtureYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "calendar_heatmap")
        let goldenJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: "calendar_heatmap")
        let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenJSON)
        guard case .object(let goldenObject) = goldenValue else {
            Issue.record("calendar_heatmap golden JSON must be an object")
            return
        }
        let expectedGolden = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)
        let compiled = try DashboardYAMLCodec.parseToCanonicalJSON(fixtureYAML)
        #expect(compiled == expectedGolden)

        let session = try DashboardEditSession(rawJSON: compiled, origin: .newBoard)
        let firstWidget = try #require(session.draft.sections.first?.rows.first?.widgets.first)
        #expect(firstWidget.kind == .known(.calendarHeatmap))
        #expect(firstWidget.timeZone == "America/New_York")
        #expect(firstWidget.weekStart == .monday)
        #expect(firstWidget.colourScale == .severity)

        try session.updateWidget(id: firstWidget.id) { mutation in
            mutation.setTimeZone("Asia/Kathmandu")
            mutation.setWeekStart(.sunday)
            mutation.setColourScale(.sequential)
        }

        let recompiled = try session.compile()
        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: recompiled.canonicalJSON)
        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
        #expect(reparsedJSON == recompiled.canonicalJSON)

        let editedWidget = try #require(recompiled.document.sections.first?.rows.first?.widgets.first)
        #expect(editedWidget.timeZone == "Asia/Kathmandu")
        #expect(editedWidget.weekStart == .sunday)
        #expect(editedWidget.colourScale == .sequential)
    }

    @Test("Preserves unknown sibling keys verbatim across calendar_heatmap inspector edits and YAML round-trip")
    @MainActor
    func preservesUnknownSiblingKeysAcrossEdits() throws {
        let rawJSON = """
            {
              "version": 1,
              "dashboard": "calendar-unknowns",
              "title": "Calendar Unknowns",
              "sections": [{
                "id": "main",
                "title": "Main",
                "rows": [{
                  "height": "medium",
                  "widgets": [{
                    "type": "calendar_heatmap",
                    "metric": "incidents.total",
                    "agg": "sum",
                    "time_zone": "UTC",
                    "x_custom_annotation": "keep-verbatim"
                  }]
                }]
              }]
            }
            """
        let session = try DashboardEditSession(rawJSON: Data(rawJSON.utf8), origin: .newBoard)
        let widgetID = try #require(session.draft.sections.first?.rows.first?.widgets.first?.id)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setTimeZone("Europe/London")
            mutation.setColourScale(.severity)
        }

        let compiled = try session.compile()
        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: compiled.canonicalJSON)
        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
        let decoded = try DashboardDecoder.decodeDocument(from: reparsedJSON)
        let widget = try #require(decoded.sections.first?.rows.first?.widgets.first)
        #expect(widget.timeZone == "Europe/London")
        #expect(widget.colourScale == .severity)
        #expect(widget.unknownFields["x_custom_annotation"] == .string("keep-verbatim"))
    }

    @Test("Type switching cleans up calendar_heatmap fields cleanly and inspector hosts without error")
    @MainActor
    func typeSwitchCleanupAndInspectorHosting() throws {
        let session = try DashboardEditSession.makeNewBoard(name: "cal-edit", title: "Calendar Edit")
        let widgetID = try session.tapAddPaletteWidget(.calendarHeatmap)
        try session.updateWidget(id: widgetID) { mutation in
            mutation.setMetric("incidents.total")
            mutation.setTimeZone("America/New_York")
            mutation.setWeekStart(.sunday)
            mutation.setColourScale(.severity)
        }

        let inspector = DashboardWidgetInspectorView(session: session, widgetID: widgetID)
        let controller = UIHostingController(rootView: inspector)
        controller.view.frame = CGRect(x: 0, y: 0, width: 380, height: 640)
        controller.view.setNeedsLayout()
        controller.view.layoutIfNeeded()
        #expect(controller.view.bounds.width > 0)

        let planToTimeseries = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .timeseries))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.timeZone))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.weekStart))
        #expect(planToTimeseries.knownFieldsToRemove.contains(.colourScale))
        try session.switchWidgetType(id: widgetID, to: .timeseries)

        let switchedToTimeseries = try #require(session.widget(id: widgetID))
        #expect(switchedToTimeseries.timeZone == nil)
        #expect(switchedToTimeseries.weekStart == nil)
        #expect(switchedToTimeseries.colourScale == nil)

        try session.updateWidget(id: widgetID) { mutation in
            mutation.setGroupBy(["service"])
            try mutation.setTop(5)
            mutation.setStep("5m")
        }
        let planBackToCalendar = try #require(session.planWidgetTypeSwitch(widgetID: widgetID, to: .calendarHeatmap))
        #expect(planBackToCalendar.knownFieldsToRemove.contains(.groupBy))
        #expect(planBackToCalendar.knownFieldsToRemove.contains(.top))
        #expect(planBackToCalendar.knownFieldsToRemove.contains(.step))
        try session.switchWidgetType(id: widgetID, to: .calendarHeatmap)

        let switchedBack = try #require(session.widget(id: widgetID))
        #expect(switchedBack.groupBy.isEmpty)
        #expect(switchedBack.top == nil)
        #expect(switchedBack.step == nil)
    }
}
