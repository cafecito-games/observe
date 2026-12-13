// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveTestKit
import ObserveUI
import Testing

@testable import ObserveFeatures

@Suite("Dashboard Service Graph Presentation, Geometry & Accessibility")
struct DashboardServiceGraphPresentationTests {
    private static let baseFrom = Date(timeIntervalSince1970: 1_765_238_400)
    private static let baseTo = Date(timeIntervalSince1970: 1_765_238_410)

    @Test("Builds distinct curved geometry, edge IDs, exact metrics, and VoiceOver labels from #474 fixture")
    func buildsDistinctBidirectionalGeometryAndMetrics() throws {
        let graph = try ObserveContractFixtures.populatedServiceGraph()
        let first = DashboardServiceGraphBuilder.build(from: graph)
        let second = DashboardServiceGraphBuilder.build(from: graph)

        // Strict determinism across builds.
        #expect(first == second)
        #expect(first.diagramNodes.count == 2)
        #expect(first.edges.count == 2 && first.diagramEdges.count == 2)
        #expect(!first.isDenseDiagramCapped && first.denseDiagramNotice == nil)

        let abRow = first.edges[0]
        let baRow = first.edges[1]
        #expect(abRow.id != baRow.id)
        #expect(abRow.hasReverseEdge && baRow.hasReverseEdge)

        let abGeom = try #require(abRow.geometry)
        let baGeom = try #require(baRow.geometry)
        #expect(abGeom.controlPoint != baGeom.controlPoint)
        #expect(abGeom.midpoint != baGeom.midpoint)
        #expect(abs(abGeom.midpoint.y - baGeom.midpoint.y) > 0.1)

        // Exact formatting & units on A -> B.
        #expect(abRow.formattedCalls == "2 calls")
        #expect(abRow.formattedThroughput == "12/min")
        #expect(abRow.formattedErrorFraction == "50%")
        #expect(abRow.formattedP95 == "50 ms")
        #expect(abRow.severity == .critical && abRow.severitySymbolName == "xmark.octagon.fill")
        #expect(abRow.unknownOutcomesNote == nil && abRow.missingDurationsNote == nil)
        #expect(abRow.accessibilityLabel.contains("A to B"))
        #expect(abRow.accessibilityLabel.contains("2 observed calls"))
        #expect(abRow.accessibilityLabel.contains("12/min"))
        #expect(abRow.accessibilityLabel.contains("50% error rate"))
        #expect(abRow.accessibilityLabel.contains("p95 50 ms"))
        #expect(abRow.accessibilityLabel.contains("1 example trace"))

        // Absent error_fraction & p95_ms on B -> A render "—" plus explicit notes.
        #expect(baRow.formattedCalls == "1 call")
        #expect(baRow.formattedThroughput == "6/min")
        #expect(baRow.formattedErrorFraction == "—")
        #expect(baRow.formattedP95 == "—")
        #expect(baRow.severity == .neutral && baRow.severitySymbolName == "minus.circle")
        #expect(baRow.unknownOutcomesNote == "1 unknown outcome")
        #expect(baRow.missingDurationsNote == "1 missing duration")
        #expect(baRow.accessibilityLabel.contains("error rate unavailable"))
        #expect(baRow.accessibilityLabel.contains("p95 unavailable"))

        // Sampling & coverage surfaced accurately.
        #expect(first.samplingNotice == "Observed retained spans only (sampling rate unknown)")
        #expect(first.coverageItems.count == 6)
        #expect(first.coverageSummary?.contains("13 spans scanned") == true)
        #expect(first.coverageSummary?.contains("6 skipped identities") == true)
        #expect(first.defaultSelectedEdgeID == abRow.id)
    }

