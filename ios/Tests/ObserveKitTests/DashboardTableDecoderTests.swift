// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Table Wire Decoder & Canonical JSON")
struct DashboardTableDecoderTests {
    private static let unknownFieldsTableJSON = #"""
        {
          "version": 1,
          "dashboard": "table-unknowns",
          "title": "Table Unknowns",
          "queries": {
            "rps": {"metric": "http.requests", "agg": "rate", "group_by": ["service"]}
          },
          "sections": [
            {
              "id": "main",
              "title": "Main",
              "rows": [
                {
                  "height": "tall",
                  "widgets": [
                    {
                      "type": "table",
                      "future_table_density": "compact",
                      "sort": {"column": "rps", "future_nulls": "last"},
                      "columns": [
                        {
                          "id": "rps",
                          "query": "rps",
                          "future_align": "right",
                          "colour_by": {"warn_above": 100, "future_mode": "background"}
                        }
                      ]
                    }
                  ]
                }
              ]
            }
          ]
        }
        """#

    @Test("Decodes committed table fixture with columns, sort, sparklines, thresholds, and canonical round-trip")
    func decodesCommittedTableFixtureAndRoundTrips() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithTable()
        #expect(record.name == "service-health-table")

        let widget = try #require(record.document.sections.first?.rows.first?.widgets.first)
        #expect(widget.kind == .known(.table))
        #expect(widget.limit == 25)
        #expect(widget.sort?.column == "error_rate" && widget.sort?.direction == .desc)
        #expect(widget.columns.count == 3)
        #expect(widget.columns[0].id == "rps" && widget.columns[0].sparkline)
        #expect(widget.columns[1].formula == "error_rate" && widget.columns[1].effectiveAggregationOrder == .before)
        #expect(widget.columns[1].colourBy?.warnAbove == 1 && widget.columns[1].colourBy?.criticalAbove == 5)
        #expect(widget.columns[2].id == "p99" && widget.columns[2].sparkline)

        let synthesized = DashboardDocument(
            dashboard: record.document.dashboard,
            title: record.document.title,
            project: record.document.project,
            range: record.document.range,
            refresh: record.document.refresh,
            queries: record.document.queries,
            formulas: record.document.formulas,
            sections: record.document.sections
        )
        let redecoded = try ObserveWireDecoder.decodeDashboardDocument(from: synthesized.rawJSON)
        #expect(redecoded.sections == record.document.sections)
        #expect(try ObserveWireDecoder.decodeDashboardDocument(from: record.rawDocumentJSON) == record.document)
    }

    @Test("Preserves unknown fields losslessly on table widget, TableColumn, colour_by, and TableSort")
    func preservesUnknownFieldsAcrossTableNestingLevels() throws {
        let document = try ObserveWireDecoder.decodeDashboardDocument(from: Data(Self.unknownFieldsTableJSON.utf8))
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        #expect(widget.unknownFields["future_table_density"] == .string("compact"))
        #expect(widget.sort?.direction == nil && widget.sort?.effectiveDirection == .desc)
        #expect(widget.sort?.unknownFields["future_nulls"] == .string("last"))
        #expect(widget.columns[0].effectiveLabel == "rps")
        #expect(widget.columns[0].unknownFields["future_align"] == .string("right"))
        #expect(widget.columns[0].colourBy?.unknownFields["future_mode"] == .string("background"))

        let synthesized = DashboardDocument(
            dashboard: document.dashboard,
            title: document.title,
            queries: document.queries,
            sections: document.sections
        )
        let canonicalText = try #require(String(data: synthesized.rawJSON, encoding: .utf8))
        #expect(canonicalText.contains("\"future_table_density\":\"compact\""))
        #expect(canonicalText.contains("\"future_nulls\":\"last\""))
        #expect(canonicalText.contains("\"future_align\":\"right\""))
        #expect(canonicalText.contains("\"future_mode\":\"background\""))
        #expect(!canonicalText.contains("\"direction\""))

        let redecoded = try ObserveWireDecoder.decodeDashboardDocument(from: synthesized.rawJSON)
        #expect(redecoded.sections == document.sections)
    }

    @Test("Decodes sort.direction strictly without trimming whitespace and rejects null, empty, and malformed values")
    func decodesSortDirectionStrictly() throws {
        let validJSON = makeTableJSON(sortFragment: #"{"column":"rps","direction":"asc"}"#)
        let validDoc = try ObserveWireDecoder.decodeDashboardDocument(from: Data(validJSON.utf8))
        #expect(validDoc.sections[0].rows[0].widgets[0].sort?.direction == .asc)

        let omittedJSON = makeTableJSON(sortFragment: #"{"column":"rps"}"#)
        let omittedDoc = try ObserveWireDecoder.decodeDashboardDocument(from: Data(omittedJSON.utf8))
        #expect(omittedDoc.sections[0].rows[0].widgets[0].sort?.direction == nil)

        let malformedDirections = [
            #""""#, #""   ""#, #"" asc ""#, #"" desc""#, "null", "123", "true", #""up""#, #"["asc"]"#,
        ]
        for badDirection in malformedDirections {
            let json = makeTableJSON(sortFragment: #"{"column":"rps","direction":\#(badDirection)}"#)
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
            }
        }
    }

    @Test("Rejects malformed table columns and sort structures fail-closed")
    func rejectsMalformedTableStructures() {
        let malformedPayloads = [
            makeTableJSON(columnsFragment: #"null"#, sortFragment: nil),
            makeTableJSON(columnsFragment: #""not-an-array""#, sortFragment: nil),
            makeTableJSON(columnsFragment: #"[42]"#, sortFragment: nil),
            makeTableJSON(columnsFragment: #"[{"query":"rps"}]"#, sortFragment: nil),
            makeTableJSON(columnsFragment: #"[{"id":"rps","sparkline":"yes"}]"#, sortFragment: nil),
            makeTableJSON(sortFragment: #"null"#),
            makeTableJSON(sortFragment: #""rps""#),
            makeTableJSON(sortFragment: #"{}"#),
            makeTableJSON(sortFragment: nil, extraFragment: #","limit":null"#),
            makeTableJSON(sortFragment: nil, extraFragment: #","limit":12.5"#),
        ]

        for payload in malformedPayloads {
            #expect(throws: ObserveError.self) {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(payload.utf8))
            }
        }
    }

    private func makeTableJSON(
        columnsFragment: String = #"[{"id":"rps","query":"rps"}]"#,
        sortFragment: String?,
        extraFragment: String = ""
    ) -> String {
        let sortEntry = sortFragment.map { #","sort":\#($0)"# } ?? ""
        return #"""
            {
              "version": 1, "dashboard": "strict-table", "title": "Strict Table",
              "sections": [{"id": "main", "title": "Main", "rows": [{"height": "tall",
                "widgets": [{"type": "table", "columns": \#(columnsFragment)\#(sortEntry)\#(extraFragment)}]
              }]}]
            }
            """#
    }
}
