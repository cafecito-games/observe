// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@Suite("Dashboard Diagram Decoder & Canonical JSON")
struct DashboardDiagramDecoderTests {
    @Test("Losslessly decodes and re-encodes static and bound diagram golden fixtures")
    func decodesAndReencodesGoldenFixtures() throws {
        for baseName in ["valid_diagram_static.golden", "valid_diagram_flowchart.golden"] {
            let rawData = try ObserveContractFixtures.rawDashboardData(named: baseName)
            let document = try DashboardDecoder.decodeDocument(from: rawData)
            let widget = try #require(document.sections.first?.rows.first?.widgets.first)
            #expect(widget.kind == .known(.diagram))
            #expect(widget.mermaid?.contains("flowchart LR\n") == true)

            if baseName == "valid_diagram_static.golden" {
                #expect(widget.bindings.isEmpty)
            } else {
                #expect(widget.bindings.count == 3)
                #expect(widget.bindings[0].target == "api")
                #expect(widget.bindings[0].query == "checkout_p99")
                #expect(widget.bindings[0].unit == "ms")
                #expect(widget.bindings[0].warnAbove == 300)
                #expect(widget.bindings[0].criticalAbove == 500)
                #expect(widget.bindings[0].colourThresholds?.warnAbove == 300)
                #expect(widget.bindings[1].formula == "error_rate")
                #expect(widget.bindings[2].target == "orders")
                #expect(widget.bindings[2].colourThresholds == nil)
            }

            let redecoded = try DashboardDecoder.decodeDocument(from: document.rawJSON)
            #expect(redecoded == document)
        }
    }

    @Test("Preserves mermaid whitespace verbatim and unknownFields on widget and bindings")
    func preservesVerbatimMermaidAndUnknownFields() throws {
        let json = """
            {
              "version": 1,
              "dashboard": "diagram-unknowns",
              "title": "Diagram Unknowns",
              "queries": {
                "checkout_p99": { "metric": "checkout.latency", "agg": "p99" }
              },
              "sections": [{
                "id": "s1",
                "title": "S1",
                "rows": [{
                  "height": "tall",
                  "widgets": [{
                    "type": "diagram",
                    "title": "Checkout",
                    "mermaid": "flowchart LR\\n    api[API] --> db[(DB)]\\n\\n",
                    "future_widget_flag": true,
                    "bindings": [{
                      "target": "api",
                      "query": "checkout_p99",
                      "unit": "ms",
                      "warn_above": 300,
                      "future_binding_hint": "spark"
                    }]
                  }]
                }]
              }]
            }
            """
        let document = try DashboardDecoder.decodeDocument(from: Data(json.utf8))
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        #expect(widget.mermaid == "flowchart LR\n    api[API] --> db[(DB)]\n\n")
        #expect(widget.unknownFields["future_widget_flag"] == .bool(true))
        #expect(widget.bindings.count == 1)
        #expect(widget.bindings[0].unknownFields["future_binding_hint"] == .string("spark"))

        let rebuilt = DashboardDocument(
            version: document.version,
            dashboard: document.dashboard,
            title: document.title,
            queries: document.queries,
            sections: document.sections
        )
        let reparsed = try DashboardDecoder.decodeDocument(from: rebuilt.rawJSON)
        let reparsedWidget = try #require(reparsed.sections.first?.rows.first?.widgets.first)
        #expect(reparsedWidget.mermaid == widget.mermaid)
        #expect(reparsedWidget.unknownFields["future_widget_flag"] == .bool(true))
        #expect(reparsedWidget.bindings[0].unknownFields["future_binding_hint"] == .string("spark"))
    }

