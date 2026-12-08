// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Shared column geometry constants ensuring pixel-exact alignment between the time ruler header
/// and every virtualised waterfall row.
internal enum TraceWaterfallLayout {
    static let nameColumnWidth: CGFloat = 128
    static let durationColumnWidth: CGFloat = 58
    static let columnSpacing: CGFloat = 8
    static let horizontalInset: CGFloat = ObserveSpacing.xl
    static let indentStep: CGFloat = 11
    static let maxVisualDepth: Int = 5
    static let barHeight: CGFloat = 10

    static func trackWidth(for containerWidth: CGFloat) -> CGFloat {
        let fixedWidth =
            horizontalInset * 2
            + nameColumnWidth
            + durationColumnWidth
            + columnSpacing * 2
            + ObserveSpacing.sm * 2
        return max(containerWidth - fixedWidth, 80)
    }
}

/// Top summary header matching the Observe trace mockup (title, hero duration, abbreviated trace ID,
/// and span/service/error count pills).
@MainActor
internal struct TraceHeaderView: View {
    let waterfall: TraceWaterfall

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
            Text(waterfall.title)
                .font(ObserveTypography.detailTitle)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(2)

            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.sm) {
                Text(TraceWaterfallBuilder.formatHeroDuration(milliseconds: waterfall.totalDurationMilliseconds))
                    .font(ObserveTypography.metricHero)
                    .foregroundStyle(
                        waterfall.errorSpanCount > 0
                            ? ObserveSeverity.critical.color
                            : ObserveColors.textPrimary
                    )

                Text(TraceWaterfallBuilder.abbreviatedTraceID(waterfall.traceID))
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textMuted)
            }

            HStack(spacing: ObserveSpacing.xs) {
                summaryPill(
                    text: "\(waterfall.rows.count) \(waterfall.rows.count == 1 ? "span" : "spans")",
                    isCritical: false
                )

                if waterfall.serviceCount > 0 {
                    summaryPill(
                        text: "\(waterfall.serviceCount) \(waterfall.serviceCount == 1 ? "service" : "services")",
                        isCritical: false
                    )
                }

                if waterfall.errorSpanCount > 0 {
                    summaryPill(
                        text: "\(waterfall.errorSpanCount) \(waterfall.errorSpanCount == 1 ? "error" : "errors")",
                        systemImage: "exclamationmark.triangle.fill",
                        isCritical: true
                    )
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func summaryPill(
        text: String,
        systemImage: String? = nil,
        isCritical: Bool
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            if let systemImage {
                Image(systemName: systemImage)
                    .font(ObserveTypography.microLabel)
                    .accessibilityHidden(true)
            }
            Text(text)
                .font(ObserveTypography.captionSemibold)
        }
        .foregroundStyle(isCritical ? ObserveSeverity.critical.color : ObserveColors.textSecondary)
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(isCritical ? ObserveSeverity.critical.surfaceColor : ObserveColors.surfaceCard)
        .overlay(
            Capsule()
                .stroke(
                    isCritical ? ObserveSeverity.critical.borderColor : ObserveColors.borderDefault,
                    lineWidth: 1
                )
        )
        .clipShape(Capsule())
    }
}

