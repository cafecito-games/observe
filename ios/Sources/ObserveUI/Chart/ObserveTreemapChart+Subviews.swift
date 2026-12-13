// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import SwiftUI

extension ObserveTreemapChart {
    internal func parentHeaderContent(for node: ObserveTreemapNode, width: CGFloat) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Text(node.name)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .truncationMode(.tail)

            Spacer(minLength: ObserveSpacing.xxs)

            if width >= 120 {
                Text("\(node.formattedValue) · \(node.formattedShareOfTotal)")
                    .font(ObserveTypography.codeCompact.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            } else if width >= 88 {
                Text(node.formattedValue)
                    .font(ObserveTypography.codeCompact.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
        }
        .padding(.horizontal, ObserveSpacing.xs)
    }

    internal func selectionCallout(for node: ObserveTreemapNode) -> some View {
        let dimensionTrail = dimensions.prefix(node.path.count).joined(separator: " / ")
        return VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                VStack(alignment: .leading, spacing: 1) {
                    if !dimensionTrail.isEmpty {
                        Text(dimensionTrail)
                            .font(ObserveTypography.microLabel)
                            .foregroundStyle(ObserveColors.textTertiary)
                            .lineLimit(1)
                    }
                    Text(node.displayPath)
                        .font(ObserveTypography.code)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: ObserveSpacing.xs)

                Button {
                    selectedNodeID = nil
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear selection")
            }

            HStack(spacing: ObserveSpacing.md) {
                calloutStat(label: "Value", value: node.formattedValue)
                if node.depth > 0 {
                    calloutStat(label: "Of parent", value: node.formattedShareOfParent)
                }
                calloutStat(label: "Of total", value: node.formattedShareOfTotal)
                if !node.isLeaf {
                    calloutStat(label: "Children", value: "\(node.children.count)")
                } else if node.isOther && node.groupedCount > 1 {
                    calloutStat(label: "Grouped", value: "\(node.groupedCount)")
                }
            }
        }
        .padding(ObserveSpacing.sm)
        .background(
            ObserveColors.surfaceElevated, in: RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .accessibilityElement(children: .contain)
    }

    private func calloutStat(label: String, value: String) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(label)
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textTertiary)
            Text(value)
                .font(ObserveTypography.captionSemibold.monospacedDigit())
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
        }
    }

    internal var parentTotalsSummaryStrip: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: ObserveSpacing.xs) {
                    ForEach(roots) { root in
                        parentPillButton(for: root)
                    }
                }
            }

            HStack(spacing: ObserveSpacing.xxs) {
                Text("Total")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                Text(formattedTotal)
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Total: \(formattedTotal)")
        }
    }

    private func parentPillButton(for root: ObserveTreemapNode) -> some View {
        let isSelected = selectedNodeID == root.id
        let swatchColor =
            root.isOther
            ? ObserveColors.chartNeutralBar
            : ObserveColors.chartSeries(at: root.paletteIndex)
        return Button {
            toggleSelection(for: root.id)
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Circle()
                    .fill(swatchColor)
                    .frame(width: 8, height: 8)
                Text(root.name)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
                Text("\(root.formattedValue) (\(root.formattedShareOfTotal))")
                    .font(ObserveTypography.codeCompact.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            .padding(.horizontal, ObserveSpacing.xs)
            .padding(.vertical, ObserveSpacing.xxs)
            .background(
                isSelected ? ObserveColors.surfaceElevated : ObserveColors.surfaceCard,
                in: Capsule()
            )
            .overlay(
                Capsule()
                    .stroke(
                        isSelected ? ObserveColors.accent : ObserveColors.borderSubtle,
                        lineWidth: 1
                    )
            )
        }
        .buttonStyle(.plain)
        .accessibilityLabel(root.accessibilitySummary)
    }

    internal var compactHierarchicalBreakdown: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ScrollView(.vertical, showsIndicators: true) {
                VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                    ForEach(flattenedBreakdownRows) { entry in
                        compactBreakdownRow(for: entry)
                    }
                }
            }
            .frame(maxHeight: 220)

            Divider()
                .overlay(ObserveColors.borderSubtle)

            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text("Total")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textSecondary)

                Spacer(minLength: ObserveSpacing.sm)

                Text(formattedTotal)
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Total: \(formattedTotal)")
        }
    }

    private struct BreakdownRow: Identifiable {
        var id: String { node.id }
        let node: ObserveTreemapNode
        let rootPaletteIndex: Int
    }

    private var flattenedBreakdownRows: [BreakdownRow] {
        var rows: [BreakdownRow] = []
        for root in roots {
            appendBreakdownRows(from: root, rootPaletteIndex: root.paletteIndex, into: &rows)
        }
        return rows
    }

    private func appendBreakdownRows(
        from node: ObserveTreemapNode,
        rootPaletteIndex: Int,
        into rows: inout [BreakdownRow]
    ) {
        rows.append(BreakdownRow(node: node, rootPaletteIndex: rootPaletteIndex))
        for child in node.children {
            appendBreakdownRows(from: child, rootPaletteIndex: rootPaletteIndex, into: &rows)
        }
    }

    private func compactBreakdownRow(for entry: BreakdownRow) -> some View {
        let node = entry.node
        let isSelected = selectedNodeID == node.id
        let swatchIndex = colourMode == .parent ? entry.rootPaletteIndex : node.paletteIndex
        let swatchColor = node.isOther ? ObserveColors.chartNeutralBar : ObserveColors.chartSeries(at: swatchIndex)

        return Button {
            toggleSelection(for: node.id)
        } label: {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                Circle()
                    .fill(swatchColor)
                    .frame(width: node.depth == 0 ? 8 : 6, height: node.depth == 0 ? 8 : 6)

                Text(node.depth == 0 ? node.name : node.displayPath)
                    .font(node.isLeaf ? ObserveTypography.code : ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
                    .truncationMode(.middle)

                Spacer(minLength: ObserveSpacing.xs)

                Text(node.formattedShareOfTotal)
                    .font(ObserveTypography.captionSemibold.monospacedDigit())
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                Text(node.formattedValue)
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            .padding(.leading, CGFloat(node.depth) * ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xxs)
            .background(
                isSelected ? ObserveColors.surfaceElevated : Color.clear,
                in: RoundedRectangle(cornerRadius: ObserveRadius.xs, style: .continuous)
            )
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(node.accessibilitySummary)
    }
}
