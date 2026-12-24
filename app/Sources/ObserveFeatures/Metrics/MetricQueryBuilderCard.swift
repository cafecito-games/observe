// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit
import ObserveUI
import SwiftUI

/// Four-row metric query builder card matching `Metrics.html`:
/// type-gated aggregations, attribute-driven group-by and where clauses, plus top-k, step, and window.
@MainActor
internal struct MetricQueryBuilderCard: View {
    let query: MetricExplorerQuery
    let supportedAggregations: [MetricAggregation]
    let availableGroupByKeys: [String]
    let hasReportedAttributes: Bool
    let onToggleAggregation: (MetricAggregation) -> Void
    let onAddGroupBy: (String) -> Void
    let onRemoveGroupBy: (String) -> Void
    let onOpenWhereEditor: () -> Void
    let onRemoveWhereFilter: (String) -> Void
    let onSelectTopK: (Int?) -> Void
    let onSelectStep: (TimeInterval?) -> Void
    let onSelectTimeRange: (TimeRange) -> Void

    var body: some View {
        VStack(spacing: 0) {
            aggregateRow
            rowDivider
            groupByRow
            rowDivider
            whereRow
            rowDivider
            topStepWindowRow
        }
        .background(ObserveColors.surfaceCard)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous)
                .stroke(ObserveColors.borderDefault, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.lg, style: .continuous))
    }

    private var rowDivider: some View {
        Divider()
            .overlay(ObserveColors.borderSubtle)
    }

    private func rowLabel(_ title: String) -> some View {
        Text(title)
            .font(ObserveTypography.microLabel)
            .tracking(ObserveTypography.sectionHeaderTracking)
            .foregroundStyle(ObserveColors.textTertiary)
            .frame(width: 68, alignment: .leading)
    }

    private var aggregateRow: some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            rowLabel("AGGREGATE")
                .padding(.top, ObserveSpacing.xs)

            ObserveFlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                ForEach(supportedAggregations, id: \.self) { aggregation in
                    let isSelected = query.aggregations.contains(aggregation)
                    Button {
                        onToggleAggregation(aggregation)
                    } label: {
                        Text(aggregation.rawValue)
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(
                                isSelected
                                    ? ObserveColors.textOnAccent
                                    : ObserveColors.textSecondary
                            )
                            .padding(.horizontal, ObserveSpacing.sm)
                            .padding(.vertical, ObserveSpacing.xs)
                            .background(
                                isSelected
                                    ? ObserveColors.accent
                                    : ObserveColors.surfaceControl
                            )
                            .clipShape(
                                RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                            )
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(isSelected ? [.isSelected] : [])
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, 10)
    }

    private var groupByRow: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            rowLabel("GROUP BY")

            ObserveFlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                ForEach(query.groupBy, id: \.self) { key in
                    removableChip(label: key) {
                        onRemoveGroupBy(key)
                    }
                }

                if !availableGroupByKeys.isEmpty {
                    Menu {
                        ForEach(availableGroupByKeys, id: \.self) { key in
                            Button(key) {
                                onAddGroupBy(key)
                            }
                        }
                    } label: {
                        Text("+ add")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.accentText)
                            .padding(.vertical, ObserveSpacing.xs)
                            .padding(.horizontal, ObserveSpacing.xs)
                    }
                    .accessibilityLabel("Add group by attribute")
                } else if query.groupBy.isEmpty {
                    Text(hasReportedAttributes ? "All attributes grouped" : "No attributes reported")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, 10)
    }

    private var whereRow: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            rowLabel("WHERE")

            ObserveFlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                ForEach(query.whereFilters.keys.sorted(), id: \.self) { key in
                    if let value = query.whereFilters[key] {
                        removableChip(label: "\(key)=\(value)") {
                            onRemoveWhereFilter(key)
                        }
                    }
                }

                if hasReportedAttributes {
                    Button(action: onOpenWhereEditor) {
                        Text("+ add")
                            .font(ObserveTypography.captionSemibold)
                            .foregroundStyle(ObserveColors.accentText)
                            .padding(.vertical, ObserveSpacing.xs)
                            .padding(.horizontal, ObserveSpacing.xs)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Add where filter")
                } else if query.whereFilters.isEmpty {
                    Text("No attributes reported")
                        .font(ObserveTypography.caption)
                        .foregroundStyle(ObserveColors.textTertiary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, 10)
    }

    private var topStepWindowRow: some View {
        HStack(alignment: .center, spacing: ObserveSpacing.sm) {
            rowLabel("TOP · STEP")

            topKMenu
            stepMenu

            Spacer(minLength: ObserveSpacing.xs)

            windowMenu
        }
        .padding(.horizontal, ObserveSpacing.md)
        .padding(.vertical, 10)
    }
}

