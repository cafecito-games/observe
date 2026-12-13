// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Accessibility
import Foundation
import ObserveKit
import SwiftUI

/// Responsive offline choropleth map chart with unit legend, scoped region selection and drill-down,
/// accessible ranked region list, expandable unmapped-codes breakdown, and Glance mode adaptation.
@MainActor
public struct ObserveGeoMapChart: View {
    public let model: ObserveGeoMapModel
    public let prefersSideBySide: Bool
    public let onOpenMetrics: ((ObserveGeoMapMappedRegion) -> Void)?

    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @Environment(\.dashboardPresentationMode) private var presentationMode
    @State internal var selectedRegionCode: String?
    @State internal var showingUnmappedDetails = false

    public init(
        model: ObserveGeoMapModel,
        prefersSideBySide: Bool = false,
        onOpenMetrics: ((ObserveGeoMapMappedRegion) -> Void)? = nil
    ) {
        self.model = model
        self.prefersSideBySide = prefersSideBySide
        self.onOpenMetrics = onOpenMetrics
    }

    internal var isGlance: Bool {
        presentationMode == .glance
    }

    internal var isInteractive: Bool {
        presentationMode == .viewer
    }

    private var useSideBySideLayout: Bool {
        !isGlance && prefersSideBySide && horizontalSizeClass != .compact
    }

    private var selectedMappedRegion: ObserveGeoMapMappedRegion? {
        selectedRegionCode.flatMap { model.mappedRegionsByCode[$0] }
    }

    private var selectedBoundaryRegion: ObserveGeoMapBoundaryRegion? {
        selectedRegionCode.flatMap { model.scopeCatalog.region(forCode: $0) }
    }

    public func accessibilityModel() -> ObserveGeoMapAccessibilityModel {
        ObserveGeoMapAccessibilityModel(model: model)
    }

