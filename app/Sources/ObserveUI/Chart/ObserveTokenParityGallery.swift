// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if DEBUG
    import Foundation
    import SwiftUI

    /// Deterministic token, box-plot, typography, and severity parity gallery for visual verification.
    @MainActor
    public struct ObserveTokenParityGallery: View {
        @Environment(\.colorScheme) private var colorScheme

        public init() {}

        public static let canvasSize = CGSize(width: 960, height: 800)

        private static let swatchColumns = Array(
            repeating: GridItem(.fixed(142), spacing: 12, alignment: .top),
            count: 6
        )

        public var body: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.xxl) {
                swatchStrip
                boxPlotAndTypographyBand
                ObserveTokenParitySeverityBand()
            }
            .padding(ObserveSpacing.xxl)
            .frame(
                width: Self.canvasSize.width,
                height: Self.canvasSize.height,
                alignment: .topLeading
            )
            .background(ObserveColors.backgroundPrimary)
        }

        private var swatchStrip: some View {
            LazyVGrid(columns: Self.swatchColumns, alignment: .leading, spacing: 10) {
                ForEach(swatchEntries) { entry in
                    VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .fill(entry.color)
                            .frame(width: 142, height: 40)
                            .overlay(
                                RoundedRectangle(cornerRadius: 8, style: .continuous)
                                    .strokeBorder(ObserveColors.borderSubtle, lineWidth: 1)
                            )

                        HStack(spacing: 0) {
                            Text(entry.name)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Text(" · \(entry.hex)")
                                .fixedSize(horizontal: true, vertical: false)
                        }
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                        .frame(width: 142, alignment: .leading)
                    }
                }
            }
        }

        private var boxPlotAndTypographyBand: some View {
            HStack(alignment: .top, spacing: ObserveSpacing.xxl) {
                ObserveTokenParityBoxPlotBand()
                    .frame(width: 600, alignment: .topLeading)

                typeRampSpecimen
                    .frame(width: 288, alignment: .topLeading)
            }
        }

        private var typeRampSpecimen: some View {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text("TYPOGRAPHY RAMP")
                    .font(ObserveTypography.sectionHeader)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(ObserveColors.textTertiary)

                Text("Checkout latency")
                    .font(ObserveTypography.detailTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.md) {
                    Text("1,284 ms")
                        .font(ObserveTypography.metricHero)
                        .foregroundStyle(ObserveColors.textPrimary)
                    Text("99.4%")
                        .font(ObserveTypography.statValue)
                        .foregroundStyle(ObserveColors.accentText)
                }

                Text("Card title · Body copy")
                    .font(ObserveTypography.cardTitle)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                Text("Primary body text sample")
                    .font(ObserveTypography.body)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)

                Text("Body secondary · metadata line")
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .lineLimit(1)

                HStack(spacing: ObserveSpacing.sm) {
                    Text("Caption semibold")
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(ObserveColors.textSecondary)
                    Text("MICRO LABEL")
                        .font(ObserveTypography.microLabel)
                        .tracking(ObserveTypography.sectionHeaderTracking)
                        .foregroundStyle(ObserveColors.textMuted)
                }

                Text("api.latency.p99 · 0x5B8CFF")
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                Text("codeCompact · 12,480 ms")
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textMuted)
                    .lineLimit(1)
            }
            .padding(ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                ObserveColors.surfaceCard,
                in: RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
            )
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .strokeBorder(ObserveColors.borderDefault, lineWidth: 1)
            )
        }

        private var swatchEntries: [TokenSwatchEntry] {
            let palette = ObserveColorPalette.resolved(for: colorScheme)
            var entries: [TokenSwatchEntry] = [
                TokenSwatchEntry("backgroundPrimary", ObserveColors.backgroundPrimary, palette.backgroundPrimary),
                TokenSwatchEntry("backgroundSecondary", ObserveColors.backgroundSecondary, palette.backgroundSecondary),
                TokenSwatchEntry("surfaceCard", ObserveColors.surfaceCard, palette.surfaceCard),
                TokenSwatchEntry("surfaceElevated", ObserveColors.surfaceElevated, palette.surfaceElevated),
                TokenSwatchEntry("borderDefault", ObserveColors.borderDefault, palette.borderDefault),
                TokenSwatchEntry("borderStrong", ObserveColors.borderStrong, palette.borderStrong),
                TokenSwatchEntry("textPrimary", ObserveColors.textPrimary, palette.textPrimary),
                TokenSwatchEntry("textSecondary", ObserveColors.textSecondary, palette.textSecondary),
                TokenSwatchEntry("textMuted", ObserveColors.textMuted, palette.textMuted),
                TokenSwatchEntry("accent", ObserveColors.accent, palette.accent),
                TokenSwatchEntry("accentSurface", ObserveColors.accentSurface, palette.accentSurface),
                TokenSwatchEntry("severityCritical", ObserveColors.severityCritical, palette.severityCritical),
                TokenSwatchEntry(
                    "severityCriticalSurface",
                    ObserveColors.severityCriticalSurface,
                    palette.severityCriticalSurface
                ),
                TokenSwatchEntry("severityWarning", ObserveColors.severityWarning, palette.severityWarning),
                TokenSwatchEntry(
                    "severityWarningSurface",
                    ObserveColors.severityWarningSurface,
                    palette.severityWarningSurface
                ),
                TokenSwatchEntry("severityHealthy", ObserveColors.severityHealthy, palette.severityHealthy),
                TokenSwatchEntry(
                    "severityHealthySurface",
                    ObserveColors.severityHealthySurface,
                    palette.severityHealthySurface
                ),
                TokenSwatchEntry("severityNeutral", ObserveColors.severityNeutral, palette.severityNeutral),
            ]
            for index in 0..<palette.chartSeries.count {
                entries.append(
                    TokenSwatchEntry(
                        "chartSeries.\(index)",
                        ObserveColors.chartSeries(at: index),
                        palette.chartSeriesColor(at: index)
                    )
                )
            }
            for tier in ObserveHeatmapIntensityTier.allCases {
                entries.append(
                    TokenSwatchEntry(
                        "heatmap.\(tier.rawValue)",
                        tier.color,
                        tier.rgbColor(for: colorScheme)
                    )
                )
            }
            return entries
        }
    }

    /// Standalone box-plot band rendered both inside ``ObserveTokenParityGallery`` and in close-up verification.
    @MainActor
    public struct ObserveTokenParityBoxPlotBand: View {
        public init() {}

        public static let boxPlotModel = ObserveBoxPlotModel(
            groups: [
                ObserveBoxPlotGroup(
                    id: "checkout-api",
                    label: "checkout-api",
                    sampleCount: 12_480,
                    formattedSampleCount: "12,480",
                    minValue: 14,
                    p25: 48,
                    p50: 112,
                    p75: 245,
                    maxValue: 812,
                    formattedMin: "14 ms",
                    formattedP25: "48 ms",
                    formattedP50: "112 ms",
                    formattedP75: "245 ms",
                    formattedMax: "812 ms",
                    color: ObserveColors.chartSeries(at: 0)
                ),
                ObserveBoxPlotGroup(
                    id: "payments-canary",
                    label: "payments · eu-west-1 · canary",
                    sampleCount: 4_320,
                    formattedSampleCount: "4,320",
                    minValue: 22,
                    p25: 65,
                    p50: 148,
                    p75: 310,
                    maxValue: 690,
                    formattedMin: "22 ms",
                    formattedP25: "65 ms",
                    formattedP50: "148 ms",
                    formattedP75: "310 ms",
                    formattedMax: "690 ms",
                    color: ObserveColors.chartSeries(at: 1)
                ),
                ObserveBoxPlotGroup(
                    id: "search",
                    label: "search",
                    sampleCount: 1,
                    formattedSampleCount: "1",
                    minValue: 180,
                    p25: 180,
                    p50: 180,
                    p75: 180,
                    maxValue: 180,
                    formattedMin: "180 ms",
                    formattedP25: "180 ms",
                    formattedP50: "180 ms",
                    formattedP75: "180 ms",
                    formattedMax: "180 ms",
                    color: ObserveColors.chartSeries(at: 2)
                ),
            ],
            unit: .milliseconds,
            valueDomain: 14...812,
            totalSampleCount: 16_801,
            formattedTotalSampleCount: "16,801",
            approximationLabel: "Approx. quartiles (DDSketch ±1%)"
        )

        public var body: some View {
            ObserveBoxPlotChart(
                model: Self.boxPlotModel,
                rowHeight: .medium,
                accessibilityTitle: "API latency by service"
            )
            .padding(
                EdgeInsets(top: 14, leading: ObserveSpacing.md, bottom: ObserveSpacing.sm, trailing: ObserveSpacing.md)
            )
            .background(
                ObserveColors.surfaceCard,
                in: RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
            )
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                    .strokeBorder(ObserveColors.borderDefault, lineWidth: 1)
            )
        }
    }

    /// Standalone severity strip band rendered inside ``ObserveTokenParityGallery`` and in close-up verification.
    @MainActor
    public struct ObserveTokenParitySeverityBand: View {
        public init() {}

        public static let statusGridModel = ObserveStatusGridModel(
            title: "Service health",
            summary: ObserveStatusGridSummary(
                healthyCount: 1,
                degradedCount: 1,
                failedCount: 1,
                unknownCount: 1,
                displayedCount: 4,
                discoveredCount: 6,
                isPartialCoverage: true,
                hasHiddenUnhealthy: true
            ),
            tiles: [
                ObserveStatusGridTile(id: "critical", label: "checkout-api", status: .failed, ageText: "8s ago"),
                ObserveStatusGridTile(id: "warning", label: "payments-eu", status: .degraded, ageText: "14s ago"),
                ObserveStatusGridTile(id: "healthy", label: "search-api", status: .healthy, ageText: "6s ago"),
                ObserveStatusGridTile(
                    id: "neutral",
                    label: "worker-batch",
                    status: .unknown,
                    ageText: "Stale · 9m ago",
                    isStale: true
                ),
            ],
            showsTileValues: false
        )

        public var body: some View {
            ObserveStatusGridView(model: Self.statusGridModel)
                .overlay(alignment: .topTrailing) {
                    HStack(spacing: ObserveSpacing.xs) {
                        ForEach(ObserveSeverity.allCases, id: \.self) { severity in
                            severityPill(for: severity)
                        }
                    }
                }
        }

        private func severityPill(for severity: ObserveSeverity) -> some View {
            HStack(spacing: ObserveSpacing.xs) {
                Circle()
                    .fill(severity.color)
                    .frame(width: 6, height: 6)
                Text(severity.accessibilityLabel)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(severity.color)
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xxs)
            .background(severity.surfaceColor, in: Capsule())
            .overlay(
                Capsule()
                    .strokeBorder(severity.borderColor, lineWidth: 1)
            )
        }
    }

    private struct TokenSwatchEntry: Identifiable {
        let name: String
        let color: Color
        let hex: String

        var id: String {
            name
        }

        init(_ name: String, _ color: Color, _ rgb: ObserveRGBColor) {
            self.name = name
            self.color = color
            self.hex = rgb.hexString
        }
    }
#endif
