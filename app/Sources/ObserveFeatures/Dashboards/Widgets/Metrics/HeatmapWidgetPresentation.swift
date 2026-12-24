// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Mode-specific visualization payload for a loaded `heatmap` dashboard widget.
public enum HeatmapWidgetContent: Sendable, Equatable {
    case group(ObserveHeatmapModel, aggregation: MetricAggregation)
    case distribution(ObserveDistributionHeatmapModel)
}

/// Pure, snapshot-testable presentation model for a loaded `heatmap` dashboard widget.
public struct HeatmapWidgetPresentation: Sendable, Equatable {
    public let content: HeatmapWidgetContent
    public let subtitle: String
    public let accessibilitySummary: String

    public var groupHeatmap: ObserveHeatmapModel? {
        if case .group(let model, _) = content {
            return model
        }
        return nil
    }

    public var distributionHeatmap: ObserveDistributionHeatmapModel? {
        if case .distribution(let model) = content {
            return model
        }
        return nil
    }

    public var aggregation: MetricAggregation? {
        if case .group(_, let aggregation) = content {
            return aggregation
        }
        return nil
    }

    public init(
        content: HeatmapWidgetContent,
        subtitle: String,
        accessibilitySummary: String
    ) {
        self.content = content
        self.subtitle = subtitle
        self.accessibilitySummary = accessibilitySummary
    }
}

/// Pure presentation builder for grouped series × time `heatmap` dashboard widgets.
///
/// Enforces deterministic sorted series rows, finite-only cells (preserving missing slots without
/// zero substitution), and a bounded rendered cell limit (default `5_000`) with an explicit
/// truncation notice.
public enum HeatmapWidgetPresentationBuilder: Sendable {
    internal struct SeriesValuesEntry {
        let displayLabel: String
        let valuesByTimestamp: [Date: Double]
    }

    internal struct GridScanResult {
        let entries: [SeriesValuesEntry]
        let columns: [Date]
        let totalFiniteCount: Int
        let sawNonFinite: Bool
        let sawOtherValues: Bool
    }

    internal struct BoundedGrid {
        let entries: ArraySlice<SeriesValuesEntry>
        let columns: [Date]
        let rowsTruncated: Bool
        let columnsTruncated: Bool
        let totalRowCount: Int
        let totalColumnCount: Int
        let totalFiniteCount: Int
        let maxCells: Int

        var wasTruncated: Bool {
            rowsTruncated || columnsTruncated
        }
    }

    private struct ValueBounds {
        let minValue: Double?
        let maxValue: Double?
    }

    public static func build(
        widget: DashboardWidget,
        document: DashboardDocument,
        widgetPlan: DashboardWidgetPlan? = nil,
        data: DashboardWidgetData?,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        maxCells: Int = ObserveHeatmapModel.defaultMaxCells,
        locale: Locale = Locale(identifier: "en_US_POSIX")
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        if let placeholder = MetricWidgetPlaceholderResolver.placeholderCopy(for: widget) {
            return .serverSupportRequired(placeholder)
        }

        let config = MetricWidgetResolvedConfig.resolve(
            widget: widget,
            document: document,
            widgetPlan: widgetPlan,
            resolvedWindow: resolvedWindow
        )
        if widget.effectiveHeatmapMode == .distribution {
            return buildDistribution(
                widget: widget,
                config: config,
                widgetPlan: widgetPlan,
                data: data,
                locale: locale
            )
        }
        guard let data else {
            return .empty(title: "No heatmap data", subtitle: "No matching samples in this time range.")
        }
        return buildGroupOutcome(
            widget: widget,
            config: config,
            data: data,
            maxCells: maxCells,
            locale: locale
        )
    }

