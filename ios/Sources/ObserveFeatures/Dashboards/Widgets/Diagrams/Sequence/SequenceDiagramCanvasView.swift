// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Accessible summary entry produced in deterministic visual order for VoiceOver verification.
public struct SequenceAccessibleElementSummary: Sendable, Equatable {
    public let id: String
    public let label: String
    public let hint: String?

    public init(id: String, label: String, hint: String? = nil) {
        self.id = id
        self.label = label
        self.hint = hint
    }
}

/// Pure SwiftUI local Mermaid `sequenceDiagram` canvas rendering participants (all 8 kinds),
/// boxes, lifelines, activations, fragments, rects, 26 arrow operators, notes, and live metric
/// severity/value overlays using semantic `ObserveColors` with zero network dependencies.
@MainActor
public struct SequenceDiagramCanvasView: View {
    public let layout: SequenceDiagramLayout
    public let overlay: DashboardDiagramOverlayModel
    public let isInteractive: Bool
    public let onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?

    @Environment(\.colorScheme) private var colorScheme

    public init(
        layout: SequenceDiagramLayout,
        overlay: DashboardDiagramOverlayModel,
        isInteractive: Bool = true,
        onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)? = nil
    ) {
        self.layout = layout
        self.overlay = overlay
        self.isInteractive = isInteractive
        self.onSelectTarget = onSelectTarget
    }

    public var body: some View {
        ZStack(alignment: .topLeading) {
            Canvas { context, _ in
                SequenceDiagramCanvasDrawing.drawRects(layout.rects, colorScheme: colorScheme, in: &context)
                SequenceDiagramCanvasDrawing.drawBoxes(layout.boxes, colorScheme: colorScheme, in: &context)
                SequenceDiagramCanvasDrawing.drawLifelines(layout.lifelines, in: &context)
                SequenceDiagramCanvasDrawing.drawActivations(layout.activations, in: &context)
                SequenceDiagramCanvasDrawing.drawFragments(layout.fragments, in: &context)
                SequenceDiagramCanvasDrawing.drawParticipants(layout.participants, overlay: overlay, in: &context)
                SequenceDiagramCanvasDrawing.drawMessages(layout.messages, overlay: overlay, in: &context)
                SequenceDiagramCanvasDrawing.drawNotes(layout.notes, in: &context)
            }
            .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)
            .accessibilityHidden(true)

            titleLayer
            noteTextLayer
            participantOverlayLayer
            messageOverlayLayer
        }
        .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)
    }
}

extension SequenceDiagramCanvasView {
    /// Resolves the bound overlay target at `point` inside `layout` if `point` hits a bound
    /// participant header/badge or bound annotated message row.
    public nonisolated static func hitTest(
        at point: CGPoint,
        in layout: SequenceDiagramLayout,
        overlay: DashboardDiagramOverlayModel
    ) -> DashboardDiagramTargetOverlay? {
        // Check messages first so a message pill/row takes precedence where bounds approach a column.
        for hitTarget in layout.hitTargets.reversed() {
            guard hitTarget.frame.contains(point),
                let targetOverlay = overlay.overlaysByTarget[hitTarget.targetID]
            else {
                continue
            }
            return targetOverlay
        }
        return nil
    }

    /// Produces structured VoiceOver elements in deterministic visual order: optional title/accTitle/
    /// accDescr summary, followed by bound participants in column order, followed by bound annotated
    /// messages in top-to-bottom sequence order.
    public nonisolated static func accessibilitySummaryElements(
        layout: SequenceDiagramLayout,
        overlay: DashboardDiagramOverlayModel
    ) -> [SequenceAccessibleElementSummary] {
        var elements: [SequenceAccessibleElementSummary] = []

        let headingParts = [
            layout.accTitle.isEmpty ? layout.title : layout.accTitle,
            layout.accDescr.isEmpty ? nil : layout.accDescr,
        ].compactMap { $0 }.filter { !$0.isEmpty }
        if !headingParts.isEmpty {
            elements.append(
                SequenceAccessibleElementSummary(
                    id: "sequence-header",
                    label: headingParts.joined(separator: ". "),
                    hint: nil
                )
            )
        }

        for participant in layout.participants {
            guard let targetOverlay = overlay.overlaysByTarget[participant.id] else { continue }
            elements.append(
                SequenceAccessibleElementSummary(
                    id: "participant-\(participant.id)",
                    label: targetOverlay.accessibleStatusText,
                    hint: "Opens scoped telemetry for \(targetOverlay.displayLabel)."
                )
            )
        }

        for message in layout.messages {
            guard let observeID = message.observeID,
                let targetOverlay = overlay.overlaysByTarget[observeID]
            else {
                continue
            }
            elements.append(
                SequenceAccessibleElementSummary(
                    id: "message-\(observeID)",
                    label: targetOverlay.accessibleStatusText,
                    hint: "Opens scoped telemetry for \(targetOverlay.displayLabel)."
                )
            )
        }
        return elements
    }

