// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import Testing

@testable import ObserveFeatures

private enum GeoMapTestFixtures {
    static let t0 = Date(timeIntervalSince1970: 1_712_000_000)
    static let t1 = Date(timeIntervalSince1970: 1_712_003_600)

    static func makeWidget(
        metric: String? = "http.server.duration",
        query: String? = nil,
        formula: String? = nil,
        groupBy: [String] = ["country"],
        aggregation: MetricAggregation? = .p95,
        unit: String? = "ms",
        top: Int? = nil,
        mapScope: DashboardGeoMapScope? = nil,
        regionDimension: String? = nil,
        colourBy: DashboardColourThresholds? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "geo", rowIndex: 0, widgetIndex: 0),
            kind: .known(.geoMap),
            title: "Geo Latency",
            query: query,
            formula: formula,
            metric: metric,
            whereFilters: ["env": "prod"],
            groupBy: groupBy,
            top: top,
            aggregation: aggregation,
            unit: unit,
            colourBy: colourBy,
            mapScope: mapScope,
            regionDimension: regionDimension
        )
    }

    static func makeDocument(
        widget: DashboardWidget,
        queries: [String: DashboardNamedQuery] = [:]
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: "geo-test",
            title: "Geo Test",
            project: "edge-api",
            range: "1h",
            queries: queries,
            sections: [
                DashboardSection(
                    id: "geo",
                    title: "Geo",
                    rows: [DashboardRow(height: .tall, widgets: [widget])]
                )
            ]
        )
    }

    static func makeMetricResult(
        dimension: String,
        entries: [(label: String, value: Double)],
        aggregation: MetricAggregation = .p95,
        unit: String = "ms"
    ) -> MetricQueryResult {
        let series = entries.map { entry in
            MetricSeries(
                name: "http.server.duration",
                type: .distribution,
                unit: unit,
                labels: [dimension: entry.label],
                points: [MetricPoint(timestamp: t1, values: [aggregation.rawValue: entry.value], count: 1)],
                summary: [aggregation.rawValue: entry.value]
            )
        }
        return MetricQueryResult(name: "http.server.duration", from: t0, to: t1, step: 60, series: series)
    }
}

