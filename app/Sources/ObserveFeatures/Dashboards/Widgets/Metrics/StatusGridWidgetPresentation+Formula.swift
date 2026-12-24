// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension StatusGridWidgetPresentationBuilder {
    private enum FormulaExtractionOutcome {
        case candidates([GroupCandidate])
        case failure(title: String, message: String)
    }

    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        locale: Locale
    ) -> MetricWidgetOutcome<StatusGridWidgetPresentation> {
        guard let colourBy = validatedThresholds(widget.colourBy) else {
            return .dataError(
                title: "Invalid thresholds",
                message: "Status grid requires valid colour_by thresholds to classify tile health."
            )
        }
        guard formulaData.primary.output == .series else {
            return .dataError(
                title: "Invalid formula output",
                message: "Status grid formulas require timestamped series output to verify sample freshness."
            )
        }

        let referenceTime = config.resolvedWindow?.to ?? formulaData.to
        let windowDuration = max(0, config.resolvedWindow?.duration ?? formulaData.windowDuration)
        let effectiveStep = max(TimeRange.minimumStep, formulaData.step)
        let freshnessResult = resolveFreshnessSeconds(
            rawFreshness: widget.freshness, windowDuration: windowDuration, effectiveStep: effectiveStep
        )
        let freshnessSeconds: TimeInterval
        switch freshnessResult {
        case .success(let resolved):
            freshnessSeconds = resolved
        case .failure(let error):
            return .dataError(title: error.title, message: error.message)
        }

        guard !formulaData.primary.series.isEmpty else {
            return .empty(title: "No host data", subtitle: "No reporting hosts in this time range.")
        }

        switch extractFormulaCandidates(
            widget: widget, config: config, formulaData: formulaData, referenceTime: referenceTime
        ) {
        case .failure(let title, let message):
            return .dataError(title: title, message: message)
        case .candidates(let candidates):
            return finalizePresentation(
                FinalizeInput(
                    widget: widget, config: config, candidates: candidates, referenceTime: referenceTime,
                    freshnessSeconds: freshnessSeconds, colourBy: colourBy,
                    formatterUnit: config.formulaFormatterUnit(aggregation: config.aggregation),
                    supportsTileDrilldown: false, locale: locale
                )
            )
        }
    }

    private static func extractFormulaCandidates(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        referenceTime: Date
    ) -> FormulaExtractionOutcome {
        let formula = formulaData.primary
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(widget: widget, formula: formula)
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formula,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )

        var candidates: [GroupCandidate] = []
        candidates.reserveCapacity(ordered.count)

        for item in ordered {
            var latest: ExtractedSample?
            for point in item.series.points {
                guard let value = point.value else {
                    continue
                }
                guard value.isFinite else {
                    return .failure(
                        title: "Invalid formula data",
                        message: "Formula response contained non-finite values."
                    )
                }
                if point.timestamp <= referenceTime {
                    if let existing = latest {
                        if point.timestamp >= existing.timestamp {
                            latest = ExtractedSample(timestamp: point.timestamp, value: value)
                        }
                    } else {
                        latest = ExtractedSample(timestamp: point.timestamp, value: value)
                    }
                }
            }

            candidates.append(
                GroupCandidate(
                    canonicalID: item.canonicalID,
                    label: item.displayLabel,
                    drilldownLabels: item.series.labels,
                    latestSample: latest
                )
            )
        }

        return .candidates(candidates)
    }
}
