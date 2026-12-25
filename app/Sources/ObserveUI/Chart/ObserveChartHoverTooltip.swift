// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Charts
import Foundation
import SwiftUI

/// Single series row inside a macOS pointer-hover chart tooltip.
public struct ObserveChartHoverTooltipRow: Identifiable, Sendable, Equatable {
    public let id: String
    public let color: Color
    public let name: String
    public let value: String

    public init(id: String, color: Color, name: String, value: String) {
        self.id = id
        self.color = color
        self.name = name
        self.value = value
    }
}

/// Complete snapshot rendered in a macOS pointer-hover chart tooltip overlay.
public struct ObserveChartHoverTooltipData: Sendable, Equatable {
    public let snappedDate: Date
    public let timestampText: String
    public let rows: [ObserveChartHoverTooltipRow]

    public init(snappedDate: Date, timestampText: String, rows: [ObserveChartHoverTooltipRow]) {
        self.snappedDate = snappedDate
        self.timestampText = timestampText
        self.rows = rows
    }
}

/// Pure horizontal placement calculation for floating chart tooltips that flip to the left of the
/// pointer whenever the trailing edge would approach within `edgeMargin` of the plot's right bound.
public struct ObserveChartHoverTooltipPlacement: Sendable, Equatable {
    public let originX: CGFloat
    public let isFlippedLeft: Bool

    public init(originX: CGFloat, isFlippedLeft: Bool) {
        self.originX = originX
        self.isFlippedLeft = isFlippedLeft
    }

    /// Computes tooltip origin X within `[0, plotWidth]` for a hovered `pointerX`.
    public static func resolve(
        pointerX: CGFloat,
        plotWidth: CGFloat,
        tooltipWidth: CGFloat,
        edgeMargin: CGFloat = 16,
        pointerGap: CGFloat = 10
    ) -> ObserveChartHoverTooltipPlacement {
        let clampedWidth = max(0, tooltipWidth)
        let rightCandidate = pointerX + pointerGap
        let wouldClipRight = (rightCandidate + clampedWidth) > (plotWidth - edgeMargin)

        if wouldClipRight {
            let leftCandidate = pointerX - pointerGap - clampedWidth
            let maxOrigin = max(4, plotWidth - clampedWidth - 4)
            let clamped = min(max(4, leftCandidate), maxOrigin)
            return ObserveChartHoverTooltipPlacement(originX: clamped, isFlippedLeft: true)
        }

        let maxOrigin = max(4, plotWidth - clampedWidth - 4)
        let clamped = min(max(4, rightCandidate), maxOrigin)
        return ObserveChartHoverTooltipPlacement(originX: clamped, isFlippedLeft: false)
    }
}

/// Floating macOS hover tooltip card styled with `surfaceElevated`, 1pt `borderDefault`, 8pt radius,
/// 8pt padding, 8×8 radius-2 series swatches, and right-aligned monospaced values.
@MainActor
public struct ObserveChartHoverTooltipCard: View {
    public let data: ObserveChartHoverTooltipData

    public init(data: ObserveChartHoverTooltipData) {
        self.data = data
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Text(data.timestampText)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)

            ForEach(data.rows) { row in
                HStack(spacing: ObserveSpacing.sm) {
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .fill(row.color)
                        .frame(width: 8, height: 8)
                        .accessibilityHidden(true)

                    Text(row.name)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                        .truncationMode(.tail)

                    Spacer(minLength: ObserveSpacing.md)

                    Text(row.value)
                        .font(ObserveTypography.code.monospacedDigit())
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                }
            }
        }
        .padding(8)
        .frame(minWidth: 164, maxWidth: 260, alignment: .leading)
        .background(ObserveColors.surfaceElevated)
        .overlay(
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
        .allowsHitTesting(false)
    }
}

#if os(macOS)
    /// Continuous pointer-hover overlay for macOS Swift Charts plots that snaps the hovered X
    /// coordinate to a bucket timestamp and floats ``ObserveChartHoverTooltipCard`` near the pointer
    /// without position animation, flipping to the left within 16pt of the right plot edge.
    @MainActor
    internal struct ObserveChartHoverOverlay: View {
        let proxy: ChartProxy
        let tooltipData: ObserveChartHoverTooltipData?
        let onHoverDateChanged: (Date?) -> Void

        @State private var measuredTooltipWidth: CGFloat = 196

        var body: some View {
            GeometryReader { geometry in
                let plotFrame = proxy.plotFrame.map { geometry[$0] } ?? geometry.frame(in: .local)

                ZStack(alignment: .topLeading) {
                    Color.clear
                        .contentShape(Rectangle())
                        .onContinuousHover { phase in
                            switch phase {
                            case .active(let location):
                                let localX = location.x - plotFrame.origin.x
                                guard localX >= 0, localX <= plotFrame.width else {
                                    onHoverDateChanged(nil)
                                    return
                                }
                                if let hoveredDate: Date = proxy.value(atX: localX) {
                                    onHoverDateChanged(hoveredDate)
                                }
                            case .ended:
                                onHoverDateChanged(nil)
                            }
                        }

                    if let tooltipData, let anchorX = proxy.position(forX: tooltipData.snappedDate) {
                        let placement = ObserveChartHoverTooltipPlacement.resolve(
                            pointerX: anchorX,
                            plotWidth: plotFrame.width,
                            tooltipWidth: measuredTooltipWidth
                        )
                        ObserveChartHoverTooltipCard(data: tooltipData)
                            .onGeometryChange(for: CGFloat.self) { cardProxy in
                                cardProxy.size.width
                            } action: { newWidth in
                                if newWidth > 0 {
                                    measuredTooltipWidth = newWidth
                                }
                            }
                            .offset(
                                x: plotFrame.origin.x + placement.originX,
                                y: plotFrame.origin.y + 6
                            )
                            .transaction { transaction in
                                transaction.animation = nil
                            }
                    }
                }
            }
        }
    }
#endif
