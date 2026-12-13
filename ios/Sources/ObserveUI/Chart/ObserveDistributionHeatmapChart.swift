// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import SwiftUI

/// Time-sliced distribution heatmap rendering chronological slices on X, shared ascending value
/// intervals bottom-to-top on Y, and sample counts via ``ObserveHeatmapIntensityTier``.
///
/// Visually and semantically distinguishes missing slices (hatched gap surface) from observed
/// zero-count cells (clean card surface) and active count cells (perceptually ordered luminance tiers).
@MainActor
public struct ObserveDistributionHeatmapChart: View {
    @Environment(\.colorScheme) internal var colorScheme

    public let model: ObserveDistributionHeatmapModel
    public let isCompact: Bool
    public let chartHeight: CGFloat
    public let accessibilityTitle: String

    @State private var selectedGroupID: String?
    @State internal var activeSelection: ObserveDistributionHeatmapCellSelection?

    public init(
        model: ObserveDistributionHeatmapModel,
        isCompact: Bool = false,
        chartHeight: CGFloat = 172,
        accessibilityTitle: String = "Distribution heatmap"
    ) {
        self.model = model
        self.isCompact = isCompact
        self.chartHeight = chartHeight
        self.accessibilityTitle = accessibilityTitle
        _selectedGroupID = State(initialValue: model.groups.first?.id)
    }

    public func accessibilityModel(
        selectedGroupID: String? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> ObserveDistributionHeatmapAccessibilityModel {
        ObserveDistributionHeatmapAccessibilityModel(
            title: accessibilityTitle,
            model: model,
            selectedGroupID: selectedGroupID ?? self.selectedGroupID ?? model.groups.first?.id,
            timeZone: timeZone,
            locale: locale
        )
    }

    public func makeAccessibilityDescriptor(
        selectedGroupID: String? = nil,
        timeZone: TimeZone = .current,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> AXChartDescriptor {
        accessibilityModel(selectedGroupID: selectedGroupID, timeZone: timeZone, locale: locale)
            .makeChartDescriptor()
    }

    private var activeGroup: ObserveDistributionHeatmapGroup? {
        model.group(id: selectedGroupID)
    }

    internal var yLabelWidth: CGFloat {
        isCompact ? 50 : 66
    }

    public var body: some View {
        let accessibleModel = accessibilityModel()

        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            if model.groups.count > 1 {
                groupPickerView
            }

            if let activeSelection {
                selectionCallout(activeSelection)
            }

            if let activeGroup {
                plotAreaWithAxes(for: activeGroup)
            }

            legendView
        }
        .onChange(of: model.groups) { _, newGroups in
            if let currentID = selectedGroupID, !newGroups.contains(where: { $0.id == currentID }) {
                selectedGroupID = newGroups.first?.id
                activeSelection = nil
            } else if selectedGroupID == nil {
                selectedGroupID = newGroups.first?.id
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityTitle)
        .accessibilityValue(accessibleModel.makeSummary())
        .accessibilityChartDescriptor(ObserveDistributionHeatmapAXBridge(model: accessibleModel))
    }
}

extension ObserveDistributionHeatmapChart {
    // MARK: - Group Selector

    @ViewBuilder
    private var groupPickerView: some View {
        if isCompact {
            HStack(spacing: ObserveSpacing.xs) {
                Text("Group")
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(ObserveColors.textTertiary)
                Picker(
                    "Series group",
                    selection: Binding(
                        get: { activeGroup?.id ?? "" },
                        set: { newID in
                            selectedGroupID = newID
                            activeSelection = nil
                        }
                    )
                ) {
                    ForEach(model.groups) { group in
                        let countText = ObserveDistributionHistogramGeometry.formatSampleCount(group.totalCount)
                        Text("\(group.label) (\(countText))").tag(group.id)
                    }
                }
                .pickerStyle(.menu)
                .labelsHidden()
                .accessibilityLabel("Distribution group")
                Spacer(minLength: 0)
            }
        } else {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: ObserveSpacing.xs) {
                    ForEach(model.groups) { group in
                        let isSelected = group.id == activeGroup?.id
                        let countText = ObserveDistributionHistogramGeometry.formatSampleCount(group.totalCount)
                        Button {
                            selectedGroupID = group.id
                            activeSelection = nil
                        } label: {
                            Text("\(group.label) (\(countText))")
                                .font(ObserveTypography.codeCompact)
                                .lineLimit(1)
                                .padding(.horizontal, ObserveSpacing.sm)
                                .padding(.vertical, ObserveSpacing.xs)
                                .background(
                                    isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl,
                                    in: Capsule()
                                )
                                .foregroundStyle(
                                    isSelected ? ObserveColors.accentText : ObserveColors.textSecondary
                                )
                                .overlay(
                                    Capsule()
                                        .stroke(
                                            isSelected ? ObserveColors.accentBorder : ObserveColors.borderSubtle,
                                            lineWidth: 1
                                        )
                                )
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(isSelected ? .isSelected : [])
                        .accessibilityLabel(
                            "\(group.label), \(countText) \(group.totalCount == 1 ? "sample" : "samples")"
                        )
                    }
                }
            }
        }
    }

    // MARK: - Interactive Selection Callout

    private func selectionCallout(_ selection: ObserveDistributionHeatmapCellSelection) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.xs) {
            selectionCalloutBody(selection)
            Spacer(minLength: 0)
            Button {
                activeSelection = nil
            } label: {
                Image(systemName: "xmark.circle.fill")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textMuted)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Dismiss cell details")
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceElevated, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .contentShape(Rectangle())
        .onTapGesture { activeSelection = nil }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(selection.accessibilityLabel(includeGroupLabel: model.groups.count > 1))
        .accessibilityHint("Tap to dismiss")
    }

