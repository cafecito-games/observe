// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Shared CLI & iOS YAML/JSON Semantic Round-Trip")
struct DashboardYAMLRoundTripTests {
    @Test("Bundled iOS YAML/JSON round-trip fixtures are byte-identical to CLI testdata")
    func bundledFixturesMatchCLITestdataByteForByte() throws {
        let repoRootURL = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
            .deletingLastPathComponent()
        let cliTestdataURL = repoRootURL.appendingPathComponent("cli/internal/dashboardspec/testdata")

        for name in ObserveContractFixtures.dashboardYAMLRoundTripFixtureNames {
            let bundledYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: name)
            let cliYAML = try String(
                contentsOf: cliTestdataURL.appendingPathComponent("\(name).yaml"),
                encoding: .utf8
            )
            #expect(bundledYAML == cliYAML, "YAML fixture '\(name)' drifted from cli/internal/dashboardspec/testdata")

            let bundledJSON = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: name)
            let cliJSON = try Data(contentsOf: cliTestdataURL.appendingPathComponent("\(name).golden.json"))
            #expect(
                bundledJSON == cliJSON,
                "Golden JSON fixture '\(name)' drifted from cli/internal/dashboardspec/testdata"
            )
        }
    }

    @Test("Shared fixtures round-trip YAML -> canonical JSON -> YAML -> identical JSON including all 16 widgets")
    func sharedFixturesSemanticRoundTrip() throws {
        for name in ObserveContractFixtures.dashboardYAMLRoundTripFixtureNames {
            let yamlText = try ObserveContractFixtures.rawDashboardYAMLFixture(named: name)
            let goldenJSONData = try ObserveContractFixtures.rawDashboardGoldenJSONFixture(named: name)

            let goldenValue = try JSONDecoder().decode(JSONValue.self, from: goldenJSONData)
            guard case .object(let goldenObject) = goldenValue else {
                Issue.record("Golden fixture '\(name)' is not a JSON object.")
                continue
            }
            let expectedCanonicalJSON = try DashboardCanonicalCompiler.encodeCanonicalJSON(goldenObject)

            // 1. YAML -> canonical JSON matches CLI golden JSON semantically and canonically.
            let parsedObject = try DashboardYAMLCodec.parseToJSONObject(yamlText)
            #expect(JSONValue.object(parsedObject) == goldenValue, "Parsed YAML mismatch for '\(name)'")
            let parsedCanonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(yamlText)
            #expect(parsedCanonicalJSON == expectedCanonicalJSON, "Canonical JSON mismatch for '\(name)'")

            // 2. JSON -> YAML -> JSON produces identical canonical JSON and deterministic YAML.
            let projectedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: expectedCanonicalJSON)
            let projectedAgain = try DashboardYAMLCodec.emitYAML(fromJSONData: expectedCanonicalJSON)
            #expect(projectedYAML == projectedAgain, "YAML projection is not deterministic for '\(name)'")
            #expect(projectedYAML.hasSuffix("\n"))
            #expect(!projectedYAML.contains("!!"))

            let reparsedCanonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(projectedYAML)
            #expect(reparsedCanonicalJSON == expectedCanonicalJSON, "Round-trip JSON mismatch for '\(name)'")
        }
    }

    @Test("Legacy CLI fixture plus service_graph round-trip YAML/JSON losslessly and preserve unknown fields")
    @MainActor
    func losslessEditSessionPreservesAllWidgetsAndUnknownFields() throws {
        // Legacy 16 widget types from CLI valid_all_widgets.yaml (kept byte-identical to CLI testdata).
        let allWidgetsYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "valid_all_widgets")
        let allWidgetsJSON = try DashboardYAMLCodec.parseToCanonicalJSON(allWidgetsYAML)
        let allWidgetsSession = try DashboardEditSession(rawJSON: allWidgetsJSON, origin: .newBoard)

        var seenTypes = collectKnownWidgetTypes(in: allWidgetsSession.lastCompiledSnapshot.document)
        let expectedLegacyTypes = Set(DashboardWidgetType.allCases).subtracting([
            .pie, .calendarHeatmap, .statusGrid, .boxPlot, .funnel, .geoMap, .serviceGraph, .diagram, .stateTimeline,
            .treemap, .scatter, .table,
        ])
        #expect(seenTypes == expectedLegacyTypes)
        #expect(seenTypes.count == 16)

        // Service graph widget round-trips through YAML -> canonical JSON -> edit session -> YAML -> identical JSON.
        let serviceGraphJSON = try DashboardYAMLCodec.parseToCanonicalJSON(Self.serviceGraphRoundTripYAML)
        let serviceGraphSession = try DashboardEditSession(rawJSON: serviceGraphJSON, origin: .newBoard)
        let emittedYAML = try DashboardYAMLCodec.emitYAML(
            fromJSONData: serviceGraphSession.lastCompiledSnapshot.canonicalJSON
        )
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == serviceGraphJSON)
        seenTypes.formUnion(collectKnownWidgetTypes(in: serviceGraphSession.lastCompiledSnapshot.document))
        #expect(
            seenTypes
                == Set(DashboardWidgetType.allCases).subtracting([
                    .pie, .calendarHeatmap, .statusGrid, .boxPlot, .funnel, .geoMap, .diagram, .stateTimeline, .treemap,
                    .scatter, .table,
                ])
        )
        #expect(seenTypes.count == 17)

        // Unknown additive fields and future widget type from valid_unknown_fields.yaml.
        let unknownYAML = try ObserveContractFixtures.rawDashboardYAMLFixture(named: "valid_unknown_fields")
        let unknownJSON = try DashboardYAMLCodec.parseToCanonicalJSON(unknownYAML)
        let unknownSession = try DashboardEditSession(rawJSON: unknownJSON, origin: .newBoard)
        #expect(unknownSession.lastCompiledSnapshot.canonicalJSON == unknownJSON)

        try unknownSession.setTitle("Updated forward-compatible board")
        let updatedYAML = try DashboardYAMLCodec.emitYAML(
            fromJSONData: unknownSession.lastCompiledSnapshot.canonicalJSON
        )
        let reparsed = try DashboardYAMLCodec.parseToJSONObject(updatedYAML)
        #expect(reparsed["title"] == .string("Updated forward-compatible board"))
        #expect(reparsed["future_board_flag"] == .bool(true))
        #expect(reparsed["future_metadata"]?.objectValue?["owner"] == .string("platform"))

        let secondWidget =
            reparsed["sections"]?.arrayValue?.first?.objectValue?["rows"]?.arrayValue?.first?.objectValue?["widgets"]?
            .arrayValue?[1].objectValue
        #expect(secondWidget?["type"] == .string("future_flamegraph"))
        #expect(secondWidget?["future_options"]?.objectValue?["palette"] == .string("true"))
        #expect(secondWidget?["future_options"]?.objectValue?["note"] == .string("2026-12-09"))
    }

    private static let boxPlotRoundTripYAML = """
        version: 1
        dashboard: release-latency-spread
        title: Release latency spread
        project: checkout-api
        range: 6h
        variables:
          - name: env
            values: [prod, staging]
            default: prod
        queries:
          latency_raw:
            metric: api.latency
            where:
              env: $env
            group_by: [release]
            top: 5
        sections:
          - id: latency
            title: Latency spread
            rows:
              - height: medium
                widgets:
                  - type: box_plot
                    title: Release comparison
                    span: 6
                    project: checkout-api
                    range: 1h
                    query: latency_raw
                    unit: ms
                  - type: box_plot
                    title: Inline latency spread
                    span: 6
                    source: metrics
                    metric: api.latency
                    where:
                      env: $env
                    group_by: [release, region]
                    top: 8
                    unit: ms
                    future_whiskers: tukey
        """

    @Test("Box plot YAML round-trips deterministically through canonical JSON and preserves all options")
    @MainActor
    func boxPlotYAMLCanonicalJSONRoundTrip() throws {
        let canonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(Self.boxPlotRoundTripYAML)
        let emittedYAML = try DashboardYAMLCodec.emitYAML(fromJSONData: canonicalJSON)
        let emittedAgain = try DashboardYAMLCodec.emitYAML(fromJSONData: canonicalJSON)
        #expect(emittedYAML == emittedAgain)
        #expect(try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML) == canonicalJSON)

        let session = try DashboardEditSession(rawJSON: canonicalJSON, origin: .newBoard)
        let widgets = session.lastCompiledSnapshot.document.sections[0].rows[0].widgets
        #expect(widgets.count == 2)
        #expect(widgets[0].kind == .known(.boxPlot) && widgets[0].query == "latency_raw")
        #expect(widgets[0].project == "checkout-api" && widgets[0].range == "1h" && widgets[0].unit == "ms")

        #expect(widgets[1].kind == .known(.boxPlot) && widgets[1].source == .metrics)
        #expect(widgets[1].metric == "api.latency" && widgets[1].whereFilters == ["env": "$env"])
        #expect(widgets[1].groupBy == ["release", "region"] && widgets[1].top == 8 && widgets[1].unit == "ms")
        #expect(widgets[1].unknownFields["future_whiskers"] == .string("tukey"))
    }

    private func collectKnownWidgetTypes(in document: DashboardDocument) -> Set<DashboardWidgetType> {
        Set(document.sections.flatMap(\.rows).flatMap(\.widgets).compactMap(\.kind.knownType))
    }

    private static let serviceGraphRoundTripYAML = """
        version: 1
        dashboard: service-deps-board
        title: Service dependencies
        project: checkout-api
        sections:
          - id: topology
            title: Topology
            rows:
              - height: tall
                widgets:
                  - type: service_graph
                    title: Service dependencies
                    span: 12
                    project: checkout-api
                    range: 1h
                    limit: 50
        """
}

