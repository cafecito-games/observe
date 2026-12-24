// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StatWidgetPresentationBuilder {
    internal struct ComparisonPeriodCopy {
        let visualSuffix: String
        let accessibilitySuffix: String
        let unavailableLabel: String
        let noDataLabel: String
        let truncatedLabel: String
    }

    internal struct TargetProgressFailure: Error {
        let title: String
        let message: String
    }

    internal static func buildMetricComparison(
        context: BuildContext,
        currentValue: Double,
        previousWindow: MetricQueryResult?,
        formatterUnit: String?
    ) -> StatComparisonPresentation? {
        guard let periodCopy = resolveComparisonPeriodCopy(for: context.widget) else {
            return nil
        }
        guard let previousWindow else {
            return .unavailable(label: periodCopy.unavailableLabel)
        }
        switch MetricWidgetDataExtractor.combinedScalarValue(
            from: previousWindow,
            aggregation: context.config.aggregation,
            groupBy: context.config.groupBy
        ) {
        case .value(let previousValue):
            return .delta(
                StatComparisonDelta.make(
                    current: currentValue,
                    previous: previousValue,
                    unit: formatterUnit,
                    displayMode: context.widget.effectiveCompareDisplay,
                    trendPolarity: context.widget.trendPolarity,
                    periodLabel: periodCopy.visualSuffix,
                    accessibilityPeriodLabel: periodCopy.accessibilitySuffix,
                    locale: context.locale
                )
            )
        case .empty:
            return .unavailable(label: periodCopy.noDataLabel)
        case .missingAggregation, .nonFinite:
            return .unavailable(label: periodCopy.unavailableLabel)
        }
    }

    internal static func buildLogComparison(
        context: BuildContext,
        currentValue: Double,
        previousWindow: LogPage?
    ) -> StatComparisonPresentation? {
        guard let periodCopy = resolveComparisonPeriodCopy(for: context.widget) else {
            return nil
        }
        guard let previousWindow else {
            return .unavailable(label: periodCopy.unavailableLabel)
        }
        if previousWindow.hasMore {
            return .unavailable(label: periodCopy.truncatedLabel)
        }
        return .delta(
            StatComparisonDelta.make(
                current: currentValue,
                previous: Double(previousWindow.logs.count),
                unit: context.config.widgetUnit,
                displayMode: context.widget.effectiveCompareDisplay,
                trendPolarity: context.widget.trendPolarity,
                periodLabel: periodCopy.visualSuffix,
                accessibilityPeriodLabel: periodCopy.accessibilitySuffix,
                locale: context.locale
            )
        )
    }

    internal static func resolveComparisonPeriodCopy(for widget: DashboardWidget) -> ComparisonPeriodCopy? {
        if widget.compare == .previousWindow {
            return ComparisonPeriodCopy(
                visualSuffix: "vs prior",
                accessibilitySuffix: "vs prior window",
                unavailableLabel: "Prior window unavailable",
                noDataLabel: "No prior window data",
                truncatedLabel: "Prior window truncated"
            )
        }
        let rawOffset = widget.compareOffset?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !rawOffset.isEmpty else {
            return nil
        }
        return ComparisonPeriodCopy(
            visualSuffix: "vs \(rawOffset) ago",
            accessibilitySuffix: "vs \(rawOffset) ago",
            unavailableLabel: "\(rawOffset) ago unavailable",
            noDataLabel: "No data \(rawOffset) ago",
            truncatedLabel: "\(rawOffset) ago truncated"
        )
    }

    internal static func resolveTargetProgress(
        context: BuildContext,
        currentValue: Double,
        formatterUnit: String?
    ) -> Result<StatTargetProgressPresentation?, TargetProgressFailure> {
        guard let targetValue = context.widget.target else {
            return .success(nil)
        }
        guard targetValue.isFinite, targetValue > 0,
            let progress = StatTargetProgressPresentation.make(
                currentValue: currentValue,
                targetValue: targetValue,
                unit: formatterUnit,
                locale: context.locale
            )
        else {
            return .failure(
                TargetProgressFailure(
                    title: "Invalid target",
                    message: "Stat target must be a finite positive number."
                )
            )
        }
        return .success(progress)
    }

    internal static func buildAccessibilitySummary(
        formattedValue: String,
        severity: ObserveSeverity,
        targetProgress: StatTargetProgressPresentation? = nil,
        comparison: StatComparisonPresentation?
    ) -> String {
        var parts = [formattedValue]
        if let targetProgress {
            parts.append(targetProgress.accessibilityDescription)
        }
        if let comparison {
            switch comparison {
            case .delta(let delta):
                parts.append(delta.accessibilityDescription)
            case .unavailable(let label):
                parts.append(label)
            }
        }
        if severity != .neutral {
            parts.append(severity.accessibilityLabel.lowercased())
        }
        return parts.joined(separator: ", ")
    }
}
