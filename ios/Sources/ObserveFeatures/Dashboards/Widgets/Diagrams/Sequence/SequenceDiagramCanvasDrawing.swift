// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import ObserveKit
import ObserveUI
import SwiftUI

/// Pure `GraphicsContext` vector drawing helpers for `SequenceDiagramCanvasView`.
///
/// Renders every Mermaid `sequenceDiagram` structural layer in deterministic back-to-front order
/// using semantic `ObserveColors` tokens across Light and Dark appearances.
internal enum SequenceDiagramCanvasDrawing {
    struct SilhouetteStyle {
        let fill: Color
        let stroke: Color
        let lineWidth: CGFloat
    }

    struct ArrowHeadRequest {
        let head: SequenceArrowHead
        let isStickHalf: Bool
        let tip: CGPoint
        let origin: CGPoint
        let color: Color
    }

    static func drawRects(
        _ rects: [SequenceRectFrame],
        colorScheme: ColorScheme,
        in context: inout GraphicsContext
    ) {
        for rect in rects.sorted(by: { $0.nestingDepth < $1.nestingDepth }) {
            let path = RoundedRectangle(cornerRadius: 6, style: .continuous).path(in: rect.frame)
            let fill = SequenceDiagramColorParser.fillColor(for: rect.color, colorScheme: colorScheme)
            context.fill(path, with: .color(fill))
            context.stroke(path, with: .color(ObserveColors.borderSubtle), lineWidth: 1)
        }
    }

    static func drawBoxes(
        _ boxes: [SequenceBoxFrame],
        colorScheme: ColorScheme,
        in context: inout GraphicsContext
    ) {
        for box in boxes {
            let path = RoundedRectangle(cornerRadius: 10, style: .continuous).path(in: box.frame)
            let fill = SequenceDiagramColorParser.fillColor(for: box.color, colorScheme: colorScheme)
            context.fill(path, with: .color(fill))
            context.stroke(path, with: .color(ObserveColors.borderDefault), lineWidth: 1)
            if !box.label.isEmpty {
                let text = Text(box.label)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                context.draw(
                    text,
                    at: CGPoint(x: box.labelFrame.midX, y: box.labelFrame.midY),
                    anchor: .center
                )
            }
        }
    }

    static func drawLifelines(
        _ lifelines: [SequenceLifelineSegment],
        in context: inout GraphicsContext
    ) {
        let style = StrokeStyle(lineWidth: 1.25, lineCap: .round, dash: [5, 5])
        for lifeline in lifelines where lifeline.endY > lifeline.startY {
            let path = Path { path in
                path.move(to: CGPoint(x: lifeline.x, y: lifeline.startY))
                path.addLine(to: CGPoint(x: lifeline.x, y: lifeline.endY))
            }
            context.stroke(path, with: .color(ObserveColors.borderStrong), style: style)
        }
    }

    static func drawActivations(
        _ activations: [SequenceActivationBar],
        in context: inout GraphicsContext
    ) {
        for activation in activations.sorted(by: { $0.nestingDepth < $1.nestingDepth }) {
            let path = RoundedRectangle(cornerRadius: 2, style: .continuous).path(in: activation.frame)
            context.fill(path, with: .color(ObserveColors.surfaceElevated))
            context.stroke(path, with: .color(ObserveColors.borderStrong), lineWidth: 1.25)
        }
    }

    static func drawFragments(
        _ fragments: [SequenceFragmentFrame],
        in context: inout GraphicsContext
    ) {
        for fragment in fragments.sorted(by: { $0.nestingDepth < $1.nestingDepth }) {
            drawSingleFragment(fragment, in: &context)
        }
    }

