// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Treemap Widget Decoding & Canonical JSON")
struct DashboardTreemapDecodingTests {
    @Test("Decodes treemap fixture with all options and round-trips canonical JSON")
    func decodesTreemapFixtureAndRoundTrips() throws {
        let record = try ObserveContractFixtures.treemapDashboardRecord()
        #expect(record.name == "host-disk-usage")
        #expect(record.document.widgetCount == 2)

        let multiLevel = record.document.sections[0].rows[0].widgets[0]
        #expect(multiLevel.kind == .known(.treemap))
        #expect(multiLevel.title == "Disk usage by host and directory")
        #expect(multiLevel.query == "disk_used")
        #expect(multiLevel.top == 5)
        #expect(multiLevel.unit == "bytes")
        #expect(multiLevel.treemapLabels == .both)
        #expect(multiLevel.effectiveTreemapLabels == .both)
        #expect(multiLevel.treemapColour == .parent)
        #expect(multiLevel.effectiveTreemapColour == .parent)

        let singleLevel = record.document.sections[0].rows[0].widgets[1]
        #expect(singleLevel.kind == .known(.treemap))
        #expect(singleLevel.groupBy == ["mount"])
        #expect(singleLevel.treemapLabels == .value)
        #expect(singleLevel.effectiveTreemapLabels == .value)
        #expect(singleLevel.treemapColour == .leaf)
        #expect(singleLevel.effectiveTreemapColour == .leaf)

        let reparsed = try DashboardDecoder.decodeDocument(from: record.document.rawJSON)
        #expect(reparsed == record.document)
        #expect(reparsed.rawJSON == record.document.rawJSON)

        let goldenData = try ObserveContractFixtures.rawDashboardData(named: "treemap_disk_usage.golden")
        let goldenText = try #require(String(bytes: goldenData, encoding: .utf8))
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let encodedText = try #require(String(bytes: record.document.rawJSON, encoding: .utf8))
        #expect(encodedText == goldenText)
    }

    @Test("Omitted treemap options default cleanly and preserve unknown sibling keys")
    func omittedTreemapOptionsAndUnknownSiblingKeys() throws {
        let raw = """
            {
              "version": 1,
              "dashboard": "treemap-defaults",
              "title": "Treemap Defaults",
              "sections": [{
                "id": "storage",
                "title": "Storage",
                "rows": [{
                  "height": "tall",
                  "widgets": [{
                    "type": "treemap",
                    "metric": "host.disk.used_bytes",
                    "agg": "sum",
                    "group_by": ["host", "directory"],
                    "future_treemap_hint": "keep-me"
                  }]
                }]
              }]
            }
            """
        let document = try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
        let widget = document.sections[0].rows[0].widgets[0]
        #expect(widget.kind == .known(.treemap))
        #expect(widget.treemapLabels == nil)
        #expect(widget.effectiveTreemapLabels == .both)
        #expect(widget.treemapColour == nil)
        #expect(widget.effectiveTreemapColour == .parent)
        #expect(widget.unknownFields["future_treemap_hint"] == .string("keep-me"))

        let canonicalText = try #require(String(bytes: document.rawJSON, encoding: .utf8))
        #expect(canonicalText.contains("\"future_treemap_hint\":\"keep-me\""))
        #expect(!canonicalText.contains("treemap_labels"))
        #expect(!canonicalText.contains("treemap_colour"))
    }

    @Test("Strict decoding rejects empty, whitespace, padded, null, and malformed treemap_labels/treemap_colour")
    func strictDecodingRejectsMalformedTreemapFields() {
        let malformedExtras: [(label: String, extra: String)] = [
            ("empty treemap_labels", #""treemap_labels": """#),
            ("whitespace treemap_labels", #""treemap_labels": "   ""#),
            ("padded treemap_labels", #""treemap_labels": " both ""#),
            ("unknown treemap_labels", #""treemap_labels": "all""#),
            ("null treemap_labels", #""treemap_labels": null"#),
            ("numeric treemap_labels", #""treemap_labels": 1"#),
            ("empty treemap_colour", #""treemap_colour": """#),
            ("whitespace treemap_colour", #""treemap_colour": "   ""#),
            ("padded treemap_colour", #""treemap_colour": " parent ""#),
            ("unknown treemap_colour", #""treemap_colour": "depth""#),
            ("null treemap_colour", #""treemap_colour": null"#),
            ("bool treemap_colour", #""treemap_colour": true"#),
        ]

        for testCase in malformedExtras {
            let raw = """
                {
                  "version": 1,
                  "dashboard": "malformed-treemap",
                  "title": "Malformed Treemap",
                  "sections": [{
                    "id": "storage",
                    "title": "Storage",
                    "rows": [{
                      "height": "tall",
                      "widgets": [{
                        "type": "treemap",
                        "metric": "host.disk.used_bytes",
                        "agg": "sum",
                        "group_by": ["host", "directory"],
                        \(testCase.extra)
                      }]
                    }]
                  }]
                }
                """
            #expect(throws: ObserveError.self, "Expected decode failure for \(testCase.label)") {
                _ = try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
            }
        }
    }

    @Test("Direct DashboardDocument fallback encoding serializes treemap_labels and treemap_colour")
    func directDocumentEncodingIncludesTreemapFields() throws {
        let widget = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "storage", rowIndex: 0, widgetIndex: 0),
            kind: .known(.treemap),
            title: "Disk usage",
            metric: "host.disk.used_bytes",
            groupBy: ["host", "directory"],
            top: 5,
            aggregation: .sum,
            treemapLabels: .percent,
            treemapColour: .leaf
        )
        let document = DashboardDocument(
            dashboard: "direct-treemap",
            title: "Direct Treemap",
            sections: [
                DashboardSection(
                    id: "storage",
                    title: "Storage",
                    rows: [DashboardRow(height: .tall, widgets: [widget])]
                )
            ]
        )
        let decoded = try DashboardDecoder.decodeDocument(from: document.rawJSON)
        let roundTripped = decoded.sections[0].rows[0].widgets[0]
        #expect(roundTripped.kind == .known(.treemap))
        #expect(roundTripped.groupBy == ["host", "directory"])
        #expect(roundTripped.top == 5)
        #expect(roundTripped.treemapLabels == .percent)
        #expect(roundTripped.treemapColour == .leaf)
    }

    @Test("Legacy fixtures remain unchanged and unaffected by treemap schema additions")
    func legacyFixturesUnchanged() throws {
        let legacyRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let encodedText = try #require(String(bytes: legacyRecord.document.rawJSON, encoding: .utf8))
        #expect(!encodedText.contains("treemap_labels"))
        #expect(!encodedText.contains("treemap_colour"))
    }
}
