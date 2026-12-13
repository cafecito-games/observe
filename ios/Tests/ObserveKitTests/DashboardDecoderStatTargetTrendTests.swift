// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Decoder Stat Target & Historical Trends")
struct DashboardDecoderStatTargetTrendTests {
    @Test("Decodes stat target progress and historical trend fields")
    func decodesStatTargetAndTrends() throws {
        let record = try ObserveContractFixtures.dashboardRecordWithStatTargetAndTrends()
        let widgets = try #require(record.document.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 3)

        let legacy = widgets[0]
        #expect(legacy.compare == .previousWindow && legacy.compareOffset == nil)
        #expect(legacy.compareDisplay == nil && legacy.effectiveCompareDisplay == .both)
        #expect(legacy.trendPolarity == nil && legacy.target == nil && legacy.unknownFields.isEmpty)

        let signups = widgets[1]
        #expect(signups.compare == nil && signups.compareOffset == "24h")
        #expect(signups.compareDisplay == .both && signups.trendPolarity == .higherIsBetter)
        #expect(signups.target == 100 && signups.sparkline && signups.unknownFields.isEmpty)

        let latency = widgets[2]
        #expect(latency.compare == nil && latency.compareOffset == "168h")
        #expect(latency.compareDisplay == .relative && latency.trendPolarity == .lowerIsBetter)
        #expect(latency.target == nil && latency.unknownFields.isEmpty)
    }

    @Test("Round-trips stat target and trend fields through canonical JSON while omitting absent legacy options")
    func roundTripsStatTargetAndTrendsCanonicalJSON() throws {
        let document = try ObserveContractFixtures.dashboardRecordWithStatTargetAndTrends().document
        let synthesized = DashboardDocument(
            dashboard: document.dashboard,
            title: document.title,
            project: document.project,
            range: document.range,
            refresh: document.refresh,
            sections: document.sections
        )
        let canonicalObject = try JSONDecoder().decode(JSONValue.self, from: synthesized.rawJSON)
        let encodedWidgets =
            canonicalObject.objectValue?["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?
            .objectValue?["widgets"]?.arrayValue ?? []
        #expect(encodedWidgets.count == 3)
        #expect(encodedWidgets[0].objectValue?["target"] == nil)
        #expect(encodedWidgets[0].objectValue?["compare_offset"] == nil)
        #expect(encodedWidgets[0].objectValue?["compare_display"] == nil)
        #expect(encodedWidgets[0].objectValue?["trend_polarity"] == nil)
        #expect(encodedWidgets[1].objectValue?["compare_offset"] == .string("24h"))
        #expect(encodedWidgets[1].objectValue?["compare_display"] == .string("both"))
        #expect(encodedWidgets[1].objectValue?["trend_polarity"] == .string("higher_is_better"))
        #expect(encodedWidgets[1].objectValue?["target"] == .integer(100))

        let redecoded = try ObserveWireDecoder.decodeDashboardDocument(from: synthesized.rawJSON)
        #expect(redecoded.sections == document.sections)
        #expect(try ObserveWireDecoder.decodeDashboardDocument(from: document.rawJSON) == document)
    }

    @Test("Rejects invalid stat target, compare_offset, compare_display, and trend_polarity values fail-closed")
    func rejectsInvalidStatTargetAndTrendFields() {
        let invalidWidgets: [String] = [
            #"{"type": "stat", "metric": "users.signups", "target": 0}"#,
            #"{"type": "stat", "metric": "users.signups", "target": -5}"#,
            #"{"type": "stat", "metric": "users.signups", "target": null}"#,
            #"{"type": "stat", "metric": "users.signups", "target": "100"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": ""}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "   "}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": " 24h "}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "1d"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "0s"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "-24h"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "abc"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": null}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": 24}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "compare_display": ""}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "compare_display": "   "}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "compare_display": " both "}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "compare_display": null}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "compare_display": "percent"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "compare_display": 1}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "trend_polarity": ""}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "trend_polarity": "   "}"#,
            #"{"type": "stat", "metric": "m", "compare_offset": "24h", "trend_polarity": " lower_is_better "}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "trend_polarity": null}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "trend_polarity": "up_is_good"}"#,
            #"{"type": "stat", "metric": "users.signups", "compare_offset": "24h", "trend_polarity": true}"#,
        ]

        for widgetJSON in invalidWidgets {
            expectDecodingFailed(widgetJSON: widgetJSON)
        }
    }

    private func expectDecodingFailed(widgetJSON: String) {
        let docJSON = """
            {
              "version": 1,
              "dashboard": "test-board",
              "title": "Test Board",
              "sections": [{
                "id": "overview",
                "title": "Overview",
                "rows": [{"height": "compact", "widgets": [\(widgetJSON)]}]
              }]
            }
            """
        do {
            _ = try ObserveWireDecoder.decodeDashboardDocument(from: Data(docJSON.utf8))
            Issue.record("Expected ObserveError.decodingFailed for \(widgetJSON)")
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