    @Test("Fails closed on padded, empty, explicit-null, or invalid binding fields")
    func rejectsMalformedDiagramBindingFields() throws {
        func wrapBindings(_ bindingsJSON: String) -> String {
            """
            {
              "version": 1,
              "dashboard": "d",
              "title": "D",
              "sections": [{
                "id": "s",
                "title": "S",
                "rows": [{
                  "height": "tall",
                  "widgets": [{
                    "type": "diagram",
                    "mermaid": "flowchart LR\\n a --> b",
                    "bindings": \(bindingsJSON)
                  }]
                }]
              }]
            }
            """
        }
        let invalidPayloads: [String] = [
            wrapBindings(#"[{"target":"a","query":"q","agg":" p99 "}]"#),
            wrapBindings(#"[{"target":"a","query":"q","agg":null}]"#),
            wrapBindings(#"[{"target":"a","formula":"f","agg_order":""}]"#),
            wrapBindings(#"[{"target":"a","formula":"f","agg_order":null}]"#),
            wrapBindings(#"[{"target":" a ","query":"q"}]"#),
            wrapBindings(#"[{"target":"a","query":""}]"#),
            wrapBindings(#"[{"target":"a","query":null}]"#),
            wrapBindings(#"[{"target":"a","formula":null}]"#),
            wrapBindings(#"[{"target":"a","query":"q","warn_above":"high"}]"#),
            wrapBindings("null"),
        ]

        for payload in invalidPayloads {
            #expect(throws: ObserveError.self) {
                _ = try DashboardDecoder.decodeDocument(from: Data(payload.utf8))
            }
        }
    }

    @Test("Losslessly decodes and re-encodes static and bound state diagram golden fixtures")
    func decodesAndReencodesStateDiagramGoldenFixtures() throws {
        for baseName in ["valid_diagram_state_static.golden", "valid_diagram_state_bound.golden"] {
            let rawData = try ObserveContractFixtures.rawDashboardData(named: baseName)
            let document = try DashboardDecoder.decodeDocument(from: rawData)
            let widget = try #require(document.sections.first?.rows.first?.widgets.first)
            #expect(widget.kind == .known(.diagram))
            #expect(widget.mermaid?.contains("stateDiagram-v2\n") == true)

            if baseName == "valid_diagram_state_static.golden" {
                #expect(widget.bindings.isEmpty)
            } else {
                #expect(widget.bindings.count == 7)
                #expect(widget.bindings[0].target == "Matchmaking")
                #expect(widget.bindings[0].query == "matchmaking_players")
                #expect(widget.bindings[0].unit == "players")
                #expect(widget.bindings[0].warnAbove == 100)
                #expect(widget.bindings[0].criticalAbove == 250)
                #expect(widget.bindings[1].target == "Lobby->Matchmaking:queue")
                #expect(widget.bindings[2].target == "Lobby->Matchmaking:retry")
                #expect(widget.bindings[2].formula == "retry_ratio")
                #expect(widget.bindings[3].target == "Matchmaking->Playing:matched")
                #expect(widget.bindings[4].target == "Playing")
                #expect(widget.bindings[5].target == "InGame")
                #expect(widget.bindings[6].target == "Playing->Lobby:return")
            }

            let redecoded = try DashboardDecoder.decodeDocument(from: document.rawJSON)
            #expect(redecoded == document)
            let redecodedWidget = try #require(redecoded.sections.first?.rows.first?.widgets.first)
            #expect(redecodedWidget.mermaid == widget.mermaid)
        }
    }

    @Test("Losslessly decodes and re-encodes static and bound sequence diagram golden fixtures")
    func decodesAndReencodesSequenceGoldenFixtures() throws {
        for baseName in ["valid_diagram_sequence_static.golden", "valid_diagram_sequence_bound.golden"] {
            let rawData = try ObserveContractFixtures.rawDashboardData(named: baseName)
            let document = try DashboardDecoder.decodeDocument(from: rawData)
            let widget = try #require(document.sections.first?.rows.first?.widgets.first)
            #expect(widget.kind == .known(.diagram))
            #expect(widget.mermaid?.contains("sequenceDiagram\n") == true)

            if baseName == "valid_diagram_sequence_static.golden" {
                #expect(widget.bindings.isEmpty)
            } else {
                #expect(widget.mermaid?.contains("%% observe-id: lookup") == true)
                #expect(widget.bindings.count == 2)
                #expect(widget.bindings[0].target == "API")
                #expect(widget.bindings[0].query == "checkout_error_rate")
                #expect(widget.bindings[0].unit == "%")
                #expect(widget.bindings[0].warnAbove == 1)
                #expect(widget.bindings[0].criticalAbove == 5)
                #expect(widget.bindings[1].target == "lookup")
                #expect(widget.bindings[1].query == "orders_lookup_p95")
                #expect(widget.bindings[1].unit == "ms")
                #expect(widget.bindings[1].warnAbove == 200)
                #expect(widget.bindings[1].criticalAbove == 500)
            }

            let redecoded = try DashboardDecoder.decodeDocument(from: document.rawJSON)
            #expect(redecoded == document)
            let redecodedWidget = try #require(redecoded.sections.first?.rows.first?.widgets.first)
            #expect(redecodedWidget.mermaid == widget.mermaid)
        }
    }
}