    public func makeAccessibilityDescriptor() -> AXChartDescriptor {
        accessibilityModel().makeChartDescriptor()
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: isGlance ? ObserveSpacing.sm : ObserveSpacing.md) {
            if useSideBySideLayout {
                HStack(alignment: .top, spacing: ObserveSpacing.md) {
                    mapColumn.frame(maxWidth: .infinity)
                    rankedListColumn.frame(width: 240, alignment: .topLeading)
                }
            } else {
                mapColumn
                if isGlance {
                    glanceTopSummary
                } else {
                    rankedListColumn
                }
            }
        }
        .onChange(of: model.mappedRegionCodes) { _, _ in
            selectedRegionCode = Self.reconciledSelection(currentSelection: selectedRegionCode, for: model)
        }
        .onChange(of: model.scope) { _, _ in
            selectedRegionCode = nil
        }
    }

    /// Reconciles an existing selection after a data refresh, clearing any selection whose region
    /// is no longer present in the scope catalog or no longer has mapped data in `model`.
    public static func reconciledSelection(
        currentSelection: String?,
        for model: ObserveGeoMapModel
    ) -> String? {
        guard let code = currentSelection else { return nil }
        guard model.scopeCatalog.region(forCode: code) != nil,
            model.mappedRegionsByCode[code] != nil
        else {
            return nil
        }
        return code
    }

    private var mapColumn: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            ObserveGeoMapCanvasView(
                model: model,
                selectedCode: isInteractive ? selectedRegionCode : nil,
                isInteractive: isInteractive,
                onTapRegion: toggleSelection(for:)
            )
            if isInteractive, let boundary = selectedBoundaryRegion {
                selectionDetailBar(boundary: boundary, mapped: selectedMappedRegion)
            }
            legendBar
        }
    }

    internal func toggleSelection(for code: String) {
        selectedRegionCode = (selectedRegionCode == code) ? nil : code
    }

    private func selectionDetailBar(
        boundary: ObserveGeoMapBoundaryRegion,
        mapped: ObserveGeoMapMappedRegion?
    ) -> some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            selectionSummaryStack(boundary: boundary, mapped: mapped)
            Spacer(minLength: ObserveSpacing.xs)
            if let mapped, model.canDrillDown, let onOpenMetrics {
                Button {
                    onOpenMetrics(mapped)
                } label: {
                    Label("View Metrics", systemImage: "arrow.up.right")
                        .font(ObserveTypography.captionSemibold)
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .accessibilityLabel("View Metrics for \(mapped.name) (\(mapped.code))")
            }
            Button {
                selectedRegionCode = nil
            } label: {
                Image(systemName: "xmark")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
                    .frame(width: 24, height: 24)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Clear region selection")
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceElevated, in: RoundedRectangle(cornerRadius: ObserveRadius.sm))
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm)
                .strokeBorder(ObserveColors.borderDefault, lineWidth: 1)
        )
    }

    private func selectionSummaryStack(
        boundary: ObserveGeoMapBoundaryRegion,
        mapped: ObserveGeoMapMappedRegion?
    ) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(spacing: ObserveSpacing.xs) {
                if let mapped {
                    regionSwatch(for: mapped.fillStyle)
                } else {
                    noDataSwatch
                }
                Text("\(boundary.name) (\(boundary.code))")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
            }
            if let mapped {
                Text("\(mapped.formattedValue) · Rank #\(mapped.rank) of \(mapped.totalMappedCount)")
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            } else {
                Text("No data in selected window")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
        }
    }

    private var legendBar: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            switch model.legend.mode {
            case .sequential(let minLabel, let maxLabel):
                sequentialLegend(minLabel: minLabel, maxLabel: maxLabel)
            case .severity(let bands):
                severityLegend(bands: bands)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(model.legend.accessibilitySummary)
    }

    private func sequentialLegend(minLabel: String, maxLabel: String) -> some View {
        HStack(spacing: ObserveSpacing.sm) {
            HStack(spacing: ObserveSpacing.xxs) {
                Text(minLabel)
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
                HStack(spacing: 2) {
                    ForEach(ObserveHeatmapIntensityTier.allCases, id: \.self) { tier in
                        RoundedRectangle(cornerRadius: 2, style: .continuous)
                            .fill(tier.color)
                            .frame(width: 14, height: 8)
                    }
                }
                Text(maxLabel)
                    .font(ObserveTypography.caption.monospacedDigit())
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)
            }
            Spacer(minLength: ObserveSpacing.xs)
            noDataLegendItem
        }
    }

    private func severityLegend(bands: [ObserveGeoMapLegendBand]) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: ObserveSpacing.sm) {
                ForEach(bands) { band in severityLegendItem(band) }
                noDataLegendItem
            }
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                ForEach(bands) { band in severityLegendItem(band) }
                noDataLegendItem
            }
        }
    }

    private func severityLegendItem(_ band: ObserveGeoMapLegendBand) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(band.severity.color)
                .frame(width: 10, height: 10)
            Text(band.label)
                .font(ObserveTypography.caption.monospacedDigit())
                .foregroundStyle(ObserveColors.textSecondary)
                .lineLimit(1)
        }
    }

    private var noDataLegendItem: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            noDataSwatch
            Text(model.legend.noDataLabel)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)
        }
    }

    internal var noDataSwatch: some View {
        RoundedRectangle(cornerRadius: 2, style: .continuous)
            .fill(ObserveColors.surfaceRecessed)
            .overlay(
                RoundedRectangle(cornerRadius: 2, style: .continuous)
                    .strokeBorder(ObserveColors.borderStrong, style: StrokeStyle(lineWidth: 1, dash: [2, 1.5]))
            )
            .frame(width: 10, height: 10)
            .accessibilityHidden(true)
    }

    internal func regionSwatch(for fillStyle: ObserveGeoMapFillStyle) -> some View {
        RoundedRectangle(cornerRadius: 2, style: .continuous)
            .fill(fillStyle.fillColor)
            .frame(width: 10, height: 10)
            .accessibilityHidden(true)
    }
}
