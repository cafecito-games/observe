// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Pure SwiftUI local flowchart canvas rendering Mermaid nodes, edges, subgraphs, and live
/// metric severity/value overlays using semantic `ObserveColors` with zero network dependencies.
@MainActor
public struct FlowchartDiagramCanvasView: View {
    public let layout: FlowchartLayout
    public let overlay: DashboardDiagramOverlayModel
    public let isInteractive: Bool
    public let onSelectTarget: (@MainActor (DashboardDiagramTargetOverlay) -> Void)?

    public init(
        layout: FlowchartLayout,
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
                drawSubgraphs(in: &context)
                drawEdges(in: &context)
                drawNodes(in: &context)
            }
            .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)

            nodeLabelAndOverlayLayer
            edgeLabelAndOverlayLayer
        }
        .frame(width: layout.canvasSize.width, height: layout.canvasSize.height)
    }

    // MARK: - Interactive Labels & Overlay Pills

    private var nodeLabelAndOverlayLayer: some View {
        ForEach(layout.nodes) { node in
            let targetOverlay = overlay.overlaysByTarget[node.id]
            nodeOverlayView(node: node, targetOverlay: targetOverlay)
        }
    }

    @ViewBuilder
    private func nodeOverlayView(
        node: FlowchartNodeLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let content = VStack(spacing: 3) {
            Text(node.label)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(2)
                .multilineTextAlignment(.center)
                .padding(.horizontal, 8)
                .frame(width: node.frame.width - 8, height: node.frame.height - 6)

            if let targetOverlay {
                metricOverlayPill(for: targetOverlay)
            }
        }
        .frame(width: max(node.frame.width, 120))
        .position(
            x: node.frame.midX,
            y: targetOverlay != nil ? node.frame.midY + 12 : node.frame.midY
        )

        if let targetOverlay, isInteractive, let onSelectTarget {
            Button {
                onSelectTarget(targetOverlay)
            } label: {
                content
            }
            .buttonStyle(.plain)
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            content
                .accessibilityLabel(targetOverlay?.accessibleStatusText ?? node.label)
        }
    }

    private var edgeLabelAndOverlayLayer: some View {
        ForEach(layout.edges) { edge in
            if Self.shouldRenderEdge(edge) {
                let targetOverlay = edge.userDefinedID ? overlay.overlaysByTarget[edge.id] : nil
                if edge.labelText != nil || targetOverlay != nil {
                    edgeOverlayView(edge: edge, targetOverlay: targetOverlay)
                }
            }
        }
    }

    @ViewBuilder
    private func edgeOverlayView(
        edge: FlowchartEdgeLayout,
        targetOverlay: DashboardDiagramTargetOverlay?
    ) -> some View {
        let content = VStack(spacing: 2) {
            if let labelText = edge.labelText {
                Text(labelText)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 1)
                    .background(ObserveColors.surfaceCard.opacity(0.92), in: Capsule())
            }
            if let targetOverlay {
                metricOverlayPill(for: targetOverlay)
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
            .accessibilityLabel(targetOverlay.accessibleStatusText)
            .accessibilityHint("Opens scoped telemetry for \(targetOverlay.displayLabel).")
        } else {
            content
                .accessibilityLabel(targetOverlay?.accessibleStatusText ?? edge.labelText ?? edge.id)
        }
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
}

extension FlowchartDiagramCanvasView {
    private func drawSubgraphs(in context: inout GraphicsContext) {
        for subgraph in layout.subgraphs {
            let path = RoundedRectangle(cornerRadius: 12, style: .continuous).path(in: subgraph.frame)
            context.fill(path, with: .color(ObserveColors.surfaceRecessed.opacity(0.65)))
            context.stroke(
                path,
                with: .color(ObserveColors.borderDefault),
                style: StrokeStyle(lineWidth: 1, dash: [5, 4])
            )
            let headerText = Text(subgraph.title)
                .font(ObserveTypography.sectionHeader)
                .foregroundStyle(ObserveColors.textSecondary)
            context.draw(
                headerText,
                at: CGPoint(x: subgraph.frame.minX + 12, y: subgraph.frame.minY + 14),
                anchor: .leading
            )
        }
    }

    /// Reports whether `edge` produces a visible stroke and arrowheads on the flowchart canvas.
    /// Invisible Mermaid layout links (`~~~`) still participate in layout but render no visuals.
    public static func shouldRenderEdge(_ edge: FlowchartEdgeLayout) -> Bool {
        edge.stroke != "invisible"
    }

    private func drawEdges(in context: inout GraphicsContext) {
        for edge in layout.edges where Self.shouldRenderEdge(edge) {
            let targetOverlay = edge.userDefinedID ? overlay.overlaysByTarget[edge.id] : nil
            let strokeColor = edgeStrokeColor(for: targetOverlay)
            let style = edgeStrokeStyle(for: edge.stroke, isHighlighted: targetOverlay != nil)
            let path = edgePath(for: edge.points)
            context.stroke(path, with: .color(strokeColor), style: style)
            drawArrowheads(for: edge, color: strokeColor, in: &context)
        }
    }