    // MARK: - Title & Notes

    @ViewBuilder
    private var titleLayer: some View {
        let accessibleHeading = [
            layout.accTitle.isEmpty ? layout.title : layout.accTitle,
            layout.accDescr.isEmpty ? nil : layout.accDescr,
        ].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ". ")

        if let title = layout.title, let titleFrame = layout.titleFrame {
            Text(title)
                .font(ObserveTypography.sectionHeader)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .frame(width: titleFrame.width, height: titleFrame.height)
                .position(x: titleFrame.midX, y: titleFrame.midY)
                .accessibilityLabel(accessibleHeading.isEmpty ? title : accessibleHeading)
                .accessibilityAddTraits(.isHeader)
        } else if !accessibleHeading.isEmpty {
            Color.clear
                .frame(width: 1, height: 1)
                .accessibilityElement()
                .accessibilityLabel(accessibleHeading)
                .accessibilityAddTraits(.isHeader)
        }
    }

    private var noteTextLayer: some View {
        ForEach(layout.notes) { note in
            Text(note.text)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 8)
                .padding(.vertical, 5)
                .frame(width: note.frame.width - 6, height: note.frame.height - 4)
                .position(x: note.frame.midX, y: note.frame.midY)
                .accessibilityHidden(true)
        }
    }

    // MARK: - Participant Overlays

    private var participantOverlayLayer: some View {
        ForEach(layout.participants) { participant in
            let targetOverlay = overlay.overlaysByTarget[participant.id]
            participantHeaderView(participant: participant, targetOverlay: targetOverlay)
            if let footerFrame = participant.footerFrame {
                participantLabelText(
                    label: participant.label,
                    kind: participant.kind,
                    in: footerFrame
                )
                .position(x: footerFrame.midX, y: footerFrame.midY)
                .accessibilityHidden(true)
            }
        }
    }

    @ViewBuilder
    private func participantHeaderView(
        participant: SequenceParticipantColumn,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let labelView = participantLabelText(
            label: participant.label,
            kind: participant.kind,
            in: participant.headerFrame
        )

        if let targetOverlay {
            let groupHeight = (participant.badgeAnchor.y + 14) - participant.headerFrame.minY
            let groupWidth = max(participant.headerFrame.width, 128)
            let groupCenterY = participant.headerFrame.minY + groupHeight / 2
            let content = ZStack(alignment: .top) {
                labelView
                    .frame(width: participant.headerFrame.width, height: participant.headerFrame.height)
                metricOverlayPill(for: targetOverlay)
                    .offset(y: participant.headerFrame.height + 4)
            }
            .frame(width: groupWidth, height: groupHeight, alignment: .top)
            .position(x: participant.centerX, y: groupCenterY)

            if isInteractive, let onSelectTarget {
                Button {
                    onSelectTarget(targetOverlay)
                } label: {
                    content
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(targetOverlay.accessibleStatusText)
                .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
            } else {
                content
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(targetOverlay.accessibleStatusText)
            }
        } else {
            labelView
                .position(x: participant.headerFrame.midX, y: participant.headerFrame.midY)
                .accessibilityHidden(true)
        }
    }

    private func participantLabelText(
        label: String,
        kind: DashboardMermaidSequenceParticipantKind,
        in rect: CGRect
    ) -> some View {
        let hasTopGlyph =
            kind == .actor || kind == .boundary || kind == .control || kind == .entity
        let topPadding: CGFloat = hasTopGlyph ? 22 : (kind == .database ? 10 : 4)
        return Text(label)
            .font(ObserveTypography.captionSemibold)
            .foregroundStyle(ObserveColors.textPrimary)
            .lineLimit(2)
            .multilineTextAlignment(.center)
            .padding(.horizontal, 6)
            .padding(.top, topPadding)
            .padding(.bottom, 4)
            .frame(width: rect.width, height: rect.height)
    }

    // MARK: - Message Labels & Overlays

    private var messageOverlayLayer: some View {
        ForEach(layout.messages) { message in
            let targetOverlay = message.observeID.flatMap { overlay.overlaysByTarget[$0] }
            messageRowOverlayView(message: message, targetOverlay: targetOverlay)
        }
    }

    @ViewBuilder
    private func messageRowOverlayView(
        message: SequenceMessageRow,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let formattedLabel =
            message.autonumberPrefix.map { "\($0). \(message.displayText)" }
            ?? message.displayText

        if let targetOverlay {
            let content = ZStack(alignment: .topLeading) {
                Color.clear
                if !formattedLabel.isEmpty {
                    messageLabelChip(formattedLabel, isHighlighted: true)
                        .frame(width: message.labelFrame.width, height: message.labelFrame.height)
                        .position(
                            x: message.labelFrame.midX - message.hitFrame.minX,
                            y: message.labelFrame.midY - message.hitFrame.minY
                        )
                }
                metricOverlayPill(for: targetOverlay)
                    .position(
                        x: message.badgeAnchor.x - message.hitFrame.minX,
                        y: message.badgeAnchor.y - message.hitFrame.minY
                    )
            }
            .frame(width: message.hitFrame.width, height: message.hitFrame.height)
            .contentShape(Rectangle())
            .position(x: message.hitFrame.midX, y: message.hitFrame.midY)

            if isInteractive, let onSelectTarget {
                Button {
                    onSelectTarget(targetOverlay)
                } label: {
                    content
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(targetOverlay.accessibleStatusText)
                .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
            } else {
                content
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(targetOverlay.accessibleStatusText)
            }
        } else if !formattedLabel.isEmpty {
            messageLabelChip(formattedLabel, isHighlighted: false)
                .frame(width: message.labelFrame.width, height: message.labelFrame.height)
                .position(x: message.labelFrame.midX, y: message.labelFrame.midY)
                .accessibilityHidden(true)
        }
    }

    private func messageLabelChip(_ text: String, isHighlighted: Bool) -> some View {
        Text(text)
            .font(ObserveTypography.microLabel)
            .foregroundStyle(isHighlighted ? ObserveColors.textPrimary : ObserveColors.textSecondary)
            .lineLimit(2)
            .multilineTextAlignment(.center)
            .padding(.horizontal, 5)
            .padding(.vertical, 1)
            .background(ObserveColors.surfaceCard.opacity(0.92), in: Capsule())
    }

    private func metricOverlayPill(for targetOverlay: DashboardDiagramTargetOverlay) -> some View {
        HStack(spacing: 3) {
            if targetOverlay.hasStaleData || targetOverlay.hasPartialData {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 8, weight: .bold))
            }
            Text(targetOverlay.primaryPillText)
                .font(ObserveTypography.codeCompact)
                .monospacedDigit()
                .lineLimit(1)
        }
        .foregroundStyle(pillForegroundColor(for: targetOverlay))
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(pillBackgroundColor(for: targetOverlay), in: Capsule())
        .overlay(
            Capsule().stroke(pillBorderColor(for: targetOverlay), lineWidth: 1)
        )
    }

    private func pillForegroundColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCritical
        case .warning: return ObserveColors.severityWarning
        case .healthy: return ObserveColors.severityHealthy
        case .neutral:
            return targetOverlay.hasNonFreshData ? ObserveColors.textSecondary : ObserveColors.textPrimary
        }
    }

    private func pillBackgroundColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface
        case .warning: return ObserveColors.severityWarningSurface
        case .healthy: return ObserveColors.severityHealthySurface
        case .neutral: return ObserveColors.surfaceElevated
        }
    }

    private func pillBorderColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalBorder
        case .warning: return ObserveColors.severityWarningBorder
        case .healthy: return ObserveColors.severityHealthyBorder
        case .neutral: return ObserveColors.borderDefault
        }
    }
}
