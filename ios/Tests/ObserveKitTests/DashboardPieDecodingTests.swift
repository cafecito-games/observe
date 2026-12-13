// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Pie Widget Decoding & Canonical JSON")
struct DashboardPieDecodingTests {
    @Test("Decodes pie and donut fixture with all options and round-trips canonical JSON")
    func decodesPieDonutFixtureAndRoundTrips() throws {
        let record = try ObserveContractFixtures.pieDonutDashboardRecord()
        #expect(record.name == "http-status-shares")
        #expect(record.document.widgetCount == 2)

        let donut = record.document.sections[0].rows[0].widgets[0]
        #expect(donut.kind == .known(.pie))
        #expect(donut.title == "HTTP status classes")
        #expect(donut.query == "http_requests")
        #expect(donut.top == 2)
        #expect(donut.pieStyle == .donut)
        #expect(donut.effectivePieStyle == .donut)
        #expect(donut.showTotal)
        #expect(donut.pieLabels == .percent)
        #expect(donut.effectivePieLabels == .percent)

        let solidPie = record.document.sections[0].rows[0].widgets[1]
        #expect(solidPie.kind == .known(.pie))
        #expect(solidPie.pieStyle == .pie)
        #expect(solidPie.effectivePieStyle == .pie)
        #expect(!solidPie.showTotal)
        #expect(solidPie.pieLabels == .both)
        #expect(solidPie.effectivePieLabels == .both)

        // Canonical JSON re-decodes identically.
        let reparsed = try DashboardDecoder.decodeDocument(from: record.document.rawJSON)
        #expect(reparsed == record.document)
        #expect(reparsed.rawJSON == record.document.rawJSON)

        // Combined legacy + pie fixtures cover all 17 known widget types.
        let legacyRecord = try ObserveContractFixtures.populatedDashboardRecord()
        let legacyTypes = Set(
            legacyRecord.document.sections.flatMap(\.rows).flatMap(\.widgets).compactMap(\.kind.knownType)
        )
        let pieTypes = Set(
            record.document.sections.flatMap(\.rows).flatMap(\.widgets).compactMap(\.kind.knownType)
        )
        let treemapRecord = try ObserveContractFixtures.treemapDashboardRecord()
        let treemapTypes = Set(
            treemapRecord.document.sections.flatMap(\.rows).flatMap(\.widgets).compactMap(\.kind.knownType)
        )
        #expect(
            legacyTypes.union(pieTypes).union(treemapTypes)
                == Set(DashboardWidgetType.allCases).subtracting([
                    .calendarHeatmap, .statusGrid, .funnel, .geoMap, .diagram, .stateTimeline, .scatter,
                ])
        )
    }

    @Test("Omitted pie options default cleanly and preserve unknown sibling keys")
    func omittedPieOptionsAndUnknownSiblingKeys() throws {
        let raw = """
            {
              "version": 1,
              "dashboard": "pie-defaults",
              "title": "Pie Defaults",
              "sections": [{
                "id": "overview",
                "title": "Overview",
                "rows": [{
                  "height": "medium",
                  "widgets": [{
                    "type": "pie",
                    "metric": "http.requests",
                    "agg": "sum",
                    "future_pie_hint": "keep-me"
                  }]
                }]
              }]
            }
            """
        let document = try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
        let widget = document.sections[0].rows[0].widgets[0]
        #expect(widget.kind == .known(.pie))
        #expect(widget.pieStyle == nil)
        #expect(widget.effectivePieStyle == .pie)
        #expect(!widget.showTotal)
        #expect(widget.pieLabels == nil)
        #expect(widget.effectivePieLabels == .percent)
        #expect(widget.unknownFields["future_pie_hint"] == .string("keep-me"))

        let canonicalText = try #require(String(bytes: document.rawJSON, encoding: .utf8))
        #expect(canonicalText.contains("\"future_pie_hint\":\"keep-me\""))
        #expect(!canonicalText.contains("pie_style"))
        #expect(!canonicalText.contains("show_total"))
        #expect(!canonicalText.contains("pie_labels"))
    }

    @Test("Strict decoding rejects empty, whitespace, padded, null, and malformed pie_style/pie_labels/show_total")
    func strictDecodingRejectsMalformedPieFields() {
        let malformedExtras: [(label: String, extra: String)] = [
            ("empty pie_style", #""pie_style": """#),
            ("whitespace pie_style", #""pie_style": "   ""#),
            ("padded pie_style", #""pie_style": " donut ""#),
            ("unknown pie_style", #""pie_style": "ring""#),
            ("null pie_style", #""pie_style": null"#),
            ("numeric pie_style", #""pie_style": 1"#),
            ("empty pie_labels", #""pie_labels": """#),
            ("whitespace pie_labels", #""pie_labels": "   ""#),
            ("padded pie_labels", #""pie_labels": " percent ""#),
            ("unknown pie_labels", #""pie_labels": "all""#),
            ("null pie_labels", #""pie_labels": null"#),
            ("bool pie_labels", #""pie_labels": true"#),
            ("null show_total", #""show_total": null"#),
            ("string show_total", #""show_total": "true""#),
        ]

        for testCase in malformedExtras {
            let raw = """
                {
                  "version": 1,
                  "dashboard": "malformed-pie",
                  "title": "Malformed Pie",
                  "sections": [{
                    "id": "overview",
                    "title": "Overview",
                    "rows": [{
                      "height": "medium",
                      "widgets": [{
                        "type": "pie",
                        "metric": "http.requests",
                        "agg": "sum",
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

    @Test("Direct DashboardDocument fallback encoding serializes pie_style, show_total, and pie_labels")
    func directDocumentEncodingIncludesPieFields() throws {
        let donut = DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0),
            kind: .known(.pie),
            title: "Status",
            metric: "http.requests",
            aggregation: .sum,
            pieStyle: .donut,
            showTotal: true,
            pieLabels: .value
        )
        let document = DashboardDocument(
            dashboard: "direct-pie",
            title: "Direct Pie",
            sections: [
                DashboardSection(
                    id: "overview",
                    title: "Overview",
                    rows: [DashboardRow(height: .medium, widgets: [donut])]
                )
            ]
        )

        let decoded = try DashboardDecoder.decodeDocument(from: document.rawJSON)
        let roundTripped = decoded.sections[0].rows[0].widgets[0]
        #expect(roundTripped.pieStyle == .donut)
        #expect(roundTripped.showTotal)
        #expect(roundTripped.pieLabels == .value)
    }
}
