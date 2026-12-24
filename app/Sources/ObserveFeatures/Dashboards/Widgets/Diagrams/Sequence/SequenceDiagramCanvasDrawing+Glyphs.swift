// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import ObserveKit
import ObserveUI
import SwiftUI

extension SequenceDiagramCanvasDrawing {
    static func drawParticipantSilhouette(
        kind: DashboardMermaidSequenceParticipantKind,
        in rect: CGRect,
        style: SilhouetteStyle,
        context: inout GraphicsContext
    ) {
        switch kind {
        case .participant:
            let path = RoundedRectangle(cornerRadius: 8, style: .continuous).path(in: rect)
            context.fill(path, with: .color(style.fill))
            context.stroke(path, with: .color(style.stroke), lineWidth: style.lineWidth)
        case .actor:
            let card = RoundedRectangle(cornerRadius: 8, style: .continuous).path(in: rect)
            context.fill(card, with: .color(style.fill))
            context.stroke(card, with: .color(style.stroke), lineWidth: style.lineWidth)
            drawActorGlyph(in: rect, stroke: style.stroke, context: &context)
        case .database:
            drawDatabaseCylinder(in: rect, style: style, context: &context)
        case .queue:
            drawQueuePipe(in: rect, style: style, context: &context)
        case .collections:
            drawCollectionsStack(in: rect, style: style, context: &context)
        case .boundary, .control, .entity:
            let card = RoundedRectangle(cornerRadius: 8, style: .continuous).path(in: rect)
            context.fill(card, with: .color(style.fill))
            context.stroke(card, with: .color(style.stroke), lineWidth: style.lineWidth)
            drawUMLGlyph(kind: kind, in: rect, stroke: style.stroke, context: &context)
        }
    }

    private static func drawActorGlyph(in rect: CGRect, stroke: Color, context: inout GraphicsContext) {
        let centerX = rect.midX
        let headRect = CGRect(x: centerX - 4, y: rect.minY + 5, width: 8, height: 8)
        context.stroke(Path(ellipseIn: headRect), with: .color(stroke), lineWidth: 1.4)

        let body = Path { path in
            path.move(to: CGPoint(x: centerX, y: headRect.maxY))
            path.addLine(to: CGPoint(x: centerX, y: headRect.maxY + 8))
            path.move(to: CGPoint(x: centerX - 6, y: headRect.maxY + 3))
            path.addLine(to: CGPoint(x: centerX + 6, y: headRect.maxY + 3))
            path.move(to: CGPoint(x: centerX, y: headRect.maxY + 8))
            path.addLine(to: CGPoint(x: centerX - 5, y: headRect.maxY + 14))
            path.move(to: CGPoint(x: centerX, y: headRect.maxY + 8))
            path.addLine(to: CGPoint(x: centerX + 5, y: headRect.maxY + 14))
        }
        context.stroke(body, with: .color(stroke), lineWidth: 1.4)
    }

