// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Horizontal filter chip bar for severity level, service, and time window selection.
@MainActor
internal struct IssueFilterChipsBar: View {
    let selectedLevel: EventLevel?
    let selectedService: String?
    let availableServices: [String]
    let selectedTimeRange: TimeRange
    let hasActiveFilters: Bool
    let onSelectLevel: (EventLevel?) -> Void
    let onSelectService: (String?) -> Void
    let onSelectTimeRange: (TimeRange) -> Void
    let onClearFilters: () -> Void

    private var levelOptions: [EventLevel] {
        EventLevel.allCases.reversed()
    }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: ObserveSpacing.sm) {
                levelChip
                serviceChip
                timeRangeChip

                if hasActiveFilters {
                    Button(action: onClearFilters) {
                        Label("Clear", systemImage: "xmark")
                            .labelStyle(.titleAndIcon)
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textSecondary)
                            .padding(.horizontal, ObserveSpacing.md)
                            .padding(.vertical, 6)
                            .background(ObserveColors.surfaceRecessed)
                            .overlay(
                                Capsule()
                                    .stroke(ObserveColors.borderSubtle, lineWidth: 1)
                            )
                            .clipShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Clear all issue filters")
                }
            }
            .padding(.horizontal, ObserveSpacing.xl)
        }
    }

    private var levelChip: some View {
        Menu {
            Button {
                onSelectLevel(nil)
            } label: {
                selectionLabel("Any level", isSelected: selectedLevel == nil)
            }

            Divider()

            ForEach(levelOptions, id: \.self) { level in
                Button {
                    onSelectLevel(level)
                } label: {
                    selectionLabel(level.rawValue.capitalized, isSelected: selectedLevel == level)
                }
            }
        } label: {
            chipPill(
                text: "level: \(selectedLevel?.rawValue ?? "any")",
                isActive: selectedLevel != nil
            )
        }
        .accessibilityLabel("Filter by level, currently \(selectedLevel?.rawValue ?? "any")")
    }

    private var serviceChip: some View {
        Menu {
            Button {
                onSelectService(nil)
            } label: {
                selectionLabel("Any service", isSelected: selectedService == nil)
            }

            if !availableServices.isEmpty {
                Divider()

                ForEach(availableServices, id: \.self) { service in
                    Button {
                        onSelectService(service)
                    } label: {
                        selectionLabel(service, isSelected: selectedService == service)
                    }
                }
            }
        } label: {
            chipPill(
                text: "service: \(selectedService ?? "any")",
                isActive: selectedService != nil
            )
        }
        .accessibilityLabel("Filter by service, currently \(selectedService ?? "any")")
    }

    private var timeRangeChip: some View {
        Menu {
            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                Button {
                    onSelectTimeRange(preset)
                } label: {
                    selectionLabel(
                        IssuePresentation.timeRangeChipLabel(for: preset),
                        isSelected: selectedTimeRange == preset
                    )
                }
            }
        } label: {
            chipPill(
                text: IssuePresentation.timeRangeChipLabel(for: selectedTimeRange),
                isActive: false
            )
        }
        .accessibilityLabel(
            "Filter by time window, currently \(IssuePresentation.timeRangeChipLabel(for: selectedTimeRange))"
        )
    }

    private func chipPill(text: String, isActive: Bool) -> some View {
        Text(text)
            .font(isActive ? ObserveTypography.captionSemibold : ObserveTypography.caption)
            .foregroundStyle(isActive ? ObserveColors.accentText : ObserveColors.textSecondary)
            .padding(.horizontal, ObserveSpacing.md)
            .padding(.vertical, 6)
            .background(isActive ? ObserveColors.accentSurface : ObserveColors.surfaceCard)
            .overlay(
                Capsule()
                    .stroke(isActive ? ObserveColors.accentBorder : ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(Capsule())
    }

    @ViewBuilder
    private func selectionLabel(_ title: String, isSelected: Bool) -> some View {
        if isSelected {
            Label(title, systemImage: "checkmark")
        } else {
            Text(title)
        }
    }
}
