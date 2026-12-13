// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Decoder Fail-Closed Contract")
struct DashboardDecoderFailureTests {
    @Test("Rejects identity mismatch between record name and document dashboard")
    func rejectsIdentityMismatch() throws {
        let mismatchData = try ObserveContractFixtures.rawDashboardData(named: "record_identity_mismatch")
        expectDecodingFailed {
            _ = try ObserveWireDecoder.decodeDashboardRecord(from: mismatchData)
        }

        let validData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        expectDecodingFailed {
            _ = try ObserveWireDecoder.decodeDashboardRecord(from: validData, expectedName: "different-name")
        }
        expectDecodingFailed {
            _ = try ObserveWireDecoder.decodeDashboardRecord(from: validData, expectedName: "checkout-health ")
        }
    }

    @Test("Rejects invalid heatmap_mode values with explicit field path")
    func rejectsInvalidHeatmapModeWithFieldPath() {
        let invalidWidgets: [String] = [
            #"{"type": "heatmap", "heatmap_mode": "density"}"#,
            #"{"type": "heatmap", "heatmap_mode": 42}"#,
            #"{"type": "heatmap", "heatmap_mode": ""}"#,
            #"{"type": "heatmap", "heatmap_mode": "   "}"#,
            #"{"type": "heatmap", "heatmap_mode": " distribution "}"#,
            #"{"type": "heatmap", "heatmap_mode": "group "}"#,
            #"{"type": "heatmap", "heatmap_mode": null}"#,
        ]
        for widgetJSON in invalidWidgets {
            let payload = wrapSingleWidget(widgetJSON)
            do {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(payload.utf8))
                Issue.record("Expected decodingFailed for invalid heatmap_mode: \(widgetJSON)")
            } catch ObserveError.decodingFailed(let message) {
                #expect(message.contains("heatmap_mode"))
            } catch {
                Issue.record("Unexpected error: \(error)")
            }
        }
    }

    @Test("Rejects surrounding whitespace on record name, document dashboard, section id, and variable name")
    func rejectsWhitespacePaddedIdentifiers() {
        let whitespaceRecords: [String] = [
            """
            {
              "name": "checkout-health ",
              "revision": 1,
              "created_at": "2026-12-08T10:00:00Z",
              "updated_at": "2026-12-09T10:00:00Z",
              "updated_by": "cli",
              "document": {
                "version": 1,
                "dashboard": "checkout-health",
                "title": "Checkout",
                "sections": []
              }
            }
            """,
            """
            {
              "name": "checkout-health",
              "revision": 1,
              "created_at": "2026-12-08T10:00:00Z",
              "updated_at": "2026-12-09T10:00:00Z",
              "updated_by": "cli",
              "document": {
                "version": 1,
                "dashboard": " checkout-health",
                "title": "Checkout",
                "sections": []
              }
            }
            """,
        ]

        for payload in whitespaceRecords {
            expectDecodingFailed {
                _ = try ObserveWireDecoder.decodeDashboardRecord(from: Data(payload.utf8))
            }
        }

        let whitespaceDocuments: [String] = [
            #"{"version": 1, "dashboard": "a", "title": "A", "variables": [{"name": " env "}], "sections": []}"#,
            #"{"version": 1, "dashboard": "a", "title": "A", "sections": [{"id": "s1 ", "title": "S1", "rows": []}]}"#,
            #"{"version": 1, "dashboard": "a", "title": "A", "formulas": {" err ": "a / b"}, "sections": []}"#,
        ]

        for payload in whitespaceDocuments {
            expectDecodingFailed {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(payload.utf8))
            }
        }
    }

    @Test("Rejects malformed root, top-level, section, and row fields")
    func rejectsMalformedStructurePayloads() throws {
        let malformedFixture = try ObserveContractFixtures.rawDashboardData(named: "record_malformed_known_field")
        expectDecodingFailed {
            _ = try ObserveWireDecoder.decodeDashboardRecord(from: malformedFixture)
        }

        let payloads: [String] = [
            "",
            "   ",
            "[]",
            "\"just a string\"",
            "{not-json",
            #"{"version": 0, "dashboard": "a", "title": "A", "sections": []}"#,
            #"{"version": 1.5, "dashboard": "a", "title": "A", "sections": []}"#,
            #"{"version": 1, "dashboard": "", "title": "A", "sections": []}"#,
            #"{"version": 1, "dashboard": "a", "title": "   ", "sections": []}"#,
            #"{"version": 1, "dashboard": "a", "title": "A"}"#,
            #"{"version": 1, "dashboard": "a", "title": "A", "range": "   ", "sections": []}"#,
            #"{"version": 1, "dashboard": "a", "title": "A", "refresh": 30, "sections": []}"#,
            """
            {
              "version": 1,
              "dashboard": "a",
              "title": "A",
              "sections": [
                {"id": "s1", "title": "S1", "rows": []},
                {"id": "s1", "title": "Dup", "rows": []}
              ]
            }
            """,
            """
            {
              "version": 1,
              "dashboard": "a",
              "title": "A",
              "sections": [{"id": "s1", "title": "S1", "rows": [{"height": "gigantic", "widgets": []}]}]
            }
            """,
        ]

        for payload in payloads {
            expectDecodingFailed {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(payload.utf8))
            }
        }
    }

    @Test("Rejects malformed known widget fields, enums, ranges, and types")
    func rejectsMalformedKnownWidgetFields() {
        let invalidWidgets: [String] = [
            #"{"type": "stat", "span": 13}"#,
            #"{"type": "stat", "span": 0}"#,
            #"{"type": "stat", "span": 4.5}"#,
            #"{"type": "meter", "of": 0}"#,
            #"{"type": "meter", "of": -2}"#,
            #"{"type": "meter", "of": 20, "style": "donut"}"#,
            #"{"type": "meter", "of": 20, "style": 42}"#,
            #"{"type": "meter", "of": 20, "style": ""}"#,
            #"{"type": "meter", "of": 20, "style": "   "}"#,
            #"{"type": "meter", "of": 20, "style": " radial "}"#,
            #"{"type": "meter", "of": 20, "style": null}"#,
            #"{"type": "transactions", "min_ms": -1}"#,
            #"{"type": "issue_list", "limit": -5}"#,
            #"{"type": "stat", "sparkline": "true"}"#,
            #"{"type": "timeseries", "threshold": {"op": "invalid", "value": 10}}"#,
            #"{"type": "timeseries", "threshold": {"op": ">"}}"#,
            #"{"type": "alert_list", "states": ["unknown_state"]}"#,
            #"{"type": "log_volume", "levels": ["verbose"]}"#,
            #"{"title": "missing type"}"#,
        ]

        for widgetJSON in invalidWidgets {
            let documentJSON = wrapSingleWidget(widgetJSON)
            expectDecodingFailed {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(documentJSON.utf8))
            }
        }
    }

    @Test("Rejects non-finite numeric values in wire JSON and canonical serialization")
    func rejectsNonFiniteNumbers() {
        let nonFiniteWidgets: [String] = [
            #"{"type": "stat", "colour_by": {"warn_above": NaN}}"#,
            #"{"type": "stat", "colour_by": {"warn_above": Infinity}}"#,
            #"{"type": "stat", "colour_by": {"warn_above": 1e309}}"#,
            #"{"type": "stat", "colour_by": {"warn_below": -1e309}}"#,
        ]

        for widgetJSON in nonFiniteWidgets {
            let documentJSON = wrapSingleWidget(widgetJSON)
            expectDecodingFailed {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(documentJSON.utf8))
            }
        }

        expectDecodingFailed {
            _ = try DashboardCanonicalJSON.encode(["bad": .double(.nan)])
        }
        expectDecodingFailed {
            _ = try DashboardCanonicalJSON.encode(["bad": .double(.infinity)])
        }
        expectDecodingFailed {
            _ = try DashboardCanonicalJSON.encode(["nested": .array([.double(-.infinity)])])
        }
    }

    @Test("Rejects oversized dashboard payloads before decoding")
    func rejectsOversizedPayload() throws {
        let validData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        expectDecodingFailed {
            _ = try ObserveWireDecoder.decodeDashboardRecord(
                from: validData,
                maxBytes: validData.count - 1
            )
        }
        expectDecodingFailed {
            _ = try ObserveWireDecoder.decodeDashboardDocument(
                from: validData,
                maxBytes: 0
            )
        }
    }

    @Test("Rejects invalid histogram_mode enum values and wrong types fail-closed")
    func rejectsInvalidHistogramModeValues() {
        let invalidWidgets = [
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": "density"}"#,
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": "CDF"}"#,
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": " cdf "}"#,
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": ""}"#,
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": null}"#,
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": 123}"#,
            #"{"type": "histogram", "metric": "api.latency_ms", "histogram_mode": true}"#,
        ]

        for widgetJSON in invalidWidgets {
            let payload = wrapSingleWidget(widgetJSON)
            do {
                _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(payload.utf8))
                Issue.record("Expected decoding failure for \(widgetJSON)")
            } catch let error as ObserveError {
                guard case .decodingFailed(let message) = error else {
                    Issue.record("Expected decodingFailed, got \(error)")
                    continue
                }
                #expect(message.contains("histogram_mode"), "Error must cite histogram_mode: \(message)")
            } catch {
                Issue.record("Expected ObserveError.decodingFailed, got \(error)")
            }
        }
    }

    private func wrapSingleWidget(_ widgetJSON: String) -> String {
        """
        {
          "version": 1,
          "dashboard": "test-board",
          "title": "Test Board",
          "sections": [
            {
              "id": "overview",
              "title": "Overview",
              "rows": [
                {
                  "height": "compact",
                  "widgets": [\(widgetJSON)]
                }
              ]
            }
          ]
        }
        """
    }

    private func expectDecodingFailed(_ operation: () throws -> Void) {
        do {
            try operation()
            Issue.record("Expected ObserveError.decodingFailed to be thrown")
        } catch let error as ObserveError {
            guard case .decodingFailed = error else {
                Issue.record("Expected ObserveError.decodingFailed, got \(error)")
                return
            }
        } catch {
            Issue.record("Expected ObserveError.decodingFailed, got \(error)")
        }
    }
}
