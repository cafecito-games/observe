// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Compare Mode, Duration Parser & Batch Formula Mapping")
struct DashboardCompareModeTests {
    @Test("DashboardDurationParser matches Go positive duration grammar strictly")
    func durationParserParity() {
        let valid: [(String, TimeInterval)] = [
            ("500ms", 0.5),
            ("10s", 10),
            ("1h", 3_600),
            ("24h", 86_400),
            ("168h", 604_800),
            ("1h30m", 5_400),
            ("1.5m", 90),
        ]
        for (raw, expected) in valid {
            #expect(DashboardDurationParser.parsePositiveDuration(raw) == expected, "raw=\(raw)")
        }

        let invalid = [
            "",
            "   ",
            "0s",
            "-1h",
            "7d",
            "1w",
            "yesterday",
            " 24h ",
            "24",
            "999999999999999999999h",
        ]
        for raw in invalid {
            #expect(DashboardDurationParser.parsePositiveDuration(raw) == nil, "expected nil for \(raw)")
        }
    }

    @Test("Decodes compare previous_window, explicit offset, and omitted with canonical JSON round-trip")
    func decodesAndRoundTripsCompareMode() throws {
        let json = """
            {
              "version": 1, "dashboard": "compare-test", "title": "Compare Test", "project": "api",
              "sections": [{
                "id": "overview", "title": "Overview",
                "rows": [{
                  "height": "medium",
                  "widgets": [
                    {"type": "timeseries", "metric": "http.latency", "agg": "p95", "compare": "previous_window"},
                    {"type": "timeseries", "metric": "http.requests", "agg": "rate", "compare": "168h"},
                    {"type": "timeseries", "metric": "cpu.usage", "agg": "avg"}
                  ]
                }]
              }]
            }
            """
        let decoded = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
        let widgets = try #require(decoded.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 3)
        #expect(widgets[0].compare == .previousWindow)
        #expect(widgets[0].compare?.explicitOffsetSeconds == nil)
        #expect(widgets[1].compare == .offset("168h"))
        #expect(widgets[1].compare?.explicitOffsetSeconds == 604_800)
        #expect(widgets[2].compare == nil)
        #expect(widgets.allSatisfy { $0.unknownFields.isEmpty })

        let reconstructed = DashboardDocument(
            version: decoded.version,
            dashboard: decoded.dashboard,
            title: decoded.title,
            project: decoded.project,
            range: decoded.range,
            refresh: decoded.refresh,
            sections: decoded.sections,
            rawJSON: nil
        )
        let rootValue = try JSONDecoder().decode(JSONValue.self, from: reconstructed.rawJSON)
        let encodedWidgets =
            rootValue.objectValue?["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?
            .objectValue?["widgets"]?.arrayValue
        #expect(encodedWidgets?.count == 3)
        #expect(encodedWidgets?[0].objectValue?["compare"] == .string("previous_window"))
        #expect(encodedWidgets?[1].objectValue?["compare"] == .string("168h"))
        #expect(encodedWidgets?[2].objectValue?["compare"] == nil)

        let reparsed = try ObserveWireDecoder.decodeDashboardDocument(from: reconstructed.rawJSON)
        #expect(reparsed.sections == decoded.sections)
        #expect(reparsed.dashboard == decoded.dashboard)
        #expect(reparsed.title == decoded.title)
        #expect(reparsed.project == decoded.project)
    }

    @Test("Decoder fails closed with ObserveError.decodingFailed on invalid compare values and types")
    func decoderRejectsInvalidCompareValuesFailClosed() {
        let invalidPayloads: [(label: String, rawJSON: String)] = [
            ("non-Go unit 7d", "\"7d\""),
            ("non-Go unit 1w", "\"1w\""),
            ("negative duration", "\"-1h\""),
            ("zero duration", "\"0s\""),
            ("keyword yesterday", "\"yesterday\""),
            ("padded offset", "\" 24h \""),
            ("padded previous_window", "\" previous_window \""),
            ("empty string", "\"\""),
            ("whitespace only", "\"   \""),
            ("explicit null", "null"),
            ("integer", "42"),
            ("boolean", "true"),
        ]

        for entry in invalidPayloads {
            let json = """
                {
                  "version": 1,
                  "dashboard": "bad-compare",
                  "title": "Bad Compare",
                  "sections": [{
                    "id": "main",
                    "title": "Main",
                    "rows": [{
                      "height": "medium",
                      "widgets": [{
                        "type": "timeseries",
                        "metric": "http.requests",
                        "agg": "rate",
                        "compare": \(entry.rawJSON)
                      }]
                    }]
                  }]
                }
                """
            do {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
                Issue.record("Expected decodingFailed for \(entry.label)")
            } catch let error as ObserveError {
                if case .decodingFailed(let message) = error {
                    #expect(message.contains("compare"), "message should name compare for \(entry.label)")
                } else {
                    Issue.record("Expected decodingFailed for \(entry.label), got \(error)")
                }
            } catch {
                Issue.record("Unexpected error for \(entry.label): \(error)")
            }
        }
    }

    @Test("DomainMapper rejects BatchMetricFormula with offset compare or compare on series output")
    func domainMapperRejectsUnsupportedBatchFormulaCompare() {
        let now = Date(timeIntervalSince1970: 1_765_200_000)
        let query = BatchMetricQuery(name: "a", metric: "http.requests")

        let scalarOffsetRequest = BatchMetricsRequest(
            timeRange: .last1Hour,
            queries: [query],
            formulas: [BatchMetricFormula(name: "f", expression: "a", output: .scalar, compare: .offset("24h"))]
        )
        do {
            _ = try DomainMapper.makeBatchMetricsRequestBody(scalarOffsetRequest, now: now)
            Issue.record("Expected mappingFailed for scalar formula with offset compare")
        } catch let error as ObserveError {
            if case .mappingFailed(let mappingError) = error {
                #expect(mappingError.field.contains("compare"))
            } else {
                Issue.record("Expected .mappingFailed, got \(error)")
            }
        } catch {
            Issue.record("Unexpected error: \(error)")
        }

        for compareMode in [DashboardCompareMode.previousWindow, .offset("24h")] {
            let seriesCompareRequest = BatchMetricsRequest(
                timeRange: .last1Hour,
                queries: [query],
                formulas: [BatchMetricFormula(name: "f", expression: "a", output: .series, compare: compareMode)]
            )
            do {
                _ = try DomainMapper.makeBatchMetricsRequestBody(seriesCompareRequest, now: now)
                Issue.record("Expected failure for series formula with compare=\(compareMode.rawValue)")
            } catch let error as ObserveError {
                guard case .badRequest(let statusCode, _) = error else {
                    Issue.record("Expected .badRequest, got \(error)")
                    continue
                }
                #expect(statusCode == 400)
            } catch {
                Issue.record("Unexpected error: \(error)")
            }
        }
    }
}
