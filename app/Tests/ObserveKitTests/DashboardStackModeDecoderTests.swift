// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Stack Mode Decoding & Canonical JSON")
struct DashboardStackModeDecoderTests {
    @Test("Decodes stacked_area stack_mode percent, absolute, and omitted with canonical JSON round-trip")
    func decodesAndRoundTripsStackMode() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithNormalizedStackedArea()
        let widgets = try #require(record.document.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 3)

        #expect(widgets[0].stackMode == .percent && widgets[0].effectiveStackMode == .percent)
        #expect(widgets[1].stackMode == .absolute && widgets[1].effectiveStackMode == .absolute)
        #expect(widgets[2].stackMode == nil && widgets[2].effectiveStackMode == .absolute)
        let allKnown = widgets.allSatisfy { $0.unknownFields.isEmpty }
        #expect(allKnown)

        let reconstructed = DashboardDocument(
            version: record.document.version,
            dashboard: record.document.dashboard,
            title: record.document.title,
            project: record.document.project,
            range: record.document.range,
            refresh: record.document.refresh,
            sections: record.document.sections,
            rawJSON: nil
        )
        let decodedJSON = try JSONDecoder().decode(JSONValue.self, from: reconstructed.rawJSON)
        let encodedWidgets =
            decodedJSON.objectValue?["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?
            .objectValue?["widgets"]?.arrayValue
        #expect(encodedWidgets?.count == 3)
        #expect(encodedWidgets?[0].objectValue?["stack_mode"] == JSONValue.string("percent"))
        #expect(encodedWidgets?[1].objectValue?["stack_mode"] == JSONValue.string("absolute"))
        #expect(encodedWidgets?[2].objectValue?["stack_mode"] == nil)

        let roundTripped = try ObserveWireDecoder.decodeDashboardDocument(from: reconstructed.rawJSON)
        #expect(roundTripped == record.document)
    }

    @Test("Rejects invalid stack_mode enum or type fail-closed with field path")
    func rejectsInvalidStackModeFailClosed() {
        let payloads: [(label: String, rawValue: String)] = [
            ("unknown enum", "\"fraction\""),
            ("empty string", "\"\""),
            ("whitespace only", "\"   \""),
            ("padded percent", "\" percent \""),
            ("null", "null"),
            ("boolean", "true"),
            ("integer", "100"),
        ]
        for entry in payloads {
            let json = """
                {
                  "version": 1, "dashboard": "bad-stack-mode", "title": "Bad Stack Mode",
                  "sections": [{
                    "id": "main", "title": "Main",
                    "rows": [{
                      "height": "medium",
                      "widgets": [{
                        "type": "stacked_area", "metric": "http.requests",
                        "agg": "rate", "stack_mode": \(entry.rawValue)
                      }]
                    }]
                  }]
                }
                """
            do {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
                Issue.record("Expected decoding failure for \(entry.label)")
            } catch let error as ObserveError {
                if case .decodingFailed(let message) = error {
                    #expect(message.contains("stack_mode"))
                } else {
                    Issue.record("Expected decodingFailed for \(entry.label), got \(error)")
                }
            } catch {
                Issue.record("Unexpected error for \(entry.label): \(error)")
            }
        }
    }
}
