// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Geo Map Decoding & Canonical JSON")
struct DashboardGeoMapDecodingTests {
    @Test("Decodes geo_map fixture with inline and named queries and round-trips losslessly")
    func decodesGeoMapFixtureAndRoundTrips() throws {
        let record = try ObserveContractFixtures.geoMapDashboardRecord()
        let widgets = record.document.sections[0].rows[0].widgets
        #expect(widgets.count == 2)

        let worldMap = widgets[0]
        #expect(worldMap.kind == .known(.geoMap))
        #expect(worldMap.metric == "http.server.duration")
        #expect(worldMap.groupBy == ["country"])
        #expect(worldMap.aggregation == .p95)
        #expect(worldMap.mapScope == .world)
        #expect(worldMap.effectiveMapScope == .world)
        #expect(worldMap.regionDimension == "country")
        #expect(worldMap.top == 8)
        #expect(worldMap.unit == "ms")
        #expect(worldMap.colourBy?.warnAbove == 200)
        #expect(worldMap.colourBy?.criticalAbove == 500)

        let usMap = widgets[1]
        #expect(usMap.kind == .known(.geoMap))
        #expect(usMap.query == "state_requests")
        #expect(usMap.mapScope == .usStates)
        #expect(usMap.effectiveMapScope == .usStates)
        #expect(usMap.regionDimension == "state_code")
        #expect(usMap.unit == "req/s")

        let reencoded = record.document.rawJSON
        let reparsed = try DashboardDecoder.decodeDocument(from: reencoded)
        #expect(reparsed == record.document)
        let jsonString = try #require(String(data: reencoded, encoding: .utf8))
        #expect(jsonString.contains(#""type":"geo_map""#))
        #expect(jsonString.contains(#""map_scope":"world""#))
        #expect(jsonString.contains(#""map_scope":"us_states""#))
        #expect(jsonString.contains(#""region_dimension":"state_code""#))
    }

    @Test("Direct DashboardDocument fallback encoding serializes map_scope and region_dimension")
    func directDocumentEncodingIncludesGeoMapFields() throws {
        let directWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "eu", rowIndex: 0, widgetIndex: 0),
            kind: .known(.geoMap),
            title: "EU Error Rate",
            metric: "http.server.errors",
            groupBy: ["country_code"],
            aggregation: .rate,
            unit: "%",
            mapScope: .europe,
            regionDimension: "country_code"
        )
        let directDoc = DashboardDocument(
            dashboard: "direct-geo-map",
            title: "Direct Geo Map",
            sections: [
                DashboardSection(
                    id: "eu",
                    title: "EU",
                    rows: [DashboardRow(height: .tall, widgets: [directWidget])]
                )
            ]
        )
        let decoded = try DashboardDecoder.decodeDocument(from: directDoc.rawJSON)
        let widget = decoded.sections[0].rows[0].widgets[0]
        #expect(widget.kind == .known(.geoMap))
        #expect(widget.mapScope == .europe)
        #expect(widget.effectiveMapScope == .europe)
        #expect(widget.regionDimension == "country_code")
    }

    @Test("Omitted map_scope defaults to world and preserves unknown sibling keys")
    func omittedOptionalFieldsDefaultCleanly() throws {
        let json = """
            {
              "version": 1,
              "dashboard": "geo-minimal",
              "title": "Geo Minimal",
              "sections": [
                {
                  "id": "geo",
                  "title": "Geo",
                  "rows": [
                    {
                      "height": "tall",
                      "widgets": [
                        {
                          "type": "geo_map",
                          "metric": "http.requests",
                          "group_by": ["country"],
                          "future_geo_option": "kept"
                        }
                      ]
                    }
                  ]
                }
              ]
            }
            """
        let doc = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
        let widget = doc.sections[0].rows[0].widgets[0]
        #expect(widget.kind == .known(.geoMap))
        #expect(widget.mapScope == nil)
        #expect(widget.effectiveMapScope == .world)
        #expect(widget.regionDimension == nil)
        #expect(widget.unknownFields["future_geo_option"] == .string("kept"))

        let reencoded = try #require(String(data: doc.rawJSON, encoding: .utf8))
        #expect(reencoded.contains(#""future_geo_option":"kept""#))
        #expect(!reencoded.contains(#""map_scope""#))
        #expect(!reencoded.contains(#""region_dimension""#))
    }

    @Test("Fail-closed decode rejects invalid, null, or empty map_scope and region_dimension")
    func rejectsMalformedGeoMapFields() {
        let invalidSnippets: [String] = [
            #""map_scope": "mars""#,
            #""map_scope": null"#,
            #""map_scope": """#,
            #""map_scope": 123"#,
            #""region_dimension": null"#,
            #""region_dimension": """#,
            #""region_dimension": "   ""#,
            #""region_dimension": 42"#,
        ]

        for snippet in invalidSnippets {
            let json = """
                {
                  "version": 1,
                  "dashboard": "geo-bad",
                  "title": "Geo Bad",
                  "sections": [
                    {
                      "id": "geo",
                      "title": "Geo",
                      "rows": [
                        {
                          "height": "tall",
                          "widgets": [
                            {
                              "type": "geo_map",
                              "metric": "http.requests",
                              "group_by": ["country"],
                              \(snippet)
                            }
                          ]
                        }
                      ]
                    }
                  ]
                }
                """
            #expect(throws: (any Error).self) {
                _ = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
            }
        }
    }

    @Test("Legacy v1 board without geo_map fields round-trips unchanged and fixtures cover expected widget types")
    func legacyBoardAndFixtureCoverage() throws {
        let legacyRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let decoded = try DashboardDecoder.decodeDocument(from: legacyRecord.document.rawJSON)
        #expect(decoded == legacyRecord.document)

        let combinedTypes = Set(
            [
                legacyRecord,
                try ObserveContractFixtures.pieDonutDashboardRecord(),
                try ObserveContractFixtures.statusGridDashboardRecord(),
                try ObserveContractFixtures.geoMapDashboardRecord(),
                try ObserveContractFixtures.stateTimelineDashboardRecord(),
            ]
            .flatMap { $0.document.sections.flatMap(\.rows).flatMap(\.widgets) }
            .compactMap(\.kind.knownType)
        )
        #expect(
            combinedTypes
                == Set(DashboardWidgetType.allCases).subtracting([
                    .treemap, .scatter, .calendarHeatmap, .funnel, .diagram,
                ])
        )
    }
}
