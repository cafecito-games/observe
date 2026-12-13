// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Funnel Decoding & Canonical JSON")
struct DashboardFunnelDecodingTests {
    @Test("Decodes funnel fixture with vertical and horizontal layouts and round-trips canonical JSON")
    func decodesFunnelFixtureAndRoundTrips() throws {
        let record = try ObserveContractFixtures.funnelDashboardRecord()
        #expect(record.name == "checkout-conversion")
        #expect(record.document.widgetCount == 2)

        let vertical = record.document.sections[0].rows[0].widgets[0]
        #expect(vertical.kind == .known(.funnel))
        #expect(vertical.title == "Checkout funnel")
        #expect(vertical.unit == "users")
        #expect(vertical.funnelLayout == .vertical)
        #expect(vertical.effectiveFunnelLayout == .vertical)
        #expect(vertical.steps.count == 3)
        #expect(vertical.steps[0].id == "cart")
        #expect(vertical.steps[0].label == "Cart viewed")
        #expect(vertical.steps[0].query == "checkout_cart")
        #expect(vertical.steps[0].formula == nil)
        #expect(vertical.steps[0].aggregation == nil)

        let horizontal = record.document.sections[0].rows[0].widgets[1]
        #expect(horizontal.kind == .known(.funnel))
        #expect(horizontal.funnelLayout == .horizontal)
        #expect(horizontal.effectiveFunnelLayout == .horizontal)
        #expect(horizontal.steps.count == 2)
        #expect(horizontal.steps[0].id == nil)
        #expect(horizontal.steps[1].formula == "paid_total")
        #expect(horizontal.steps[1].aggregation == .sum)

        let reparsed = try DashboardDecoder.decodeDocument(from: record.document.rawJSON)
        #expect(reparsed == record.document)
        #expect(reparsed.rawJSON == record.document.rawJSON)
    }

    @Test("Omitted funnel_layout defaults to vertical and preserves unknown fields at widget and step levels")
    func preservesUnknownFieldsAndDefaults() throws {
        let raw = """
            {
              "version": 1,
              "dashboard": "funnel-unknowns",
              "title": "Funnel Unknowns",
              "sections": [{
                "id": "overview",
                "title": "Overview",
                "rows": [{
                  "height": "medium",
                  "widgets": [{
                    "type": "funnel",
                    "future_widget_hint": "keep-widget",
                    "steps": [
                      {"id": "s1", "label": "Start", "query": "q1", "step_extra": 42},
                      {"label": "Finish", "query": "q2"}
                    ]
                  }]
                }]
              }]
            }
            """
        let document = try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
        let widget = document.sections[0].rows[0].widgets[0]
        #expect(widget.funnelLayout == nil)
        #expect(widget.effectiveFunnelLayout == .vertical)
        #expect(widget.unknownFields["future_widget_hint"] == .string("keep-widget"))
        #expect(widget.steps[0].unknownFields["step_extra"] == .integer(42))

        let canonicalText = try #require(String(bytes: document.rawJSON, encoding: .utf8))
        #expect(canonicalText.contains("\"future_widget_hint\":\"keep-widget\""))
        #expect(canonicalText.contains("\"step_extra\":42"))
        #expect(!canonicalText.contains("funnel_layout"))
    }

    @Test("Strict decoding rejects malformed funnel_layout and steps entries")
    func rejectsMalformedFunnelFields() {
        let malformedWidgets: [(name: String, body: String)] = [
            ("null funnel_layout", #""type":"funnel","funnel_layout":null"#),
            ("empty funnel_layout", #""type":"funnel","funnel_layout":"""#),
            ("padded funnel_layout", #""type":"funnel","funnel_layout":" vertical ""#),
            ("unknown funnel_layout", #""type":"funnel","funnel_layout":"diagonal""#),
            ("null steps", #""type":"funnel","steps":null"#),
            ("non-array steps", #""type":"funnel","steps":{}"#),
            ("null step element", #""type":"funnel","steps":[null]"#),
            ("missing step label", #""type":"funnel","steps":[{"query":"a"}]"#),
            ("blank step label", #""type":"funnel","steps":[{"label":"  ","query":"a"}]"#),
            ("null step id", #""type":"funnel","steps":[{"id":null,"label":"A","query":"a"}]"#),
            ("blank step id", #""type":"funnel","steps":[{"id":" ","label":"A","query":"a"}]"#),
            ("null step query", #""type":"funnel","steps":[{"label":"A","query":null}]"#),
            ("blank step query", #""type":"funnel","steps":[{"label":"A","query":""}]"#),
            ("null step formula", #""type":"funnel","steps":[{"label":"A","formula":null}]"#),
            ("null step agg", #""type":"funnel","steps":[{"label":"A","query":"a","agg":null}]"#),
            ("padded step agg", #""type":"funnel","steps":[{"label":"A","query":"a","agg":" sum "}]"#),
            ("invalid step agg", #""type":"funnel","steps":[{"label":"A","query":"a","agg":"median"}]"#),
        ]

        for testCase in malformedWidgets {
            let raw = """
                {
                  "version": 1,
                  "dashboard": "malformed-funnel",
                  "title": "Malformed",
                  "sections": [{
                    "id": "overview",
                    "title": "Overview",
                    "rows": [{
                      "height": "medium",
                      "widgets": [{\(testCase.body)}]
                    }]
                  }]
                }
                """
            #expect(throws: (any Error).self, "Expected decoding failure for \(testCase.name)") {
                _ = try DashboardDecoder.decodeDocument(from: Data(raw.utf8))
            }
        }
    }

    @Test("Validates funnel step ID pattern matching Go contract")
    func validatesStepIDPattern() {
        #expect(DashboardFunnelStep.isValidStepID("cart"))
        #expect(DashboardFunnelStep.isValidStepID("Stage_01-beta"))
        #expect(!DashboardFunnelStep.isValidStepID(""))
        #expect(!DashboardFunnelStep.isValidStepID("-leading"))
        #expect(!DashboardFunnelStep.isValidStepID("_leading"))
        #expect(!DashboardFunnelStep.isValidStepID("has space"))
        #expect(!DashboardFunnelStep.isValidStepID(String(repeating: "a", count: 65)))
    }
}
