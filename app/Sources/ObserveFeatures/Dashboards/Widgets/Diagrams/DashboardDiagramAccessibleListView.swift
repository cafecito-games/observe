// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Accessible tabular value list presenting every bound diagram target's label, formatted
/// readings, severity, and freshness state cleanly in both compact (iPhone) and regular (iPad) layouts.
@MainActor
public struct DashboardDiagramAccessibleListView: View {
    public let overlay: DashboardDiagramOverlayModel
    public let isInteractive: Bool
    public let onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?

    public init(
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool = true,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)? = nil
    ) {
        self.overlay = overlay
        self.isInteractive = isInteractive
        self.onSelectTarget = onSelectTarget
    }

    public var body: some View {
        if overlay.targetOverlays.isEmpty {
            Text("Static diagram with no live metric bindings.")
                .font(ObserveTypography.bodySecondary)
                .foregroundStyle(ObserveColors.textSecondary)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .center)
                .padding(ObserveSpacing.md)
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(overlay.targetOverlays) { targetOverlay in
                        targetRow(for: targetOverlay)
                    }
                }
                .padding(.vertical, ObserveSpacing.xxs)
            }
        }
    }

    @ViewBuilder
    private func targetRow(for targetOverlay: DashboardDiagramTargetOverlay) -> some View {
        let rowBody = targetRowContent(for: targetOverlay)
        if isInteractive, let onSelectTarget {
            Button {
                onSelectTarget(targetOverlay)
            } label: {
                rowBody
            }
            .buttonStyle(.plain)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            rowBody
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(targetOverlay.accessibleStatusText)
        }
    }

    private func targetRowContent(for targetOverlay: DashboardDiagramTargetOverlay) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            targetRowHeader(for: targetOverlay)
            ForEach(targetOverlay.readings) { reading in
                readingRow(for: reading)
            }
        }
        .padding(ObserveSpacing.sm)
        .background(ObserveColors.surfaceElevated, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
    }

    private func targetRowHeader(for targetOverlay: DashboardDiagramTargetOverlay) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Circle()
                .fill(severityDotColor(targetOverlay.worstKnownSeverity))
                .frame(width: 8, height: 8)
            Text(targetOverlay.displayLabel)
                .font(ObserveTypography.bodySemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
            if let kind = targetOverlay.targetKind {
                Text(kind.rawValue.capitalized)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background(ObserveColors.surfaceRecessed, in: Capsule())
            }
            Spacer(minLength: ObserveSpacing.xs)
            if targetOverlay.hasPartialData {
                Text("Partial")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.severityWarning)
            }
            if isInteractive && onSelectTarget != nil {
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
    }

    private func readingRow(for reading: DashboardDiagramBindingReading) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            if let label = MetricWidgetResolvedConfig.nonEmptyTrimmed(reading.label) {
                Text(label)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            } else if let queryOrFormula = reading.queryName ?? reading.formulaExpression {
                Text(queryOrFormula)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .lineLimit(1)
            }
            Spacer(minLength: ObserveSpacing.xs)
            Text(DashboardDiagramOverlayModel.formatAccessibleReadingSegment(reading))
                .font(ObserveTypography.codeCompact)
                .monospacedDigit()
                .foregroundStyle(readingColor(for: reading.status))
        }
    }

    private func severityDotColor(_ severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical: return ObserveColors.severityCritical
        case .warning: return ObserveColors.severityWarning
        case .healthy: return ObserveColors.severityHealthy
        case .neutral: return ObserveColors.severityNeutral
        }
    }

    private func readingColor(for status: DashboardDiagramBindingStatus) -> Color {
        switch status {
        case .value(_, _, let severity, let isStale, _):
            if isStale { return ObserveColors.severityWarning }
            switch severity {
            case .critical: return ObserveColors.severityCritical
            case .warning: return ObserveColors.severityWarning
            case .healthy: return ObserveColors.severityHealthy
            case .neutral: return ObserveColors.textPrimary
            }
        case .missing, .loading:
            return ObserveColors.textSecondary
        case .ambiguous:
            return ObserveColors.severityWarning
        case .failed:
            return ObserveColors.severityCritical
        }
    }
}
