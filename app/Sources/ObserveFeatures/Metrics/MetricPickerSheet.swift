// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Searchable metric discovery picker displaying each metric's name, instrument type, unit, and
/// series count.
@MainActor
internal struct MetricPickerSheet: View {
    @Bindable var store: MetricQueryStore
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Group {
                if store.filteredMetricNames.isEmpty {
                    ObserveEmptyStateView(
                        systemImage: "magnifyingglass",
                        title: store.metricSearchText.isEmpty ? "No metrics available" : "No matching metrics",
                        subtitle: store.metricSearchText.isEmpty
                            ? "This server has not reported any metrics yet."
                            : "Try searching by metric name, counter, gauge, distribution, or unit."
                    )
                } else {
                    List(store.filteredMetricNames) { metric in
                        Button {
                            Task {
                                await store.selectMetric(metric)
                            }
                            dismiss()
                        } label: {
                            metricRow(metric)
                        }
                        .buttonStyle(.plain)
                        .listRowBackground(ObserveColors.surfaceCard)
                    }
                    .observeGroupedListStyle()
                    .scrollContentBackground(.hidden)
                }
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Select Metric")
            .observeNavigationTitleDisplayMode(.inline)
            .observeSearchable(
                text: $store.metricSearchText,
                prompt: "Search metrics, type, or unit"
            )
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") {
                        dismiss()
                    }
                }
            }
        }
        .observeSheetSizing(.metricPicker, showDragIndicatorOnIOS: false)
    }

    private func metricRow(_ metric: MetricNameInfo) -> some View {
        let isSelected =
            store.query.metricName == metric.name
            && store.query.project == metric.projectID

        return HStack(spacing: ObserveSpacing.md) {
            VStack(alignment: .leading, spacing: ObserveSpacing.xs) {
                Text(metric.name)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)

                Text("Project: \(metric.projectID)")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)

                HStack(spacing: ObserveSpacing.xs) {
                    typeBadge(metric.type)

                    if let unit = metric.unit, !unit.isEmpty {
                        Text("· \(unit)")
                            .font(ObserveTypography.caption)
                            .foregroundStyle(ObserveColors.textSecondary)
                    }

                    Text("· \(metric.seriesCount) series")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textSecondary)
                }
            }

            Spacer(minLength: ObserveSpacing.sm)

            if isSelected {
                Image(systemName: "checkmark")
                    .font(ObserveTypography.bodySemibold)
                    .foregroundStyle(ObserveColors.accent)
            }
        }
        .contentShape(Rectangle())
    }

    private func typeBadge(_ type: MetricType) -> some View {
        Text(type.rawValue)
            .font(ObserveTypography.microLabel)
            .foregroundStyle(ObserveColors.accentText)
            .padding(.horizontal, ObserveSpacing.xs + 2)
            .padding(.vertical, ObserveSpacing.xxs)
            .background(ObserveColors.accentSurface)
            .overlay(
                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                    .stroke(ObserveColors.accentBorder, lineWidth: 1)
            )
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
    }
}

/// Attribute-driven `WHERE` filter picker built exclusively from ``MetricNameInfo/attributes`` so
/// filters are selected from reported values instead of free-text typing.
@MainActor
internal struct MetricWhereFilterSheet: View {
    let availableAttributes: [String: [String]]
    let existingFilters: [String: String]
    let onSelectFilter: (String, String) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var selectedKey: String

    init(
        availableAttributes: [String: [String]],
        existingFilters: [String: String],
        onSelectFilter: @escaping (String, String) -> Void
    ) {
        self.availableAttributes = availableAttributes
        self.existingFilters = existingFilters
        self.onSelectFilter = onSelectFilter
        let sortedKeys = availableAttributes.keys.sorted()
        let firstUnfiltered = sortedKeys.first(where: { existingFilters[$0] == nil })
        _selectedKey = State(initialValue: firstUnfiltered ?? sortedKeys.first ?? "")
    }

    private var sortedKeys: [String] {
        availableAttributes.keys.sorted()
    }

    private var valuesForSelectedKey: [String] {
        (availableAttributes[selectedKey] ?? []).sorted()
    }

    var body: some View {
        NavigationStack {
            Group {
                if sortedKeys.isEmpty {
                    ObserveEmptyStateView(
                        systemImage: "line.3.horizontal.decrease.circle",
                        title: "No reported attributes",
                        subtitle: "This metric has not reported any filterable attribute values."
                    )
                } else {
                    List {
                        Section("Attribute") {
                            ForEach(sortedKeys, id: \.self) { key in
                                Button {
                                    selectedKey = key
                                } label: {
                                    HStack {
                                        Text(key)
                                            .font(ObserveTypography.code)
                                            .foregroundStyle(ObserveColors.textPrimary)
                                        Spacer()
                                        if let active = existingFilters[key] {
                                            Text(active)
                                                .font(ObserveTypography.caption)
                                                .foregroundStyle(ObserveColors.textTertiary)
                                        }
                                        if selectedKey == key {
                                            Image(systemName: "checkmark")
                                                .foregroundStyle(ObserveColors.accent)
                                        }
                                    }
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .listRowBackground(ObserveColors.surfaceCard)
                            }
                        }

                        if !selectedKey.isEmpty {
                            Section("Reported values for \(selectedKey)") {
                                ForEach(valuesForSelectedKey, id: \.self) { value in
                                    Button {
                                        onSelectFilter(selectedKey, value)
                                        dismiss()
                                    } label: {
                                        HStack {
                                            Text(value)
                                                .font(ObserveTypography.code)
                                                .foregroundStyle(ObserveColors.textPrimary)
                                            Spacer()
                                            if existingFilters[selectedKey] == value {
                                                Image(systemName: "checkmark")
                                                    .foregroundStyle(ObserveColors.accent)
                                            }
                                        }
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .listRowBackground(ObserveColors.surfaceCard)
                                }
                            }
                        }
                    }
                    .observeGroupedListStyle()
                    .scrollContentBackground(.hidden)
                }
            }
            .background(ObserveColors.backgroundPrimary.ignoresSafeArea())
            .navigationTitle("Add Where Filter")
            .observeNavigationTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        dismiss()
                    }
                }
            }
        }
    }
}
