// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Accessible directed edge list and selected-edge trace drill-down strip paired with
/// ``DashboardServiceGraphCanvasView``.
@MainActor
public struct DashboardServiceGraphEdgeListView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    public let edges: [DashboardServiceGraphEdgeRow]
    public let selectedEdgeID: ServiceGraphEdge.DirectedEdgeID?
    public let isInteractive: Bool
    public let onSelectEdge: ((ServiceGraphEdge.DirectedEdgeID) -> Void)?
    public let onOpenExample: ((ServiceGraphExample) -> Void)?

    public init(
        edges: [DashboardServiceGraphEdgeRow],
        selectedEdgeID: ServiceGraphEdge.DirectedEdgeID?,
        isInteractive: Bool = true,
        onSelectEdge: ((ServiceGraphEdge.DirectedEdgeID) -> Void)? = nil,
        onOpenExample: ((ServiceGraphExample) -> Void)? = nil
    ) {
        self.edges = edges
        self.selectedEdgeID = selectedEdgeID
        self.isInteractive = isInteractive
        self.onSelectEdge = onSelectEdge
        self.onOpenExample = onOpenExample
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(edges) { row in
                    edgeRowView(row)
                }
            }
            .background(ObserveColors.surfaceRecessed)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))

            if isInteractive, let selected = edges.first(where: { $0.id == selectedEdgeID }) {
                selectedEdgeDetailPanel(selected)
            }
        }
    }

    @ViewBuilder
    private func edgeRowView(_ row: DashboardServiceGraphEdgeRow) -> some View {
        let isSelected = selectedEdgeID == row.id
        if isInteractive {
            Button {
                onSelectEdge?(row.id)
            } label: {
                edgeRowContent(row: row, isSelected: isSelected)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(row.accessibilityLabel)
            .accessibilityHint("Selects directed dependency to inspect metrics and example traces.")
            .accessibilityAddTraits(isSelected ? .isSelected : [])
        } else {
            edgeRowContent(row: row, isSelected: false)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(row.accessibilityLabel)
        }
    }

    private func edgeRowContent(row: DashboardServiceGraphEdgeRow, isSelected: Bool) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .center, spacing: ObserveSpacing.xs) {
                Image(systemName: row.severitySymbolName)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(row.severity.color)
                    .accessibilityHidden(true)

                Text("\(row.edge.source) → \(row.edge.target)")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? nil : 1)

                Spacer(minLength: ObserveSpacing.xs)

                if row.hasReverseEdge {
                    Text("BIDIR")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .padding(.horizontal, ObserveSpacing.xs)
                        .padding(.vertical, 2)
                        .background(ObserveColors.surfaceControl, in: Capsule())
                }
            }

            ObserveFlowLayout(horizontalSpacing: ObserveSpacing.md, verticalSpacing: ObserveSpacing.xs) {
                metricChip(label: "calls", value: row.formattedCalls)
                metricChip(label: "rate", value: row.formattedThroughput)
                metricChip(label: "err", value: row.formattedErrorFraction, valueColor: row.severity.color)
                metricChip(label: "p95", value: row.formattedP95)
            }

            if row.unknownOutcomesNote != nil || row.missingDurationsNote != nil {
                annotationsLine(
                    unknownOutcomesNote: row.unknownOutcomesNote,
                    missingDurationsNote: row.missingDurationsNote
                )
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .frame(
            maxWidth: .infinity,
            minHeight: DashboardLayoutTokens.minimumTouchTarget,
            alignment: .leading
        )
        .background(isSelected ? ObserveColors.surfaceSelected : Color.clear)
        .overlay(alignment: .bottom) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
        .contentShape(Rectangle())
    }

    private func selectedEdgeDetailPanel(_ row: DashboardServiceGraphEdgeRow) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .center, spacing: ObserveSpacing.xs) {
                Image(systemName: row.severitySymbolName)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(row.severity.color)
                    .accessibilityHidden(true)
                Text("\(row.edge.source) → \(row.edge.target)")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? nil : 2)
            }

            ObserveFlowLayout(horizontalSpacing: ObserveSpacing.md, verticalSpacing: ObserveSpacing.xs) {
                metricChip(label: "observed", value: row.formattedCalls)
                metricChip(label: "throughput", value: row.formattedThroughput)
                metricChip(
                    label: "errors",
                    value: "\(row.formattedErrorFraction) "
                        + "(\(DashboardTelemetryFormatting.formatCount(row.edge.errors)))",
                    valueColor: row.severity.color
                )
                metricChip(label: "p95", value: row.formattedP95)
            }

            if row.unknownOutcomesNote != nil || row.missingDurationsNote != nil {
                annotationsLine(
                    unknownOutcomesNote: row.unknownOutcomesNote,
                    missingDurationsNote: row.missingDurationsNote
                )
            }

            exampleTracesSection(for: row)
        }
        .padding(ObserveSpacing.sm)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    @ViewBuilder
    private func exampleTracesSection(for row: DashboardServiceGraphEdgeRow) -> some View {
        if row.edge.examples.isEmpty {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "info.circle")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .accessibilityHidden(true)
                Text("No example traces available")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            }
            .frame(minHeight: DashboardLayoutTokens.minimumTouchTarget, alignment: .leading)
            .accessibilityElement(children: .combine)
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("EXAMPLE TRACES")
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)

                ObserveFlowLayout(horizontalSpacing: ObserveSpacing.xs, verticalSpacing: ObserveSpacing.xs) {
                    ForEach(Array(row.edge.examples.prefix(3))) { example in
                        exampleTraceButton(example)
                    }
                }

                if row.edge.examplesTruncated {
                    Text("More traces omitted")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
        }
    }

    private func exampleTraceButton(_ example: ServiceGraphExample) -> some View {
        let abbreviated = TraceWaterfallBuilder.abbreviatedTraceID(example.traceID)
        return Button {
            onOpenExample?(example)
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Image(systemName: "arrow.up.right.square")
                    .font(ObserveTypography.captionSemibold)
                    .accessibilityHidden(true)
                Text(abbreviated)
                    .font(ObserveTypography.codeCompact)
                Text(example.projectID)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .foregroundStyle(ObserveColors.accentText)
            .padding(.horizontal, ObserveSpacing.sm)
            .frame(
                minWidth: DashboardLayoutTokens.minimumTouchTarget,
                minHeight: DashboardLayoutTokens.minimumTouchTarget
            )
            .background(ObserveColors.accentSurface, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm)
                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
            )
        }
        .buttonStyle(.plain)
        .disabled(onOpenExample == nil)
        .accessibilityLabel("Open trace \(abbreviated) in project \(example.projectID)")
        .accessibilityHint("Opens Trace Detail scoped to this project and time window.")
    }

    private func metricChip(
        label: String,
        value: String,
        valueColor: Color = ObserveColors.textPrimary
    ) -> some View {
        HStack(spacing: 4) {
            Text(label)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
            Text(value)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(valueColor)
        }
    }

    private func annotationsLine(
        unknownOutcomesNote: String?,
        missingDurationsNote: String?
    ) -> some View {
        let combined = [unknownOutcomesNote, missingDurationsNote].compactMap { $0 }.joined(separator: " · ")
        return Text(combined)
            .font(ObserveTypography.caption)
            .foregroundStyle(ObserveColors.textTertiary)
    }
}
