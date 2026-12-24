// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete native SwiftUI renderer for the `service_graph` dashboard widget.
///
/// Combines a deterministic directed dependency diagram (``DashboardServiceGraphCanvasView``) with
/// an accessible edge list and example trace drill-down strip (``DashboardServiceGraphEdgeListView``),
/// surfacing sampling uncertainty, coverage diagnostics, and truncation notices honestly.
@MainActor
public struct DashboardServiceGraphWidgetView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let presentation: DashboardServiceGraphPresentation
    public let widthMode: DashboardLayoutWidthMode
    public let columnSpan: Int
    public let presentationMode: DashboardPresentationMode
    public let onOpenExample: ((ServiceGraphExample) -> Void)?

    @State private var selectedEdgeID: ServiceGraphEdge.DirectedEdgeID?
    @State private var isCoverageExpanded: Bool = false
    @State private var showDiagramInAccessibilityMode: Bool = false

    public init(
        presentation: DashboardServiceGraphPresentation,
        widthMode: DashboardLayoutWidthMode = .regular,
        columnSpan: Int = 12,
        presentationMode: DashboardPresentationMode = .viewer,
        onOpenExample: ((ServiceGraphExample) -> Void)? = nil
    ) {
        self.presentation = presentation
        self.widthMode = widthMode
        self.columnSpan = columnSpan
        self.presentationMode = presentationMode
        self.onOpenExample = onOpenExample
        _selectedEdgeID = State(initialValue: presentation.defaultSelectedEdgeID)
    }

    private var isGlance: Bool {
        presentationMode == .glance
    }

    internal var displayedGlanceEdges: [DashboardServiceGraphEdgeRow] {
        Array(presentation.edges.prefix(DashboardServiceGraphBuilder.maxGlanceEdgeRows))
    }

    internal var activeDenseNotice: String? {
        presentation.denseNotice(for: presentationMode)
    }

    private var usesSideBySideLayout: Bool {
        !isGlance
            && widthMode == .regular
            && columnSpan >= 8
            && !dynamicTypeSize.isAccessibilitySize
    }

    private var effectiveSelectedEdgeID: ServiceGraphEdge.DirectedEdgeID? {
        if let selectedEdgeID, presentation.edgeRow(for: selectedEdgeID) != nil {
            return selectedEdgeID
        }
        return presentation.defaultSelectedEdgeID
    }

    public var body: some View {
        Group {
            if presentation.isEmpty {
                emptyGraphContent
            } else if isGlance {
                glanceContent
            } else {
                interactiveContent
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .onChange(of: presentation.edges.map(\.id)) { _, validIDs in
            if let current = selectedEdgeID, !validIDs.contains(current) {
                selectedEdgeID = presentation.defaultSelectedEdgeID
            } else if selectedEdgeID == nil {
                selectedEdgeID = presentation.defaultSelectedEdgeID
            }
        }
    }

    private var emptyGraphContent: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            DashboardWidgetEmptyView(
                systemImage: "point.3.connected.trianglepath.dotted",
                title: "No service dependencies",
                subtitle: emptySubtitle
            )
            if presentation.hasStatusNotices(for: presentationMode) {
                statusNoticesSection
            }
        }
    }

    private var emptySubtitle: String {
        let coverage = presentation.graph.coverage
        if coverage.scannedSpans > 0 {
            let scanned = DashboardTelemetryFormatting.formatCount(coverage.scannedSpans)
            return "Scanned \(scanned) retained spans with no cross-service parent-child edges."
        }
        return "No retained cross-service span dependencies were observed in this window."
    }

    private var glanceContent: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            DashboardServiceGraphCanvasView(
                nodes: presentation.diagramNodes,
                edges: presentation.diagramEdges,
                selectedEdgeID: nil,
                isInteractive: false
            )
            .frame(minHeight: 140, maxHeight: 180)

            DashboardServiceGraphEdgeListView(
                edges: displayedGlanceEdges,
                selectedEdgeID: nil,
                isInteractive: false
            )

            if presentation.hasStatusNotices(for: presentationMode) {
                statusNoticesSection
            }
        }
    }

    private var interactiveContent: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if presentation.hasStatusNotices(for: presentationMode) {
                statusNoticesSection
            }

            if usesSideBySideLayout {
                HStack(alignment: .top, spacing: ObserveSpacing.md) {
                    diagramSection
                        .frame(maxWidth: .infinity, minHeight: 220)
                    edgeListSection
                        .frame(maxWidth: .infinity)
                }
            } else {
                VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                    if dynamicTypeSize.isAccessibilitySize {
                        accessibilityDiagramToggle
                        if showDiagramInAccessibilityMode {
                            diagramSection
                                .frame(minHeight: 200)
                        }
                    } else {
                        diagramSection
                            .frame(minHeight: 190, maxHeight: 240)
                    }
                    edgeListSection
                }
            }
        }
    }

    private var accessibilityDiagramToggle: some View {
        Button {
            showDiagramInAccessibilityMode.toggle()
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: showDiagramInAccessibilityMode ? "chevron.down" : "chevron.right")
                    .font(ObserveTypography.captionSemibold)
                    .accessibilityHidden(true)
                Text(showDiagramInAccessibilityMode ? "Hide dependency diagram" : "Show dependency diagram")
                    .font(ObserveTypography.captionSemibold)
            }
            .foregroundStyle(ObserveColors.accentText)
            .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
        }
        .buttonStyle(.plain)
    }

    private var diagramSection: some View {
        DashboardServiceGraphCanvasView(
            nodes: presentation.diagramNodes,
            edges: presentation.diagramEdges,
            selectedEdgeID: effectiveSelectedEdgeID,
            isInteractive: true,
            onSelectEdge: { edgeID in
                selectedEdgeID = edgeID
            }
        )
    }

    private var edgeListSection: some View {
        DashboardServiceGraphEdgeListView(
            edges: presentation.edges,
            selectedEdgeID: effectiveSelectedEdgeID,
            isInteractive: true,
            onSelectEdge: { edgeID in
                selectedEdgeID = edgeID
            },
            onOpenExample: onOpenExample
        )
    }
}

