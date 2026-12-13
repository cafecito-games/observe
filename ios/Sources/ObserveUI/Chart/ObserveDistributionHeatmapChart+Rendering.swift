// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

extension ObserveDistributionHeatmapChart {
    internal func drawHeatmapGrid(
        in context: inout GraphicsContext,
        size: CGSize,
        group: ObserveDistributionHeatmapGroup
    ) {
        let sliceCount = group.slices.count
        let binCount = model.intervals.count
        guard sliceCount > 0, binCount > 0 else {
            return
        }

        let cellWidth = size.width / CGFloat(sliceCount)
        let cellHeight = size.height / CGFloat(binCount)
        let inset: CGFloat = cellWidth > 5 && cellHeight > 5 ? 0.5 : 0

        for slice in group.slices {
            let columnX = CGFloat(slice.sliceIndex) * cellWidth
            let columnRect = CGRect(x: columnX, y: 0, width: cellWidth, height: size.height)

            if slice.isMissing {
                drawMissingSliceColumn(in: &context, rect: columnRect)
                continue
            }

            for interval in model.intervals {
                let rowFromTop = (binCount - 1) - interval.binIndex
                let rect = CGRect(
                    x: columnX + inset,
                    y: CGFloat(rowFromTop) * cellHeight + inset,
                    width: max(cellWidth - inset * 2, 1),
                    height: max(cellHeight - inset * 2, 1)
                )
                let appearance = model.cellAppearance(
                    in: group,
                    sliceIndex: slice.sliceIndex,
                    binIndex: interval.binIndex
                )
                drawObservedCell(in: &context, rect: rect, appearance: appearance)
            }
        }

        drawSelectionHighlight(in: &context, canvasSize: size, group: group)
    }

    private func drawMissingSliceColumn(in context: inout GraphicsContext, rect: CGRect) {
        context.fill(Path(rect), with: .color(ObserveColors.surfaceRecessed))

        var hatch = Path()
        let spacing: CGFloat = 6
        var offset: CGFloat = -rect.height
        while offset < rect.width + rect.height {
            hatch.move(to: CGPoint(x: rect.minX + offset, y: rect.maxY))
            hatch.addLine(to: CGPoint(x: rect.minX + offset + rect.height, y: rect.minY))
            offset += spacing
        }
        context.drawLayer { layerContext in
            layerContext.clip(to: Path(rect))
            layerContext.stroke(
                hatch,
                with: .color(ObserveColors.borderSubtle.opacity(0.7)),
                lineWidth: 0.75
            )
        }
        context.stroke(
            Path(rect.insetBy(dx: 0.5, dy: 0.5)),
            with: .color(ObserveColors.borderSubtle),
            style: StrokeStyle(lineWidth: 0.75, dash: [3, 3])
        )
    }

    private func drawObservedCell(
        in context: inout GraphicsContext,
        rect: CGRect,
        appearance: ObserveDistributionHeatmapCellAppearance
    ) {
        switch appearance {
        case .missingSlice:
            drawMissingSliceColumn(in: &context, rect: rect)
        case .observedZero:
            context.fill(Path(rect), with: .color(ObserveColors.surfaceCard))
            context.stroke(Path(rect), with: .color(ObserveColors.borderSubtle.opacity(0.45)), lineWidth: 0.5)
        case .observedCount(_, let tier):
            let fillColor = Color(uiColor: tier.rgbColor(for: colorScheme).uiColor)
            context.fill(Path(rect), with: .color(fillColor))
        }
    }

    private func drawSelectionHighlight(
        in context: inout GraphicsContext,
        canvasSize: CGSize,
        group: ObserveDistributionHeatmapGroup
    ) {
        guard let selected = activeSelection,
            selected.groupID == group.id,
            !group.slices.isEmpty,
            !model.intervals.isEmpty
        else {
            return
        }
        let cellWidth = canvasSize.width / CGFloat(group.slices.count)
        let binCount = model.intervals.count
        let cellHeight = canvasSize.height / CGFloat(binCount)
        let highlightRect: CGRect
        if selected.isMissingSlice {
            highlightRect = CGRect(
                x: CGFloat(selected.sliceIndex) * cellWidth + 0.75,
                y: 0.75,
                width: max(cellWidth - 1.5, 1),
                height: max(canvasSize.height - 1.5, 1)
            )
        } else {
            let rowFromTop = (binCount - 1) - selected.binIndex
            highlightRect = CGRect(
                x: CGFloat(selected.sliceIndex) * cellWidth + 0.75,
                y: CGFloat(rowFromTop) * cellHeight + 0.75,
                width: max(cellWidth - 1.5, 1),
                height: max(cellHeight - 1.5, 1)
            )
        }
        context.stroke(
            Path(roundedRect: highlightRect, cornerRadius: 2),
            with: .color(ObserveColors.accent),
            lineWidth: 1.75
        )
    }

    // MARK: - X Axis & Legend