    private static func buildGroupOutcome(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        data: DashboardWidgetData,
        maxCells: Int,
        locale: Locale
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        switch data {
        case .metric(let primary, _):
            guard !MetricWidgetDataExtractor.isResultEmpty(primary) else {
                return .empty(title: "No heatmap data", subtitle: "No matching samples in this time range.")
            }
            let scan = scanGrid(primary: primary, config: config)
            guard !scan.entries.isEmpty, !scan.columns.isEmpty else {
                return failureOrEmpty(scan: scan, aggregation: config.aggregation)
            }
            let bounded = boundGrid(scan: scan, maxCells: max(1, maxCells))
            return assemblePresentation(
                widget: widget,
                config: config,
                formatterUnit: config.formatterUnit(from: primary, aggregation: config.aggregation),
                chartUnit: config.chartUnit(from: primary, aggregations: [config.aggregation]),
                baseTimeDomain: config.timeDomain(from: primary, fallbackDates: bounded.columns),
                bounded: bounded,
                locale: locale
            )
        case .formula(let formulaData):
            return buildFromFormula(
                widget: widget,
                config: config,
                formulaData: formulaData,
                maxCells: maxCells,
                locale: locale
            )
        default:
            return .dataError(
                title: "Incompatible widget data",
                message: "Heatmap widget requires metric or formula telemetry data."
            )
        }
    }

