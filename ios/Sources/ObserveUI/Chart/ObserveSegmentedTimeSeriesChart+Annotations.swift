// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Charts
import Foundation
import SwiftUI

extension ObserveSegmentedTimeSeriesChart {
    internal var hasAnnotationStatusBadges: Bool {
        !unavailableAnnotationLabels.isEmpty || isAnnotationTruncated
    }

    internal var hasAnnotationFooter: Bool {
        !annotations.isEmpty || hasAnnotationStatusBadges
    }

    @ChartContentBuilder
    internal func annotationRuleMark(
        cluster: ObserveChartAnnotationCluster,
        xDomain: ClosedRange<Date>
    ) -> some ChartContent {
        RuleMark(x: .value("Annotation", cluster.anchorTimestamp))
            .foregroundStyle(cluster.accentColor.opacity(0.75))
            .lineStyle(cluster.ruleStrokeStyle)
            .annotation(
                position: .top,
                alignment: Self.markerAlignment(for: cluster, in: xDomain),
                spacing: ObserveSpacing.xxs
            ) {
                annotationRuleBadge(cluster: cluster, xDomain: xDomain)
            }
            .accessibilityHidden(true)
    }

    /// Chooses leading/trailing alignment near window bounds so boundary events at exact `from`/`to`
    /// never clip past the plot frame.
    nonisolated public static func markerAlignment(
        for cluster: ObserveChartAnnotationCluster,
        in xDomain: ClosedRange<Date>
    ) -> Alignment {
        let duration = xDomain.upperBound.timeIntervalSince(xDomain.lowerBound)
        guard duration > 0 else {
            return .center
        }
        let ratio = cluster.anchorTimestamp.timeIntervalSince(xDomain.lowerBound) / duration
        if ratio <= 0.12 {
            return .leading
        }
        if ratio >= 0.88 {
            return .trailing
        }
        return .center
    }

    @ViewBuilder
    private func annotationRuleBadge(
        cluster: ObserveChartAnnotationCluster,
        xDomain: ClosedRange<Date>
    ) -> some View {
        let badge = annotationMarkerPill(cluster: cluster, showLabel: false)
        if let onSelect = onSelectAnnotationCluster {
            Button {
                onSelect(cluster)
            } label: {
                badge
            }
            .buttonStyle(.plain)
            .accessibilityLabel(cluster.accessibilityDescription(in: xDomain))
            .accessibilityHint("Opens event details and scoped logs")
        } else {
            badge
        }
    }

    @ViewBuilder
    internal func annotationFooterView(xDomain: ClosedRange<Date>) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            if hasAnnotationStatusBadges {
                annotationStatusRow
            }
            if !annotations.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: ObserveSpacing.xs) {
                        ForEach(annotations) { cluster in
                            annotationFooterChip(cluster: cluster, xDomain: xDomain)
                        }
                    }
                }
                .accessibilityIdentifier("observe.chart.annotations.chips")
            }
        }
    }

    private var annotationStatusRow: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: ObserveSpacing.xs) {
                annotationStatusBadges
            }
            VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
                annotationStatusBadges
            }
        }
        .accessibilityIdentifier("observe.chart.annotations.status")
    }

    @ViewBuilder
    private var annotationStatusBadges: some View {
        if !unavailableAnnotationLabels.isEmpty {
            unavailableAnnotationBadge
        }
        if isAnnotationTruncated {
            truncatedAnnotationBadge
        }
    }

    @ViewBuilder
    private func annotationFooterChip(
        cluster: ObserveChartAnnotationCluster,
        xDomain: ClosedRange<Date>
    ) -> some View {
        let pill = annotationMarkerPill(cluster: cluster, showLabel: !isCompactLayout)
        if let onSelect = onSelectAnnotationCluster {
            Button {
                onSelect(cluster)
            } label: {
                pill
            }
            .buttonStyle(.plain)
            .accessibilityLabel(cluster.accessibilityDescription(in: xDomain))
            .accessibilityHint("Opens event details and scoped logs")
        } else {
            pill
                .accessibilityElement(children: .combine)
                .accessibilityLabel(cluster.accessibilityDescription(in: xDomain))
        }
    }

    private func annotationMarkerPill(
        cluster: ObserveChartAnnotationCluster,
        showLabel: Bool
    ) -> some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: cluster.systemImage)
                .font(.system(size: 10, weight: .semibold))
            if cluster.isMixed {
                Image(systemName: ObserveChartAnnotationKind.deployment.systemImage)
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(ObserveChartAnnotationKind.deployment.accentColor)
            }
            if cluster.count > 1 {
                Text("\(cluster.count)")
                    .font(ObserveTypography.codeCompact.monospacedDigit())
            } else if showLabel {
                Text(cluster.compactLabel)
                    .font(ObserveTypography.codeCompact)
                    .lineLimit(1)
            }
        }
        .foregroundStyle(cluster.accentColor)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, 2)
        .background(cluster.surfaceColor, in: Capsule())
        .overlay(
            Capsule()
                .strokeBorder(cluster.accentColor.opacity(0.35), lineWidth: 1)
        )
    }

    private var unavailableAnnotationBadge: some View {
        let text = Self.unavailableBadgeText(for: unavailableAnnotationLabels, compact: isCompactLayout)
        return HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: "exclamationmark.triangle")
                .font(.system(size: 10, weight: .semibold))
            Text(text)
                .font(ObserveTypography.codeCompact)
                .lineLimit(1)
        }
        .foregroundStyle(ObserveSeverity.warning.color)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, 2)
        .background(ObserveSeverity.warning.surfaceColor, in: Capsule())
        .overlay(
            Capsule()
                .strokeBorder(ObserveSeverity.warning.color.opacity(0.35), lineWidth: 1)
        )
        .accessibilityElement(children: .combine)
        .accessibilityLabel(Self.unavailableBadgeText(for: unavailableAnnotationLabels, compact: false))
        .accessibilityIdentifier("observe.chart.annotations.unavailable")
    }

    private var truncatedAnnotationBadge: some View {
        HStack(spacing: ObserveSpacing.xxs) {
            Image(systemName: "ellipsis.circle")
                .font(.system(size: 10, weight: .semibold))
            Text(isCompactLayout ? "Capped" : "Showing latest events")
                .font(ObserveTypography.codeCompact)
                .lineLimit(1)
        }
        .foregroundStyle(Color.observeTextSecondary)
        .padding(.horizontal, ObserveSpacing.xs)
        .padding(.vertical, 2)
        .background(ObserveColors.surfaceControl, in: Capsule())
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Annotation events capped to latest results")
        .accessibilityIdentifier("observe.chart.annotations.truncated")
    }

    /// Formats the unavailable annotation status pill text cleanly for compact and regular layouts.
    nonisolated public static func unavailableBadgeText(for labels: [String], compact: Bool) -> String {
        if labels.count == 1, let only = labels.first {
            return compact ? "\(only) N/A" : "\(only) unavailable"
        }
        return compact ? "Annotations N/A" : "Annotations unavailable"
    }
}