    @Test("Surfaces scan_truncated, edges_truncated, generic truncated, and missing examples accurately")
    func surfacesTruncationAndMissingExamples() {
        let edgeNoExamples = ServiceGraphEdge(
            source: "gateway",
            target: "auth",
            calls: 100,
            callsPerSecond: 10,
            errors: 2,
            unknownOutcomes: 0,
            errorFraction: 0.02,
            missingDurations: 0,
            p95Milliseconds: 1_420,
            examples: [],
            examplesTruncated: true
        )
        let graph = ServiceGraph(
            projectID: "proj-1",
            from: Self.baseFrom,
            to: Self.baseTo,
            edges: [edgeNoExamples],
            samplingUnknown: false,
            truncated: true,
            coverage: ServiceGraphCoverage(
                scannedSpans: 50_000,
                duplicates: 0,
                invalidSpans: 0,
                ambiguousSpans: 0,
                orphans: 0,
                ambiguousParents: 0,
                missingService: 0,
                sameService: 0,
                scanTruncated: true,
                edgesTruncated: true
            )
        )

        let presentation = DashboardServiceGraphBuilder.build(from: graph)
        #expect(presentation.samplingNotice == nil)
        #expect(presentation.truncationBanners.count == 2)
        #expect(presentation.truncationBanners[0].title == "Scan truncated — narrow time range")
        #expect(presentation.truncationBanners[1].title == "Edges capped at 1")
        #expect(presentation.edges[0].severity == .warning)
        #expect(presentation.edges[0].formattedThroughput == "10/s")
        #expect(presentation.edges[0].formattedP95 == "1.4 s")
        #expect(presentation.edges[0].edge.examples.isEmpty)
        #expect(presentation.edges[0].edge.examplesTruncated)
        #expect(presentation.edges[0].accessibilityLabel.contains("no example traces"))
    }

    @Test("Handles empty graphs with zero spans vs scanned-but-skipped spans honestly")
    func emptyGraphWithZeroVsScannedSpans() throws {
        let zeroEmpty = try ObserveContractFixtures.emptyServiceGraph()
        let zeroPresentation = DashboardServiceGraphBuilder.build(from: zeroEmpty)
        #expect(zeroPresentation.isEmpty)
        #expect(zeroPresentation.subtitle == "No dependencies")
        #expect(zeroPresentation.samplingNotice != nil)
        #expect(zeroPresentation.coverageSummary == nil)

        let skippedOnly = ServiceGraph(
            projectID: "1",
            from: Self.baseFrom,
            to: Self.baseTo,
            edges: [],
            samplingUnknown: true,
            truncated: true,
            coverage: ServiceGraphCoverage(
                scannedSpans: 42,
                duplicates: 0,
                invalidSpans: 0,
                ambiguousSpans: 0,
                orphans: 12,
                ambiguousParents: 0,
                missingService: 5,
                sameService: 25,
                scanTruncated: true,
                edgesTruncated: false
            )
        )
        let skippedPresentation = DashboardServiceGraphBuilder.build(from: skippedOnly)
        #expect(skippedPresentation.isEmpty)
        #expect(skippedPresentation.truncationBanners.count == 1)
        #expect(skippedPresentation.coverageSummary == "42 spans scanned · 42 skipped identities")
        #expect(skippedPresentation.coverageItems.map(\.id) == ["orphans", "missing_service", "same_service"])
    }

