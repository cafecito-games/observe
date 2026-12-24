// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

extension StateDiagramCanvasView {
    internal func drawComposites(in context: inout GraphicsContext) {
        let composites = layout.states
            .filter { $0.kind == .composite }
            .sorted { $0.depth < $1.depth }

        for composite in composites {
            let targetOverlay = overlay.overlaysByTarget[composite.id]
            let containerPath = RoundedRectangle(cornerRadius: 12, style: .continuous).path(in: composite.frame)
            context.fill(containerPath, with: .color(compositeFillColor(for: targetOverlay)))
            context.stroke(
                containerPath,
                with: .color(stateBorderColor(for: targetOverlay)),
                lineWidth: targetOverlay != nil ? 2.0 : 1.25
            )

            let dividerY = composite.frame.minY + composite.headerHeight
            let headerDivider = Path { path in
                path.move(to: CGPoint(x: composite.frame.minX, y: dividerY))
                path.addLine(to: CGPoint(x: composite.frame.maxX, y: dividerY))
            }
            context.stroke(headerDivider, with: .color(ObserveColors.borderSubtle), lineWidth: 1)
        }
    }

    internal func drawRegionDividers(in context: inout GraphicsContext) {
        for divider in layout.regionDividers {
            let line = Path { path in
                path.move(to: divider.start)
                path.addLine(to: divider.end)
            }
            context.stroke(
                line,
                with: .color(ObserveColors.borderStrong),
                style: StrokeStyle(lineWidth: 1.25, dash: [6, 4])
            )
        }
    }

    internal func drawTransitions(in context: inout GraphicsContext) {
        for transition in layout.transitions {
            let targetOverlay = overlay.overlaysByTarget[transition.selector]
            let color = transitionStrokeColor(for: targetOverlay)
            let lineWidth: CGFloat = targetOverlay != nil ? 2.2 : 1.5
            let path = transitionPath(for: transition.points)
            context.stroke(
                path,
                with: .color(color),
                style: StrokeStyle(lineWidth: lineWidth, lineCap: .round, lineJoin: .round)
            )
            drawArrowhead(for: transition.points, color: color, in: &context)
        }
    }

    internal func drawLeafStates(in context: inout GraphicsContext) {
        for state in layout.states where state.kind != .composite {
            switch state.kind {
            case .plain:
                drawPlainState(state, in: &context)
            case .start:
                let circle = Path(ellipseIn: state.frame)
                context.fill(circle, with: .color(ObserveColors.textPrimary))
            case .end:
                let outer = Path(ellipseIn: state.frame)
                context.fill(outer, with: .color(ObserveColors.surfaceCard))
                context.stroke(outer, with: .color(ObserveColors.textPrimary), lineWidth: 1.75)
                let inner = Path(ellipseIn: state.frame.insetBy(dx: 5.5, dy: 5.5))
                context.fill(inner, with: .color(ObserveColors.textPrimary))
            case .fork, .join:
                let bar = RoundedRectangle(cornerRadius: 3, style: .continuous).path(in: state.frame)
                context.fill(bar, with: .color(ObserveColors.textPrimary))
            case .choice:
                let diamond = diamondPath(in: state.frame)
                context.fill(diamond, with: .color(ObserveColors.surfaceCard))
                context.stroke(diamond, with: .color(ObserveColors.borderStrong), lineWidth: 1.5)
            case .composite:
                break
            }
        }
    }

    internal func drawNotes(in context: inout GraphicsContext) {
        for note in layout.notes {
            if let start = note.connectorStart, let end = note.connectorEnd {
                let connector = Path { path in
                    path.move(to: start)
                    path.addLine(to: end)
                }
                context.stroke(
                    connector,
                    with: .color(ObserveColors.borderDefault),
                    style: StrokeStyle(lineWidth: 1.1, dash: [4, 4])
                )
            }
            let cardPath = noteCardPath(in: note.frame)
            context.fill(cardPath, with: .color(ObserveColors.surfaceElevated))
            context.stroke(cardPath, with: .color(ObserveColors.borderDefault), lineWidth: 1)
        }
    }

