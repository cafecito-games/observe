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
        ObserveFilterChipRail(
            spacing: ObserveSpacing.sm,
            horizontalInset: ObserveSpacing.xl,
            bleedsToHorizontalEdges: false,
            accessibilityLabel: "Issue filters"
        ) {
            levelChip
            serviceChip
            timeRangeChip

            if hasActiveFilters {
                ObserveFilterChip.clear(
                    "Clear",
                    style: .capsule,
                    accessibilityLabel: "Clear all issue filters",
                    action: onClearFilters
                )
            }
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
        .observeChipMenuStyle()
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
        .observeChipMenuStyle()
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
        .observeChipMenuStyle()
        .accessibilityLabel(
            "Filter by time window, currently \(IssuePresentation.timeRangeChipLabel(for: selectedTimeRange))"
        )
    }

    private func chipPill(text: String, isActive: Bool) -> some View {
        ObserveFilterChipLabel(
            title: text,
            tone: isActive ? .accent : .neutral,
            isSelected: isActive,
            trailingSystemImage: "chevron.down"
        )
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
