// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Top controls header for the Issues screen: summary subtitle, search input, status segmented
/// control, and level/service/window filter chips.
@MainActor
internal struct IssueControlsHeaderView: View {
    let summaryText: String?
    let searchText: String
    let selectedStatus: IssueStatus
    let selectedLevel: EventLevel?
    let selectedService: String?
    let availableServices: [String]
    let selectedTimeRange: TimeRange
    let hasActiveFilters: Bool
    let onSearchChanged: (String) -> Void
    let onSubmitSearch: () -> Void
    let onClearSearch: () -> Void
    let onSelectStatus: (IssueStatus) -> Void
    let onSelectLevel: (EventLevel?) -> Void
    let onSelectService: (String?) -> Void
    let onSelectTimeRange: (TimeRange) -> Void
    let onClearFilters: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: ObserveSpacing.md) {
            if let summaryText {
                Text(summaryText)
                    .font(ObserveTypography.bodySecondary)
                    .foregroundStyle(ObserveColors.textSecondary)
                    .padding(.horizontal, ObserveSpacing.xl)
            }

            #if !os(macOS)
                // On macOS, IssuesView places search in the unified window toolbar via `.observeSearchable`.
                searchField
                    .padding(.horizontal, ObserveSpacing.xl)
            #endif

            statusSegmentedControl
                .padding(.horizontal, ObserveSpacing.xl)

            IssueFilterChipsBar(
                selectedLevel: selectedLevel,
                selectedService: selectedService,
                availableServices: availableServices,
                selectedTimeRange: selectedTimeRange,
                hasActiveFilters: hasActiveFilters,
                onSelectLevel: onSelectLevel,
                onSelectService: onSelectService,
                onSelectTimeRange: onSelectTimeRange,
                onClearFilters: onClearFilters
            )
        }
        .padding(.top, ObserveSpacing.xs)
        .padding(.bottom, ObserveSpacing.md)
    }

    private var searchField: some View {
        let searchBinding = Binding<String>(
            get: { searchText },
            set: onSearchChanged
        )

        return HStack(spacing: ObserveSpacing.sm) {
            Image(systemName: "magnifyingglass")
                .font(ObserveTypography.body)
                .foregroundStyle(ObserveColors.textTertiary)
                .accessibilityHidden(true)

            TextField(
                "",
                text: searchBinding,
                prompt: Text("Search titles and culprits")
                    .foregroundStyle(ObserveColors.textMuted)
            )
            .font(ObserveTypography.body)
            .foregroundStyle(ObserveColors.textPrimary)
            .observePlainTextEntry()
            .submitLabel(.search)
            .onSubmit(onSubmitSearch)

            if !searchText.isEmpty {
                Button(action: onClearSearch) {
                    Image(systemName: "xmark.circle.fill")
                        .font(ObserveTypography.body)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Clear search")
            }
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, 9)
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
    }

    @ViewBuilder
    private var statusSegmentedControl: some View {
        #if os(macOS)
            Picker(
                "Issue status",
                selection: Binding(
                    get: { selectedStatus },
                    set: { onSelectStatus($0) }
                )
            ) {
                ForEach(IssueStatus.allCases, id: \.self) { status in
                    Text(IssuePresentation.statusTitle(for: status))
                        .tag(status)
                }
            }
            .labelsHidden()
            .pickerStyle(.segmented)
            .fixedSize()
        #else
            HStack(spacing: ObserveSpacing.xs) {
                ForEach(IssueStatus.allCases, id: \.self) { status in
                    let isSelected = selectedStatus == status
                    Button {
                        onSelectStatus(status)
                    } label: {
                        Text(IssuePresentation.statusTitle(for: status))
                            .font(isSelected ? ObserveTypography.captionSemibold : ObserveTypography.caption)
                            .foregroundStyle(isSelected ? ObserveColors.textPrimary : ObserveColors.textTertiary)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 7)
                            .background(isSelected ? ObserveColors.surfaceSelected : Color.clear)
                            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isSelected ? [.isSelected] : [])
                }
            }
            .padding(3)
            .background(ObserveColors.surfaceCard)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous)
                    .stroke(ObserveColors.borderDefault, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.md, style: .continuous))
        #endif
    }
}
