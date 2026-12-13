// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Pure SwiftUI local state diagram canvas rendering states, composite containers, concurrency
/// region dividers, pseudostates (`[*]`, `fork`, `join`, `choice`), transitions, notes, and live
/// metric severity/value overlays using semantic `ObserveColors` with zero network dependencies.
@MainActor
public struct StateDiagramCanvasView: View {
    public let layout: StateDiagramLayout
    public let overlay: DashboardDiagramOverlayModel
    public let isInteractive: Bool
    public let onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?

    public init(
        layout: StateDiagramLayout,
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
                drawComposites(in: &context)
                drawRegionDividers(in: &context)
                drawTransitions(in: &context)
                drawLeafStates(in: &context)
                drawNotes(in: &context)
            }
            .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)

            compositeHeaderLayer
            plainStateContentLayer
            transitionBadgeLayer
            noteTextLayer
        }
        .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)
    }

    /// Formats the pill badge text shown at a bound transition anchor (`<label> · <value>` when
    /// labeled, or `<value>` when unlabeled).
    public static func transitionBadgeText(
        labelText: String?,
        overlay: DashboardDiagramTargetOverlay
    ) -> String {
        if let labelText, !labelText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return "\(labelText) · \(overlay.primaryPillText)"
        }
        return overlay.primaryPillText
    }

    // MARK: - Composite State Headers

    private var compositeHeaderLayer: some View {
        ForEach(Self.orderedCompositeStates(in: layout)) { state in
            let targetOverlay = overlay.overlaysByTarget[state.id]
            compositeHeaderView(state: state, targetOverlay: targetOverlay)
        }
    }

    @ViewBuilder
    private func compositeHeaderView(
        state: StateNodeLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let hitRect = Self.interactiveHitRect(for: state)
        let headerContent = HStack(spacing: ObserveSpacing.xs) {
            VStack(alignment: .leading, spacing: 1) {
                Text(state.title)
                    .font(ObserveTypography.sectionHeader)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
                ForEach(Array(state.descriptions.enumerated()), id: \.offset) { _, description in
                    Text(description)
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                }
            }
            Spacer(minLength: ObserveSpacing.xs)
            if let targetOverlay {
                metricOverlayPill(text: targetOverlay.primaryPillText, targetOverlay: targetOverlay)
            }
        }
        .padding(.horizontal, 12)
        .frame(width: hitRect.width, height: hitRect.height)
        .contentShape(Rectangle())

        if let targetOverlay, isInteractive, let onSelectTarget {
            Button {
                onSelectTarget(targetOverlay)
            } label: {
                headerContent
            }
            .buttonStyle(.plain)
            .position(x: hitRect.midX, y: hitRect.midY)
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            headerContent
                .position(x: hitRect.midX, y: hitRect.midY)
                .accessibilityLabel(targetOverlay?.accessibleStatusText ?? state.title)
        }
    }

    // MARK: - Plain State Content & Live Metric Pills

    private var plainStateContentLayer: some View {
        ForEach(Self.orderedPlainStates(in: layout)) { state in
            let targetOverlay = overlay.overlaysByTarget[state.id]
            plainStateOverlayView(state: state, targetOverlay: targetOverlay)
        }
    }

    @ViewBuilder
    private func plainStateOverlayView(
        state: StateNodeLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let content = VStack(spacing: 3) {
            Text(state.title)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .frame(height: max(18, state.headerHeight - 6))

            if !state.descriptions.isEmpty {
                VStack(spacing: 2) {
                    ForEach(Array(state.descriptions.enumerated()), id: \.offset) { _, description in
                        Text(description)
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .multilineTextAlignment(.center)
                            .lineLimit(3)
                    }
                }
                .padding(.top, 2)
            }

            if let targetOverlay {
                metricOverlayPill(text: targetOverlay.primaryPillText, targetOverlay: targetOverlay)
                    .padding(.top, 2)
            } else {
                Spacer(minLength: 0)
            }
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
        .frame(width: state.frame.width, height: state.frame.height)
        .contentShape(Rectangle())

        if let targetOverlay, isInteractive, let onSelectTarget {
            Button {
                onSelectTarget(targetOverlay)
            } label: {
                content
            }
            .buttonStyle(.plain)
            .position(x: state.frame.midX, y: state.frame.midY)
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            content
                .position(x: state.frame.midX, y: state.frame.midY)
                .accessibilityLabel(targetOverlay?.accessibleStatusText ?? state.title)
        }
    }

    // MARK: - Transition Badges

    private var transitionBadgeLayer: some View {
        ForEach(layout.transitions) { transition in
            let targetOverlay = overlay.overlaysByTarget[transition.selector]
            if transition.labelText != nil || targetOverlay != nil {
                transitionBadgeView(transition: transition, targetOverlay: targetOverlay)
            }
        }
    }

    @ViewBuilder
    private func transitionBadgeView(
        transition: StateTransitionLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let badgeBounds = Self.transitionBadgeBounds(for: transition)
        if let targetOverlay {
            let badgeText = Self.transitionBadgeText(labelText: transition.labelText, overlay: targetOverlay)
            let pill = metricOverlayPill(text: badgeText, targetOverlay: targetOverlay)
                .frame(maxWidth: badgeBounds.width, maxHeight: badgeBounds.height)
                .contentShape(Capsule())

            if isInteractive, let onSelectTarget {
                Button {
                    onSelectTarget(targetOverlay)
                } label: {
                    pill
                }
                .buttonStyle(.plain)
                .position(transition.labelCenter)
                .accessibilityLabel(targetOverlay.accessibleStatusText)
                .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
            } else {
                pill
                    .position(transition.labelCenter)
                    .accessibilityLabel(targetOverlay.accessibleStatusText)
            }
        } else if let labelText = transition.labelText {
            Text(labelText)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)
                .truncationMode(.tail)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(ObserveColors.surfaceCard.opacity(0.94), in: Capsule())
                .overlay(Capsule().stroke(ObserveColors.borderSubtle, lineWidth: 1))
                .frame(maxWidth: badgeBounds.width, maxHeight: badgeBounds.height)
                .position(transition.labelCenter)
                .accessibilityLabel(
                    "\(transition.fromDisplay) to \(transition.toDisplay) (\(labelText))"
                )
        }
    }

    // MARK: - Notes

    private var noteTextLayer: some View {
        ForEach(layout.notes) { note in
            Text(note.text)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textSecondary)
                .multilineTextAlignment(.leading)
                .padding(.horizontal, 8)
                .padding(.vertical, 6)
                .frame(width: note.frame.width, height: note.frame.height, alignment: .topLeading)
                .position(x: note.frame.midX, y: note.frame.midY)
                .accessibilityLabel("Note: \(note.text)")
        }
    }

    // MARK: - Shared Pill Styling

    private func metricOverlayPill(
        text: String,
        targetOverlay: DashboardDiagramTargetOverlay
    ) -> some View {
        HStack(spacing: 3) {
            if targetOverlay.hasStaleData || targetOverlay.hasPartialData {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 8, weight: .bold))
            }
            Text(text)
                .font(ObserveTypography.codeCompact)
                .monospacedDigit()
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .foregroundStyle(pillForegroundColor(for: targetOverlay))
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(pillBackgroundColor(for: targetOverlay), in: Capsule())
        .overlay(
            Capsule().stroke(pillBorderColor(for: targetOverlay), lineWidth: 1)
        )
    }
}