    private static func drawDatabaseCylinder(
        in rect: CGRect,
        style: SilhouetteStyle,
        context: inout GraphicsContext
    ) {
        let capHeight = min(12, rect.height * 0.24)
        let halfCap = capHeight / 2
        let body = Path { path in
            path.move(to: CGPoint(x: rect.minX, y: rect.minY + halfCap))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY - halfCap))
            path.addQuadCurve(
                to: CGPoint(x: rect.maxX, y: rect.maxY - halfCap),
                control: CGPoint(x: rect.midX, y: rect.maxY + halfCap * 0.6)
            )
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY + halfCap))
            path.closeSubpath()
        }
        let topEllipse = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: capHeight)
        context.fill(body, with: .color(style.fill))
        context.fill(Path(ellipseIn: topEllipse), with: .color(style.fill))
        context.stroke(body, with: .color(style.stroke), lineWidth: style.lineWidth)
        context.stroke(Path(ellipseIn: topEllipse), with: .color(style.stroke), lineWidth: style.lineWidth)
    }

    private static func drawQueuePipe(
        in rect: CGRect,
        style: SilhouetteStyle,
        context: inout GraphicsContext
    ) {
        let capWidth = min(12, rect.width * 0.14)
        let pill = RoundedRectangle(cornerRadius: rect.height * 0.38, style: .continuous).path(in: rect)
        context.fill(pill, with: .color(style.fill))
        context.stroke(pill, with: .color(style.stroke), lineWidth: style.lineWidth)

        let rightCap = CGRect(
            x: rect.maxX - capWidth - 2,
            y: rect.minY + 3,
            width: capWidth,
            height: max(6, rect.height - 6)
        )
        context.stroke(Path(ellipseIn: rightCap), with: .color(style.stroke), lineWidth: max(1, style.lineWidth - 0.3))
    }

    private static func drawCollectionsStack(
        in rect: CGRect,
        style: SilhouetteStyle,
        context: inout GraphicsContext
    ) {
        let backRect = rect.offsetBy(dx: 4, dy: -4)
        let backPath = RoundedRectangle(cornerRadius: 6, style: .continuous).path(in: backRect)
        context.fill(backPath, with: .color(style.fill))
        context.stroke(backPath, with: .color(style.stroke), lineWidth: max(1, style.lineWidth - 0.25))

        let frontPath = RoundedRectangle(cornerRadius: 6, style: .continuous).path(in: rect)
        context.fill(frontPath, with: .color(style.fill))
        context.stroke(frontPath, with: .color(style.stroke), lineWidth: style.lineWidth)
    }

    private static func drawUMLGlyph(
        kind: DashboardMermaidSequenceParticipantKind,
        in rect: CGRect,
        stroke: Color,
        context: inout GraphicsContext
    ) {
        let centerX = rect.midX
        let circleRect = CGRect(x: centerX - 6, y: rect.minY + 6, width: 12, height: 12)
        context.stroke(Path(ellipseIn: circleRect), with: .color(stroke), lineWidth: 1.4)

        switch kind {
        case .boundary:
            let bar = Path { path in
                path.move(to: CGPoint(x: circleRect.minX - 6, y: circleRect.minY))
                path.addLine(to: CGPoint(x: circleRect.minX - 6, y: circleRect.maxY))
                path.move(to: CGPoint(x: circleRect.minX - 6, y: circleRect.midY))
                path.addLine(to: CGPoint(x: circleRect.minX, y: circleRect.midY))
            }
            context.stroke(bar, with: .color(stroke), lineWidth: 1.4)
        case .control:
            let tip = Path { path in
                path.move(to: CGPoint(x: centerX + 2, y: circleRect.minY - 3))
                path.addLine(to: CGPoint(x: centerX - 2, y: circleRect.minY))
                path.addLine(to: CGPoint(x: centerX + 2, y: circleRect.minY + 3))
            }
            context.stroke(tip, with: .color(stroke), lineWidth: 1.3)
        case .entity:
            let base = Path { path in
                path.move(to: CGPoint(x: circleRect.minX - 3, y: circleRect.maxY + 1))
                path.addLine(to: CGPoint(x: circleRect.maxX + 3, y: circleRect.maxY + 1))
            }
            context.stroke(base, with: .color(stroke), lineWidth: 1.4)
        default:
            break
        }
    }

    static func drawDestroyMarker(at center: CGPoint, in context: inout GraphicsContext) {
        let radius: CGFloat = 8
        let cross = Path { path in
            path.move(to: CGPoint(x: center.x - radius, y: center.y - radius))
            path.addLine(to: CGPoint(x: center.x + radius, y: center.y + radius))
            path.move(to: CGPoint(x: center.x + radius, y: center.y - radius))
            path.addLine(to: CGPoint(x: center.x - radius, y: center.y + radius))
        }
        context.stroke(
            cross,
            with: .color(ObserveColors.borderStrong),
            style: StrokeStyle(lineWidth: 2.0, lineCap: .round)
        )
    }

    static func drawCentralConnectionMarker(
        at center: CGPoint,
        color: Color,
        in context: inout GraphicsContext
    ) {
        let rect = CGRect(x: center.x - 4, y: center.y - 4, width: 8, height: 8)
        context.fill(Path(ellipseIn: rect), with: .color(ObserveColors.surfaceCard))
        context.stroke(Path(ellipseIn: rect), with: .color(color), lineWidth: 1.5)
    }

    static func drawArrowHead(_ request: ArrowHeadRequest, in context: inout GraphicsContext) {
        guard request.head != .none else { return }
        switch request.head {
        case .none:
            return
        case .filled, .open:
            drawPointedArrowHead(request, in: &context)
        case .cross:
            drawCrossArrowHead(at: request.tip, color: request.color, in: &context)
        case .halfTop, .halfBottom:
            drawHalfArrowHead(request, in: &context)
        }
    }

    private static func drawPointedArrowHead(_ request: ArrowHeadRequest, in context: inout GraphicsContext) {
        let tip = request.tip
        let angle = atan2(tip.y - request.origin.y, tip.x - request.origin.x)
        let length: CGFloat = 9
        let spread: CGFloat = .pi / 6
        let leftWing = CGPoint(x: tip.x - length * cos(angle - spread), y: tip.y - length * sin(angle - spread))
        let rightWing = CGPoint(x: tip.x - length * cos(angle + spread), y: tip.y - length * sin(angle + spread))

        if request.head == .filled {
            let path = Path { path in
                path.move(to: tip)
                path.addLine(to: leftWing)
                path.addLine(to: rightWing)
                path.closeSubpath()
            }
            context.fill(path, with: .color(request.color))
        } else {
            let path = Path { path in
                path.move(to: leftWing)
                path.addLine(to: tip)
                path.addLine(to: rightWing)
            }
            context.stroke(path, with: .color(request.color), style: StrokeStyle(lineWidth: 1.6, lineCap: .round))
        }
    }

    private static func drawCrossArrowHead(at tip: CGPoint, color: Color, in context: inout GraphicsContext) {
        let size: CGFloat = 5
        let cross = Path { path in
            path.move(to: CGPoint(x: tip.x - size, y: tip.y - size))
            path.addLine(to: CGPoint(x: tip.x + size, y: tip.y + size))
            path.move(to: CGPoint(x: tip.x + size, y: tip.y - size))
            path.addLine(to: CGPoint(x: tip.x - size, y: tip.y + size))
        }
        context.stroke(cross, with: .color(color), style: StrokeStyle(lineWidth: 1.6, lineCap: .round))
    }

    private static func drawHalfArrowHead(_ request: ArrowHeadRequest, in context: inout GraphicsContext) {
        let tip = request.tip
        let length: CGFloat = 9
        let verticalSign: CGFloat = request.head == .halfTop ? -1 : 1
        let horizontalDir: CGFloat = tip.x >= request.origin.x ? -1 : 1
        let wing = CGPoint(x: tip.x + horizontalDir * length, y: tip.y + verticalSign * (length * 0.55))
        if request.isStickHalf {
            let stick = Path { path in
                path.move(to: tip)
                path.addLine(to: wing)
            }
            context.stroke(stick, with: .color(request.color), style: StrokeStyle(lineWidth: 1.6, lineCap: .round))
        } else {
            let base = CGPoint(x: tip.x + horizontalDir * length, y: tip.y)
            let triangle = Path { path in
                path.move(to: tip)
                path.addLine(to: wing)
                path.addLine(to: base)
                path.closeSubpath()
            }
            context.fill(triangle, with: .color(request.color))
        }
    }

    static func participantFillColor(for overlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let overlay else { return ObserveColors.surfaceCard }
        switch overlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface
        case .warning: return ObserveColors.severityWarningSurface
        case .healthy: return ObserveColors.severityHealthySurface
        case .neutral: return ObserveColors.surfaceElevated
        }
    }

    static func participantBorderColor(for overlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let overlay else { return ObserveColors.borderDefault }
        return severityBorderColor(overlay.worstKnownSeverity)
    }

    static func messageStrokeColor(for overlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let overlay else { return ObserveColors.borderStrong }
        return severityBorderColor(overlay.worstKnownSeverity)
    }

    static func severityBorderColor(_ severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical: return ObserveColors.severityCriticalBorder
        case .warning: return ObserveColors.severityWarningBorder
        case .healthy: return ObserveColors.severityHealthyBorder
        case .neutral: return ObserveColors.accentBorder
        }
    }
}
