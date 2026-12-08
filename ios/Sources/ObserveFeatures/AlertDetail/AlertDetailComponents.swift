// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Status banner summarizing the rule's current evaluation state, elapsed duration, and start time.
@MainActor
internal struct AlertDetailStatusBanner: View {
    let detail: AlertRuleDetailSnapshot
    let referenceDate: Date
    let timeZone: TimeZone
    let locale: Locale

    var body: some View {
        let severity = detail.statusSeverity
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            HStack(alignment: .center, spacing: ObserveSpacing.sm) {
                Circle()
                    .fill(severity.color)
                    .frame(width: 8, height: 8)
                    .accessibilityHidden(true)

                Text(detail.status.rawValue.uppercased())
                    .font(ObserveTypography.captionSemibold)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(severity.color)

                if let durationText {
                    Text("for \(durationText)")
                        .font(ObserveTypography.bodySecondary)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
            }

            Spacer(minLength: ObserveSpacing.sm)

            if let sinceText {
                Text("since \(sinceText)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
        .padding(.horizontal, ObserveSpacing.md + ObserveSpacing.xxs)
        .padding(.vertical, ObserveSpacing.md)
        .background(severity.surfaceColor)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(severity.borderColor, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .combine)
    }

    private var durationText: String? {
        guard let since = detail.since else {
            return nil
        }
        let elapsed = max(0, referenceDate.timeIntervalSince(since))
        if elapsed < 60 {
            return "\(Int(elapsed.rounded(.down)))s"
        }
        return ObserveDurationFormatter.format(seconds: elapsed, locale: locale)
    }

    private var sinceText: String? {
        guard let since = detail.since else {
            return nil
        }
        let formatter = DateFormatter()
        formatter.timeZone = timeZone
        formatter.locale = locale
        formatter.dateFormat = "HH:mm"
        return formatter.string(from: since)
    }
}

/// Contiguous horizontal state timeline showing `ok`, `pending`, and `firing` durations across the window.
@MainActor
internal struct AlertDetailStateTimelineView: View {
    let timeline: AlertStateTimeline
    let locale: Locale

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs + ObserveSpacing.xxs) {
            GeometryReader { geometry in
                HStack(spacing: 0) {
                    ForEach(timeline.segments) { segment in
                        Rectangle()
                            .fill(Self.color(for: segment.status))
                            .frame(width: segmentWidth(for: segment, totalWidth: geometry.size.width))
                    }
                }
            }
            .frame(height: 6)
            .background(ObserveColors.surfaceTrack)
            .clipShape(Capsule())

            Text(timeline.summaryCaption(locale: locale))
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textTertiary)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Rule state timeline")
        .accessibilityValue(timeline.accessibilitySummary(locale: locale))
    }

    private func segmentWidth(for segment: AlertStateTimelineSegment, totalWidth: CGFloat) -> CGFloat {
        guard timeline.totalDuration > 0, totalWidth > 0 else {
            return 0
        }
        let ratio = segment.duration / timeline.totalDuration
        return max(0, totalWidth * CGFloat(ratio))
    }

    internal static func color(for status: AlertStatus) -> Color {
        switch status {
        case .ok:
            return ObserveColors.surfaceTrack
        case .pending:
            return ObserveColors.severityWarning
        case .firing:
            return ObserveColors.severityCritical
        }
    }
}

/// Segmented range selector supporting Observe's five standard windows (`15m`, `1h`, `6h`, `24h`, `7d`).
@MainActor
internal struct AlertDetailRangeSelector: View {
    let activeTimeRange: TimeRange
    let onSelect: (TimeRange) -> Void

    var body: some View {
        HStack(spacing: ObserveSpacing.xs + ObserveSpacing.xxs) {
            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                let isSelected = preset == activeTimeRange
                Button {
                    onSelect(preset)
                } label: {
                    Text(preset.shortLabel)
                        .font(ObserveTypography.captionSemibold)
                        .foregroundStyle(isSelected ? ObserveColors.textPrimary : ObserveColors.textTertiary)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, ObserveSpacing.xs + ObserveSpacing.xxs)
                        .background(
                            RoundedRectangle(cornerRadius: ObserveRadius.sm + 1, style: .continuous)
                                .fill(isSelected ? ObserveColors.surfaceSelected : Color.clear)
                        )
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(isSelected ? [.isSelected] : [])
                .accessibilityLabel("Time window \(preset.shortLabel)")
            }
        }
        .padding(ObserveSpacing.xs - 1)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }
}

/// Three-card KPI strip displaying Current, Peak (over the active range), and explicitly defined Baseline.
@MainActor
internal struct AlertDetailStatStrip: View {
    let detail: AlertRuleDetailSnapshot
    let seriesState: Loadable<AlertDetailSeriesState>
    let activeTimeRange: TimeRange
    let locale: Locale

    var body: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            statCard(
                label: "CURRENT",
                valueText: formattedCurrent,
                caption: nil
            )
            statCard(
                label: peakLabel,
                valueText: formattedPeak,
                caption: nil
            )
            statCard(
                label: "BASELINE",
                valueText: formattedBaseline,
                caption: baselineCaption
            )
        }
    }

    private var peakLabel: String {
        let short = activeTimeRange.shortLabel.uppercased()
        return short == "CUSTOM" ? "PEAK" : "PEAK \(short)"
    }

    private var unit: String? {
        seriesState.value?.rawUnit ?? detail.metadata.inferredUnit
    }

    private var formattedCurrent: String {
        guard let value = seriesState.value?.currentValue ?? detail.lastValue else {
            return "—"
        }
        return ObserveMetricValueFormatter.format(value, unit: unit, locale: locale)
    }

    private var formattedPeak: String {
        guard let value = seriesState.value?.peakValue else {
            return "—"
        }
        return ObserveMetricValueFormatter.format(value, unit: unit, locale: locale)
    }

    private var formattedBaseline: String {
        guard let baseline = seriesState.value?.baseline else {
            return "—"
        }
        return ObserveMetricValueFormatter.format(baseline.value, unit: unit, locale: locale)
    }

    private var baselineCaption: String {
        if let baseline = seriesState.value?.baseline {
            return baseline.label
        }
        return "24h quiet median"
    }

    private func statCard(label: String, valueText: String, caption: String?) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Text(label)
                .font(ObserveTypography.microLabel)
                .tracking(ObserveTypography.sectionHeaderTracking)
                .foregroundStyle(ObserveColors.textTertiary)
                .lineLimit(1)

            Text(valueText)
                .font(ObserveTypography.statValue)
                .foregroundStyle(ObserveColors.textPrimary)
                .lineLimit(1)
                .minimumScaleFactor(0.8)

            if let caption {
                Text(caption)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textMuted)
                    .lineLimit(1)
                    .minimumScaleFactor(0.85)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 58, alignment: .topLeading)
        .padding(.horizontal, ObserveSpacing.sm + ObserveSpacing.xxs)
        .padding(.vertical, ObserveSpacing.sm + ObserveSpacing.xxs)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
        .accessibilityElement(children: .combine)
    }
}