@Suite("Geo Map Widget Presentation & Join Semantics")
struct GeoMapWidgetPresentationTests {
    @Test("World scope joins ISO alpha-2 codes with case/whitespace normalization and keeps zero distinct from no-data")
    func worldScopeJoinsAndDistinguishesZero() throws {
        let widget = GeoMapTestFixtures.makeWidget(top: 3, mapScope: .world)
        let document = GeoMapTestFixtures.makeDocument(widget: widget)
        let result = GeoMapTestFixtures.makeMetricResult(
            dimension: "country",
            entries: [
                ("US", 180), ("DE", 95), ("JP", 0), ("GB", 120), (" fr ", 150),
                ("Georgia", 300), ("Washington", 250), ("Korea", 210), ("Congo", 190),
                ("203.0.113.42", 410), ("123 Main St", 50),
            ]
        )

        let outcome = GeoMapWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: result, previousWindow: nil)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }

        let map = presentation.mapModel
        #expect(map.mappedRegions.map(\.code) == ["US", "FR", "GB", "DE", "JP"])
        #expect(map.mappedRegions.map(\.rank) == [1, 2, 3, 4, 5])
        #expect(map.visibleRankedRegions.count == 3)
        #expect(map.rankedListFooterText == "Showing top 3 of 5 regions")

        let japan = try #require(map.mappedRegionsByCode["JP"])
        #expect(japan.value == 0 && japan.fillStyle == .sequential(.veryLow))
        #expect(map.mappedRegionsByCode["CA"] == nil)
        #expect(map.mappedRegionsByCode["FR"]?.rawLabelValue == " fr ")
        #expect(map.unmappedCount == 6)
        #expect(
            Set(map.unmappedEntries.map(\.rawLabel))
                == Set(["Georgia", "Washington", "Korea", "Congo", "203.0.113.42", "123 Main St"])
        )

        let replay = GeoMapWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: result, previousWindow: nil)
        )
        #expect(replay == outcome)
    }

    @Test("US states scope joins ISO 3166-2:US codes and rejects bare USPS codes")
    func usStatesScopeStrictJoin() throws {
        let widget = GeoMapTestFixtures.makeWidget(groupBy: ["state"], mapScope: .usStates, regionDimension: "state")
        let document = GeoMapTestFixtures.makeDocument(widget: widget)
        let result = GeoMapTestFixtures.makeMetricResult(
            dimension: "state",
            entries: [
                ("US-CA", 210), ("US-NY", 180), ("US-DC", 90), ("us_tx", 145),
                ("CA", 500), ("DE", 400), ("Washington", 120),
            ]
        )

        let outcome = GeoMapWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: result, previousWindow: nil)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }

        let map = presentation.mapModel
        #expect(map.mappedRegions.map(\.code) == ["US-CA", "US-NY", "US-TX", "US-DC"])
        #expect(map.unmappedCount == 3)
        #expect(try #require(map.unmappedEntries.first { $0.rawLabel == "CA" }).reason == .invalidFormat)
        #expect(try #require(map.unmappedEntries.first { $0.rawLabel == "DE" }).reason == .invalidFormat)
    }

    @Test("Europe scope marks valid non-European country codes as outsideScope and applies colour_by severity")
    func europeScopeMarksOutsideScope() throws {
        let widget = GeoMapTestFixtures.makeWidget(
            mapScope: .europe,
            colourBy: DashboardColourThresholds(warnAbove: 100, criticalAbove: 200)
        )
        let document = GeoMapTestFixtures.makeDocument(widget: widget)
        let result = GeoMapTestFixtures.makeMetricResult(
            dimension: "country",
            entries: [("DE", 220), ("FR", 140), ("GB", 60), ("US", 300), ("JP", 80), ("ZZ", 10)]
        )

        let outcome = GeoMapWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .metric(primary: result, previousWindow: nil)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded presentation, got \(outcome)")
            return
        }

        let map = presentation.mapModel
        #expect(map.mappedRegions.map(\.code) == ["DE", "FR", "GB"])
        #expect(map.mappedRegionsByCode["DE"]?.fillStyle == .severity(.critical))
        #expect(map.mappedRegionsByCode["FR"]?.fillStyle == .severity(.warning))
        #expect(map.mappedRegionsByCode["GB"]?.fillStyle == .severity(.healthy))
        #expect(presentation.severity == .critical)
        #expect(try #require(map.unmappedEntries.first { $0.rawLabel == "US" }).reason == .outsideScope)
        #expect(try #require(map.unmappedEntries.first { $0.rawLabel == "JP" }).reason == .outsideScope)
        #expect(try #require(map.unmappedEntries.first { $0.rawLabel == "ZZ" }).reason == .unknownCode)
    }

    @Test("Normalized code collision, non-finite values, missing aggregation, and corrupt catalog fail closed")
    func failClosedDataErrors() {
        let widget = GeoMapTestFixtures.makeWidget(mapScope: .world)
        let document = GeoMapTestFixtures.makeDocument(widget: widget)

        let collisionResult = GeoMapTestFixtures.makeMetricResult(
            dimension: "country", entries: [("us", 100), ("US", 200)])
        assertDataError(
            GeoMapWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metric(primary: collisionResult, previousWindow: nil)),
            expectedTitleSubstring: "Ambiguous region codes"
        )

        let nanResult = GeoMapTestFixtures.makeMetricResult(dimension: "country", entries: [("US", .nan)])
        assertDataError(
            GeoMapWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metric(primary: nanResult, previousWindow: nil)),
            expectedTitleSubstring: "Invalid metric data"
        )

        let wrongAggResult = GeoMapTestFixtures.makeMetricResult(
            dimension: "country", entries: [("US", 100)], aggregation: .avg)
        assertDataError(
            GeoMapWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metric(primary: wrongAggResult, previousWindow: nil)),
            expectedTitleSubstring: "Missing aggregation"
        )

        let validResult = GeoMapTestFixtures.makeMetricResult(dimension: "country", entries: [("US", 100)])
        assertDataError(
            GeoMapWidgetPresentationBuilder.build(
                widget: widget, document: document, data: .metric(primary: validResult, previousWindow: nil),
                catalogResult: .failure(.invalidJSON("corrupted"))
            ),
            expectedTitleSubstring: "boundary"
        )
    }

    private func assertDataError(
        _ outcome: MetricWidgetOutcome<GeoMapWidgetPresentation>,
        expectedTitleSubstring: String
    ) {
        guard case .dataError(let title, _) = outcome else {
            Issue.record("Expected dataError containing '\(expectedTitleSubstring)', got \(outcome)")
            return
        }
        #expect(title.contains(expectedTitleSubstring))
    }
}

