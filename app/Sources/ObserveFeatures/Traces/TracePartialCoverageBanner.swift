// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Persistent inline coverage notice displayed above partial trace list results, including empty
/// and exhausted states.
///
/// Surfaces the exact searched interval, actual candidate limit, non-color visual cues, and direct
/// refinement menus for time window and project selection without altering saved preferences
/// automatically.
@MainActor
internal struct TracePartialCoverageBanner: View {
    @Environment(\.colorSchemeContrast) private var colorSchemeContrast
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.locale) private var locale
    @Environment(\.timeZone) private var timeZone

    let coverage: TraceQueryCoverage
    let timeRange: TimeRange
    let project: String?
    let discoveredProjectIDs: [String]
    let system: any SystemService
    let onSelectTimeRange: (TimeRange) -> Void
    let onSelectProject: (String?) -> Void

    private var presentation: TraceCoverageNoticePresentation? {
        TraceCoveragePresentation.notice(
            for: coverage,
            scope: .list,
            locale: locale,
            timeZone: timeZone
        )
    }

    internal var body: some View {
        if let presentation {
            VStack(alignment: .leading, spacing: ObserveSpacing.sm) {
                noticeSummary(presentation)
                refinementControls
            }
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, ObserveSpacing.md)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ObserveSeverity.warning.surfaceColor)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(
                        colorSchemeContrast == .increased
                            ? ObserveSeverity.warning.color
                            : ObserveSeverity.warning.borderColor,
                        lineWidth: ObserveFilterMetrics.borderWidth(for: colorSchemeContrast)
                    )
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("traces-partial-coverage-notice")
        }
    }

    private func noticeSummary(_ presentation: TraceCoverageNoticePresentation) -> some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
            HStack(alignment: .firstTextBaseline, spacing: ObserveSpacing.xs) {
                Image(systemName: "clock.badge.exclamationmark")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveSeverity.warning.color)
                    .accessibilityHidden(true)

                Text(presentation.headline)
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            Text(presentation.message)
                .font(ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textSecondary)
                .fixedSize(horizontal: false, vertical: true)

            if let intervalDetail = presentation.intervalDetail {
                Text(intervalDetail)
                    .font(ObserveTypography.codeCompact)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(presentation.accessibilityLabel)
        .accessibilityIdentifier("traces-partial-coverage-summary")
    }

    @ViewBuilder
    private var refinementControls: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                timeRangeActionMenu
                projectActionMenu
            }
        } else {
            HStack(spacing: ObserveSpacing.sm) {
                timeRangeActionMenu
                projectActionMenu
            }
        }
    }

    private var timeRangeActionMenu: some View {
        Menu {
            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                Button {
                    onSelectTimeRange(preset)
                } label: {
                    if timeRange == preset {
                        Label(preset.shortLabel, systemImage: "checkmark")
                    } else {
                        Text(preset.shortLabel)
                    }
                }
            }
        } label: {
            refinementActionLabel(
                title: "Time: \(timeRange.shortLabel)",
                systemImage: "clock",
                isSelected: false
            )
        }
        .accessibilityLabel("Narrow time window, currently \(timeRange.shortLabel)")
        .accessibilityHint("Choose a shorter time window to search earlier traces")
        .accessibilityIdentifier("traces-partial-coverage-time-action")
    }

    private var projectActionMenu: some View {
        ProjectPickerMenu(
            project: project,
            system: system,
            discoveredIDs: discoveredProjectIDs,
            onSelect: onSelectProject
        ) { selectedLabel in
            refinementActionLabel(
                title: selectedLabel.map { "Project: \($0)" } ?? "Select project",
                systemImage: "folder",
                isSelected: project != nil
            )
            .accessibilityLabel(
                selectedLabel.map { "Change project, currently \($0)" }
                    ?? "Select project, currently all projects"
            )
        }
        .accessibilityHint("Limit the search to one project to cover more time")
        .accessibilityIdentifier("traces-partial-coverage-project-action")
    }

    private func refinementActionLabel(
        title: String,
        systemImage: String,
        isSelected: Bool
    ) -> some View {
        HStack(spacing: ObserveSpacing.xs) {
            Image(systemName: systemImage)
                .font(ObserveTypography.captionSemibold)
                .foregroundStyle(isSelected ? ObserveColors.textPrimary : ObserveColors.textSecondary)
                .accessibilityHidden(true)

            Text(title)
                .font(isSelected ? ObserveTypography.captionSemibold : ObserveTypography.caption)
                .foregroundStyle(ObserveColors.textPrimary)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)

            Image(systemName: "chevron.down")
                .font(ObserveTypography.microLabel)
                .foregroundStyle(ObserveColors.textSecondary)
                .accessibilityHidden(true)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, ObserveSpacing.sm)
        .frame(
            minWidth: ObserveFilterMetrics.minimumTouchTarget,
            maxWidth: dynamicTypeSize.isAccessibilitySize ? .infinity : nil,
            minHeight: ObserveFilterMetrics.minimumTouchTarget,
            alignment: .leading
        )
        .background(isSelected ? ObserveColors.surfaceSelected : ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(
                    colorSchemeContrast == .increased
                        ? ObserveColors.borderStrong
                        : ObserveColors.borderDefault,
                    lineWidth: ObserveFilterMetrics.borderWidth(for: colorSchemeContrast)
                )
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        .contentShape(Rectangle())
    }
}