    private func drawPlainState(_ state: StateNodeLayout, in context: inout GraphicsContext) {
        let targetOverlay = overlay.overlaysByTarget[state.id]
        let fill = plainFillColor(for: targetOverlay)
        let border = stateBorderColor(for: targetOverlay)
        let lineWidth: CGFloat = targetOverlay != nil ? 2.0 : 1.25

        let rounded = RoundedRectangle(cornerRadius: 10, style: .continuous).path(in: state.frame)
        context.fill(rounded, with: .color(fill))
        context.stroke(rounded, with: .color(border), lineWidth: lineWidth)

        if state.showsDescriptionDivider {
            let dividerY = state.frame.minY + state.headerHeight
            let divider = Path { path in
                path.move(to: CGPoint(x: state.frame.minX + 1, y: dividerY))
                path.addLine(to: CGPoint(x: state.frame.maxX - 1, y: dividerY))
            }
            context.stroke(divider, with: .color(ObserveColors.borderSubtle), lineWidth: 1)
        }
    }

    private func diamondPath(in rect: CGRect) -> Path {
        Path { path in
            path.move(to: CGPoint(x: rect.midX, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
            path.addLine(to: CGPoint(x: rect.midX, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.midY))
            path.closeSubpath()
        }
    }

    private func noteCardPath(in rect: CGRect) -> Path {
        let fold: CGFloat = 9
        return Path { path in
            path.move(to: CGPoint(x: rect.minX, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX - fold, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY + fold))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
            path.closeSubpath()
        }
    }

    private func transitionPath(for points: [CGPoint]) -> Path {
        Path { path in
            guard let first = points.first else { return }
            path.move(to: first)
            if points.count == 3 {
                path.addQuadCurve(to: points[2], control: points[1])
            } else if points.count == 4 {
                path.addCurve(to: points[3], control1: points[1], control2: points[2])
            } else {
                for point in points.dropFirst() {
                    path.addLine(to: point)
                }
            }
        }
    }

    private func drawArrowhead(
        for points: [CGPoint],
        color: Color,
        in context: inout GraphicsContext
    ) {
        guard points.count >= 2, let tip = points.last else { return }
        let previous = points[points.count - 2]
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

    internal func transitionStrokeColor(for targetOverlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let targetOverlay else {
            return ObserveColors.borderStrong
        }
        return severityBorderColor(targetOverlay.worstKnownSeverity)
    }

    internal func plainFillColor(for targetOverlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let targetOverlay else {
            return ObserveColors.surfaceCard
        }
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface
        case .warning: return ObserveColors.severityWarningSurface
        case .healthy: return ObserveColors.severityHealthySurface
        case .neutral: return ObserveColors.surfaceElevated
        }
    }

    internal func compositeFillColor(for targetOverlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let targetOverlay else {
            return ObserveColors.surfaceRecessed.opacity(0.65)
        }
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface.opacity(0.55)
        case .warning: return ObserveColors.severityWarningSurface.opacity(0.55)
        case .healthy: return ObserveColors.severityHealthySurface.opacity(0.55)
        case .neutral: return ObserveColors.surfaceRecessed.opacity(0.75)
        }
    }

    internal func stateBorderColor(for targetOverlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let targetOverlay else {
            return ObserveColors.borderDefault
        }
        return severityBorderColor(targetOverlay.worstKnownSeverity)
    }

    internal func severityBorderColor(_ severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical: return ObserveColors.severityCriticalBorder
        case .warning: return ObserveColors.severityWarningBorder
        case .healthy: return ObserveColors.severityHealthyBorder
        case .neutral: return ObserveColors.accentBorder
        }
    }

    internal func pillForegroundColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCritical
        case .warning: return ObserveColors.severityWarning
        case .healthy: return ObserveColors.severityHealthy
        case .neutral:
            return targetOverlay.hasNonFreshData ? ObserveColors.textSecondary : ObserveColors.textPrimary
        }
    }

    internal func pillBackgroundColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface
        case .warning: return ObserveColors.severityWarningSurface
        case .healthy: return ObserveColors.severityHealthySurface
        case .neutral: return ObserveColors.surfaceElevated
        }
    }

    internal func pillBorderColor(for targetOverlay: DashboardDiagramTargetOverlay) -> Color {
        switch targetOverlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalBorder
        case .warning: return ObserveColors.severityWarningBorder
        case .healthy: return ObserveColors.severityHealthyBorder
        case .neutral: return ObserveColors.borderDefault
        }
    }
}