    private static func drawSingleFragment(
        _ fragment: SequenceFragmentFrame,
        in context: inout GraphicsContext
    ) {
        let framePath = RoundedRectangle(cornerRadius: 6, style: .continuous).path(in: fragment.frame)
        context.stroke(framePath, with: .color(ObserveColors.borderStrong), lineWidth: 1.2)
        drawFragmentHeader(fragment, in: &context)

        let dividerStyle = StrokeStyle(lineWidth: 1, dash: [4, 4])
        for divider in fragment.dividers {
            let line = Path { path in
                path.move(to: CGPoint(x: divider.startX, y: divider.y))
                path.addLine(to: CGPoint(x: divider.endX, y: divider.y))
            }
            context.stroke(line, with: .color(ObserveColors.borderStrong), style: dividerStyle)
            if !divider.label.isEmpty {
                let dividerText = Text("[\(divider.label)]")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                context.draw(
                    dividerText,
                    at: CGPoint(x: divider.labelFrame.minX, y: divider.labelFrame.midY),
                    anchor: .leading
                )
            }
        }
    }

    private static func drawFragmentHeader(
        _ fragment: SequenceFragmentFrame,
        in context: inout GraphicsContext
    ) {
        let badge = fragment.operatorBadgeFrame
        let notch = min(8, badge.height * 0.4)
        let pentagon = Path { path in
            path.move(to: CGPoint(x: badge.minX, y: badge.minY))
            path.addLine(to: CGPoint(x: badge.maxX, y: badge.minY))
            path.addLine(to: CGPoint(x: badge.maxX, y: badge.maxY - notch))
            path.addLine(to: CGPoint(x: badge.maxX - notch, y: badge.maxY))
            path.addLine(to: CGPoint(x: badge.minX, y: badge.maxY))
            path.closeSubpath()
        }
        context.fill(pentagon, with: .color(ObserveColors.surfaceElevated))
        context.stroke(pentagon, with: .color(ObserveColors.borderStrong), lineWidth: 1)

        let operatorText = Text(fragment.kind)
            .font(ObserveTypography.microLabel)
            .foregroundStyle(ObserveColors.textPrimary)
        context.draw(operatorText, at: CGPoint(x: badge.midX - 2, y: badge.midY), anchor: .center)

        if !fragment.label.isEmpty {
            let guardText = Text("[\(fragment.label)]")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textSecondary)
            context.draw(
                guardText,
                at: CGPoint(x: fragment.headerLabelFrame.minX, y: fragment.headerLabelFrame.midY),
                anchor: .leading
            )
        }
    }

    static func drawParticipants(
        _ participants: [SequenceParticipantColumn],
        overlay: DashboardDiagramOverlayModel,
        in context: inout GraphicsContext
    ) {
        for participant in participants {
            let targetOverlay = overlay.overlaysByTarget[participant.id]
            let style = SilhouetteStyle(
                fill: participantFillColor(for: targetOverlay),
                stroke: participantBorderColor(for: targetOverlay),
                lineWidth: targetOverlay != nil ? 2.0 : 1.25
            )
            drawParticipantSilhouette(
                kind: participant.kind,
                in: participant.headerFrame,
                style: style,
                context: &context
            )
            if let footerFrame = participant.footerFrame {
                drawParticipantSilhouette(
                    kind: participant.kind,
                    in: footerFrame,
                    style: style,
                    context: &context
                )
            }
            if let destroyCenter = participant.destroyMarkerCenter {
                drawDestroyMarker(at: destroyCenter, in: &context)
            }
        }
    }
}

extension SequenceDiagramCanvasDrawing {
    static func drawMessages(
        _ messages: [SequenceMessageRow],
        overlay: DashboardDiagramOverlayModel,
        in context: inout GraphicsContext
    ) {
        for message in messages {
            let targetOverlay = message.observeID.flatMap { overlay.overlaysByTarget[$0] }
            let color = messageStrokeColor(for: targetOverlay)
            let lineWidth: CGFloat = targetOverlay != nil ? 2.0 : 1.4
            let style =
                message.arrowStyle.lineStyle == .dashed
                ? StrokeStyle(lineWidth: lineWidth, lineCap: .round, dash: [5, 4])
                : StrokeStyle(lineWidth: lineWidth, lineCap: .round, lineJoin: .round)

            if message.isSelfMessage, let loop = message.selfLoopRect {
                drawSelfMessage(message, loop: loop, color: color, style: style, in: &context)
            } else {
                drawStraightMessage(message, color: color, style: style, in: &context)
            }
        }
    }

