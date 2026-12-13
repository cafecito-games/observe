// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard State Timeline Lossless Decoding & Round-Trip")
struct DashboardStateTimelineDecodingTests {
    @Test("Decodes state_timeline fixture with exact codes and half-open ranges and round-trips losslessly")
    func decodesStateTimelineFixture() throws {
        let record = try ObserveContractFixtures.stateTimelineDashboardRecord()
        #expect(record.name == "service-availability")
        let widgets = try #require(record.document.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 2)

        let exactWidget = widgets[0]
        #expect(exactWidget.kind == .known(.stateTimeline))
        #expect(exactWidget.query == "probe_status")
        #expect(exactWidget.stateMap.count == 3)
        #expect(exactWidget.stateMap[0] == DashboardStateMapping(label: "Healthy", tone: .healthy, value: 1))
        #expect(exactWidget.stateMap[1] == DashboardStateMapping(label: "Maintenance", tone: .info, value: 2))
        #expect(exactWidget.stateMap[2] == DashboardStateMapping(label: "Down", tone: .critical, value: 0))

        let rangeWidget = widgets[1]
        #expect(rangeWidget.kind == .known(.stateTimeline))
        #expect(rangeWidget.formula == "success_rate")
        #expect(rangeWidget.step == "1m")
        #expect(rangeWidget.unit == "%")
        #expect(rangeWidget.stateMap.count == 3)
        #expect(rangeWidget.stateMap[0] == DashboardStateMapping(label: "Healthy", tone: .healthy, min: 99))
        #expect(
            rangeWidget.stateMap[1]
                == DashboardStateMapping(label: "Degraded", tone: .warning, min: 95, max: 99)
        )
        #expect(rangeWidget.stateMap[2] == DashboardStateMapping(label: "Down", tone: .critical, max: 95))

        let reparsed = try DashboardDecoder.decodeDocument(from: record.document.rawJSON)
        #expect(reparsed == record.document)
        #expect(reparsed.rawJSON == record.document.rawJSON)

        // Combined legacy, pie, and state_timeline fixtures cover every known widget type except diagram and funnel.
        let legacyTypes = Set(
            try ObserveContractFixtures.populatedDashboardRecord().document.sections
                .flatMap(\.rows).flatMap(\.widgets).compactMap(\.kind.knownType)
        )
        let pieTypes = Set(
            try ObserveContractFixtures.pieDonutDashboardRecord().document.sections
                .flatMap(\.rows).flatMap(\.widgets).compactMap(\.kind.knownType)
        )
        let timelineTypes = Set(widgets.compactMap(\.kind.knownType))
        #expect(
            legacyTypes.union(pieTypes).union(timelineTypes)
                == Set(DashboardWidgetType.allCases).subtracting([
                    .calendarHeatmap, .statusGrid, .funnel, .geoMap, .treemap, .scatter, .diagram,
                ])
        )
    }

    @Test("Preserves unknown sibling keys on widget and state_map entries across canonical JSON round-trip")
    func preservesUnknownSiblingKeys() throws {
        let raw = """
            {
              "version": 1,
              "dashboard": "state-unknown",
              "title": "State Unknown",
              "sections": [{
                "id": "overview",
                "title": "Overview",
                "rows": [{
                  "height": "medium",
                  "widgets": [{
                    "type": "state_timeline",
                    "metric": "service.probe.status",
                    "future_timeline_flag": true,
                    "state_map": [
                      {"label": "Healthy", "tone": "healthy", "value": 1, "future_badge": "ok"},
                      {"label": "Down", "tone": "critical", "value": 0}
                    ]
                  }]
                }]
              }]
            }
            """
        let decoded = try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
        let widget = try #require(decoded.sections.first?.rows.first?.widgets.first)
        #expect(widget.kind == .known(.stateTimeline))
        #expect(widget.unknownFields["future_timeline_flag"] == .bool(true))
        #expect(widget.stateMap.count == 2)
        #expect(widget.stateMap[0].unknownFields["future_badge"] == .string("ok"))

        let reconstructed = DashboardDocument(
            version: decoded.version,
            dashboard: decoded.dashboard,
            title: decoded.title,
            sections: decoded.sections
        )
        let reparsed = try DashboardDecoder.decodeDocument(from: reconstructed.rawJSON)
        let reparsedWidget = try #require(reparsed.sections.first?.rows.first?.widgets.first)
        #expect(reparsedWidget.unknownFields["future_timeline_flag"] == .bool(true))
        #expect(reparsedWidget.stateMap[0].unknownFields["future_badge"] == .string("ok"))
    }

    @Test("Fails closed on malformed state_map JSON payloads")
    func rejectsMalformedStateMapJSON() {
        let malformedSnippets: [(name: String, stateMapJSON: String)] = [
            ("null state_map", "null"),
            ("object state_map", "{}"),
            ("null entry", "[null]"),
            ("missing label", #"[{"tone":"healthy","value":1}]"#),
            ("null label", #"[{"label":null,"tone":"healthy","value":1}]"#),
            ("blank label", #"[{"label":"   ","tone":"healthy","value":1}]"#),
            ("missing tone", #"[{"label":"Healthy","value":1}]"#),
            ("null tone", #"[{"label":"Healthy","tone":null,"value":1}]"#),
            ("empty tone", #"[{"label":"Healthy","tone":"","value":1}]"#),
            ("padded tone", #"[{"label":"Healthy","tone":" healthy ","value":1}]"#),
            ("invalid tone", #"[{"label":"Healthy","tone":"green","value":1}]"#),
            ("null value", #"[{"label":"Healthy","tone":"healthy","value":null,"min":1}]"#),
            ("string value", #"[{"label":"Healthy","tone":"healthy","value":"1"}]"#),
            ("null min", #"[{"label":"Healthy","tone":"healthy","min":null,"max":1}]"#),
            ("null max", #"[{"label":"Healthy","tone":"healthy","min":0,"max":null}]"#),
        ]

        for testCase in malformedSnippets {
            let raw = """
                {
                  "version": 1,
                  "dashboard": "bad-state-map",
                  "title": "Bad",
                  "sections": [{
                    "id": "overview",
                    "title": "Overview",
                    "rows": [{
                      "height": "medium",
                      "widgets": [{
                        "type": "state_timeline",
                        "metric": "service.probe.status",
                        "state_map": \(testCase.stateMapJSON)
                      }]
                    }]
                  }]
                }
                """
            #expect(throws: ObserveError.self, "Expected failure for \(testCase.name)") {
                try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
            }
        }
    }
}
