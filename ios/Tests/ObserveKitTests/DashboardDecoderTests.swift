// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveTestKit
import Testing

@testable import ObserveKit

@Suite("Dashboard Lossless Decoder")
struct DashboardDecoderTests {
    @Test("Decodes complete version-1 dashboard header, variables, glance, queries, and formulas")
    func decodesCompleteBoardHeaderAndQueries() throws {
        let rawData = try ObserveContractFixtures.rawDashboardData(named: "record_complete_v1")
        let record = try ObserveWireDecoder.decodeDashboardRecord(
            from: rawData,
            expectedName: "checkout-health"
        )

        #expect(record.name == "checkout-health")
        #expect(record.revision == 3)
        #expect(record.updatedBy == "cli-admin")
        #expect(record.unknownFields.isEmpty)

        let document = record.document
        #expect(document.version == 1)
        #expect(document.dashboard == "checkout-health")
        #expect(document.title == "Checkout health")
        #expect(document.project == "checkout-api")
        #expect(document.range == "6h")
        #expect(document.refresh == "15s")
        #expect(document.variables.count == 2)
        #expect(document.variables[0].from == .dimension)
        #expect(document.variables[0].defaultValue == "checkout-api")
        #expect(document.variables[1].values == ["prod", "staging"])
        #expect(document.glance?.sections == ["overview"])
        #expect(document.glance?.dimAfter == "22:00")
        #expect(document.glance?.alertTakeover == .critical)
        #expect(document.queries.count == 3)
        #expect(document.queries["checkout_latency"]?.aggregation == .p99)
        #expect(document.queries["checkout_latency"]?.groupBy == ["service"])
        #expect(document.queries["checkout_latency"]?.top == 5)
        #expect(document.queries["errors"]?.source == .logs)
        #expect(document.queries["errors"]?.levels == [.warn, .error, .fatal])
        #expect(document.queries["errors"]?.search == "timeout OR declined")
        #expect(document.formulas == ["error_rate": "errors / total * 100"])
        #expect(document.sections.count == 2)
        #expect(!document.sections[0].collapsed)
        #expect(document.sections[1].collapsed)
        #expect(document.widgetCount == 18)
    }

    @Test("Decodes all 18 widget types, positional identities, thresholds, and canonical raw JSON")
    func decodesAllEighteenWidgetTypesAndPositions() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let document = record.document

        let allWidgets = document.sections.flatMap { section in
            section.rows.flatMap(\.widgets)
        }
        let decodedTypes = Set(allWidgets.compactMap(\.kind.knownType))
        let expectedLegacyTypes = Set(DashboardWidgetType.allCases).subtracting([.pie])
        #expect(decodedTypes == expectedLegacyTypes)

        let firstStat = document.sections[0].rows[0].widgets[0]
        #expect(firstStat.position == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0))
        #expect(firstStat.kind == .known(.stat))
        #expect(firstStat.span == 3)
        #expect(firstStat.compare == .previousWindow)
        #expect(firstStat.sparkline)
        #expect(firstStat.effectiveAggregationOrder == .before)
        #expect(firstStat.colourBy?.warnAbove == 600)
        #expect(firstStat.colourBy?.criticalAbove == 800)
        #expect(firstStat.colourBy?.warnBelow == 10.5)
        #expect(firstStat.colourBy?.criticalBelow == 2.5)

        let meterWidget = document.sections[0].rows[0].widgets[1]
        #expect(meterWidget.position == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1))
        #expect(meterWidget.effectiveAggregationOrder == .after)
        #expect(meterWidget.of == 5.0)

        let timeseriesWidget = document.sections[0].rows[1].widgets[0]
        #expect(timeseriesWidget.threshold?.op == .greaterThanOrEqual)
        #expect(timeseriesWidget.threshold?.value == 800)
        #expect(timeseriesWidget.threshold?.label == "SLO")

        let quantileBand = document.sections[0].rows[1].widgets[1]
        #expect(quantileBand.aggregations == [.p50, .p90, .p99])

        let boxPlot = document.sections[1].rows[1].widgets[2]
        #expect(boxPlot.position == DashboardWidgetPosition(sectionID: "deep-dive", rowIndex: 1, widgetIndex: 2))
        #expect(boxPlot.kind == .known(.boxPlot) && boxPlot.metric == "api.latency" && boxPlot.unit == "ms")
        #expect(boxPlot.whereFilters == ["env": "$env"] && boxPlot.groupBy == ["release"] && boxPlot.top == 5)

