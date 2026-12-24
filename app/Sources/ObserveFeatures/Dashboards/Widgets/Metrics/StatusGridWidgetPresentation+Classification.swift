// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StatusGridWidgetPresentationBuilder {
    internal static func resolveFreshnessSeconds(
        rawFreshness: String?,
        windowDuration: TimeInterval,
        effectiveStep: TimeInterval
    ) -> Result<TimeInterval, FreshnessResolutionError> {
        guard let rawFreshness, !rawFreshness.isEmpty else {
            guard windowDuration > 0 else {
                return .success(max(TimeRange.minimumStep, effectiveStep))
            }
            return .success(min(max(defaultFreshnessSeconds, effectiveStep), windowDuration))
        }

        let trimmed = rawFreshness.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed == rawFreshness,
            let parsed = DashboardDurationParser.parsePositiveDuration(rawFreshness),
            parsed.isFinite
        else {
            return .failure(
                FreshnessResolutionError(
                    title: "Invalid freshness window",
                    message: "Freshness '\(rawFreshness)' must be a positive duration."
                )
            )
        }
        guard parsed >= TimeRange.minimumStep else {
            return .failure(
                FreshnessResolutionError(
                    title: "Invalid freshness window",
                    message: "Freshness '\(rawFreshness)' must be at least 10s."
                )
            )
        }
        guard parsed <= windowDuration else {
            return .failure(
                FreshnessResolutionError(
                    title: "Invalid freshness window",
                    message: "Freshness '\(rawFreshness)' exceeds the effective time range."
                )
            )
        }
        guard parsed >= effectiveStep else {
            return .failure(
                FreshnessResolutionError(
                    title: "Invalid freshness window",
                    message: "Freshness '\(rawFreshness)' is shorter than the effective step."
                )
            )
        }
        return .success(parsed)
    }

    internal static func validatedThresholds(
        _ thresholds: DashboardColourThresholds?
    ) -> DashboardColourThresholds? {
        guard let thresholds else {
            return nil
        }
        let values = [
            thresholds.warnAbove, thresholds.criticalAbove,
            thresholds.warnBelow, thresholds.criticalBelow,
        ]
        guard values.contains(where: { $0 != nil }) else {
            return nil
        }
        for value in values {
            if let value, !value.isFinite {
                return nil
            }
        }
        if let warnAbove = thresholds.warnAbove, let critAbove = thresholds.criticalAbove, critAbove < warnAbove {
            return nil
        }
        if let warnBelow = thresholds.warnBelow, let critBelow = thresholds.criticalBelow, critBelow > warnBelow {
            return nil
        }
        return thresholds
    }

    internal static func finalizePresentation(
        _ input: FinalizeInput
    ) -> MetricWidgetOutcome<StatusGridWidgetPresentation> {
        guard !input.candidates.isEmpty else {
            return .empty(title: "No host data", subtitle: "No reporting hosts in this time range.")
        }

        let classified = input.candidates.map { classifyTile(candidate: $0, input: input) }
        let sorted = sortTiles(classified, mode: input.widget.effectiveStatusSort)
        let capped = applyTopCap(sorted, cap: input.config.top)
        let summary = buildSummary(
            displayedTiles: capped.displayed,
            discoveredCount: sorted.count,
            isPartialCoverage: capped.isPartialCoverage,
            hasHiddenUnhealthy: capped.hasHiddenUnhealthy
        )

        let title = DashboardWidgetDisplayTitle.resolve(for: input.widget)
        let gridModel = ObserveStatusGridModel(
            title: title,
            summary: summary,
            tiles: capped.displayed,
            showsTileValues: input.widget.tileValues
        )
        let accessibilityModel = ObserveStatusGridAccessibilityModel(
            model: gridModel,
            isInteractive: input.supportsTileDrilldown
        )
        let subtitle = MetricWidgetDataExtractor.metadataSubtitle(
            aggregation: input.config.aggregation,
            groupBy: input.config.groupBy,
            top: input.config.top
        )
        return .loaded(
            StatusGridWidgetPresentation(
                gridModel: gridModel,
                subtitle: subtitle,
                severity: summary.cardSeverity,
                accessibilitySummary: accessibilityModel.summaryLabel,
                supportsTileDrilldown: input.supportsTileDrilldown
            )
        )
    }

    private struct CappedTiles {
        let displayed: [ObserveStatusGridTile]
        let isPartialCoverage: Bool
        let hasHiddenUnhealthy: Bool
    }

    private static func applyTopCap(_ sorted: [ObserveStatusGridTile], cap: Int?) -> CappedTiles {
        guard let cap, sorted.count > cap else {
            return CappedTiles(displayed: sorted, isPartialCoverage: false, hasHiddenUnhealthy: false)
        }
        return CappedTiles(
            displayed: Array(sorted.prefix(cap)),
            isPartialCoverage: true,
            hasHiddenUnhealthy: sorted.dropFirst(cap).contains { $0.status != .healthy }
        )
    }

    private static func classifyTile(
        candidate: GroupCandidate,
        input: FinalizeInput
    ) -> ObserveStatusGridTile {
        guard let sample = candidate.latestSample else {
            return ObserveStatusGridTile(
                id: candidate.canonicalID,
                label: candidate.label,
                status: .unknown,
                formattedValue: nil,
                ageText: "No sample",
                isStale: true,
                drilldownLabels: candidate.drilldownLabels
            )
        }

        let formattedValue = ObserveMetricValueFormatter.format(
            sample.value,
            unit: input.formatterUnit,
            locale: input.locale
        )
        let ageSeconds = max(0, input.referenceTime.timeIntervalSince(sample.timestamp))
        if ageSeconds > input.freshnessSeconds {
            return ObserveStatusGridTile(
                id: candidate.canonicalID,
                label: candidate.label,
                status: .unknown,
                formattedValue: formattedValue,
                ageText: "Stale · \(formatAgeDuration(ageSeconds)) ago",
                isStale: true,
                drilldownLabels: candidate.drilldownLabels
            )
        }

        let severity = MetricWidgetResolvedConfig.evaluateSeverity(sample.value, thresholds: input.colourBy)
        let state = mapState(for: severity)
        let ageText = ageSeconds < 1 ? "Just now" : "\(formatAgeDuration(ageSeconds)) ago"
        return ObserveStatusGridTile(
            id: candidate.canonicalID,
            label: candidate.label,
            status: state,
            formattedValue: formattedValue,
            ageText: ageText,
            isStale: false,
            drilldownLabels: candidate.drilldownLabels
        )
    }

    private static func mapState(for severity: ObserveSeverity) -> ObserveStatusGridState {
        switch severity {
        case .critical:
            return .failed
        case .warning:
            return .degraded
        case .healthy:
            return .healthy
        case .neutral:
            return .unknown
        }
    }

    private static func sortTiles(
        _ tiles: [ObserveStatusGridTile],
        mode: DashboardStatusGridSort
    ) -> [ObserveStatusGridTile] {
        switch mode {
        case .name:
            return tiles.sorted { lhs, rhs in
                lhs.label != rhs.label ? lhs.label < rhs.label : lhs.id < rhs.id
            }
        case .severity:
            return tiles.sorted { lhs, rhs in
                if lhs.status.severitySortRank != rhs.status.severitySortRank {
                    return lhs.status.severitySortRank < rhs.status.severitySortRank
                }
                return lhs.label != rhs.label ? lhs.label < rhs.label : lhs.id < rhs.id
            }
        }
    }

    private static func buildSummary(
        displayedTiles: [ObserveStatusGridTile],
        discoveredCount: Int,
        isPartialCoverage: Bool,
        hasHiddenUnhealthy: Bool
    ) -> ObserveStatusGridSummary {
        var healthyCount = 0
        var degradedCount = 0
        var failedCount = 0
        var unknownCount = 0
        for tile in displayedTiles {
            switch tile.status {
            case .healthy: healthyCount += 1
            case .degraded: degradedCount += 1
            case .failed: failedCount += 1
            case .unknown: unknownCount += 1
            }
        }
        return ObserveStatusGridSummary(
            healthyCount: healthyCount,
            degradedCount: degradedCount,
            failedCount: failedCount,
            unknownCount: unknownCount,
            displayedCount: displayedTiles.count,
            discoveredCount: discoveredCount,
            isPartialCoverage: isPartialCoverage,
            hasHiddenUnhealthy: hasHiddenUnhealthy
        )
    }

    internal static func formatAgeDuration(_ seconds: TimeInterval) -> String {
        let totalSeconds = max(0, Int(seconds.rounded()))
        if totalSeconds < 60 {
            return "\(totalSeconds)s"
        }
        if totalSeconds < 3600 {
            let minutes = totalSeconds / 60
            let remainingSeconds = totalSeconds % 60
            return remainingSeconds == 0 ? "\(minutes)m" : "\(minutes)m \(remainingSeconds)s"
        }
        let hours = totalSeconds / 3600
        let remainingMinutes = (totalSeconds % 3600) / 60
        return remainingMinutes == 0 ? "\(hours)h" : "\(hours)h \(remainingMinutes)m"
    }
}
