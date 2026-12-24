// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension PieWidgetPresentationBuilder {
    internal static func finalizePresentation(
        _ input: FinalizeInput
    ) -> MetricWidgetOutcome<PieWidgetPresentation> {
        guard let merged = mergeDuplicateLabels(input.candidates) else {
            return .dataError(title: "Invalid metric data", message: "Combined slice value overflowed.")
        }

        let positive = merged.filter { $0.value > 0 }
        guard !positive.isEmpty else {
            return .empty(title: "No pie data", subtitle: "No matching samples in this time range.")
        }

        let ranked = rankCandidates(positive)
        let total = ranked.reduce(0.0) { $0 + $1.value }
        guard total.isFinite else {
            return .dataError(title: "Invalid metric data", message: "Combined pie total is non-finite.")
        }
        guard total > 0 else {
            return .empty(title: "No pie data", subtitle: "No matching samples in this time range.")
        }

        guard
            let slices = buildSlices(
                ranked: ranked,
                top: input.config.top,
                total: total,
                formatterUnit: input.formatterUnit,
                locale: input.locale
            )
        else {
            return .dataError(title: "Invalid metric data", message: "Remainder slice sum is non-finite.")
        }

        return .loaded(makeLoadedPresentation(input: input, slices: slices, total: total, totalGroups: ranked.count))
    }

    private static func makeLoadedPresentation(
        input: FinalizeInput,
        slices: [ObservePieSlice],
        total: Double,
        totalGroups: Int
    ) -> PieWidgetPresentation {
        let style = mapPieStyle(input.widget.effectivePieStyle)
        let labelMode = mapPieLabelMode(input.widget.effectivePieLabels)
        let showTotal = input.widget.showTotal && style == .donut
        let formattedTotal = MetricWidgetDataExtractor.formatMetricValue(
            total,
            unit: input.formatterUnit,
            locale: input.locale
        )
        let title = DashboardWidgetDisplayTitle.resolve(for: input.widget)
        let summary = ObservePieAccessibilityModel(
            title: title,
            style: style,
            slices: slices,
            total: total,
            formattedTotal: formattedTotal,
            unit: input.chartUnit,
            locale: input.locale
        ).makeSummary()

        return PieWidgetPresentation(
            slices: slices,
            style: style,
            labelMode: labelMode,
            showTotal: showTotal,
            total: total,
            formattedTotal: formattedTotal,
            unit: input.chartUnit,
            aggregation: input.aggregation,
            totalGroupCount: totalGroups,
            subtitle: input.subtitle,
            accessibilitySummary: summary
        )
    }

    private static func mergeDuplicateLabels(_ candidates: [Candidate]) -> [Candidate]? {
        let deterministicallyOrdered = candidates.sorted { lhs, rhs in
            if lhs.label != rhs.label {
                return lhs.label < rhs.label
            }
            if lhs.value != rhs.value {
                return lhs.value > rhs.value
            }
            return lhs.id < rhs.id
        }
        var merged: [Candidate] = []
        merged.reserveCapacity(deterministicallyOrdered.count)
        for candidate in deterministicallyOrdered {
            if let last = merged.last, last.label == candidate.label {
                let combinedValue = last.value + candidate.value
                guard combinedValue.isFinite else {
                    return nil
                }
                merged[merged.count - 1] = Candidate(
                    id: min(last.id, candidate.id),
                    label: candidate.label,
                    value: combinedValue
                )
            } else {
                merged.append(candidate)
            }
        }
        return merged
    }

    internal static func rankCandidates(_ candidates: [Candidate]) -> [Candidate] {
        candidates.sorted { lhs, rhs in
            if lhs.value != rhs.value {
                return lhs.value > rhs.value
            }
            if lhs.label != rhs.label {
                return lhs.label < rhs.label
            }
            return lhs.id < rhs.id
        }
    }

    private static func buildSlices(
        ranked: [Candidate],
        top: Int?,
        total: Double,
        formatterUnit: String?,
        locale: Locale
    ) -> [ObservePieSlice]? {
        let shouldRollUpOther = top.map { $0 > 0 && ranked.count > $0 } ?? false
        let keptCandidates: [Candidate] = shouldRollUpOther ? Array(ranked.prefix(top ?? ranked.count)) : ranked

        var slices: [ObservePieSlice] = keptCandidates.enumerated().map { index, entry in
            let share = entry.value / total
            return ObservePieSlice(
                id: entry.id,
                rank: index + 1,
                label: entry.label,
                value: entry.value,
                share: share,
                formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                    entry.value,
                    unit: formatterUnit,
                    locale: locale
                ),
                formattedPercentage: ObservePieFormatting.formatPercentage(share: share, locale: locale),
                isOther: false,
                groupedCount: 1,
                paletteIndex: index
            )
        }

        if shouldRollUpOther, let topLimit = top {
            let remainder = Array(ranked.dropFirst(topLimit))
            let otherValue = remainder.reduce(0.0) { $0 + $1.value }
            guard otherValue.isFinite else {
                return nil
            }
            let otherShare = otherValue / total
            slices.append(
                ObservePieSlice(
                    id: otherSliceID,
                    rank: slices.count + 1,
                    label: otherSliceLabel,
                    value: otherValue,
                    share: otherShare,
                    formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                        otherValue,
                        unit: formatterUnit,
                        locale: locale
                    ),
                    formattedPercentage: ObservePieFormatting.formatPercentage(share: otherShare, locale: locale),
                    isOther: true,
                    groupedCount: remainder.count,
                    paletteIndex: slices.count
                )
            )
        }

        return slices
    }

    private static func mapPieStyle(_ style: DashboardPieStyle) -> ObservePieStyle {
        switch style {
        case .pie:
            return .pie
        case .donut:
            return .donut
        }
    }

    private static func mapPieLabelMode(_ labels: DashboardPieLabels) -> ObservePieLabelMode {
        switch labels {
        case .percent:
            return .percent
        case .value:
            return .value
        case .both:
            return .both
        case .none:
            return .none
        }
    }
}