    private func selectionCalloutBody(_ selection: ObserveDistributionHeatmapCellSelection) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(spacing: ObserveSpacing.xs) {
                if model.groups.count > 1 {
                    Text(selection.groupLabel)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                }
                Text(selection.formattedTimeRange)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            if selection.isMissingSlice {
                Text("No data (missing slice)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            } else {
                let count = selection.sampleCount ?? 0
                let countText = ObserveDistributionHistogramGeometry.formatSampleCount(count)
                let totalText = ObserveDistributionHistogramGeometry.formatSampleCount(selection.sliceTotalCount)
                let sampleWord = count == 1 ? "sample" : "samples"
                Text("\(selection.formattedValueBounds) · \(countText) \(sampleWord) of \(totalText)")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    // MARK: - Plot Grid & Axes

    private func plotAreaWithAxes(for group: ObserveDistributionHeatmapGroup) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .top, spacing: ObserveSpacing.xs) {
                yAxisColumn
                    .frame(width: yLabelWidth, height: chartHeight)

                heatmapCanvas(for: group)
                    .frame(maxWidth: .infinity)
                    .frame(height: chartHeight)
            }

            xAxisRow
        }
    }

    private var yAxisColumn: some View {
        let tickIndices = model.yAxisTickIndices(isCompact: isCompact)
        let boundaryCount = max(model.boundaries.count - 1, 1)

        return GeometryReader { proxy in
            ZStack(alignment: .trailing) {
                ForEach(tickIndices, id: \.self) { boundaryIndex in
                    let value = model.boundaries[boundaryIndex]
                    let fractionFromBottom = CGFloat(boundaryIndex) / CGFloat(boundaryCount)
                    let rawY = proxy.size.height * (1.0 - fractionFromBottom)
                    let clampedY = min(max(rawY, 7), max(proxy.size.height - 7, 7))
                    Text(ObserveDistributionHistogramGeometry.formatValueAxisTick(value, unit: model.unit))
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textMuted)
                        .lineLimit(1)
                        .minimumScaleFactor(0.75)
                        .position(x: proxy.size.width * 0.5, y: clampedY)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private func heatmapCanvas(for group: ObserveDistributionHeatmapGroup) -> some View {
        GeometryReader { proxy in
            Canvas { context, size in
                drawHeatmapGrid(in: &context, size: size, group: group)
            }
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
            )
            .contentShape(Rectangle())
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { gesture in
                        updateSelection(
                            at: gesture.location,
                            in: proxy.size,
                            group: group,
                            toggleIfSame: false
                        )
                    }
                    .onEnded { gesture in
                        let isTap = hypot(gesture.translation.width, gesture.translation.height) < 6
                        updateSelection(
                            at: gesture.location,
                            in: proxy.size,
                            group: group,
                            toggleIfSame: isTap
                        )
                    }
            )
            .overlay {
                accessibleSliceOverlay(for: group)
            }
        }
    }

    private func updateSelection(
        at location: CGPoint,
        in size: CGSize,
        group: ObserveDistributionHeatmapGroup,
        toggleIfSame: Bool
    ) {
        guard
            let hit = ObserveDistributionHeatmapModel.cellIndices(
                forPoint: location,
                in: size,
                sliceCount: group.slices.count,
                binCount: model.intervals.count
            ),
            let nextSelection = model.selection(
                groupID: group.id,
                sliceIndex: hit.sliceIndex,
                binIndex: hit.binIndex
            )
        else {
            return
        }
        let isSameCell =
            activeSelection?.groupID == nextSelection.groupID
            && activeSelection?.sliceIndex == nextSelection.sliceIndex
            && activeSelection?.binIndex == nextSelection.binIndex
        if toggleIfSame && isSameCell {
            activeSelection = nil
            return
        }
        activeSelection = nextSelection
    }

    /// Exposes per-slice accessible elements for VoiceOver navigation without flooding large grids.
    private func accessibleSliceOverlay(for group: ObserveDistributionHeatmapGroup) -> some View {
        HStack(spacing: 0) {
            ForEach(group.slices) { slice in
                let peakBinIndex = peakBinIndex(for: slice)
                let sliceSelection = model.selection(
                    groupID: group.id,
                    sliceIndex: slice.sliceIndex,
                    binIndex: peakBinIndex
                )
                Color.clear
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(
                        sliceSelection?.accessibilityLabel(includeGroupLabel: model.groups.count > 1) ?? ""
                    )
                    .accessibilityAddTraits(.isButton)
                    .accessibilityAction {
                        activeSelection = sliceSelection
                    }
            }
        }
        .allowsHitTesting(false)
    }

    private func peakBinIndex(for slice: ObserveDistributionHeatmapSlice) -> Int {
        guard let counts = slice.counts, !counts.isEmpty else {
            return 0
        }
        var bestIndex = 0
        var bestCount: Int64 = -1
        for (index, count) in counts.enumerated() where count > bestCount {
            bestCount = count
            bestIndex = index
        }
        return bestIndex
    }
}