    private static func scanGrid(
        primary: MetricQueryResult,
        config: MetricWidgetResolvedConfig
    ) -> GridScanResult {
        let ordered = MetricWidgetDataExtractor.orderedSeries(from: primary, groupBy: config.groupBy)
        var entries: [SeriesValuesEntry] = []
        var columnSet: Set<Date> = []
        var totalFiniteCount = 0
        var sawNonFinite = false
        var sawOtherValues = false

        for item in ordered {
            var valuesByTimestamp: [Date: Double] = [:]
            if !item.series.summary.isEmpty {
                sawOtherValues = true
            }
            for point in item.series.points {
                if !point.values.isEmpty {
                    sawOtherValues = true
                }
                if let raw = point.values[config.aggregation.rawValue] {
                    if raw.isFinite {
                        valuesByTimestamp[point.timestamp] = raw
                        columnSet.insert(point.timestamp)
                    } else {
                        sawNonFinite = true
                    }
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
            sawOtherValues: sawOtherValues
        )
    }

    internal static func boundGrid(scan: GridScanResult, maxCells: Int) -> BoundedGrid {
        let totalRows = scan.entries.count
        let totalCols = scan.columns.count
        let displayedEntries: ArraySlice<SeriesValuesEntry>
        let displayedColumns: [Date]

        if totalRows > maxCells {
            displayedEntries = scan.entries.prefix(maxCells)
            displayedColumns = scan.columns.last.map { [$0] } ?? []
        } else {
            displayedEntries = scan.entries[...]
            let maxCols = max(1, maxCells / totalRows)
            displayedColumns = totalCols > maxCols ? Array(scan.columns.suffix(maxCols)) : scan.columns
        }

        return BoundedGrid(
            entries: displayedEntries,
            columns: displayedColumns,
            rowsTruncated: displayedEntries.count < totalRows,
            columnsTruncated: displayedColumns.count < totalCols,
            totalRowCount: totalRows,
            totalColumnCount: totalCols,
            totalFiniteCount: scan.totalFiniteCount,
            maxCells: maxCells
        )
    }
}

extension HeatmapWidgetPresentationBuilder {
    // swiftlint:disable:next function_parameter_count
    internal static func assemblePresentation(
        widget: DashboardWidget,
        config: MetricWidgetResolvedConfig,
        formatterUnit: String?,
        chartUnit: ObserveChartUnit,
        baseTimeDomain: ClosedRange<Date>,
        bounded: BoundedGrid,
        locale: Locale
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        let bounds = computeBounds(bounded: bounded)
        let cells = buildCells(bounded: bounded, bounds: bounds, unit: formatterUnit, locale: locale)

        let timeDomain: ClosedRange<Date>
        if bounded.columnsTruncated, let firstCol = bounded.columns.first, let lastCol = bounded.columns.last {
            timeDomain = ObserveChartGeometry.xDomain(dates: [firstCol, lastCol])
        } else {
            timeDomain = baseTimeDomain
        }

        let heatmap = ObserveHeatmapModel(
            rows: bounded.entries.map(\.displayLabel),
            columns: bounded.columns,
            cells: cells,
            minValue: bounds.minValue,
            maxValue: bounds.maxValue,
            formattedMinValue: bounds.minValue.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
            },
            formattedMaxValue: bounds.maxValue.map {
                MetricWidgetDataExtractor.formatMetricValue($0, unit: formatterUnit, locale: locale)
            },
            unit: chartUnit,
            timeDomain: timeDomain,
            totalFiniteCellCount: bounded.totalFiniteCount,
            maxCellsLimit: bounded.maxCells,
            wasTruncated: bounded.wasTruncated,
            truncationNotice: bounded.wasTruncated
                ? truncationNotice(bounded: bounded, renderedCells: cells.count) : nil
        )

        let title = DashboardWidgetDisplayTitle.resolve(for: widget)
        let summary = ObserveHeatmapAccessibilityModel(
            title: title,
            heatmap: heatmap,
            locale: locale
        ).makeSummary()

        return .loaded(
            HeatmapWidgetPresentation(
                content: .group(heatmap, aggregation: config.aggregation),
                subtitle: MetricWidgetDataExtractor.metadataSubtitle(
                    aggregation: config.aggregation,
                    groupBy: config.groupBy,
                    top: config.top
                ),
                accessibilitySummary: summary
            )
        )
    }

    private static func computeBounds(bounded: BoundedGrid) -> ValueBounds {
        var minValue: Double?
        var maxValue: Double?
        for entry in bounded.entries {
            for timestamp in bounded.columns {
                guard let value = entry.valuesByTimestamp[timestamp], value.isFinite else {
                    continue
                }
                minValue = minValue.map { min($0, value) } ?? value
                maxValue = maxValue.map { max($0, value) } ?? value
            }
        }
        return ValueBounds(minValue: minValue, maxValue: maxValue)
    }

    private static func buildCells(
        bounded: BoundedGrid,
        bounds: ValueBounds,
        unit: String?,
        locale: Locale
    ) -> [ObserveHeatmapCell] {
        let span = (bounds.maxValue ?? 0) - (bounds.minValue ?? 0)
        var cells: [ObserveHeatmapCell] = []
        cells.reserveCapacity(min(bounded.totalFiniteCount, bounded.maxCells))

        for (rowIndex, entry) in bounded.entries.enumerated() {
            for (columnIndex, timestamp) in bounded.columns.enumerated() {
                guard cells.count < bounded.maxCells else {
                    break
                }
                guard let value = entry.valuesByTimestamp[timestamp], value.isFinite else {
                    continue
                }
                let normalized: Double =
                    (span > 1e-12 && bounds.minValue != nil) ? ((value - (bounds.minValue ?? 0)) / span) : 0.5
                cells.append(
                    ObserveHeatmapCell(
                        rowIndex: rowIndex,
                        columnIndex: columnIndex,
                        rowLabel: entry.displayLabel,
                        timestamp: timestamp,
                        value: value,
                        formattedValue: MetricWidgetDataExtractor.formatMetricValue(
                            value,
                            unit: unit,
                            locale: locale
                        ),
                        normalizedIntensity: normalized
                    )
                )
            }
        }
        return cells
    }

    internal static func failureOrEmpty(
        scan: GridScanResult,
        aggregation: MetricAggregation
    ) -> MetricWidgetOutcome<HeatmapWidgetPresentation> {
        if scan.sawNonFinite {
            return .dataError(
                title: "Invalid metric data",
                message: "Metric response contained non-finite values for '\(aggregation.rawValue)'."
            )
        }
        if scan.sawOtherValues {
            return .dataError(
                title: "Missing aggregation",
                message: "Metric response did not include requested aggregation '\(aggregation.rawValue)'."
            )
        }
        return .empty(title: "No heatmap data", subtitle: "No matching samples in this time range.")
    }

    private static func truncationNotice(bounded: BoundedGrid, renderedCells: Int) -> String {
        if bounded.rowsTruncated {
            let shown = bounded.entries.count
            return
                "Truncated to \(bounded.maxCells) cell cap: showing first \(shown) of \(bounded.totalRowCount) series."
        }
        if bounded.columnsTruncated {
            let shownCols = bounded.columns.count
            let totalCols = bounded.totalColumnCount
            let totalFinite = bounded.totalFiniteCount
            return "Truncated to \(bounded.maxCells) cell cap: showing latest \(shownCols) of \(totalCols) buckets "
                + "(\(renderedCells) of \(totalFinite) cells)."
        }
        return "Truncated to \(renderedCells) of \(bounded.totalFiniteCount) cells."
    }
}