    private func drawNodes(in context: inout GraphicsContext) {
        for node in layout.nodes {
            let targetOverlay = overlay.overlaysByTarget[node.id]
            let fill = nodeFillColor(for: targetOverlay)
            let stroke = nodeBorderColor(for: targetOverlay)
            let lineWidth: CGFloat = targetOverlay != nil ? 2.0 : 1.25

            let shapePath = FlowchartNodeShapePath.path(for: node.shape, in: node.frame)
            context.fill(shapePath, with: .color(fill))
            context.stroke(shapePath, with: .color(stroke), lineWidth: lineWidth)

            if node.shape == "cyl" {
                drawCylinderCap(in: node.frame, stroke: stroke, lineWidth: lineWidth, context: &context)
            } else if node.shape == "dbl-circ" {
                let insetRect = node.frame.insetBy(dx: 5, dy: 5)
                context.stroke(
                    Path(ellipseIn: insetRect),
                    with: .color(stroke),
                    lineWidth: max(1, lineWidth - 0.5)
                )
            } else if node.shape == "fr-rect" {
                let leftLine = Path { path in
                    path.move(to: CGPoint(x: node.frame.minX + 10, y: node.frame.minY))
                    path.addLine(to: CGPoint(x: node.frame.minX + 10, y: node.frame.maxY))
                    path.move(to: CGPoint(x: node.frame.maxX - 10, y: node.frame.minY))
                    path.addLine(to: CGPoint(x: node.frame.maxX - 10, y: node.frame.maxY))
                }
                context.stroke(leftLine, with: .color(stroke), lineWidth: 1)
            }
        }
    }

    private func drawCylinderCap(
        in rect: CGRect,
        stroke: Color,
        lineWidth: CGFloat,
        context: inout GraphicsContext
    ) {
        let capHeight = min(14, rect.height * 0.24)
        let topEllipse = CGRect(x: rect.minX, y: rect.minY, width: rect.width, height: capHeight)
        context.stroke(Path(ellipseIn: topEllipse), with: .color(stroke), lineWidth: lineWidth)
    }

    private func edgePath(for points: [CGPoint]) -> Path {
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

    private func drawArrowheads(
        for edge: FlowchartEdgeLayout,
        color: Color,
        in context: inout GraphicsContext
    ) {
        guard edge.points.count >= 2, let end = edge.points.last else { return }
        let prev = edge.points[edge.points.count - 2]
        let lowerType = edge.arrowType.lowercased()

        if lowerType != "arrow_open" && lowerType != "none" {
            drawEndMarker(at: end, from: prev, arrowType: lowerType, color: color, in: &context)
        }
        if lowerType.hasPrefix("double_") && edge.points.count >= 2 {
            drawEndMarker(
                at: edge.points[0],
                from: edge.points[1],
                arrowType: lowerType,
                color: color,
                in: &context
            )
        }
    }

    private func drawEndMarker(
        at tip: CGPoint,
        from previous: CGPoint,
        arrowType: String,
        color: Color,
        in context: inout GraphicsContext
    ) {
        let angle = atan2(tip.y - previous.y, tip.x - previous.x)
        if arrowType.contains("circle") {
            let circleRect = CGRect(x: tip.x - 4, y: tip.y - 4, width: 8, height: 8)
            context.fill(Path(ellipseIn: circleRect), with: .color(color))
            return
        }
        if arrowType.contains("cross") {
            let size: CGFloat = 5
            let cross = Path { path in
                path.move(to: CGPoint(x: tip.x - size, y: tip.y - size))
                path.addLine(to: CGPoint(x: tip.x + size, y: tip.y + size))
                path.move(to: CGPoint(x: tip.x + size, y: tip.y - size))
                path.addLine(to: CGPoint(x: tip.x - size, y: tip.y + size))
            }
            context.stroke(cross, with: .color(color), lineWidth: 1.5)
            return
        }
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

    private func edgeStrokeStyle(for stroke: String, isHighlighted: Bool) -> StrokeStyle {
        let width: CGFloat = stroke == "thick" ? 3.0 : (isHighlighted ? 2.0 : 1.5)
        if stroke == "dotted" {
            return StrokeStyle(lineWidth: width, lineCap: .round, dash: [4, 4])
        }
        return StrokeStyle(lineWidth: width, lineCap: .round, lineJoin: .round)
    }

    private func edgeStrokeColor(for overlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let overlay else {
            return ObserveColors.borderStrong
        }
        return severityBorderColor(overlay.worstKnownSeverity)
    }

    private func nodeFillColor(for overlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let overlay else {
            return ObserveColors.surfaceCard
        }
        switch overlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface
        case .warning: return ObserveColors.severityWarningSurface
        case .healthy: return ObserveColors.severityHealthySurface
        case .neutral: return ObserveColors.surfaceElevated
        }
    }

    private func nodeBorderColor(for overlay: DashboardDiagramTargetOverlay?) -> Color {
        guard let overlay else {
            return ObserveColors.borderDefault
        }
        return severityBorderColor(overlay.worstKnownSeverity)
    }

    private func severityBorderColor(_ severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical: return ObserveColors.severityCriticalBorder
        case .warning: return ObserveColors.severityWarningBorder
        case .healthy: return ObserveColors.severityHealthyBorder
        case .neutral: return ObserveColors.accentBorder
        }
    }

    private func pillForegroundColor(for overlay: DashboardDiagramTargetOverlay) -> Color {
        switch overlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCritical
        case .warning: return ObserveColors.severityWarning
        case .healthy: return ObserveColors.severityHealthy
        case .neutral:
            return overlay.hasNonFreshData ? ObserveColors.textSecondary : ObserveColors.textPrimary
        }
    }

    private func pillBackgroundColor(for overlay: DashboardDiagramTargetOverlay) -> Color {
        switch overlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalSurface
        case .warning: return ObserveColors.severityWarningSurface
        case .healthy: return ObserveColors.severityHealthySurface
        case .neutral: return ObserveColors.surfaceElevated
        }
    }

    private func pillBorderColor(for overlay: DashboardDiagramTargetOverlay) -> Color {
        switch overlay.worstKnownSeverity {
        case .critical: return ObserveColors.severityCriticalBorder
        case .warning: return ObserveColors.severityWarningBorder
        case .healthy: return ObserveColors.severityHealthyBorder
        case .neutral: return ObserveColors.borderDefault
        }
    }
}
