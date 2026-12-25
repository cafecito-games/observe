// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI
import SwiftUI

/// Concrete SwiftUI renderer for the `alert_status` dashboard widget displaying firing, pending,
/// and healthy rule counts with non-color status/severity cues from the shared board snapshot.
@MainActor
public struct DashboardAlertStatusWidgetView: View {
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var contentWidth: CGFloat?

    public let presentation: DashboardAlertStatusPresentation
    public let presentationMode: DashboardPresentationMode

    public init(
        presentation: DashboardAlertStatusPresentation,
        presentationMode: DashboardPresentationMode = .viewer
    ) {
        self.presentation = presentation
        self.presentationMode = presentationMode
    }

    public var body: some View {
        if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: "bell.slash",
                title: presentation.emptyTitle,
                subtitle: presentation.emptySubtitle
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                countsGrid

                if let severitySummary = presentation.severitySummary {
                    HStack(spacing: ObserveSpacing.xs) {
                        Image(
                            systemName: presentation.counts.firing > 0
                                ? "exclamationmark.triangle.fill"
                                : "clock.fill"
                        )
                        .font(ObserveTypography.microLabel)
                        .foregroundStyle(presentation.cardSeverity.color)
                        .accessibilityHidden(true)

                        Text(severitySummary)
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityElement(children: .combine)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .onGeometryChange(for: CGFloat.self) { proxy in
                proxy.size.width
            } action: { newWidth in
                if newWidth > 0 {
                    contentWidth = newWidth
                }
            }
        }
    }

    private var layoutMode: DashboardAlertStatusLayoutMode {
        guard let contentWidth else {
            return dynamicTypeSize.isAccessibilitySize ? .stacked : .regular
        }
        return DashboardAlertWidgetLayout.statusMode(
            contentWidth: contentWidth,
            isAccessibilitySize: dynamicTypeSize.isAccessibilitySize
        )
    }

    private var showsStackedRowLabel: Bool {
        guard let contentWidth else {
            return true
        }
        return DashboardAlertWidgetLayout.showsStackedRowLabel(contentWidth: contentWidth)
    }

    @ViewBuilder
    private var countsGrid: some View {
        switch layoutMode {
        case .regular:
            HStack(spacing: ObserveSpacing.sm) {
                ForEach(presentation.statusBuckets) { bucket in
                    regularAlertCountTile(bucket)
                }
            }

        case .compact:
            HStack(spacing: ObserveSpacing.sm) {
                ForEach(presentation.statusBuckets) { bucket in
                    compactAlertCountTile(bucket)
                }
            }
            .fixedSize(horizontal: false, vertical: true)

        case .stacked:
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                ForEach(presentation.statusBuckets) { bucket in
                    stackedAlertCountRow(bucket)
                }
            }
        }
    }

    private func regularAlertCountTile(_ bucket: DashboardAlertStatusBucket) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            HStack(spacing: ObserveSpacing.xxs) {
                Image(systemName: bucket.systemImage)
                    .font(ObserveTypography.microLabel)
                    .foregroundStyle(
                        bucket.accentSeverity == .neutral ? ObserveColors.textTertiary : bucket.accentSeverity.color
                    )
                    .accessibilityHidden(true)

                Text(bucket.uppercaseLabel)
                    .font(ObserveTypography.microLabel)
                    .tracking(ObserveTypography.sectionHeaderTracking)
                    .foregroundStyle(
                        bucket.accentSeverity == .neutral ? ObserveColors.textTertiary : bucket.accentSeverity.color
                    )
                    .lineLimit(1)
            }