extension DashboardServiceGraphWidgetView {
    private var statusNoticesSection: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if let samplingNotice = presentation.samplingNotice {
                statusPill(
                    systemImage: "waveform.path.ecg",
                    text: samplingNotice,
                    severity: .neutral
                )
            }

            ForEach(presentation.truncationBanners) { banner in
                statusPill(
                    systemImage: banner.systemImage,
                    text: banner.title,
                    severity: banner.severity
                )
            }

            if let denseNotice = activeDenseNotice {
                statusPill(
                    systemImage: "square.grid.2x2",
                    text: denseNotice,
                    severity: .neutral
                )
            }

            if let coverageSummary = presentation.coverageSummary {
                coverageSection(summary: coverageSummary)
            }
        }
    }

    @ViewBuilder
    private func coverageSection(summary: String) -> some View {
        if isGlance || presentation.coverageItems.isEmpty {
            statusPill(
                systemImage: "eye.trianglebadge.exclamationmark",
                text: summary,
                severity: presentation.graph.coverage.hasIncompleteCoverage ? .warning : .neutral
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                coverageToggleButton(summary: summary)
                if isCoverageExpanded {
                    coverageBreakdownChips
                }
            }
        }
    }

    private func coverageToggleButton(summary: String) -> some View {
        Button {
            isCoverageExpanded.toggle()
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "eye.trianglebadge.exclamationmark")
                    .font(ObserveTypography.captionSemibold)
                    .accessibilityHidden(true)
                Text(summary)
                    .font(ObserveTypography.caption)
                    .multilineTextAlignment(.leading)
                Spacer(minLength: ObserveSpacing.xs)
                Image(systemName: isCoverageExpanded ? "chevron.up" : "chevron.down")
                    .font(ObserveTypography.microLabel)
                    .accessibilityHidden(true)
            }
            .foregroundStyle(
                presentation.graph.coverage.hasIncompleteCoverage
                    ? ObserveColors.severityWarning
                    : ObserveColors.textSecondary
            )
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget)
            .background(ObserveColors.surfaceControl, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm)
                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Span coverage details: \(summary)")
        .accessibilityHint(isCoverageExpanded ? "Collapses span breakdown." : "Expands skipped span breakdown.")
    }

    private var coverageBreakdownChips: some View {
        ObserveFlowLayout(horizontalSpacing: ObserveSpacing.sm, verticalSpacing: ObserveSpacing.xs) {
            ForEach(presentation.coverageItems) { item in
                Text("\(item.label): \(DashboardTelemetryFormatting.formatCount(item.spanCount))")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .padding(.horizontal, ObserveSpacing.xs)
                    .padding(.vertical, 2)
                    .background(ObserveColors.surfaceRecessed, in: Capsule())
            }
        }
    }

    private func statusPill(
        systemImage: String,
        text: String,
        severity: ObserveSeverity
    ) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            Image(systemName: systemImage)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(severity == .neutral ? ObserveColors.textTertiary : severity.color)
                .accessibilityHidden(true)
            Text(text)
                .font(ObserveTypography.caption)
                .foregroundStyle(severity == .neutral ? ObserveColors.textSecondary : severity.color)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            severity == .neutral ? ObserveColors.surfaceControl : severity.surfaceColor,
            in: RoundedRectangle(cornerRadius: ObserveRadius.sm)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(severity == .neutral ? ObserveColors.borderSubtle : severity.borderColor, lineWidth: 1)
        )
        .accessibilityElement(children: .combine)
    }
}