/// Interactive zoom preset and horizontal pan bar keeping sub-pixel short spans reachable on mobile.
@MainActor
internal struct TraceZoomControlsBar: View {
    let viewport: TraceTimeViewport
    let activePreset: TraceZoomPreset?
    let zoomFactorLabel: String
    let hasSelectedSpan: Bool
    let onSelectPreset: (TraceZoomPreset) -> Void
    let onZoomToSelectedSpan: () -> Void
    let onZoomIn: () -> Void
    let onZoomOut: () -> Void
    let onPanBackward: () -> Void
    let onPanForward: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: ObserveSpacing.xs) {
                    ForEach(TraceZoomPreset.allCases) { preset in
                        let isSelected = activePreset == preset
                        Button {
                            onSelectPreset(preset)
                        } label: {
                            Text(preset.label)
                                .font(ObserveTypography.captionSemibold)
                                .foregroundStyle(isSelected ? ObserveColors.accentText : ObserveColors.textSecondary)
                                .padding(.horizontal, ObserveSpacing.sm)
                                .padding(.vertical, ObserveSpacing.xs)
                                .background(isSelected ? ObserveColors.accentSurface : ObserveColors.surfaceControl)
                                .overlay(
                                    Capsule()
                                        .stroke(
                                            isSelected ? ObserveColors.accentBorder : ObserveColors.borderDefault,
                                            lineWidth: 1
                                        )
                                )
                                .clipShape(Capsule())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Zoom \(preset.label)")
                    }

                    if hasSelectedSpan {
                        Button(action: onZoomToSelectedSpan) {
                            HStack(spacing: ObserveSpacing.xs) {
                                Image(systemName: "scope")
                                    .font(ObserveTypography.caption)
                                Text("Focus")
                                    .font(ObserveTypography.captionSemibold)
                            }
                            .foregroundStyle(ObserveColors.accentText)
                            .padding(.horizontal, ObserveSpacing.sm)
                            .padding(.vertical, ObserveSpacing.xs)
                            .background(ObserveColors.accentSurface)
                            .overlay(
                                Capsule()
                                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
                            )
                            .clipShape(Capsule())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Zoom to selected span")
                    }
                }
            }

            if viewport.isZoomed {
                zoomedViewportStrip
            }
        }
    }

    private var zoomedViewportStrip: some View {
        HStack(spacing: ObserveSpacing.sm) {
            let startLabel = TraceWaterfallGeometry.formatRulerTick(
                viewport.startMilliseconds,
                visibleSpanMilliseconds: viewport.visibleDurationMilliseconds,
                isLeadingTick: viewport.startMilliseconds < 1e-6
            )
            let endLabel = TraceWaterfallGeometry.formatRulerTick(
                viewport.endMilliseconds,
                visibleSpanMilliseconds: viewport.visibleDurationMilliseconds
            )
            Text("\(startLabel) – \(endLabel) · \(zoomFactorLabel)")
                .font(ObserveTypography.codeCompact)
                .foregroundStyle(ObserveColors.accentText)
                .lineLimit(1)

            Spacer(minLength: 0)

            HStack(spacing: ObserveSpacing.xs) {
                compactIconButton(
                    systemImage: "chevron.left",
                    accessibilityLabel: "Pan earlier",
                    isEnabled: viewport.canPanBackward,
                    action: onPanBackward
                )
                compactIconButton(
                    systemImage: "minus.magnifyingglass",
                    accessibilityLabel: "Zoom out",
                    isEnabled: viewport.isZoomed,
                    action: onZoomOut
                )
                compactIconButton(
                    systemImage: "plus.magnifyingglass",
                    accessibilityLabel: "Zoom in",
                    isEnabled: viewport.zoomFactor < TraceTimeViewport.maximumZoomFactor,
                    action: onZoomIn
                )
                compactIconButton(
                    systemImage: "chevron.right",
                    accessibilityLabel: "Pan later",
                    isEnabled: viewport.canPanForward,
                    action: onPanForward
                )
            }
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.vertical, ObserveSpacing.xs)
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }

    private func compactIconButton(
        systemImage: String,
        accessibilityLabel: String,
        isEnabled: Bool,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(isEnabled ? ObserveColors.textPrimary : ObserveColors.textMuted)
                .frame(width: 26, height: 24)
                .background(ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(!isEnabled)
        .accessibilityLabel(accessibilityLabel)
    }
}

/// Column header and adaptive horizontal time ruler aligned over the waterfall rows.
@MainActor
internal struct TraceTimeRulerHeaderView: View {
    let ticks: [TraceRulerTick]
    let trackWidth: CGFloat

    var body: some View {
        HStack(spacing: TraceWaterfallLayout.columnSpacing) {
            Text("SPAN")
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textMuted)
                .frame(width: TraceWaterfallLayout.nameColumnWidth, alignment: .leading)

            ZStack(alignment: .leading) {
                ForEach(ticks) { tick in
                    Text(tick.label)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textMuted)
                        .lineLimit(1)
                        .fixedSize()
                        .position(
                            x: tickPosition(for: tick, in: trackWidth),
                            y: 7
                        )
                }
            }
            .frame(width: trackWidth, height: 14)

            Text("DUR")
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textMuted)
                .frame(width: TraceWaterfallLayout.durationColumnWidth, alignment: .trailing)
        }
        .padding(.horizontal, ObserveSpacing.sm)
        .padding(.bottom, ObserveSpacing.xs)
        .overlay(alignment: .bottom) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(rulerAccessibilitySummary)
    }

    private func tickPosition(for tick: TraceRulerTick, in width: CGFloat) -> CGFloat {
        if tick.fraction <= 0 {
            return min(10, width / 2)
        }
        if tick.fraction >= 1 {
            return max(width - 18, width / 2)
        }
        return CGFloat(tick.fraction) * width
    }

    private var rulerAccessibilitySummary: String {
        guard let first = ticks.first, let last = ticks.last else {
            return "Timeline ruler"
        }
        return "Timeline ruler from \(first.label) to \(last.label)"
    }
}

/// Wrapping legend strip mapping each service to its deterministic non-critical palette color,
/// plus an explicit Error entry when error spans exist.
@MainActor
internal struct TraceServiceLegendView: View {
    let items: [TraceServiceLegendItem]
    let hasErrorSpans: Bool

    var body: some View {
        ObserveFlowLayout(horizontalSpacing: ObserveSpacing.md, verticalSpacing: ObserveSpacing.xs) {
            ForEach(items) { item in
                HStack(spacing: ObserveSpacing.xs) {
                    RoundedRectangle(cornerRadius: 2, style: .continuous)
                        .fill(ObserveColors.chartSeries(at: item.paletteIndex))
                        .frame(width: 8, height: 8)
                        .accessibilityHidden(true)

                    Text(item.serviceName)
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
            }

            if hasErrorSpans {
                HStack(spacing: ObserveSpacing.xs) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(ObserveSeverity.critical.color)
                        .accessibilityHidden(true)

                    Text("error")
                        .font(ObserveTypography.codeCompact)
                        .foregroundStyle(ObserveSeverity.critical.color)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.top, ObserveSpacing.sm)
        .overlay(alignment: .top) {
            Rectangle()
                .fill(ObserveColors.borderSubtle)
                .frame(height: 1)
        }
    }
}