    internal var xAxisRow: some View {
        let duration = model.timeDomain.upperBound.timeIntervalSince(model.timeDomain.lowerBound)
        let ticks = ObserveChartTimeAxis.tickDates(
            in: model.timeDomain,
            maxTicks: ObserveChartTimeAxis.recommendedTickCount(for: duration, compact: isCompact)
        )
        return HStack(spacing: ObserveSpacing.xs) {
            Spacer()
                .frame(width: yLabelWidth)
            HStack {
                ForEach(Array(ticks.enumerated()), id: \.offset) { index, tick in
                    if index > 0 {
                        Spacer(minLength: 0)
                    }
                    Text(ObserveChartTimeAxis.formatTick(tick, in: model.timeDomain))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textMuted)
                        .lineLimit(1)
                }
            }
        }
        .accessibilityHidden(true)
    }

    internal var legendView: some View {
        let maxText = ObserveDistributionHistogramGeometry.formatSampleCount(max(model.maxCellCount, 1))
        return HStack(spacing: isCompact ? ObserveSpacing.xs : ObserveSpacing.sm) {
            legendMissingSwatch
            legendObservedZeroSwatch

            HStack(spacing: 2) {
                Text("1")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
                ForEach(ObserveHeatmapIntensityTier.allCases, id: \.self) { tier in
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .fill(tier.color)
                        .frame(width: isCompact ? 10 : 14, height: 10)
                }
                Text(maxText)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textTertiary)
            }

            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(
            "Legend: missing slice shown as hatched gap, observed zero shown as empty cell, "
                + "active counts from 1 to \(maxText) samples"
        )
    }

    private var legendMissingSwatch: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(ObserveColors.surfaceRecessed)
                .overlay(
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, style: StrokeStyle(lineWidth: 1, dash: [2, 2]))
                )
                .frame(width: 12, height: 10)
            Text(isCompact ? "Gap" : "Missing")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    private var legendObservedZeroSwatch: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(ObserveColors.surfaceCard)
                .overlay(
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .stroke(ObserveColors.borderDefault, lineWidth: 1)
                )
                .frame(width: 12, height: 10)
            Text("0")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textTertiary)
        }
    }

    // MARK: - VoiceOver Slice & Bin Navigation

    /// Exposes per-slice VoiceOver navigation: missing slices remain distinct gap elements, while
    /// observed slices support adjustable stepping across all value bins including zero-count cells.
    internal func accessibleSliceOverlay(for group: ObserveDistributionHeatmapGroup) -> some View {
        let accessibleModel = accessibilityModel(selectedGroupID: group.id)
        let includeGroupLabel = model.groups.count > 1

        return HStack(spacing: 0) {
            ForEach(group.slices) { slice in
                if slice.isMissing {
                    missingSliceAccessibleElement(
                        slice: slice,
                        accessibleModel: accessibleModel,
                        includeGroupLabel: includeGroupLabel
                    )
                } else {
                    observedSliceAccessibleElement(
                        slice: slice,
                        group: group,
                        accessibleModel: accessibleModel,
                        includeGroupLabel: includeGroupLabel
                    )
                }
            }
        }
        .allowsHitTesting(false)
    }

    private func missingSliceAccessibleElement(
        slice: ObserveDistributionHeatmapSlice,
        accessibleModel: ObserveDistributionHeatmapAccessibilityModel,
        includeGroupLabel: Bool
    ) -> some View {
        let missingSelection = accessibleModel.sliceSelection(sliceIndex: slice.sliceIndex, binIndex: 0)
        return Color.clear
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(missingSelection?.accessibilityLabel(includeGroupLabel: includeGroupLabel) ?? "")
            .accessibilityAddTraits(.isButton)
            .accessibilityAction {
                gestureState.select(missingSelection)
            }
    }

    private func observedSliceAccessibleElement(
        slice: ObserveDistributionHeatmapSlice,
        group: ObserveDistributionHeatmapGroup,
        accessibleModel: ObserveDistributionHeatmapAccessibilityModel,
        includeGroupLabel: Bool
    ) -> some View {
        let sliceKey = "\(group.id):\(slice.sliceIndex)"
        let currentBin = focusedBinIndex(for: slice, in: group, sliceKey: sliceKey)
        let sliceSelection = accessibleModel.sliceSelection(sliceIndex: slice.sliceIndex, binIndex: currentBin)
        let binCount = model.intervals.count
        let valueText = binCount > 0 ? "Bin \(currentBin + 1) of \(binCount)" : ""

        return Color.clear
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(sliceSelection?.accessibilityLabel(includeGroupLabel: includeGroupLabel) ?? "")
            .accessibilityValue(valueText)
            .accessibilityHint("Swipe up or down to inspect other value intervals, including zero-count bins.")
            .accessibilityAddTraits(.isButton)
            .accessibilityAdjustableAction { direction in
                guard
                    let nextSelection = accessibleModel.steppedSliceSelection(
                        sliceIndex: slice.sliceIndex,
                        currentBinIndex: currentBin,
                        direction: direction
                    )
                else {
                    return
                }
                accessibleBinBySliceKey[sliceKey] = nextSelection.binIndex
                gestureState.select(nextSelection)
            }
            .accessibilityAction {
                accessibleBinBySliceKey[sliceKey] = currentBin
                gestureState.select(sliceSelection)
            }
    }

    private func focusedBinIndex(
        for slice: ObserveDistributionHeatmapSlice,
        in group: ObserveDistributionHeatmapGroup,
        sliceKey: String
    ) -> Int {
        if let activeSelection {
            let matchesSlice =
                activeSelection.groupID == group.id
                && activeSelection.sliceIndex == slice.sliceIndex
                && !activeSelection.isMissingSlice
            if matchesSlice && model.intervals.indices.contains(activeSelection.binIndex) {
                return activeSelection.binIndex
            }
        }
        if let saved = accessibleBinBySliceKey[sliceKey], model.intervals.indices.contains(saved) {
            return saved
        }
        return ObserveDistributionHeatmapAccessibilityModel.defaultBinIndex(for: slice)
    }
}