extension DashboardYAMLRoundTripTests {
    @Test("YAML <-> draft <-> canonical JSON round-trips histogram_mode: cdf and toggles bars <-> cdf losslessly")
    @MainActor
    func histogramModeYAMLDraftCanonicalRoundTrip() throws {
        let cdfYAML = """
            version: 1
            dashboard: latency-cdf
            title: Latency CDF
            sections:
              - id: latency
                title: Latency
                rows:
                  - height: medium
                    widgets:
                      - type: histogram
                        title: Request duration CDF
                        metric: http.request.duration_ms
                        group_by:
                          - service
                        unit: ms
                        histogram_mode: cdf
            """

        let canonicalJSON = try DashboardYAMLCodec.parseToCanonicalJSON(cdfYAML)
        let session = try DashboardEditSession(rawJSON: canonicalJSON, origin: .newBoard)
        let widget = try #require(session.draft.sections.first?.rows.first?.widgets.first)
        #expect(widget.histogramMode == .cdf)
        #expect(widget.effectiveHistogramMode == .cdf)

        let emittedYAML = try DashboardYAMLCodec.emitYAML(
            fromJSONData: session.lastCompiledSnapshot.canonicalJSON
        )
        #expect(emittedYAML.contains("histogram_mode: cdf"))
        let reparsedJSON = try DashboardYAMLCodec.parseToCanonicalJSON(emittedYAML)
        #expect(reparsedJSON == canonicalJSON)

        try session.updateWidget(id: widget.id) { $0.setHistogramMode(.bars) }
        #expect(session.widget(id: widget.id)?.histogramMode == .bars)
        let barsYAML = try DashboardYAMLCodec.emitYAML(
            fromJSONData: session.lastCompiledSnapshot.canonicalJSON
        )
        #expect(barsYAML.contains("histogram_mode: bars"))

        try session.updateWidget(id: widget.id) { $0.setHistogramMode(nil) }
        #expect(session.widget(id: widget.id)?.histogramMode == nil)
        #expect(session.widget(id: widget.id)?.effectiveHistogramMode == .bars)
        let omittedYAML = try DashboardYAMLCodec.emitYAML(
            fromJSONData: session.lastCompiledSnapshot.canonicalJSON
        )
        #expect(!omittedYAML.contains("histogram_mode"))
    }
}