@Suite("Geo Map Formula & Drill-Down")
struct GeoMapWidgetFormulaAndDrilldownTests {
    @Test("Formula-backed geo_map extracts scalar series values and disables single-metric drill-down")
    func formulaBackedGeoMapPresentation() {
        let queries: [String: DashboardNamedQuery] = [
            "errs": DashboardNamedQuery(metric: "http.errors", groupBy: ["country"], aggregation: .sum),
            "reqs": DashboardNamedQuery(metric: "http.requests", groupBy: ["country"], aggregation: .sum),
        ]
        let widget = GeoMapTestFixtures.makeWidget(
            metric: nil, formula: "(errs / reqs) * 100", groupBy: [], aggregation: nil, unit: "%", mapScope: .world
        )
        let document = GeoMapTestFixtures.makeDocument(widget: widget, queries: queries)
        let primary = BatchFormulaResult(
            name: "error_rate",
            output: .scalar,
            series: [
                BatchMetricSeries(labels: ["country": "US"], value: 2.5),
                BatchMetricSeries(labels: ["country": "DE"], value: 0.4),
            ]
        )
        let formulaData = DashboardFormulaWidgetData(
            from: GeoMapTestFixtures.t0, to: GeoMapTestFixtures.t1, step: 60, primary: primary
        )
        let outcome = GeoMapWidgetPresentationBuilder.build(
            widget: widget, document: document, data: .formula(formulaData)
        )
        guard case .loaded(let presentation) = outcome else {
            Issue.record("Expected loaded formula presentation, got \(outcome)")
            return
        }
        #expect(presentation.mapModel.mappedRegions.map(\.code) == ["US", "DE"])
        #expect(!presentation.supportsRegionDrilldown && !presentation.mapModel.canDrillDown)
    }

    @Test("Region drill-down merges raw label into whereFilters, clears groupBy, and disables in Glance mode")
    @MainActor
    func regionDrilldownBuildsScopedMetricScope() throws {
        let widget = GeoMapTestFixtures.makeWidget(mapScope: .world, regionDimension: "country")
        let document = GeoMapTestFixtures.makeDocument(widget: widget)
        let plan = DashboardQueryPlanner.compile(document: document, now: GeoMapTestFixtures.t1)
        let window = DashboardAbsoluteWindow(from: GeoMapTestFixtures.t0, to: GeoMapTestFixtures.t1)

        var capturedScope: MetricScope?
        let context = DashboardWidgetRenderContext(
            widget: widget, position: widget.position, rowHeight: .tall, columnSpan: 12,
            widthMode: .regular, presentationMode: .viewer, document: document, plan: plan,
            widgetPlan: plan.widgetPlan(at: widget.position), data: nil, isRefreshing: false,
            lastSucceededAt: GeoMapTestFixtures.t1, effectiveTimeRange: window.timeRange, resolvedWindow: window,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(openMetricsQuery: { capturedScope = $0 })
        )

        let selectedRegion = ObserveGeoMapMappedRegion(
            code: "FR", name: "France", rawLabelValue: "fr", value: 150, formattedValue: "150 ms",
            rank: 1, totalMappedCount: 1, fillStyle: .sequential(.high)
        )

        let scope = try #require(
            GeoMapRegionDrilldown.resolveScope(
                for: selectedRegion, regionDimension: "country", context: context, presentationMode: .viewer
            )
        )
        #expect(scope.project == "edge-api" && scope.metricName == "http.server.duration")
        #expect(scope.groupBy.isEmpty && scope.whereFilters == ["env": "prod", "country": "fr"])
        #expect(scope.aggregations == [.p95] && scope.topK == nil)

        context.navigation.openMetricsQuery?(scope)
        #expect(capturedScope == scope)

        let glanceScope = GeoMapRegionDrilldown.resolveScope(
            for: selectedRegion, regionDimension: "country", context: context, presentationMode: .glance
        )
        #expect(glanceScope == nil)
    }
}
