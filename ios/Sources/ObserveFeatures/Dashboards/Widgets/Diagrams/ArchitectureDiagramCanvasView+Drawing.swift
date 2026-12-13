// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension ArchitectureDiagramCanvasView {
    internal var edgeOverlayLayer: some View {
        ForEach(layout.edges) { edge in
            let targetOverlay = overlay.overlaysByTarget[edge.selector]
            if edge.labelText != nil || targetOverlay != nil {
                edgeOverlayView(edge: edge, targetOverlay: targetOverlay)
            }
        }
    }

    @ViewBuilder
    internal func edgeOverlayView(
        edge: ArchitectureEdgeLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let content = VStack(spacing: 2) {
            if let labelText = edge.labelText {
                Text(labelText)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background(ObserveColors.surfaceCard.opacity(0.94), in: Capsule())
                    .overlay(Capsule().stroke(ObserveColors.borderSubtle, lineWidth: 0.75))
            }
            if let targetOverlay {
                metricPill(for: targetOverlay)
            }
        }
        .position(edge.labelCenter)

        if let targetOverlay, isInteractive, let onSelectTarget {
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
                .accessibilityLabel(
                    targetOverlay?.accessibleStatusText
                        ?? "Connection \(edge.labelText ?? edge.selector)"
                )
        }
    }

    internal func metricPill(for targetOverlay: DashboardDiagramTargetOverlay) -> some View {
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
        .foregroundStyle(ArchitectureDiagramVisualStyle.pillForegroundColor(for: targetOverlay))
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(ArchitectureDiagramVisualStyle.pillBackgroundColor(for: targetOverlay), in: Capsule())
        .overlay(
            Capsule().stroke(ArchitectureDiagramVisualStyle.pillBorderColor(for: targetOverlay), lineWidth: 1)
        )
    }

    internal func drawGroupContainers(in context: inout GraphicsContext) {
        for group in layout.groups {
            let state = ArchitectureDiagramVisualStyle.groupState(for: group.id, in: overlay)
            let path = RoundedRectangle(cornerRadius: 14, style: .continuous).path(in: group.frame)
            context.fill(path, with: .color(ArchitectureDiagramVisualStyle.groupFillColor(for: state)))

            let lineWidth: CGFloat = state.showsHealthBadge ? 1.75 : 1.25
            context.stroke(
                path,
                with: .color(ArchitectureDiagramVisualStyle.groupBorderColor(for: state)),
                style: StrokeStyle(lineWidth: lineWidth, dash: [6, 4])
            )

            let dividerY = group.headerFrame.maxY
            let divider = Path { line in
                line.move(to: CGPoint(x: group.frame.minX + 10, y: dividerY))
                line.addLine(to: CGPoint(x: group.frame.maxX - 10, y: dividerY))
            }
            context.stroke(divider, with: .color(ObserveColors.borderSubtle), lineWidth: 0.75)
        }
    }

    internal func drawServiceCards(in context: inout GraphicsContext) {
        for service in layout.services {
            let state = ArchitectureDiagramVisualStyle.targetState(for: service.id, in: overlay)
            let cardPath = RoundedRectangle(cornerRadius: 12, style: .continuous).path(in: service.frame)
            context.fill(cardPath, with: .color(ArchitectureDiagramVisualStyle.serviceFillColor(for: state)))

            let lineWidth: CGFloat = state == .unboundNeutral ? 1.25 : 2.0
            context.stroke(
                cardPath,
                with: .color(ArchitectureDiagramVisualStyle.serviceBorderColor(for: state)),
                lineWidth: lineWidth
            )
        }
    }

    internal func drawJunctions(in context: inout GraphicsContext) {
        for junction in layout.junctions {
            let dotRect = CGRect(
                x: junction.center.x - 4,
                y: junction.center.y - 4,
                width: 8,
                height: 8
            )
            let dotPath = Path(ellipseIn: dotRect)
            context.fill(dotPath, with: .color(ObserveColors.borderStrong))
            context.stroke(dotPath, with: .color(ObserveColors.surfaceCard), lineWidth: 1.5)
        }
    }

    internal func drawEdges(in context: inout GraphicsContext) {
        for edge in layout.edges {
            guard edge.points.count >= 2 else { continue }
            let state = ArchitectureDiagramVisualStyle.targetState(for: edge.selector, in: overlay)
            let strokeColor = ArchitectureDiagramVisualStyle.connectionStrokeColor(for: state)
            let lineWidth: CGFloat = state == .unboundNeutral ? 1.5 : 2.25

            let polyline = Path { path in
                path.move(to: edge.points[0])
                for point in edge.points.dropFirst() {
                    path.addLine(to: point)
                }
            }
            context.stroke(
                polyline,
                with: .color(strokeColor),
                style: StrokeStyle(lineWidth: lineWidth, lineCap: .round, lineJoin: .round)
            )

            if edge.leftArrow {
                drawArrowhead(at: edge.points[0], from: edge.points[1], color: strokeColor, in: &context)
            }
            if edge.rightArrow, let endPoint = edge.points.last {
                drawArrowhead(
                    at: endPoint,
                    from: edge.points[edge.points.count - 2],
                    color: strokeColor,
                    in: &context
                )
            }
        }
    }

    private func drawArrowhead(
        at tip: CGPoint,
        from previous: CGPoint,
        color: Color,
        in context: inout GraphicsContext
    ) {
        let angle = atan2(tip.y - previous.y, tip.x - previous.x)
        let length: CGFloat = 9
        let spread: CGFloat = .pi / 6
        let leftWing = CGPoint(
            x: tip.x - length * cos(angle - spread),
            y: tip.y - length * sin(angle - spread)
        )
        let rightWing = CGPoint(
            x: tip.x - length * cos(angle + spread),
            y: tip.y - length * sin(angle + spread)
        )
        let head = Path { path in
            path.move(to: tip)
            path.addLine(to: leftWing)
            path.addLine(to: rightWing)
            path.closeSubpath()
        }
        context.fill(head, with: .color(color))
    }
}
