// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveFeatures
import ObserveKit
import Testing

enum DashboardMetricWidgetTestSupport {
    static let baseNow = Date(timeIntervalSince1970: 1_765_195_200)
    static let posix = Locale(identifier: "en_US_POSIX")

    static func makeWidget(
        positionIndex: Int = 0,
        type: DashboardWidgetType,
        title: String? = nil,
        formula: String? = nil,
        metric: String? = nil,
        groupBy: [String] = [],
        top: Int? = nil,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        aggregations: [MetricAggregation] = [],
        unit: String? = nil,
        stackMode: DashboardStackMode? = nil,
        compare: DashboardCompareMode? = nil,
        compareOffset: String? = nil,
        compareDisplay: DashboardCompareDisplay? = nil,
        trendPolarity: DashboardTrendPolarity? = nil,
        target: Double? = nil,
        sparkline: Bool = false,
        colourBy: DashboardColourThresholds? = nil,
        threshold: DashboardThresholdRule? = nil,
        of: Double? = nil,
        style: DashboardMeterStyle? = nil,
        orientation: DashboardBarOrientation? = nil,
        barMode: DashboardBarMode? = nil,
        categoryBy: String? = nil,
        seriesBy: String? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: DashboardWidgetPosition(sectionID: "main", rowIndex: positionIndex, widgetIndex: 0),
            kind: .known(type),
            title: title,
            formula: formula,
            metric: metric,
            groupBy: groupBy,
            top: top,
            aggregation: aggregation,
            aggregationOrder: aggregationOrder,
            aggregations: aggregations,
            unit: unit,
            stackMode: stackMode,
            compare: compare,
            compareOffset: compareOffset,
            compareDisplay: compareDisplay,
            trendPolarity: trendPolarity,
            target: target,
            sparkline: sparkline,
            colourBy: colourBy,
            threshold: threshold,
            of: of,
            style: style,
            orientation: orientation,
            barMode: barMode,
            categoryBy: categoryBy,
            seriesBy: seriesBy
        )
    }

    static func makeDocument(widgets: [DashboardWidget]) -> DashboardDocument {
        DashboardDocument(
            dashboard: "metrics-test",
            title: "Metrics Test",
            sections: [
                DashboardSection(
                    id: "main",
                    title: "Main",
                    rows: widgets.map { DashboardRow(height: .medium, widgets: [$0]) }
                )
            ]
        )
    }

    static func makeScalarResult(
        name: String,
        agg: MetricAggregation,
        value: Double
    ) -> MetricQueryResult {
        MetricQueryResult(
            name: name,
            from: baseNow.addingTimeInterval(-3_600),
            to: baseNow,
            step: 60,
            series: [
                MetricSeries(
                    name: name,
                    type: .gauge,
                    points: [MetricPoint(timestamp: baseNow, values: [agg.rawValue: value], count: 1)],
                    summary: [agg.rawValue: value]
                )
            ]
        )
    }

    static func verifyServerSupport<T: Sendable & Equatable>(_ outcome: MetricWidgetOutcome<T>) {
        if case .serverSupportRequired(let copy) = outcome {
            #expect(copy.title == "Needs server support")
            #expect(!copy.message.contains("#200"))
        } else {
            Issue.record("Expected serverSupportRequired placeholder, got \(outcome)")
        }
    }
}
