// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveKit
import SwiftUI
import Testing
import UIKit

@testable import ObserveUI

@Suite("ObserveGeoMap Boundary Catalog, Renderer & Accessibility")
struct ObserveGeoMapTests {
    private struct LayoutProbe {
        let prefersSideBySide: Bool
        let mode: DashboardPresentationMode
        let width: CGFloat
    }

    @Test("Bundled boundaries_v1.json loads offline with valid schema, unique codes, and finite closed polygons")
    func bundledCatalogValidatesOffline() throws {
        let catalog = try ObserveGeoMapBoundaryCatalog.bundledResult.get()
        #expect(catalog.schemaVersion == 1)
        #expect(catalog.license.contains("Public Domain"))
        #expect(!catalog.datasetVersion.isEmpty)

        for scope in DashboardGeoMapScope.allCases {
            let scopeCatalog = try #require(catalog.catalog(for: scope))
            #expect(scopeCatalog.aspectRatio.isFinite && scopeCatalog.aspectRatio > 0)
            #expect(!scopeCatalog.regions.isEmpty)
            #expect(scopeCatalog.regions.count == scopeCatalog.regionsByCode.count)
            assertValidGeometry(in: scopeCatalog)
        }

        let world = try #require(catalog.catalog(for: .world))
        for code in ["US", "DE", "JP", "GB", "FR"] {
            #expect(world.region(forCode: code) != nil)
        }
        #expect(world.region(forCode: "AQ") == nil)

        let usStates = try #require(catalog.catalog(for: .usStates))
        #expect(usStates.regions.count == 51)
        for code in ["US-CA", "US-NY", "US-DC", "US-AK", "US-HI"] {
            #expect(usStates.region(forCode: code) != nil)
        }
        #expect(usStates.region(forCode: "CA") == nil)

        let europe = try #require(catalog.catalog(for: .europe))
        #expect(europe.region(forCode: "DE") != nil && europe.region(forCode: "US") == nil)
        #expect(catalog.containsWorldCountryCode("US"))

        let california = try #require(usStates.region(forCode: "US-CA"))
        #expect(usStates.hitTest(normalizedPoint: california.centroid)?.code == "US-CA")

        // Overlapping mapped polygons resolve in reverse drawing order so smaller topmost regions win.
        let singaporeTap = ObserveGeoMapPoint(x: 0.7831, y: 0.2631)
        let sgHit = world.hitTest(normalizedPoint: singaporeTap, preferredCodes: ["MY", "SG"])
        #expect(sgHit?.code == "SG")
        let lesotho = try #require(world.region(forCode: "LS"))
        #expect(world.hitTest(normalizedPoint: lesotho.centroid, preferredCodes: ["ZA", "LS"])?.code == "LS")
    }

    @Test("Boundary catalog fails closed on corrupt JSON, wrong schema version, missing scope, or duplicate codes")
    func boundaryCatalogFailsClosedOnCorruptPayloads() {
        #expect(throws: ObserveGeoMapCatalogError.self) {
            _ = try ObserveGeoMapBoundaryCatalog.decode(from: Data("not json".utf8))
        }