            Text("\(bucket.count)")
                .font(
                    presentationMode == .glance
                        ? ObserveTypography.metricHero
                        : ObserveTypography.summaryCount
                )
                .foregroundStyle(
                    bucket.accentSeverity == .neutral ? ObserveColors.textSecondary : ObserveColors.textPrimary
                )
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, ObserveSpacing.sm + ObserveSpacing.xxs)
        .padding(.vertical, ObserveSpacing.sm)
        .background(
            bucket.accentSeverity == .neutral ? ObserveColors.surfaceRecessed : bucket.accentSeverity.surfaceColor
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    bucket.accentSeverity == .neutral ? ObserveColors.borderSubtle : bucket.accentSeverity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(bucket.spokenLabel)
    }

    private func compactAlertCountTile(_ bucket: DashboardAlertStatusBucket) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xxs) {
            Image(systemName: bucket.systemImage)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(
                    bucket.accentSeverity == .neutral ? ObserveColors.textTertiary : bucket.accentSeverity.color
                )
                .accessibilityHidden(true)

            Text("\(bucket.count)")
                .font(
                    presentationMode == .glance
                        ? ObserveTypography.metricHero
                        : ObserveTypography.summaryCount
                )
                .foregroundStyle(
                    bucket.accentSeverity == .neutral ? ObserveColors.textSecondary : ObserveColors.textPrimary
                )
                .lineLimit(1)
                .minimumScaleFactor(0.75)
        }
        .padding(ObserveSpacing.sm)
        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(
            bucket.accentSeverity == .neutral ? ObserveColors.surfaceRecessed : bucket.accentSeverity.surfaceColor
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    bucket.accentSeverity == .neutral ? ObserveColors.borderSubtle : bucket.accentSeverity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .help(bucket.tooltipLabel)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(bucket.spokenLabel)
    }

    private func stackedAlertCountRow(_ bucket: DashboardAlertStatusBucket) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: bucket.systemImage)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(
                    bucket.accentSeverity == .neutral ? ObserveColors.textTertiary : bucket.accentSeverity.color
                )
                .frame(minWidth: 14)
                .accessibilityHidden(true)

            if showsStackedRowLabel {
                Text(bucket.titleCaseLabel)
                    .font(ObserveTypography.body)
                    .foregroundStyle(
                        bucket.accentSeverity == .neutral ? ObserveColors.textTertiary : bucket.accentSeverity.color
                    )
                    .lineLimit(1)
                    .minimumScaleFactor(0.85)
                    .allowsTightening(true)
            }

            Spacer(minLength: ObserveSpacing.xs)

            Text("\(bucket.count)")
                .font(ObserveTypography.statValue)
                .foregroundStyle(
                    bucket.accentSeverity == .neutral ? ObserveColors.textSecondary : ObserveColors.textPrimary
                )
                .lineLimit(1)
                .fixedSize()
        }
        .padding(.horizontal, ObserveSpacing.sm + ObserveSpacing.xxs)
        .padding(.vertical, ObserveSpacing.xs + ObserveSpacing.xxs)
        .frame(
            maxWidth: .infinity,
            minHeight: DashboardLayoutTokens.alertStatusStackedRowMinHeight,
            alignment: .leading
        )
        .background(
            bucket.accentSeverity == .neutral ? ObserveColors.surfaceRecessed : bucket.accentSeverity.surfaceColor
        )
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    bucket.accentSeverity == .neutral ? ObserveColors.borderSubtle : bucket.accentSeverity.borderColor,
                    lineWidth: 1
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .help(bucket.tooltipLabel)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(bucket.spokenLabel)
    }
}

/// Concrete SwiftUI renderer for the `alert_list` dashboard widget.
///
/// Displays deterministically ordered alert rules with non-color status and severity cues, raw
/// last value/message/duration, and read-only row navigation into Alert Detail using the active
/// board time range.
@MainActor
public struct DashboardAlertListWidgetView: View {
    @State private var contentWidth: CGFloat?

    public let presentation: DashboardAlertListPresentation
    public let effectiveTimeRange: TimeRange
    public let presentationMode: DashboardPresentationMode
    private let onSelectRule: (String) -> Void

    public init(
        presentation: DashboardAlertListPresentation,
        effectiveTimeRange: TimeRange,
        presentationMode: DashboardPresentationMode = .viewer,
        onSelectRule: @escaping (String) -> Void
    ) {
        self.presentation = presentation
        self.effectiveTimeRange = effectiveTimeRange
        self.presentationMode = presentationMode
        self.onSelectRule = onSelectRule
    }

    public var body: some View {
        if presentation.isEmpty {
            DashboardWidgetEmptyView(
                systemImage: presentation.emptySystemImage,
                title: presentation.emptyTitle,
                subtitle: presentation.emptySubtitle
            )
        } else {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                ForEach(presentation.rows) { row in
                    DashboardAlertListRowView(
                        row: row,
                        effectiveTimeRange: effectiveTimeRange,
                        presentationMode: presentationMode,
                        layoutMode: layoutMode,
                        onSelectRule: onSelectRule
                    )
                }

                if let truncationCaption = presentation.truncationCaption {
                    Text(truncationCaption)
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                        .padding(.top, ObserveSpacing.xxs)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Spacer(minLength: 0)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .onGeometryChange(for: CGFloat.self) { proxy in
                proxy.size.width
            } action: { newWidth in
                if newWidth > 0 {
                    contentWidth = newWidth
                }
            }
        }
    }

    private var layoutMode: DashboardAlertListLayoutMode {
        guard let contentWidth else {
            return .regular
        }
        return DashboardAlertWidgetLayout.listMode(contentWidth: contentWidth)
    }
}
