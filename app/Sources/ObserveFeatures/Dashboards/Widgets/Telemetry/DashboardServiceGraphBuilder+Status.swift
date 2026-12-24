// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension DashboardServiceGraphBuilder {
    internal struct StatusMetadata {
        let denseDiagramNotice: String?
        let glanceDenseNotice: String?
        let samplingNotice: String?
        let truncationBanners: [DashboardServiceGraphStatusBanner]
        let coverageItems: [DashboardServiceGraphCoverageItem]
        let coverageSummary: String?
        let overallSeverity: ObserveSeverity
        let subtitle: String
        let accessibilitySummary: String
    }

    internal static func buildStatusMetadata(
        graph: ServiceGraph,
        edgeRows: [DashboardServiceGraphEdgeRow],
        shownDiagramEdges: Int,
        totalNodeCount: Int,
        isDenseDiagramCapped: Bool
    ) -> StatusMetadata {
        let denseDiagramNotice = makeDenseDiagramNotice(
            shownEdges: shownDiagramEdges,
            totalEdges: edgeRows.count,
            isCapped: isDenseDiagramCapped
        )
        let glanceDenseNotice = makeGlanceDenseNotice(
            shownDiagramEdges: shownDiagramEdges,
            totalEdges: edgeRows.count,
            isDiagramCapped: isDenseDiagramCapped
        )
        let samplingNotice =
            graph.samplingUnknown
            ? "Observed retained spans only (sampling rate unknown)"
            : nil
        let truncationBanners = buildTruncationBanners(graph: graph)
        let coverageItems = buildCoverageItems(graph.coverage)
        let coverageSummary = buildCoverageSummary(coverage: graph.coverage, items: coverageItems)
        let overallSeverity = computeOverallSeverity(edgeRows)
        let subtitle = makeSubtitle(edgeCount: edgeRows.count, nodeCount: totalNodeCount)
        let accessibilitySummary = makeAccessibilitySummary(
            edgeCount: edgeRows.count,
            nodeCount: totalNodeCount,
            samplingUnknown: graph.samplingUnknown,
            truncationBanners: truncationBanners,
            coverageSummary: coverageSummary
        )
        return StatusMetadata(
            denseDiagramNotice: denseDiagramNotice,
            glanceDenseNotice: glanceDenseNotice,
            samplingNotice: samplingNotice,
            truncationBanners: truncationBanners,
            coverageItems: coverageItems,
            coverageSummary: coverageSummary,
            overallSeverity: overallSeverity,
            subtitle: subtitle,
            accessibilitySummary: accessibilitySummary
        )
    }

    internal static func classifySeverity(errorFraction: Double?) -> ObserveSeverity {
        guard let errorFraction, errorFraction.isFinite else {
            return .neutral
        }
        if errorFraction >= criticalErrorFractionThreshold {
            return .critical
        }
        if errorFraction > 0 {
            return .warning
        }
        return .healthy
    }

    internal static func symbolName(for severity: ObserveSeverity) -> String {
        switch severity {
        case .critical:
            return "xmark.octagon.fill"
        case .warning:
            return "exclamationmark.triangle.fill"
        case .healthy:
            return "checkmark.circle"
        case .neutral:
            return "minus.circle"
        }
    }

    internal static func formatCalls(_ count: Int) -> String {
        let formatted = DashboardTelemetryFormatting.formatCount(count)
        return "\(formatted) \(count == 1 ? "call" : "calls")"
    }

    internal static func formatNote(count: Int, singular: String, plural: String) -> String? {
        guard count > 0 else {
            return nil
        }
        let formatted = DashboardTelemetryFormatting.formatCount(count)
        return "\(formatted) \(count == 1 ? singular : plural)"
    }

    internal static func makeEdgeAccessibilityLabel(
        edge: ServiceGraphEdge,
        formattedThroughput: String,
        formattedErrorFraction: String,
        formattedP95: String
    ) -> String {
        let callsText =
            "\(DashboardTelemetryFormatting.formatCount(edge.calls)) observed "
            + (edge.calls == 1 ? "call" : "calls")
        let errorText =
            edge.errorFraction == nil
            ? "error rate unavailable"
            : "\(formattedErrorFraction) error rate"
        let p95Text = edge.p95Milliseconds == nil ? "p95 unavailable" : "p95 \(formattedP95)"
        let examplesCount = edge.examples.count
        let exampleText =
            examplesCount == 0
            ? "no example traces"
            : "\(examplesCount) example \(examplesCount == 1 ? "trace" : "traces")"
        return "\(edge.source) to \(edge.target), \(callsText), \(formattedThroughput), \(errorText), "
            + "\(p95Text), \(exampleText)"
    }

    internal static func selectDefaultEdgeID(
        from rows: [DashboardServiceGraphEdgeRow]
    ) -> ServiceGraphEdge.DirectedEdgeID? {
        rows.first(where: { $0.severity == .critical })?.id
            ?? rows.first(where: { $0.severity == .warning })?.id
            ?? rows.first?.id
    }

    private static func buildTruncationBanners(graph: ServiceGraph) -> [DashboardServiceGraphStatusBanner] {
        var banners: [DashboardServiceGraphStatusBanner] = []
        if graph.coverage.scanTruncated {
            banners.append(
                DashboardServiceGraphStatusBanner(
                    id: "scan-truncated",
                    systemImage: "exclamationmark.triangle.fill",
                    title: "Scan truncated — narrow time range",
                    detail: "Span scan cap reached before inspecting the full window.",
                    severity: .warning
                )
            )
        }
        if graph.coverage.edgesTruncated {
            let countText = DashboardTelemetryFormatting.formatCount(graph.edges.count)
            banners.append(
                DashboardServiceGraphStatusBanner(
                    id: "edges-truncated",
                    systemImage: "line.3.horizontal.decrease.circle",
                    title: "Edges capped at \(countText)",
                    detail: "Additional lower-volume dependencies were omitted.",
                    severity: .warning
                )
            )
        }
        if graph.truncated && banners.isEmpty {
            banners.append(
                DashboardServiceGraphStatusBanner(
                    id: "graph-truncated",
                    systemImage: "exclamationmark.triangle.fill",
                    title: "Results truncated",
                    detail: "A scan, edge, or example cap omitted data.",
                    severity: .warning
                )
            )
        }
        return banners
    }

    private static func buildCoverageItems(_ coverage: ServiceGraphCoverage) -> [DashboardServiceGraphCoverageItem] {
        let candidates = [
            DashboardServiceGraphCoverageItem(id: "orphans", label: "Orphans", spanCount: coverage.orphans),
            DashboardServiceGraphCoverageItem(
                id: "missing_service",
                label: "Missing service",
                spanCount: coverage.missingService
            ),
            DashboardServiceGraphCoverageItem(
                id: "ambiguous_spans",
                label: "Ambiguous spans",
                spanCount: coverage.ambiguousSpans
            ),
            DashboardServiceGraphCoverageItem(
                id: "ambiguous_parents",
                label: "Ambiguous parents",
                spanCount: coverage.ambiguousParents
            ),
            DashboardServiceGraphCoverageItem(
                id: "invalid_spans",
                label: "Invalid spans",
                spanCount: coverage.invalidSpans
            ),
            DashboardServiceGraphCoverageItem(id: "duplicates", label: "Duplicates", spanCount: coverage.duplicates),
            DashboardServiceGraphCoverageItem(
                id: "same_service",
                label: "Same-service calls",
                spanCount: coverage.sameService
            ),
        ]
        return candidates.filter { $0.spanCount > 0 }
    }

    private static func buildCoverageSummary(
        coverage: ServiceGraphCoverage,
        items: [DashboardServiceGraphCoverageItem]
    ) -> String? {
        guard !items.isEmpty || coverage.hasIncompleteCoverage else {
            return nil
        }
        let scannedText = DashboardTelemetryFormatting.formatCount(coverage.scannedSpans)
        if coverage.skippedIdentityCount > 0 {
            let skippedText = DashboardTelemetryFormatting.formatCount(coverage.skippedIdentityCount)
            return "\(scannedText) spans scanned · \(skippedText) skipped identities"
        }
        return "\(scannedText) spans scanned · incomplete coverage"
    }

    private static func makeDenseDiagramNotice(
        shownEdges: Int,
        totalEdges: Int,
        isCapped: Bool
    ) -> String? {
        guard isCapped, totalEdges > 0 else {
            return nil
        }
        let shownText = DashboardTelemetryFormatting.formatCount(shownEdges)
        let totalText = DashboardTelemetryFormatting.formatCount(totalEdges)
        return "Showing top \(shownText) of \(totalText) edges in diagram — all \(totalText) edges listed below"
    }

    private static func makeGlanceDenseNotice(
        shownDiagramEdges: Int,
        totalEdges: Int,
        isDiagramCapped: Bool
    ) -> String? {
        guard totalEdges > 0 else {
            return nil
        }
        let totalText = DashboardTelemetryFormatting.formatCount(totalEdges)
        if totalEdges > maxGlanceEdgeRows {
            let displayedText = DashboardTelemetryFormatting.formatCount(maxGlanceEdgeRows)
            return "Showing top \(displayedText) of \(totalText) edges"
        }
        if isDiagramCapped {
            let shownText = DashboardTelemetryFormatting.formatCount(shownDiagramEdges)
            return "Showing top \(shownText) of \(totalText) edges in diagram"
        }
        return nil
    }

    private static func computeOverallSeverity(_ rows: [DashboardServiceGraphEdgeRow]) -> ObserveSeverity {
        if rows.contains(where: { $0.severity == .critical }) {
            return .critical
        }
        if rows.contains(where: { $0.severity == .warning }) {
            return .warning
        }
        return .neutral
    }

    private static func makeSubtitle(edgeCount: Int, nodeCount: Int) -> String {
        guard edgeCount > 0 else {
            return "No dependencies"
        }
        let edgeText =
            "\(DashboardTelemetryFormatting.formatCount(edgeCount)) "
            + (edgeCount == 1 ? "edge" : "edges")
        let nodeText =
            "\(DashboardTelemetryFormatting.formatCount(nodeCount)) "
            + (nodeCount == 1 ? "service" : "services")
        return "\(edgeText) · \(nodeText)"
    }

    private static func makeAccessibilitySummary(
        edgeCount: Int,
        nodeCount: Int,
        samplingUnknown: Bool,
        truncationBanners: [DashboardServiceGraphStatusBanner],
        coverageSummary: String?
    ) -> String {
        var parts: [String] = []
        if edgeCount == 0 {
            parts.append("No service dependencies observed.")
        } else {
            parts.append(
                "\(DashboardTelemetryFormatting.formatCount(edgeCount)) directed "
                    + (edgeCount == 1 ? "dependency" : "dependencies")
                    + " across \(DashboardTelemetryFormatting.formatCount(nodeCount)) "
                    + (nodeCount == 1 ? "service" : "services") + "."
            )
        }
        if samplingUnknown {
            parts.append("Observed retained spans only; sampling rate unknown.")
        }
        for banner in truncationBanners {
            parts.append("\(banner.title).")
        }
        if let coverageSummary {
            parts.append("\(coverageSummary).")
        }
        return parts.joined(separator: " ")
    }
}
