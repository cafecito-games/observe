// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Bar Modes Wire Codec")
struct DashboardBarModesCodecTests {
    private static let stackedPercentJSON = """
        {
          "version": 1,
          "dashboard": "bar-codec-test",
          "title": "Bar Codec Test",
          "sections": [
            {
              "id": "traffic",
              "title": "Traffic",
              "rows": [
                {
                  "height": "medium",
                  "widgets": [
                    {
                      "type": "bar",
                      "title": "Status shares",
                      "metric": "http.requests",
                      "group_by": ["service", "status_class"],
                      "agg": "sum",
                      "orientation": "vertical",
                      "bar_mode": "stacked_percent",
                      "category_by": "service",
                      "series_by": "status_class"
                    }
                  ]
                }
              ]
            }
          ]
        }
        """

    @Test("Decodes and canonically round-trips orientation, bar_mode, category_by, and series_by")
    func decodesAndRoundTripsAllBarFields() throws {
        let document = try DashboardDecoder.decodeDocument(from: Data(Self.stackedPercentJSON.utf8))
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        #expect(widget.orientation == .vertical)
        #expect(widget.barMode == .stackedPercent)
        #expect(widget.categoryBy == "service")
        #expect(widget.seriesBy == "status_class")
        #expect(widget.effectiveBarOrientation == .vertical)
        #expect(widget.effectiveBarMode == .stackedPercent)
        #expect(widget.effectiveBarMode.isMultiSeries)
        #expect(widget.effectiveBarMode.isStacked)
        #expect(widget.unknownFields.isEmpty)

        let synthesized = DashboardDocument(
            dashboard: document.dashboard,
            title: document.title,
            sections: document.sections
        )
        let encoded = synthesized.rawJSON
        let encodedText = try #require(String(data: encoded, encoding: .utf8))
        #expect(encodedText.contains(#""orientation":"vertical""#))
        #expect(encodedText.contains(#""bar_mode":"stacked_percent""#))
        #expect(encodedText.contains(#""category_by":"service""#))
        #expect(encodedText.contains(#""series_by":"status_class""#))

        let redecoded = try DashboardDecoder.decodeDocument(from: encoded)
        #expect(redecoded.sections == document.sections)
        #expect(try DashboardDecoder.decodeDocument(from: document.rawJSON) == document)
    }

    @Test("Legacy bar widget omitting new fields defaults safely and does not inject keys")
    func legacyBarOmitsNewFieldsOnRoundTrip() throws {
        let recordData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        let record = try DashboardDecoder.decodeRecord(from: recordData)
        let barWidget = try #require(
            record.document.sections
                .flatMap(\.rows)
                .flatMap(\.widgets)
                .first { $0.kind.knownType == .bar }
        )

        #expect(barWidget.orientation == nil)
        #expect(barWidget.barMode == nil)
        #expect(barWidget.categoryBy == nil)
        #expect(barWidget.seriesBy == nil)
        #expect(barWidget.effectiveBarOrientation == .horizontal)
        #expect(barWidget.effectiveBarMode == .ranked)
        #expect(!barWidget.effectiveBarMode.isMultiSeries)
        #expect(!barWidget.effectiveBarMode.isStacked)

        let synthesized = DashboardDocument(
            version: record.document.version,
            dashboard: record.document.dashboard,
            title: record.document.title,
            project: record.document.project,
            range: record.document.range,
            refresh: record.document.refresh,
            variables: record.document.variables,
            glance: record.document.glance,
            queries: record.document.queries,
            formulas: record.document.formulas,
            sections: record.document.sections,
            unknownFields: record.document.unknownFields
        )
        let reencoded = synthesized.rawJSON
        let reencodedText = try #require(String(data: reencoded, encoding: .utf8))
        #expect(!reencodedText.contains(#""orientation""#))
        #expect(!reencodedText.contains(#""bar_mode""#))
        #expect(!reencodedText.contains(#""category_by""#))
        #expect(!reencodedText.contains(#""series_by""#))
        let redecoded = try DashboardDecoder.decodeDocument(from: reencoded)
        #expect(redecoded.sections == record.document.sections)
        #expect(try DashboardDecoder.decodeDocument(from: record.document.rawJSON).rawJSON == record.document.rawJSON)
    }

    @Test("Fails closed on invalid, empty, padded, or null orientation and bar_mode")
    func rejectsMalformedOrientationAndBarMode() {
        let invalidSnippets: [(field: String, fragment: String)] = [
            ("orientation", #""orientation":"diagonal""#),
            ("orientation", #""orientation":"""#),
            ("orientation", #""orientation":"   ""#),
            ("orientation", #""orientation":" vertical ""#),
            ("orientation", #""orientation":null"#),
            ("orientation", #""orientation":1"#),
            ("bar_mode", #""bar_mode":"stacked_100""#),
            ("bar_mode", #""bar_mode":"""#),
            ("bar_mode", #""bar_mode":"   ""#),
            ("bar_mode", #""bar_mode":" grouped ""#),
            ("bar_mode", #""bar_mode":null"#),
            ("bar_mode", #""bar_mode":true"#),
        ]

        for entry in invalidSnippets {
            let json = widgetJSON(extraFields: entry.fragment)
            do {
                _ = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
                Issue.record("Expected decode failure for \(entry.fragment)")
            } catch let error as ObserveError {
                if case .decodingFailed(let message) = error {
                    #expect(message.contains(entry.field))
                } else {
                    Issue.record("Expected decodingFailed for \(entry.fragment), got \(error)")
                }
            } catch {
                Issue.record("Unexpected error type for \(entry.fragment): \(error)")
            }
        }
    }

    @Test("Fails closed on blank, null, or non-string category_by and series_by")
    func rejectsBlankOrInvalidCategoryAndSeriesKeys() {
        let invalidSnippets: [(field: String, fragment: String)] = [
            ("category_by", #""category_by":"""#),
            ("category_by", #""category_by":"   ""#),
            ("category_by", #""category_by":null"#),
            ("category_by", #""category_by":42"#),
            ("series_by", #""series_by":"""#),
            ("series_by", #""series_by":"\t\n""#),
            ("series_by", #""series_by":null"#),
            ("series_by", #""series_by":false"#),
        ]

        for entry in invalidSnippets {
            let json = widgetJSON(extraFields: entry.fragment)
            do {
                _ = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
                Issue.record("Expected decode failure for \(entry.fragment)")
            } catch let error as ObserveError {
                if case .decodingFailed(let message) = error {
                    #expect(message.contains(entry.field))
                } else {
                    Issue.record("Expected decodingFailed for \(entry.fragment), got \(error)")
                }
            } catch {
                Issue.record("Unexpected error type for \(entry.fragment): \(error)")
            }
        }
    }

    private func widgetJSON(extraFields: String) -> String {
        """
        {
          "version": 1,
          "dashboard": "bar-fail-test",
          "title": "Bar Fail Test",
          "sections": [
            {
              "id": "main",
              "title": "Main",
              "rows": [
                {
                  "height": "medium",
                  "widgets": [
                    {
                      "type": "bar",
                      "metric": "http.requests",
                      "group_by": ["service", "status_class"],
                      "agg": "sum",
                      \(extraFields)
                    }
                  ]
                }
              ]
            }
          ]
        }
        """
    }
}
