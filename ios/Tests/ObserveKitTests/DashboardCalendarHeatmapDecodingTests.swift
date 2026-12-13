// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard calendar_heatmap decoding and canonical JSON")
struct DashboardCalendarHeatmapDecodingTests {
    @Test("Decodes calendar_heatmap fixture record and preserves options and defaults")
    func decodesCalendarHeatmapFixtureRecord() throws {
        let record = try ObserveContractFixtures.calendarHeatmapDashboardRecord()
        #expect(record.name == "daily-activity")

        let widgets = record.document.sections.flatMap(\.rows).flatMap(\.widgets)
        #expect(widgets.count == 2)

        let metricWidget = widgets[0]
        #expect(metricWidget.kind == .known(.calendarHeatmap))
        #expect(metricWidget.query == "daily_incidents")
        #expect(metricWidget.timeZone == "America/New_York")
        #expect(metricWidget.effectiveTimeZone == "America/New_York")
        #expect(metricWidget.weekStart == .monday)
        #expect(metricWidget.effectiveWeekStart == .monday)
        #expect(metricWidget.colourScale == .severity)
        #expect(metricWidget.effectiveColourScale == .severity)
        #expect(metricWidget.unit == "incidents")

        let logWidget = widgets[1]
        #expect(logWidget.kind == .known(.calendarHeatmap))
        #expect(logWidget.query == "error_logs")
        #expect(logWidget.timeZone == "Asia/Kolkata")
        #expect(logWidget.weekStart == .sunday)
        #expect(logWidget.effectiveWeekStart == .sunday)
        #expect(logWidget.colourScale == .sequential)
        #expect(logWidget.effectiveColourScale == .sequential)

        let redecoded = try DashboardDecoder.decodeDocument(from: record.document.rawJSON)
        #expect(redecoded == record.document)
    }

    @Test("Direct DashboardDocument canonical JSON serialization preserves calendar_heatmap options")
    func directDocumentCanonicalJSONRoundTrip() throws {
        let directWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "activity", rowIndex: 0, widgetIndex: 0),
            kind: .known(.calendarHeatmap),
            title: "Direct Calendar",
            metric: "incidents.total",
            aggregation: .sum,
            timeZone: "Asia/Kathmandu",
            weekStart: .sunday,
            colourScale: .severity
        )
        let directDoc = DashboardDocument(
            version: 1,
            dashboard: "direct-calendar",
            title: "Direct Calendar",
            sections: [
                DashboardSection(
                    id: "activity",
                    title: "Activity",
                    rows: [DashboardRow(height: .medium, widgets: [directWidget])]
                )
            ]
        )
        let decodedDirect = try DashboardDecoder.decodeDocument(from: directDoc.rawJSON)
        let roundTripped = decodedDirect.sections[0].rows[0].widgets[0]
        #expect(roundTripped.timeZone == "Asia/Kathmandu")
        #expect(roundTripped.weekStart == .sunday)
        #expect(roundTripped.colourScale == .severity)
    }

    @Test("Omitted calendar_heatmap fields default cleanly and unknown sibling fields round-trip")
    func omittedFieldsDefaultAndUnknownFieldsRoundTrip() throws {
        let json = """
            {
              "version": 1,
              "dashboard": "calendar-defaults",
              "title": "Calendar Defaults",
              "sections": [{
                "id": "main",
                "title": "Main",
                "rows": [{
                  "height": "medium",
                  "widgets": [{
                    "type": "calendar_heatmap",
                    "metric": "http.errors",
                    "agg": "sum",
                    "future_hint": "keep-me"
                  }]
                }]
              }]
            }
            """
        let document = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        #expect(widget.kind == .known(.calendarHeatmap))
        #expect(widget.timeZone == nil)
        #expect(widget.effectiveTimeZone == "UTC")
        #expect(widget.weekStart == nil)
        #expect(widget.effectiveWeekStart == .monday)
        #expect(widget.colourScale == nil)
        #expect(widget.effectiveColourScale == .sequential)
        #expect(widget.unknownFields["future_hint"] == .string("keep-me"))

        let decodedAgain = try DashboardDecoder.decodeDocument(from: document.rawJSON)
        #expect(decodedAgain == document)
    }

    @Test("Rejects malformed, null, empty, and whitespace-padded calendar_heatmap options")
    func rejectsMalformedOptions() {
        let badWidgets: [String] = [
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","time_zone":null}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","time_zone":""}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","time_zone":"   "}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","time_zone":42}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","week_start":null}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","week_start":""}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","week_start":"monday "}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","week_start":"tuesday"}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","colour_scale":null}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","colour_scale":""}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","colour_scale":" severity"}"#,
            #"{"type":"calendar_heatmap","metric":"m","agg":"sum","colour_scale":"rainbow"}"#,
        ]

        for widgetJSON in badWidgets {
            let documentJSON = """
                {
                  "version": 1,
                  "dashboard": "bad-calendar",
                  "title": "Bad",
                  "sections": [{
                    "id": "main",
                    "title": "Main",
                    "rows": [{
                      "height": "medium",
                      "widgets": [\(widgetJSON)]
                    }]
                  }]
                }
                """
            #expect(throws: ObserveError.self) {
                _ = try DashboardDecoder.decodeDocument(from: Data(documentJSON.utf8))
            }
        }
    }

    @Test("Combined contract fixtures cover every non-diagram widget type including calendar_heatmap")
    func combinedFixturesCoverCalendarHeatmap() throws {
        let legacyRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let pieRecord = try ObserveContractFixtures.pieDonutDashboardRecord()
        let statusGridRecord = try ObserveContractFixtures.statusGridDashboardRecord()
        let stateTimelineRecord = try ObserveContractFixtures.stateTimelineDashboardRecord()
        let calendarRecord = try ObserveContractFixtures.calendarHeatmapDashboardRecord()

        let combinedTypes = Set(
            [legacyRecord, pieRecord, statusGridRecord, stateTimelineRecord, calendarRecord]
                .flatMap { $0.document.sections.flatMap(\.rows).flatMap(\.widgets) }
                .compactMap(\.kind.knownType)
        )
        #expect(
            combinedTypes
                == Set(DashboardWidgetType.allCases).subtracting([
                    .treemap, .scatter, .funnel, .geoMap, .diagram,
                ])
        )
    }
}