    private static func drawSelfMessage(
        _ message: SequenceMessageRow,
        loop: CGRect,
        color: Color,
        style: StrokeStyle,
        in context: inout GraphicsContext
    ) {
        let path = Path { path in
            path.move(to: CGPoint(x: loop.minX, y: loop.minY))
            path.addLine(to: CGPoint(x: loop.maxX, y: loop.minY))
            path.addLine(to: CGPoint(x: loop.maxX, y: loop.maxY))
            path.addLine(to: CGPoint(x: loop.minX, y: loop.maxY))
        }
        context.stroke(path, with: .color(color), style: style)
        drawArrowHead(
            ArrowHeadRequest(
                head: message.arrowStyle.endHead,
                isStickHalf: message.arrowStyle.isStickHalfHead,
                tip: CGPoint(x: loop.minX, y: loop.maxY),
                origin: CGPoint(x: loop.maxX, y: loop.maxY),
                color: color
            ),
            in: &context
        )
        drawArrowHead(
            ArrowHeadRequest(
                head: message.arrowStyle.startHead,
                isStickHalf: message.arrowStyle.isStickHalfHead,
                tip: CGPoint(x: loop.minX, y: loop.minY),
                origin: CGPoint(x: loop.maxX, y: loop.minY),
                color: color
            ),
            in: &context
        )
        if message.arrowStyle.hasCentralConnection {
            drawCentralConnectionMarker(at: CGPoint(x: loop.maxX, y: loop.midY), color: color, in: &context)
        }
    }

    private static func drawStraightMessage(
        _ message: SequenceMessageRow,
        color: Color,
        style: StrokeStyle,
        in context: inout GraphicsContext
    ) {
        let startPoint = CGPoint(x: message.fromX, y: message.y)
        let endPoint = CGPoint(x: message.toX, y: message.y)
        let path = Path { path in
            path.move(to: startPoint)
            path.addLine(to: endPoint)
        }
        context.stroke(path, with: .color(color), style: style)
        drawArrowHead(
            ArrowHeadRequest(
                head: message.arrowStyle.endHead,
                isStickHalf: message.arrowStyle.isStickHalfHead,
                tip: endPoint,
                origin: startPoint,
                color: color
            ),
            in: &context
        )
        drawArrowHead(
            ArrowHeadRequest(
                head: message.arrowStyle.startHead,
                isStickHalf: message.arrowStyle.isStickHalfHead,
                tip: startPoint,
                origin: endPoint,
                color: color
            ),
            in: &context
        )
        if message.arrowStyle.hasCentralConnection {
            let midPoint = CGPoint(x: (startPoint.x + endPoint.x) / 2, y: message.y)
            drawCentralConnectionMarker(at: midPoint, color: color, in: &context)
        }
    }

    static func drawNotes(_ notes: [SequenceNoteFrame], in context: inout GraphicsContext) {
        let foldSize: CGFloat = 10
        for note in notes {
            let rect = note.frame
            let body = Path { path in
                path.move(to: CGPoint(x: rect.minX, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX - foldSize, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY + foldSize))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
                path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
                path.closeSubpath()
            }
            context.fill(body, with: .color(ObserveColors.surfaceElevated))
            context.stroke(body, with: .color(ObserveColors.borderDefault), lineWidth: 1.1)

            let fold = Path { path in
                path.move(to: CGPoint(x: rect.maxX - foldSize, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX - foldSize, y: rect.minY + foldSize))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY + foldSize))
            }
            context.stroke(fold, with: .color(ObserveColors.borderDefault), lineWidth: 1)
        }
    }
}