extension MetricQueryBuilderCard {
    private var topKMenu: some View {
        Menu {
            Button {
                onSelectTopK(nil)
            } label: {
                menuSelectionLabel("All series", isSelected: query.topK == nil)
            }

            ForEach(MetricExplorerQuery.standardTopKOptions, id: \.self) { option in
                Button {
                    onSelectTopK(option)
                } label: {
                    menuSelectionLabel("Top \(option)", isSelected: query.topK == option)
                }
            }
        } label: {
            Text(query.topK.map { "\($0)" } ?? "All")
                .font(ObserveTypography.code)
                .foregroundStyle(ObserveColors.textPrimary)
                .padding(.horizontal, ObserveSpacing.sm)
                .padding(.vertical, ObserveSpacing.xs)
                .background(ObserveColors.surfaceControl)
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .accessibilityLabel("Top series limit: \(query.topK.map { "\($0)" } ?? "All")")
    }

    private var stepMenu: some View {
        let defaultStep = TimeRange.defaultStep(
            for: query.timeRange.queryParameters(now: Date(timeIntervalSince1970: 0)).duration
        )
        let defaultLabel = MetricExplorerQuery.shortStepLabel(for: defaultStep)

        return Menu {
            Button {
                onSelectStep(nil)
            } label: {
                menuSelectionLabel("Auto (\(defaultLabel))", isSelected: query.isUsingDefaultStep)
            }

            Divider()

            ForEach(MetricExplorerQuery.standardStepOptions, id: \.self) { seconds in
                let isSelected = query.stepOverride.map { abs($0 - seconds) < 0.5 } ?? false
                Button {
                    onSelectStep(seconds)
                } label: {
                    menuSelectionLabel(
                        MetricExplorerQuery.shortStepLabel(for: seconds),
                        isSelected: isSelected
                    )
                }
            }
        } label: {
            HStack(spacing: ObserveSpacing.xxs) {
                Text(query.effectiveStepLabel)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                if !query.isUsingDefaultStep {
                    Circle()
                        .fill(ObserveColors.accent)
                        .frame(width: 5, height: 5)
                }
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(ObserveColors.surfaceControl)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .accessibilityLabel(
            query.isUsingDefaultStep
                ? "Step: \(query.effectiveStepLabel) automatic"
                : "Step: \(query.effectiveStepLabel) custom override"
        )
    }

    private var windowMenu: some View {
        Menu {
            ForEach(TimeRange.standardPresets, id: \.self) { preset in
                Button {
                    onSelectTimeRange(preset)
                } label: {
                    menuSelectionLabel("\(preset.shortLabel) window", isSelected: query.timeRange == preset)
                }
            }
        } label: {
            HStack(spacing: ObserveSpacing.xs) {
                Text("\(query.timeRange.shortLabel) window")
                    .font(ObserveTypography.caption)
                    .foregroundStyle(ObserveColors.textSecondary)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.caption2)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
        }
        .accessibilityLabel("Time window: \(query.timeRange.shortLabel)")
    }

    private func removableChip(label: String, onRemove: @escaping () -> Void) -> some View {
        Button(action: onRemove) {
            HStack(spacing: ObserveSpacing.xs) {
                Text(label)
                    .font(ObserveTypography.code)
                    .foregroundStyle(ObserveColors.textPrimary)
                    .lineLimit(1)
                Text("×")
                    .font(ObserveTypography.captionSemibold)
                    .foregroundStyle(ObserveColors.textTertiary)
            }
            .padding(.horizontal, ObserveSpacing.sm)
            .padding(.vertical, ObserveSpacing.xs)
            .background(ObserveColors.surfaceControl)
            .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Remove \(label)")
    }

    @ViewBuilder
    private func menuSelectionLabel(_ title: String, isSelected: Bool) -> some View {
        if isSelected {
            Label(title, systemImage: "checkmark")
        } else {
            Text(title)
        }
    }
}
