// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import Testing

@testable import ObserveKit

@Suite("Dashboard Histogram Mode Lossless Codec")
struct DashboardHistogramModeDecodingTests {
    @Test("Decodes and canonically round-trips histogram_mode values and omitted default")
    func decodesAndRoundTripsHistogramMode() throws {
        let json = #"""
            {
              "version": 1,
              "dashboard": "hist-modes",
              "title": "Histogram Modes",
              "sections": [
                {
                  "id": "overview",
                  "title": "Overview",
                  "rows": [
                    {
                      "height": "medium",
                      "widgets": [
                        {"type": "histogram", "metric": "api.latency_ms"},
                        {"type": "histogram", "metric": "api.latency_ms", "histogram_mode": "bars"},
                        {"type": "histogram", "metric": "api.latency_ms", "histogram_mode": "cdf"}
                      ]
                    }
                  ]
                }
              ]
            }
            """#

        let document = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
        let widgets = try #require(document.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 3)

        #expect(widgets[0].histogramMode == nil)
        #expect(widgets[0].effectiveHistogramMode == .bars)
        #expect(widgets[0].unknownFields.isEmpty)
        #expect(widgets[1].histogramMode == .bars)
        #expect(widgets[1].effectiveHistogramMode == .bars)
        #expect(widgets[2].histogramMode == .cdf)
        #expect(widgets[2].effectiveHistogramMode == .cdf)

        let reparsedFromWire = try ObserveWireDecoder.decodeDashboardDocument(from: document.rawJSON)
        #expect(reparsedFromWire == document)

        let synthesized = DashboardDocument(
            version: document.version,
            dashboard: document.dashboard,
            title: document.title,
            sections: document.sections
        )
        let reparsedFromSynthesized = try ObserveWireDecoder.decodeDashboardDocument(from: synthesized.rawJSON)
        #expect(reparsedFromSynthesized == synthesized)
        #expect(reparsedFromSynthesized.sections == document.sections)

        let canonicalText = try #require(String(bytes: synthesized.rawJSON, encoding: .utf8))
        #expect(canonicalText.contains(#""histogram_mode":"bars""#))
        #expect(canonicalText.contains(#""histogram_mode":"cdf""#))
    }

    @Test("Rejects invalid histogram_mode enum values, whitespace, null, and wrong types fail-closed")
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
}