        let wrongVersion = #"{"schema_version":2,"dataset_version":"v2","license":"PD","scopes":{}}"#
        #expect(throws: ObserveGeoMapCatalogError.unsupportedSchemaVersion(2)) {
            _ = try ObserveGeoMapBoundaryCatalog.decode(from: Data(wrongVersion.utf8))
        }

        let validRegion = makeSampleRegionJSON(code: "US", name: "United States", offset: 0.1)
        let missingScope = """
            {"schema_version":1,"dataset_version":"test","license":"PD","scopes":{
              "world":{"aspect_ratio":2.0,"code_standard":"ISO-3166-1-alpha-2","regions":[\(validRegion)]}
            }}
            """
        #expect(throws: ObserveGeoMapCatalogError.missingScope(.usStates)) {
            _ = try ObserveGeoMapBoundaryCatalog.decode(from: Data(missingScope.utf8))
        }

        let dupRegion = makeSampleRegionJSON(code: "US", name: "Duplicate", offset: 0.4)
        let usRegion = makeSampleRegionJSON(code: "US-CA", name: "California", offset: 0.1)
        let euRegion = makeSampleRegionJSON(code: "DE", name: "Germany", offset: 0.1)
        let duplicateCode = """
            {"schema_version":1,"dataset_version":"test","license":"PD","scopes":{
              "world":{"aspect_ratio":2.0,"code_standard":"ISO-3166-1-alpha-2","regions":[\(validRegion),\(dupRegion)]},
              "us_states":{"aspect_ratio":1.4,"code_standard":"ISO-3166-2:US","regions":[\(usRegion)]},
              "europe":{"aspect_ratio":1.1,"code_standard":"ISO-3166-1-alpha-2","regions":[\(euRegion)]}
            }}
            """
        #expect(throws: ObserveGeoMapCatalogError.duplicateRegionCode(scope: "world", code: "US")) {
            _ = try ObserveGeoMapBoundaryCatalog.decode(from: Data(duplicateCode.utf8))
        }

        // Bare USPS code "CA" under us_states must fail closed during catalog decoding.
        let bareUSPSRegion = makeSampleRegionJSON(code: "CA", name: "California", offset: 0.1)
        let badUSStatesCode = """
            {"schema_version":1,"dataset_version":"test","license":"PD","scopes":{
              "world":{"aspect_ratio":2.0,"code_standard":"ISO-3166-1-alpha-2","regions":[\(validRegion)]},
              "us_states":{"aspect_ratio":1.4,"code_standard":"ISO-3166-2:US","regions":[\(bareUSPSRegion)]},
              "europe":{"aspect_ratio":1.1,"code_standard":"ISO-3166-1-alpha-2","regions":[\(euRegion)]}
            }}
            """
        #expect(throws: ObserveGeoMapCatalogError.self) {
            _ = try ObserveGeoMapBoundaryCatalog.decode(from: Data(badUSStatesCode.utf8))
        }
    }

    @Test("Selection clears on refresh when all returned series are out-of-scope/unmapped")
    @MainActor
    func selectionClearsWhenRefreshHasOnlyUnmappedSeries() throws {
        let catalog = try ObserveGeoMapBoundaryCatalog.bundledResult.get()
        let europeCatalog = try #require(catalog.catalog(for: .europe))
        let legend = ObserveGeoMapLegend(
            mode: .sequential(minLabel: "—", maxLabel: "—"),
            accessibilitySummary: "No mapped values"
        )
        let unmappedOnlyModel = ObserveGeoMapModel(
            title: "EU Latency",
            scope: .europe,
            scopeCatalog: europeCatalog,
            regionDimension: "country",
            mappedRegions: [],
            visibleRankedRegions: [],
            unmappedEntries: [
                ObserveGeoMapUnmappedEntry(
                    id: "us", rawLabel: "US", normalizedCode: "US", value: 120,
                    formattedValue: "120 ms", reason: .outsideScope
                ),
                ObserveGeoMapUnmappedEntry(
                    id: "jp", rawLabel: "JP", normalizedCode: "JP", value: 90,
                    formattedValue: "90 ms", reason: .outsideScope
                ),
            ],
            legend: legend,
            unit: .milliseconds,
            canDrillDown: true
        )
        #expect(ObserveGeoMapChart.reconciledSelection(currentSelection: "DE", for: unmappedOnlyModel) == nil)
    }

    @Test("Accessibility model and AXChartDescriptor distinguish zero value from no-data and include unmapped count")
    func accessibilityDescriptorDistinguishesZeroAndNoData() throws {
        let catalog = try ObserveGeoMapBoundaryCatalog.bundledResult.get()
        let worldCatalog = try #require(catalog.catalog(for: .world))
        let model = makeAccessibilitySampleModel(worldCatalog: worldCatalog)

        let accessibility = ObserveGeoMapAccessibilityModel(model: model)
        let summary = accessibility.makeSummary()
        #expect(summary.contains("World map"))
        #expect(summary.contains("2 mapped regions"))
        #expect(summary.contains("United States (US)"))
        #expect(summary.contains("240 ms"))
        #expect(summary.contains("1 unmapped"))

        let jpBoundary = try #require(worldCatalog.region(forCode: "JP"))
        let deBoundary = try #require(worldCatalog.region(forCode: "DE"))
        let jpLabel = accessibility.regionLabel(for: jpBoundary)
        let deLabel = accessibility.regionLabel(for: deBoundary)
        #expect(jpLabel.contains("0 ms") && jpLabel.contains("very low intensity") && !jpLabel.contains("no data"))
        #expect(deLabel.contains("no data"))

        let descriptor = accessibility.makeChartDescriptor()
        #expect(descriptor.title == "Global p95 latency")
        #expect(descriptor.series.count == 1 && descriptor.series[0].dataPoints.count == 2)
    }

    @Test("ObserveGeoMapChart hosts cleanly across compact, regular, Glance, sequential, and severity modes")
    @MainActor
    func chartHostsAcrossLayoutsAndModes() throws {
        let catalog = try ObserveGeoMapBoundaryCatalog.bundledResult.get()
        let worldCatalog = try #require(catalog.catalog(for: .world))

        let severityRegion = ObserveGeoMapMappedRegion(
            code: "DE", name: "Germany", rawLabelValue: "DE", value: 520, formattedValue: "520 ms",
            rank: 1, totalMappedCount: 1, fillStyle: .severity(.critical)
        )
        let severityLegend = ObserveGeoMapLegend(
            mode: .severity(bands: [
                ObserveGeoMapLegendBand(id: "healthy", label: "Healthy", severity: .healthy, indicatorGlyph: "●"),
                ObserveGeoMapLegendBand(
                    id: "critical", label: "Critical ≥ 500 ms", severity: .critical, indicatorGlyph: "◆"
                ),
            ]),
            accessibilitySummary: "Healthy, Critical >= 500 ms"
        )
        let model = ObserveGeoMapModel(
            title: "EU Latency", scope: .world, scopeCatalog: worldCatalog, regionDimension: "country",
            mappedRegions: [severityRegion], visibleRankedRegions: [severityRegion], unmappedEntries: [],
            legend: severityLegend, unit: .milliseconds, canDrillDown: true
        )

        let probes = [
            LayoutProbe(prefersSideBySide: false, mode: .viewer, width: 360),
            LayoutProbe(prefersSideBySide: true, mode: .viewer, width: 920),
            LayoutProbe(prefersSideBySide: false, mode: .glance, width: 700),
        ]

        for probe in probes {
            let chart = ObserveGeoMapChart(model: model, prefersSideBySide: probe.prefersSideBySide)
            let controller = UIHostingController(
                rootView: chart.environment(\.dashboardPresentationMode, probe.mode)
            )
            controller.view.frame = CGRect(x: 0, y: 0, width: probe.width, height: 340)
            controller.view.setNeedsLayout()
            controller.view.layoutIfNeeded()
            #expect(controller.view.bounds.width == probe.width)
        }
    }

    private func assertValidGeometry(in scopeCatalog: ObserveGeoMapScopeCatalog) {
        for region in scopeCatalog.regions {
            #expect(!region.name.isEmpty)
            #expect(region.centroid.x.isFinite && region.centroid.y.isFinite)
            #expect(region.bounds.minX <= region.bounds.maxX && region.bounds.minY <= region.bounds.maxY)
            #expect(!region.polygons.isEmpty)
            for ring in region.polygons {
                #expect(ring.count >= 4 && ring.first == ring.last)
                #expect(ring.allSatisfy { $0.x.isFinite && $0.y.isFinite })
            }
        }
    }

    private func makeSampleRegionJSON(code: String, name: String, offset: Double) -> String {
        let maxCoord = offset + 0.2
        let mid = offset + 0.1
        let ring = "[\(offset),\(offset)],[\(maxCoord),\(offset)],[\(maxCoord),\(maxCoord)],[\(offset),\(offset)]"
        return """
            {"code":"\(code)","name":"\(name)","centroid":[\(mid),\(mid)],\
            "bounds":[\(offset),\(offset),\(maxCoord),\(maxCoord)],\
            "polygons":[[\(ring)]]}
            """
    }

    private func makeAccessibilitySampleModel(worldCatalog: ObserveGeoMapScopeCatalog) -> ObserveGeoMapModel {
        let usMapped = ObserveGeoMapMappedRegion(
            code: "US", name: "United States", rawLabelValue: "US", value: 240, formattedValue: "240 ms",
            rank: 1, totalMappedCount: 2, fillStyle: .sequential(.peak)
        )
        let jpZero = ObserveGeoMapMappedRegion(
            code: "JP", name: "Japan", rawLabelValue: "JP", value: 0, formattedValue: "0 ms",
            rank: 2, totalMappedCount: 2, fillStyle: .sequential(.veryLow)
        )
        let unmapped = ObserveGeoMapUnmappedEntry(
            id: "raw:ip", rawLabel: "203.0.113.42", normalizedCode: "203.0.113.42",
            value: 50, formattedValue: "50 ms", reason: .invalidFormat
        )
        let legend = ObserveGeoMapLegend(
            mode: .sequential(minLabel: "0 ms", maxLabel: "240 ms"),
            accessibilitySummary: "Scale from 0 ms to 240 ms; neutral fill indicates no data"
        )
        return ObserveGeoMapModel(
            title: "Global p95 latency", scope: .world, scopeCatalog: worldCatalog, regionDimension: "country",
            mappedRegions: [usMapped, jpZero], visibleRankedRegions: [usMapped, jpZero],
            unmappedEntries: [unmapped], legend: legend, unit: .milliseconds, canDrillDown: true
        )
    }
}
