// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Native SwiftUI directed service dependency diagram keeping `A -> B` and `B -> A` arcs,
/// directional arrowheads, and interactive selection hit targets visually and semantically distinct.
@MainActor
public struct DashboardServiceGraphCanvasView: View {
    public let nodes: [DashboardServiceGraphNode]
    public let edges: [DashboardServiceGraphEdgeRow]
    public let selectedEdgeID: ServiceGraphEdge.DirectedEdgeID?
    public let isInteractive: Bool
    public let onSelectEdge: ((ServiceGraphEdge.DirectedEdgeID) -> Void)?

    public init(
        nodes: [DashboardServiceGraphNode],
        edges: [DashboardServiceGraphEdgeRow],
        selectedEdgeID: ServiceGraphEdge.DirectedEdgeID?,
        isInteractive: Bool = true,
        onSelectEdge: ((ServiceGraphEdge.DirectedEdgeID) -> Void)? = nil
    ) {
        self.nodes = nodes
        self.edges = edges
        self.selectedEdgeID = selectedEdgeID
        self.isInteractive = isInteractive
        self.onSelectEdge = onSelectEdge
    }

    public var body: some View {
        GeometryReader { proxy in
            let canvasSize = proxy.size
            ZStack {
                edgesCanvas(size: canvasSize)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)

                ForEach(nodes) { node in
                    nodePill(node)
                        .position(
                            x: node.normalizedPosition.x * canvasSize.width,
                            y: node.normalizedPosition.y * canvasSize.height
                        )
                        .allowsHitTesting(false)
                }

                if isInteractive {
                    ForEach(edges) { row in
                        if let geometry = row.geometry {
                            edgeHitTarget(row: row, geometry: geometry, canvasSize: canvasSize)
                        }
                    }
                }
            }
        }
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    private func edgesCanvas(size: CGSize) -> some View {
        Canvas { context, drawSize in
            for row in edges {
                guard let geometry = row.geometry else {
                    continue
                }
                let isSelected = selectedEdgeID == row.id
                let strokeColor = edgeStrokeColor(row: row, isSelected: isSelected)
                let lineWidth: CGFloat = isSelected ? 3.0 : 1.75

                let startPoint = CGPoint(
                    x: geometry.startPoint.x * drawSize.width,
                    y: geometry.startPoint.y * drawSize.height
                )
                let controlPoint = CGPoint(
                    x: geometry.controlPoint.x * drawSize.width,
                    y: geometry.controlPoint.y * drawSize.height
                )
                let endPoint = CGPoint(
                    x: geometry.endPoint.x * drawSize.width,
                    y: geometry.endPoint.y * drawSize.height
                )

                var curvePath = Path()
                curvePath.move(to: startPoint)
                curvePath.addQuadCurve(to: endPoint, control: controlPoint)
                context.stroke(
                    curvePath,
                    with: .color(strokeColor),
                    style: StrokeStyle(lineWidth: lineWidth, lineCap: .round, lineJoin: .round)
                )

                let arrowTip = geometry.point(at: 0.72, in: drawSize)
                let tangent = geometry.tangentAngle(at: 0.72, in: drawSize)
                let arrowPath = makeArrowheadPath(tip: arrowTip, angle: tangent, length: isSelected ? 10 : 8)
                context.fill(arrowPath, with: .color(strokeColor))
            }
        }
        .frame(width: size.width, height: size.height)
    }

    private func edgeStrokeColor(row: DashboardServiceGraphEdgeRow, isSelected: Bool) -> Color {
        let baseColor: Color
        switch row.severity {
        case .critical:
            baseColor = ObserveColors.severityCritical
        case .warning:
            baseColor = ObserveColors.severityWarning
        case .healthy:
            baseColor = ObserveColors.accent
        case .neutral:
            baseColor = ObserveColors.textSecondary
        }
        if selectedEdgeID == nil || isSelected {
            return baseColor
        }
        return baseColor.opacity(0.35)
    }

    private func makeArrowheadPath(tip: CGPoint, angle: Angle, length: CGFloat) -> Path {
        let spread: Double = .pi / 6
        let radians = angle.radians
        let leftWing = CGPoint(
            x: tip.x - length * CGFloat(cos(radians - spread)),
            y: tip.y - length * CGFloat(sin(radians - spread))
        )
        let rightWing = CGPoint(
            x: tip.x - length * CGFloat(cos(radians + spread)),
            y: tip.y - length * CGFloat(sin(radians + spread))
        )
        var path = Path()
        path.move(to: tip)
        path.addLine(to: leftWing)
        path.addLine(to: rightWing)
        path.closeSubpath()
        return path
    }

    private func nodePill(_ node: DashboardServiceGraphNode) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Circle()
                .fill(ObserveColors.chartSeries(at: node.paletteIndex))
                .frame(width: 8, height: 8)
            Text(node.name)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceCard, in: Capsule())
        .overlay(
            Capsule()
                .stroke(ObserveColors.borderStrong, lineWidth: 1)
        )
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(node.accessibilityLabel)
    }

    private func edgeHitTarget(
        row: DashboardServiceGraphEdgeRow,
        geometry: DashboardServiceGraphEdgeGeometry,
        canvasSize: CGSize
    ) -> some View {
        let isSelected = selectedEdgeID == row.id
        let anchorX = geometry.midpoint.x * canvasSize.width
        let anchorY = geometry.midpoint.y * canvasSize.height
        return Button {
            onSelectEdge?(row.id)
        } label: {
            Text(row.formattedCalls)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(isSelected ? ObserveColors.textOnAccent : ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.xs)
                .padding(.vertical, 2)
                .background(
                    isSelected ? edgeBadgeFill(for: row.severity) : ObserveColors.surfaceElevated.opacity(0.95),
                    in: Capsule()
                )
                .overlay(
                    Capsule()
                        .stroke(
                            isSelected ? edgeBadgeFill(for: row.severity) : ObserveColors.borderDefault,
                            lineWidth: 1
                        )
                )
                .frame(
                    minWidth: DashboardLayoutTokens.minimumTouchTarget,
                    minHeight: DashboardLayoutTokens.minimumTouchTarget
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .position(x: anchorX, y: anchorY)
        .accessibilityLabel(row.accessibilityLabel)
        .accessibilityHint("Selects directed dependency \(row.edge.source) to \(row.edge.target).")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func edgeBadgeFill(for severity: ObserveSeverity) -> Color {
        switch severity {
        case .critical:
            return ObserveColors.severityCritical
        case .warning:
            return ObserveColors.severityWarning
        case .healthy, .neutral:
            return ObserveColors.accent
        }
    }
}
