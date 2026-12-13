// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Scatter Decoding & Canonical JSON")
struct DashboardScatterDecodingTests {
    private static func makeScatterDocumentJSON(
        widgetFields: String,
        extraRoot: String = ""
    ) -> Data {
        let json = """
            {
              "version": 1,
              "dashboard": "payload-vs-latency",
              "title": "Request size vs latency",
              "project": "checkout-api",
              "range": "1h",
              \(extraRoot)
              "queries": {
                "request_size": {
                  "metric": "http.request.size_bytes",
                  "agg": "avg",
                  "group_by": ["service"]
                },
                "request_latency": {
                  "metric": "http.server.duration_ms",
                  "agg": "p99",
                  "group_by": ["service"]
                }
              },
              "sections": [
                {
                  "id": "correlation",
                  "title": "Payload and latency",
                  "rows": [
                    {
                      "height": "tall",
                      "widgets": [
                        {
                          "type": "scatter",
                          \(widgetFields)
                        }
                      ]
                    }
                  ]
                }
              ]
            }
            """
        return Data(json.utf8)
    }

    @Test("Decodes scatter widget with all seven fields, preserves unknown keys, and round-trips canonical JSON")
    func decodesFullScatterWidgetAndRoundTrips() throws {
        let data = Self.makeScatterDocumentJSON(
            widgetFields: """
                "title": "Request size vs p99 latency",
                "x_query": "request_size",
                "y_query": "request_latency",
                "x_label": "Request size",
                "y_label": "p99 latency",
                "x_unit": "bytes",
                "y_unit": "ms",
                "step": "1m",
                "max_points": 500,
                "future_scatter_hint": {"enabled": true}
                """
        )

        let document = try DashboardDecoder.decodeDocument(from: data)
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)

        #expect(widget.kind == .known(.scatter))
        #expect(widget.rawType == "scatter")
        #expect(widget.xQuery == "request_size")
        #expect(widget.yQuery == "request_latency")
        #expect(widget.xLabel == "Request size")
        #expect(widget.yLabel == "p99 latency")
        #expect(widget.xUnit == "bytes")
        #expect(widget.yUnit == "ms")
        #expect(widget.maxPoints == 500)
        #expect(widget.effectiveMaxPoints == 500)
        #expect(widget.unknownFields["future_scatter_hint"] == .object(["enabled": .bool(true)]))

        let reparsed = try DashboardDecoder.decodeDocument(from: document.rawJSON)
        #expect(reparsed == document)

        let fallbackEncoded = DashboardCanonicalJSON.encodeDocumentFallback(
            DashboardCanonicalJSON.DocumentInput(
                version: document.version,
                dashboard: document.dashboard,
                title: document.title,
                project: document.project,
                range: document.range,
                refresh: document.refresh,
                variables: document.variables,
                glance: document.glance,
                queries: document.queries,
                formulas: document.formulas,
                sections: document.sections,
                unknownFields: document.unknownFields
            )
        )
        let reparsedFallback = try DashboardDecoder.decodeDocument(from: fallbackEncoded)
        #expect(reparsedFallback.dashboard == document.dashboard && reparsedFallback.refresh == document.refresh)
        #expect(reparsedFallback.queries == document.queries && reparsedFallback.sections == document.sections)
        #expect(reparsedFallback.sections.first?.rows.first?.widgets.first == widget)
    }

    @Test("Effective maxPoints defaults to 500 when omitted and accepts boundary values 1 and 5000")
    func maxPointsDefaultsAndBounds() throws {
        let omitted = try DashboardDecoder.decodeDocument(
            from: Self.makeScatterDocumentJSON(
                widgetFields: """
                    "x_query": "request_size",
                    "y_query": "request_latency"
                    """
            )
        )
        let omittedWidget = try #require(omitted.sections.first?.rows.first?.widgets.first)
        #expect(omittedWidget.maxPoints == nil)
        #expect(omittedWidget.effectiveMaxPoints == DashboardWidget.defaultScatterMaxPoints)

        for boundary in [1, DashboardWidget.maxScatterPoints] {
            let doc = try DashboardDecoder.decodeDocument(
                from: Self.makeScatterDocumentJSON(
                    widgetFields: """
                        "x_query": "request_size",
                        "y_query": "request_latency",
                        "max_points": \(boundary)
                        """
                )
            )
            let widget = try #require(doc.sections.first?.rows.first?.widgets.first)
            #expect(widget.maxPoints == boundary)
            #expect(widget.effectiveMaxPoints == boundary)
        }
    }

    @Test("Rejects malformed max_points values fail-closed")
    func rejectsMalformedMaxPoints() {
        let badValues = ["0", "-5", "5001", "12.5", "\"500\"", "null", "true"]
        for rawValue in badValues {
            let data = Self.makeScatterDocumentJSON(
                widgetFields: """
                    "x_query": "request_size",
                    "y_query": "request_latency",
                    "max_points": \(rawValue)
                    """
            )
            #expect(throws: ObserveError.self) {
                _ = try DashboardDecoder.decodeDocument(from: data)
            }
        }
    }

    @Test("Rejects explicit null and empty or whitespace string values on scatter string fields")
    func rejectsNullAndBlankScatterStrings() {
        let fields = ["x_query", "y_query", "x_label", "y_label", "x_unit", "y_unit"]
        let badValues = ["null", "\"\"", "\"   \""]

        for field in fields {
            for badValue in badValues {
                let baseFields: String
                if field == "x_query" {
                    baseFields = "\"x_query\": \(badValue), \"y_query\": \"request_latency\""
                } else if field == "y_query" {
                    baseFields = "\"x_query\": \"request_size\", \"y_query\": \(badValue)"
                } else {
                    baseFields =
                        "\"x_query\": \"request_size\", \"y_query\": \"request_latency\", \"\(field)\": \(badValue)"
                }
                let data = Self.makeScatterDocumentJSON(widgetFields: baseFields)
                #expect(throws: ObserveError.self) {
                    _ = try DashboardDecoder.decodeDocument(from: data)
                }
            }
        }
    }

    @Test("Legacy populated dashboard fixture continues decoding cleanly without scatter fields")
    func legacyFixtureRemainsUnchanged() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let widgets = record.document.sections.flatMap(\.rows).flatMap(\.widgets)
        #expect(!widgets.isEmpty)
        for widget in widgets {
            #expect(widget.xQuery == nil)
            #expect(widget.yQuery == nil)
            #expect(widget.maxPoints == nil)
        }
    }
}
