// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

extension HeatmapWidgetPresentationBuilder {
    internal static func buildFromFormula(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formulaData: DashboardFormulaWidgetData,
        maxCells: Int,
        locale: Locale
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        guard !MetricWidgetFormulaAdapter.isResultEmpty(formulaData.primary) else {
            return .empty(title: "No heatmap data", subtitle: "No matching samples in this time range.")
        }

        let scan = scanFormulaGrid(widget: widget, formula: formulaData.primary, config: config)
        guard !scan.entries.isEmpty, !scan.columns.isEmpty else {
            return failureOrEmpty(scan: scan, aggregation: config.aggregation)
        }

        let bounded = boundGrid(scan: scan, maxCells: max(1, maxCells))
        return assemblePresentation(
            widget: widget,
            config: config,
            formatterUnit: config.formulaFormatterUnit(aggregation: config.aggregation),
            chartUnit: config.formulaChartUnit(aggregation: config.aggregation),
            baseTimeDomain: config.timeDomain(from: formulaData, fallbackDates: bounded.columns),
            bounded: bounded,
            locale: locale
        )
    }

    private static func scanFormulaGrid(
        widget: DashboardWidget,
        formula: BatchFormulaResult,
        config: MetricWidgetResolvedConfig
    ) -> GridScanResult {
        let defaultLabel = MetricWidgetFormulaAdapter.defaultSeriesLabel(widget: widget, formula: formula)
        let ordered = MetricWidgetFormulaAdapter.orderedSeries(
            from: formula,
            defaultLabel: defaultLabel,
            groupBy: config.groupBy
        )

        var entries: [SeriesValuesEntry] = []
        var columnSet: Set<Date> = []
        var totalFiniteCount = 0
        var sawNonFinite = false

        for item in ordered {
            var valuesByTimestamp: [Date: Double] = [:]
            for point in item.series.points {
                guard let raw = point.value else {
                    continue
                }
                if raw.isFinite {
                    valuesByTimestamp[point.timestamp] = raw
                    columnSet.insert(point.timestamp)
                } else {
                    sawNonFinite = true
                }
            }
            if !valuesByTimestamp.isEmpty {
                totalFiniteCount += valuesByTimestamp.count
                entries.append(
                    SeriesValuesEntry(displayLabel: item.displayLabel, valuesByTimestamp: valuesByTimestamp)
                )
            }
        }

        return GridScanResult(
            entries: entries,
            columns: columnSet.sorted(),
            totalFiniteCount: totalFiniteCount,
            sawNonFinite: sawNonFinite,
            sawOtherValues: false
        )
    }
}
