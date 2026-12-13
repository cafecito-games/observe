// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Status Grid Decoding & Canonical JSON")
struct DashboardStatusGridDecodingTests {
    @Test("Decodes status_grid fixture with named query and inline options and round-trips losslessly")
    func decodesStatusGridFixtureAndRoundTrips() throws {
        let record = try ObserveContractFixtures.statusGridDashboardRecord()
        let widgets = record.document.sections[0].rows[0].widgets
        #expect(widgets.count == 2)

        let cpuGrid = widgets[0]
        #expect(cpuGrid.kind == .known(.statusGrid))
        #expect(cpuGrid.query == "host_cpu")
        #expect(cpuGrid.freshness == "5m")
        #expect(cpuGrid.statusSort == .name)
        #expect(cpuGrid.effectiveStatusSort == .name)
        #expect(cpuGrid.tileValues)
        #expect(cpuGrid.top == 24)
        #expect(cpuGrid.unit == "%")
        #expect(cpuGrid.colourBy?.warnAbove == 80)
        #expect(cpuGrid.colourBy?.criticalAbove == 95)

        let memGrid = widgets[1]
        #expect(memGrid.kind == .known(.statusGrid))
        #expect(memGrid.metric == "host.memory.utilization")
        #expect(memGrid.groupBy == ["server_id"])
        #expect(memGrid.aggregation == .last)
        #expect(memGrid.freshness == "2m")
        #expect(memGrid.statusSort == .severity)
        #expect(memGrid.effectiveStatusSort == .severity)
        #expect(!memGrid.tileValues)

        let reencoded = record.document.rawJSON
        let reparsed = try DashboardDecoder.decodeDocument(from: reencoded)
        #expect(reparsed == record.document)
        let jsonString = try #require(String(data: reencoded, encoding: .utf8))
        #expect(jsonString.contains(#""type":"status_grid""#))
        #expect(jsonString.contains(#""freshness":"5m""#))
        #expect(jsonString.contains(#""status_sort":"severity""#))
        #expect(jsonString.contains(#""tile_values":true"#))
    }

    @Test("Direct DashboardDocument fallback encoding serializes freshness, status_sort, and tile_values")
    func directDocumentEncodingIncludesStatusGridFields() throws {
        let directWidget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "fleet", rowIndex: 0, widgetIndex: 0),
            kind: .known(.statusGrid),
            title: "Direct Fleet",
            metric: "host.cpu.utilization",
            groupBy: ["server_id"],
            aggregation: .last,
            colourBy: DashboardColourThresholds(warnAbove: 80, criticalAbove: 95),
            freshness: "2m",
            statusSort: .severity,
            tileValues: true
        )
        let directDoc = DashboardDocument(
            dashboard: "direct-status-grid",
            title: "Direct Status Grid",
            sections: [
                DashboardSection(
                    id: "fleet",
                    title: "Fleet",
                    rows: [DashboardRow(height: .medium, widgets: [directWidget])]
                )
            ]
        )
        let decodedDirect = try DashboardDecoder.decodeDocument(from: directDoc.rawJSON)
        let roundTrippedDirect = decodedDirect.sections[0].rows[0].widgets[0]
        #expect(roundTrippedDirect.freshness == "2m")
        #expect(roundTrippedDirect.statusSort == .severity)
        #expect(roundTrippedDirect.tileValues)
    }

    @Test("Omitted status_grid optional fields decode cleanly to defaults and omit false tile_values on encode")
    func omittedOptionalFieldsDecodeToDefaults() throws {
        let json = """
            {
              "version": 1,
              "dashboard": "fleet-minimal",
              "title": "Fleet Minimal",
              "sections": [
                {
                  "id": "fleet",
                  "title": "Fleet",
                  "rows": [
                    {
                      "height": "medium",
                      "widgets": [
                        {
                          "type": "status_grid",
                          "metric": "host.cpu.utilization",
                          "group_by": ["server_id"],
                          "colour_by": { "warn_above": 80 }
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
        #expect(widget.kind == .known(.statusGrid))
        #expect(widget.freshness == nil)
        #expect(widget.statusSort == nil)
        #expect(widget.effectiveStatusSort == .name)
        #expect(!widget.tileValues)

        let encoded = doc.rawJSON
        let encodedText = try #require(String(data: encoded, encoding: .utf8))
        #expect(!encodedText.contains("tile_values"))
        #expect(!encodedText.contains("freshness"))
        #expect(!encodedText.contains("status_sort"))
    }

    @Test("Invalid, empty, padded, or null status_grid fields fail closed during decode")
    func invalidStatusGridFieldsFailClosed() {
        let invalidSnippets: [String] = [
            #""status_sort": "alphabetical""#,
            #""status_sort": """#,
            #""status_sort": " name ""#,
            #""status_sort": null"#,
            #""freshness": null"#,
            #""freshness": """#,
            #""freshness": "   ""#,
            #""freshness": 300"#,
            #""tile_values": null"#,
            #""tile_values": "true""#,
        ]

        for snippet in invalidSnippets {
            let json = """
                {
                  "version": 1,
                  "dashboard": "fleet-invalid",
                  "title": "Fleet Invalid",
                  "sections": [
                    {
                      "id": "fleet",
                      "title": "Fleet",
                      "rows": [
                        {
                          "height": "medium",
                          "widgets": [
                            {
                              "type": "status_grid",
                              "metric": "host.cpu.utilization",
                              "group_by": ["server_id"],
                              "colour_by": { "warn_above": 80 },
                              \(snippet)
                            }
                          ]
                        }
                      ]
                    }
                  ]
                }
                """
            #expect(throws: ObserveError.self, "Expected decode failure for \(snippet)") {
                _ = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
            }
        }
    }

    @Test("Legacy v1 board without status_grid fields round-trips unchanged and fixtures cover expected widget types")
    func legacyBoardRoundTripsUnchanged() throws {
        let legacyRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let decoded = try DashboardDecoder.decodeDocument(from: legacyRecord.document.rawJSON)
        #expect(decoded == legacyRecord.document)

        let pieRecord = try ObserveContractFixtures.pieDonutDashboardRecord()
        let statusGridRecord = try ObserveContractFixtures.statusGridDashboardRecord()
        let stateTimelineRecord = try ObserveContractFixtures.stateTimelineDashboardRecord()
        let combinedTypes = Set(
            [legacyRecord, pieRecord, statusGridRecord, stateTimelineRecord]
                .flatMap { $0.document.sections.flatMap(\.rows).flatMap(\.widgets) }
                .compactMap(\.kind.knownType)
        )
        #expect(
            combinedTypes
                == Set(DashboardWidgetType.allCases).subtracting([
                    .calendarHeatmap, .funnel, .geoMap, .treemap, .scatter, .diagram,
                ])
        )
    }
}