    @Test(
        "Caps dense graphs (200 edges / 25 services) to legible diagram overview while keeping all 200 edges selectable"
    )
    func capsDenseGraphOverviewWhilePreservingFullEdgeList() {
        let denseGraph = Self.makeDenseGraph(serviceCount: 25, edgeCount: 200)
        let presentation = DashboardServiceGraphBuilder.build(from: denseGraph)
        #expect(presentation.totalNodeCount == 25)
        #expect(presentation.diagramNodes.count == DashboardServiceGraphBuilder.maxDiagramNodes)
        #expect(presentation.diagramEdges.count <= DashboardServiceGraphBuilder.maxDiagramEdges)
        #expect(presentation.edges.count == 200)
        #expect(presentation.isDenseDiagramCapped)
        #expect(presentation.denseDiagramNotice?.contains("all 200 edges listed below") == true)
        #expect(presentation.denseNotice(for: .viewer) == presentation.denseDiagramNotice)
        #expect(presentation.denseNotice(for: .glance) == "Showing top 4 of 200 edges")
        #expect(presentation.denseNotice(for: .glance)?.contains("all 200 edges listed below") == false)
        #expect(
            presentation.diagramNodes.allSatisfy {
                $0.normalizedPosition.x.isFinite && $0.normalizedPosition.y.isFinite
            }
        )
    }

    @Test("Glance notice reports 4 displayed rows even when diagram is uncapped and stays nil at or below 4 edges")
    func glanceDenseNoticeReflectsActualDisplayedEdgeCount() {
        let sixEdgeGraph = Self.makeDenseGraph(serviceCount: 4, edgeCount: 6, samplingUnknown: false, truncated: false)
        let sixEdgePresentation = DashboardServiceGraphBuilder.build(from: sixEdgeGraph)
        #expect(!sixEdgePresentation.isDenseDiagramCapped)
        #expect(sixEdgePresentation.denseNotice(for: .viewer) == nil)
        #expect(!sixEdgePresentation.hasStatusNotices(for: .viewer))
        #expect(sixEdgePresentation.denseNotice(for: .glance) == "Showing top 4 of 6 edges")
        #expect(sixEdgePresentation.hasStatusNotices(for: .glance))

        let twoEdgeGraph = Self.makeDenseGraph(serviceCount: 2, edgeCount: 2, samplingUnknown: false, truncated: false)
        let twoEdgePresentation = DashboardServiceGraphBuilder.build(from: twoEdgeGraph)
        #expect(twoEdgePresentation.denseNotice(for: .viewer) == nil)
        #expect(twoEdgePresentation.denseNotice(for: .glance) == nil)
    }

    @Test("Builder saturates programmatically constructed Int.max call counts without trapping")
    func builderHandlesExtremeCallCountsWithoutOverflowTrap() {
        let extremeEdges = [
            Self.makeEdge(source: "A", target: "B", calls: Int.max),
            Self.makeEdge(source: "A", target: "C", calls: 1),
            Self.makeEdge(source: "B", target: "A", calls: Int.max),
        ]
        let graph = ServiceGraph(
            projectID: "prod",
            from: Self.baseFrom,
            to: Self.baseTo,
            edges: extremeEdges,
            samplingUnknown: false,
            truncated: false,
            coverage: ServiceGraphCoverage(
                scannedSpans: Int.max,
                duplicates: Int.max,
                invalidSpans: 0,
                ambiguousSpans: 0,
                orphans: 1,
                ambiguousParents: 0,
                missingService: 0,
                sameService: 0,
                scanTruncated: false,
                edgesTruncated: false
            )
        )

        let presentation = DashboardServiceGraphBuilder.build(from: graph)
        let nodeA = presentation.diagramNodes.first { $0.name == "A" }
        #expect(nodeA?.outgoingCalls == Int.max)
        #expect(nodeA?.incomingCalls == Int.max)
        #expect(nodeA?.totalIncidentCalls == Int.max)
        #expect(presentation.coverageSummary != nil)
    }
}

extension DashboardServiceGraphPresentationTests {
    private static func makeEdge(source: String, target: String, calls: Int) -> ServiceGraphEdge {
        ServiceGraphEdge(
            source: source,
            target: target,
            calls: calls,
            callsPerSecond: Double(min(calls, 10_000)) / 60.0,
            errors: 0,
            unknownOutcomes: 0,
            errorFraction: 0,
            missingDurations: 0,
            p95Milliseconds: 15,
            examples: [],
            examplesTruncated: false
        )
    }

    private static func makeDenseGraph(
        serviceCount: Int,
        edgeCount: Int,
        samplingUnknown: Bool = true,
        truncated: Bool = true
    ) -> ServiceGraph {
        var edges: [ServiceGraphEdge] = []
        let services = (0..<serviceCount).map { String(format: "svc-%02d", $0) }
        var remaining = edgeCount
        for sourceIndex in 0..<services.count where remaining > 0 {
            for targetIndex in 0..<services.count where sourceIndex != targetIndex && remaining > 0 {
                edges.append(makeEdge(source: services[sourceIndex], target: services[targetIndex], calls: remaining))
                remaining -= 1
            }
        }
        return ServiceGraph(
            projectID: "prod",
            from: baseFrom,
            to: baseTo,
            edges: edges,
            samplingUnknown: samplingUnknown,
            truncated: truncated,
            coverage: ServiceGraphCoverage(
                scannedSpans: 5_000,
                duplicates: 0,
                invalidSpans: 0,
                ambiguousSpans: 0,
                orphans: 0,
                ambiguousParents: 0,
                missingService: 0,
                sameService: 0,
                scanTruncated: false,
                edgesTruncated: truncated
            )
        )
    }
}