        let issueList = document.sections[1].rows[2].widgets[0]
        #expect(issueList.status == .unresolved)
        #expect(issueList.level == .error)
        #expect(issueList.orderBy == .events)
        #expect(issueList.limit == 10)

        let alertList = document.sections[1].rows[2].widgets[1]
        #expect(alertList.states == [.firing, .pending])

        let transactions = document.sections[1].rows[3].widgets[0]
        #expect(transactions.operation == "http.server")
        #expect(transactions.name == "POST /checkout")
        #expect(transactions.minimumDurationMilliseconds == 250.5)

        let noteWidget = document.sections[1].rows[3].widgets[1]
        #expect(noteWidget.position == DashboardWidgetPosition(sectionID: "deep-dive", rowIndex: 3, widgetIndex: 1))
        #expect(noteWidget.markdown?.contains("\n\n- Escalate") == true)

        let reparsedDocument = try ObserveWireDecoder.decodeDashboardDocument(from: record.rawDocumentJSON)
        #expect(reparsedDocument == document)
    }

    @Test("Decodes service_graph widget as known type and round-trips canonical JSON")
    func decodesServiceGraphWidgetAndCanonicalJSON() throws {
        let record = try ObserveContractFixtures.populatedDashboardRecord()
        let serviceGraphWidget = record.document.sections[1].rows[3].widgets[2]
        let expectedPosition = DashboardWidgetPosition(sectionID: "deep-dive", rowIndex: 3, widgetIndex: 2)
        #expect(serviceGraphWidget.position == expectedPosition && serviceGraphWidget.kind == .known(.serviceGraph))
        #expect(
            serviceGraphWidget.title == "Service dependencies" && serviceGraphWidget.range == "1h"
                && serviceGraphWidget.limit == 50
        )
        let canonicalWidget = try DashboardCanonicalJSON.encode([
            "type": .string("service_graph"), "title": .string("Service dependencies"),
            "range": .string("1h"), "limit": .integer(50),
        ])
        let reparsed = try JSONDecoder().decode([String: JSONValue].self, from: canonicalWidget)
        #expect(reparsed["type"] == .string("service_graph") && reparsed["limit"] == .integer(50))
    }

    @Test("Preserves unknown additive fields verbatim and applies default range and refresh")
    func preservesUnknownFieldsAndAppliesDefaults() throws {
        let rawData = try ObserveContractFixtures.rawDashboardData(named: "record_unknown_fields")
        let record = try ObserveWireDecoder.decodeDashboardRecord(from: rawData)

        #expect(record.unknownFields["future_record_etag"] == .string("sha256:abc123"))

        let document = record.document
        #expect(document.version == 2)
        #expect(document.range == DashboardDocument.defaultRange)
        #expect(document.refresh == DashboardDocument.defaultRefresh)
        #expect(
            document.unknownFields["future_board_badge"]
                == .object(["priority": .integer(1), "tier": .string("gold")])
        )
        #expect(document.variables[0].unknownFields["future_multi_select"] == .bool(true))
        #expect(document.glance?.unknownFields["future_rotation_seconds"] == .integer(45))
        #expect(document.queries["latency"]?.unknownFields["future_downsample"] == .string("lttb"))
        #expect(document.sections[0].unknownFields["future_icon"] == .string("bolt.fill"))
        #expect(document.sections[0].rows[0].unknownFields["future_sticky"] == .bool(true))

        let widget = document.sections[0].rows[0].widgets[0]
        #expect(widget.kind == .known(.stat))
        #expect(widget.unknownFields["future_sparkline_style"] == .string("area"))
        #expect(widget.unknownFields["future_annotations"] == .array([.string("deploys"), .string("incidents")]))
        #expect(widget.colourBy?.unknownFields["future_palette"] == .string("high_contrast"))
        #expect(widget.threshold?.unknownFields["future_dashed"] == .bool(true))

        let rawDocumentText = try #require(String(data: document.rawJSON, encoding: .utf8))
        #expect(rawDocumentText.contains("\"future_board_badge\""))
        #expect(rawDocumentText.contains("\"future_sparkline_style\":\"area\""))
        #expect(rawDocumentText.contains("\"future_palette\":\"high_contrast\""))
        #expect(rawDocumentText.contains("\"future_dashed\":true"))
        #expect(!rawDocumentText.contains("\"range\""))
        #expect(!rawDocumentText.contains("\"refresh\""))

        let redecoded = try ObserveWireDecoder.decodeDashboardDocument(from: document.rawJSON)
        #expect(redecoded == document)
    }

    @Test("Decodes unrecognized widget type as unsupported without failing known siblings")
    func decodesUnknownWidgetTypeWithoutFailingSiblings() throws {
        let rawData = try ObserveContractFixtures.rawDashboardData(named: "record_unknown_widget")
        let record = try ObserveWireDecoder.decodeDashboardRecord(from: rawData)
        let widgets = record.document.sections[0].rows[0].widgets

        #expect(widgets.count == 3)
        #expect(widgets[0].kind == .known(.stat))
        #expect(widgets[0].position == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 0))

        let unsupported = widgets[1]
        #expect(unsupported.position == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 1))
        #expect(unsupported.title == "Dependency map")
        #expect(unsupported.span == 6)
        #expect(unsupported.rawType == "service_topology")

        if case .unsupported(let widgetType, let rawObject) = unsupported.kind {
            #expect(widgetType == "service_topology")
            #expect(rawObject["layout_mode"] == .string("force_directed"))
            #expect(rawObject["edge_metric"] == .string("rpc.errors"))
            #expect(rawObject["max_hops"] == .integer(3))
        } else {
            Issue.record("Expected .unsupported widget kind")
        }

        #expect(widgets[2].kind == .known(.note))
        #expect(widgets[2].position == DashboardWidgetPosition(sectionID: "overview", rowIndex: 0, widgetIndex: 2))

        let rawDocumentText = try #require(String(data: record.rawDocumentJSON, encoding: .utf8))
        #expect(rawDocumentText.contains("\"service_topology\""))
        #expect(rawDocumentText.contains("\"layout_mode\":\"force_directed\""))
    }

    @Test("Unsupported widget ignores non-readable title and out-of-range span instead of failing board")
    func unsupportedWidgetToleratesUnreadableOptionalHeaderFields() throws {
        let json = #"""
            {
              "version": 3,
              "dashboard": "future-header",
              "title": "Future header",
              "sections": [
                {
                  "id": "main",
                  "title": "Main",
                  "rows": [
                    {
                      "height": "medium",
                      "widgets": [
                        {
                          "type": "custom_canvas_v3",
                          "title": {"localized": "Canvas"},
                          "span": 24,
                          "nodes": [1, 2, 3]
                        }
                      ]
                    }
                  ]
                }
              ]
            }
            """#

        let document = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
        let widget = try #require(document.sections.first?.rows.first?.widgets.first)
        #expect(widget.title == nil)
        #expect(widget.span == nil)
        if case .unsupported(let type, let rawObject) = widget.kind {
            #expect(type == "custom_canvas_v3")
            #expect(rawObject["span"] == .integer(24))
            #expect(rawObject["title"] == .object(["localized": .string("Canvas")]))
        } else {
            Issue.record("Expected .unsupported widget kind")
        }
    }

    @Test("Decodes dashboard summaries list including empty and populated fixtures")
    func decodesDashboardSummariesList() throws {
        let summaries = try ObserveContractFixtures.populatedDashboardSummaries()
        #expect(summaries.count == 2)
        #expect(summaries[0].name == "checkout-health")
        #expect(summaries[0].title == "Checkout health")
        #expect(summaries[0].project == "checkout-api")
        #expect(summaries[0].revision == 3)
        #expect(summaries[0].updatedBy == "cli-admin")
        #expect(summaries[0].widgetCount == 17)
        #expect(summaries[1].name == "minimal-board")
        #expect(summaries[1].project == nil)
        #expect(summaries[1].updatedBy.isEmpty)

        let empty = try ObserveContractFixtures.emptyDashboardSummaries()
        #expect(empty.isEmpty)
    }
}

extension DashboardDecoderTests {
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
}

extension DashboardDecoderTests {
    private static let meterStylesJSON = """
        {
          "version": 1,
          "dashboard": "meter-styles",
          "title": "Meter Styles",
          "sections": [
            {
              "id": "pool",
              "title": "Pool",
              "rows": [
                {
                  "height": "medium",
                  "widgets": [
                    {"type": "meter", "title": "Legacy", "metric": "db.pool", "of": 20},
                    {"type": "meter", "title": "Linear", "metric": "db.pool", "of": 20, "style": "linear"},
                    {"type": "meter", "title": "Radial", "metric": "db.pool", "of": 20, "style": "radial"}
                  ]
                }
              ]
            }
          ]
        }
        """

    @Test("Decodes meter style radial, linear, and omitted, and round-trips canonical JSON losslessly")
    func decodesAndRoundTripsMeterStyle() throws {
        let document = try ObserveWireDecoder.decodeDashboardDocument(from: Data(Self.meterStylesJSON.utf8))
        let widgets = try #require(document.sections.first?.rows.first?.widgets)
        #expect(widgets.count == 3)

        #expect(widgets[0].style == nil)
        #expect(widgets[0].effectiveMeterStyle == .linear)
        #expect(widgets[0].unknownFields.isEmpty)

        #expect(widgets[1].style == .linear)
        #expect(widgets[1].effectiveMeterStyle == .linear)
        #expect(widgets[1].unknownFields.isEmpty)

        #expect(widgets[2].style == .radial)
        #expect(widgets[2].effectiveMeterStyle == .radial)
        #expect(widgets[2].unknownFields.isEmpty)

        // Reconstruct a DashboardDocument without explicit rawJSON to exercise DashboardCanonicalJSON encoding.
        let synthesized = DashboardDocument(
            dashboard: document.dashboard,
            title: document.title,
            sections: document.sections
        )
        let canonicalObject = try JSONDecoder().decode(JSONValue.self, from: synthesized.rawJSON)
        let encodedWidgets =
            canonicalObject.objectValue?["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?
            .objectValue?["widgets"]?.arrayValue ?? []
        #expect(encodedWidgets.count == 3)
        #expect(encodedWidgets[0].objectValue?["style"] == nil)
        #expect(encodedWidgets[1].objectValue?["style"] == JSONValue.string("linear"))
        #expect(encodedWidgets[2].objectValue?["style"] == JSONValue.string("radial"))

        let redecoded = try ObserveWireDecoder.decodeDashboardDocument(from: synthesized.rawJSON)
        #expect(redecoded.sections == document.sections)
        #expect(try ObserveWireDecoder.decodeDashboardDocument(from: document.rawJSON) == document)
    }

    @Test("Decodes heatmap_mode distribution and group, and preserves omission on legacy heatmaps")
    func decodesHeatmapModeAndPreservesLegacyOmission() throws {
        let json = """
            {
              "version": 1,
              "dashboard": "latency-heatmaps",
              "title": "Latency Heatmaps",
              "sections": [{
                "id": "main",
                "title": "Main",
                "rows": [{
                  "height": "medium",
                  "widgets": [
                    {"type": "heatmap", "metric": "http.duration", "heatmap_mode": "distribution", "step": "1m"},
                    {"type": "heatmap", "metric": "http.duration", "heatmap_mode": "group"},
                    {"type": "heatmap", "metric": "http.duration"}
                  ]
                }]
              }]
            }
            """
        let document = try ObserveWireDecoder.decodeDashboardDocument(from: Data(json.utf8))
        let widgets = document.sections[0].rows[0].widgets
        #expect(widgets[0].heatmapMode == .distribution && widgets[0].effectiveHeatmapMode == .distribution)
        #expect(widgets[0].unknownFields.isEmpty)
        #expect(widgets[1].heatmapMode == .group && widgets[1].effectiveHeatmapMode == .group)
        #expect(widgets[2].heatmapMode == nil && widgets[2].effectiveHeatmapMode == .group)

        let legacyDocument = makeSingleHeatmapDocument(name: "legacy", heatmapMode: nil, step: nil)
        let legacyText = try #require(String(bytes: legacyDocument.rawJSON, encoding: .utf8))
        #expect(!legacyText.contains("heatmap_mode"))

        let distDocument = makeSingleHeatmapDocument(name: "dist", heatmapMode: .distribution, step: "1m")
        let roundTripped = try ObserveWireDecoder.decodeDashboardDocument(from: distDocument.rawJSON)
        #expect(roundTripped.sections[0].rows[0].widgets[0].heatmapMode == .distribution)
    }

    private func makeSingleHeatmapDocument(
        name: String,
        heatmapMode: DashboardHeatmapMode?,
        step: String?
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: name,
            title: name,
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: [
                        DashboardRow(
                            height: .medium,
                            widgets: [
                                DashboardWidget(
                                    position: DashboardWidgetPosition(sectionID: "main", rowIndex: 0, widgetIndex: 0),
                                    kind: .known(.heatmap),
                                    metric: "http.duration",
                                    heatmapMode: heatmapMode,
                                    step: step
                                )
                            ]
                        )
                    ]
                )
            ]
        )
    }
}
