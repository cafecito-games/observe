// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

extension ObserveGeoMapChart {
    internal var rankedListColumn: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            if model.visibleRankedRegions.isEmpty {
                Text("No mapped regions in scope")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
            } else {
                ForEach(model.visibleRankedRegions) { region in
                    rankedRow(for: region)
                }
            }

            if let footerText = model.rankedListFooterText {
                Text(footerText)
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .padding(.top, ObserveSpacing.xxs)
            }

            if model.unmappedCount > 0 {
                unmappedSummarySection
            }
        }
    }

    private func rankedRow(for region: ObserveGeoMapMappedRegion) -> some View {
        let isSelected = isInteractive && selectedRegionCode == region.code
        let rowContent = HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
            regionSwatch(for: region.fillStyle)
            Text("#\(region.rank)")
                .font(ObserveTypography.codeCompact.monospacedDigit())
                .foregroundStyle(ObserveColors.textTertiary)
                .frame(minWidth: 22, alignment: .leading)
            Text(region.name)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
            Text(region.code)
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)
            Spacer(minLength: ObserveSpacing.xs)
            Text(region.formattedValue)
                .font(ObserveTypography.captionSemibold.monospacedDigit())
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
        }
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, ObserveSpacing.xxs)
        .background(
            isSelected ? ObserveColors.surfaceSelected : Color.clear,
            in: RoundedRectangle(cornerRadius: ObserveRadius.xs)
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.xs)
                .strokeBorder(isSelected ? ObserveColors.borderStrong : Color.clear, lineWidth: 1)
        )

        return Group {
            if isInteractive {
                Button {
                    toggleSelection(for: region.code)
                } label: {
                    rowContent
                }
                .buttonStyle(.plain)
                .accessibilityLabel(region.accessibilityLabel)
                .accessibilityAddTraits(isSelected ? [.isSelected] : [])
            } else {
                rowContent
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(region.accessibilityLabel)
            }
        }
    }

    private var unmappedSummarySection: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            Divider()
                .overlay(ObserveColors.borderSubtle)
                .padding(.vertical, ObserveSpacing.xxs)

            let summaryTitle =
                model.unmappedCount == 1
                ? "1 unmapped region code"
                : "\(model.unmappedCount) unmapped region codes"

            Button {
                showingUnmappedDetails.toggle()
            } label: {
                HStack(spacing: ObserveSpacing.xs) {
                    Image(systemName: "questionmark.circle")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Text(summaryTitle)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Spacer(minLength: ObserveSpacing.xs)
                    Image(systemName: showingUnmappedDetails ? "chevron.up" : "chevron.down")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(summaryTitle). \(showingUnmappedDetails ? "Collapse" : "Expand") details.")

            if showingUnmappedDetails {
                unmappedDetailRows
            }
        }
    }

    private var unmappedDetailRows: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            ForEach(model.unmappedEntries) { entry in
                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                    Text(entry.displayLabel)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textPrimary)
                        .lineLimit(1)
                    Text("· \(entry.reason.displayLabel)")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .lineLimit(1)
                    Spacer(minLength: ObserveSpacing.xs)
                    Text(entry.formattedValue)
                        .font(ObserveTypography.caption.monospacedDigit())
                        .foregroundStyle(ObserveColors.textSecondary)
                        .lineLimit(1)
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(entry.displayLabel), \(entry.reason.displayLabel), \(entry.formattedValue)")
            }
        }
        .padding(.leading, ObserveSpacing.xs)
    }

    internal var glanceTopSummary: some View {
        HStack(spacing: ObserveSpacing.md) {
            ForEach(model.visibleRankedRegions.prefix(3)) { region in
                HStack(spacing: ObserveSpacing.xxs) {
                    regionSwatch(for: region.fillStyle)
                    Text(region.code)
                        .font(DashboardGlanceTokens.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Text(region.formattedValue)
                        .font(DashboardGlanceTokens.bodySemibold.monospacedDigit())
                        .foregroundStyle(ObserveColors.textPrimary)
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(region.accessibilityLabel)
            }
            Spacer(minLength: 0)
            if model.unmappedCount > 0 {
                Text("\(model.unmappedCount) unmapped")
                    .font(DashboardGlanceTokens.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
    }
}