extension StateDiagramCanvasView {
    /// Returns composite states ordered outermost-to-innermost (ascending `depth`) for back-to-front
    /// SwiftUI layer rendering so inner composites and nested child states win hit testing.
    public static func orderedCompositeStates(in layout: StateDiagramLayout) -> [StateNodeLayout] {
        layout.states
            .filter { $0.kind == .composite }
            .sorted { $0.depth < $1.depth }
    }

    /// Returns plain states ordered by ascending `depth` so deeper nested states render on top.
    public static func orderedPlainStates(in layout: StateDiagramLayout) -> [StateNodeLayout] {
        layout.states
            .filter { $0.kind == .plain }
            .sorted { $0.depth < $1.depth }
    }

    /// Returns the interactive hit rectangle for `state`: strictly the header band for composites
    /// (so composite frames never swallow taps on nested child states) and the full frame for plain states.
    public static func interactiveHitRect(for state: StateNodeLayout) -> CGRect {
        if state.kind == .composite {
            return CGRect(
                x: state.frame.minX,
                y: state.frame.minY,
                width: state.frame.width,
                height: state.headerHeight
            )
        }
        return state.frame
    }

    /// Returns the reserved bounding rectangle allocated for a transition's label or live pill.
    public static func transitionBadgeBounds(for transition: StateTransitionLayout) -> CGRect {
        StateDiagramLayoutEngine.estimatedTransitionLabelRect(
            center: transition.labelCenter,
            labelText: transition.labelText
        )
    }

    /// Resolves which bound target receives a tap at `point` following the exact front-to-back
    /// interactive layer precedence: transition badges, then plain states, then composite headers.
    public static func hitTestTargetID(
        at point: CGPoint,
        in layout: StateDiagramLayout,
        overlay: DashboardDiagramOverlayModel
    ) -> String? {
        for transition in layout.transitions.reversed() where overlay.overlaysByTarget[transition.selector] != nil {
            if transitionBadgeBounds(for: transition).contains(point) {
                return transition.selector
            }
        }
        for state in orderedPlainStates(in: layout).reversed() where overlay.overlaysByTarget[state.id] != nil {
            if interactiveHitRect(for: state).contains(point) {
                return state.id
            }
        }
        for composite in orderedCompositeStates(in: layout).reversed()
        where overlay.overlaysByTarget[composite.id] != nil {
            if interactiveHitRect(for: composite).contains(point) {
                return composite.id
            }
        }
        return nil
    }
}
