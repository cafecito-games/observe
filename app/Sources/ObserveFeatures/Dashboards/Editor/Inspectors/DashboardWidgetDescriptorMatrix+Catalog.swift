// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardWidgetDescriptorMatrix {
    internal static let metricDescriptors: [DashboardWidgetDescriptor] = [
        makeStatDescriptor(), makeMeterDescriptor(), makeTimeseriesDescriptor(),
        makeQuantileBandDescriptor(), makeStackedAreaDescriptor(), makeBarDescriptor(),
        makePieDescriptor(), makeHeatmapDescriptor(), makeCalendarHeatmapDescriptor(), makeStatusGridDescriptor(),
        makeHistogramDescriptor(), makeBoxPlotDescriptor(), makeFunnelDescriptor(), makeGeoMapDescriptor(),
        makeStateTimelineDescriptor(), makeTreemapDescriptor(), makeScatterDescriptor(), makeTableDescriptor(),
    ]

    internal static let operationalAndLogDescriptors: [DashboardWidgetDescriptor] = [
        makeLogVolumeDescriptor(), makeLogStreamDescriptor(), makeAlertStatusDescriptor(),
        makeAlertListDescriptor(), makeIssueListDescriptor(), makeTransactionsDescriptor(),
        makeServiceGraphDescriptor(), makeSessionHealthDescriptor(), makeDiagramDescriptor(),
        makeNoteDescriptor(),
    ]

    internal static let metricScope: Set<DashboardWidgetField> = [.title, .span, .project, .range]
    internal static let allDataModes: [DashboardWidgetInputMode] = [.namedQuery, .formula, .inlineMetrics, .inlineLogs]

    private static func makeStatDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .stat,
            displayName: "Stat",
            systemImage: "number.square",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: true,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [
                .unit, .target, .compare, .compareOffset, .compareDisplay, .trendPolarity, .sparkline, .colourBy,
            ],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeMeterDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .meter,
            displayName: "Meter",
            systemImage: "gauge.with.dots.needle.33percent",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: true,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.of, .style, .unit, .colourBy],
            requiredFields: [.of],
            supportsLogBucketStep: false
        )
    }

    private static func makeTimeseriesDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .timeseries,
            displayName: "Time Series",
            systemImage: "chart.xyaxis.line",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit, .compare, .threshold, .annotations],
            requiredFields: [],
            supportsLogBucketStep: true
        )
    }

    private static func makeQuantileBandDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .quantileBand,
            displayName: "Quantile Band",
            systemImage: "chart.line.uptrend.xyaxis",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .inlineMetrics],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .quantilesListOnly,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.aggregations, .unit, .threshold],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeStackedAreaDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .stackedArea,
            displayName: "Stacked Area",
            systemImage: "chart.bar.xaxis.ascending",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .additiveOnly,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit, .stackMode, .threshold],
            requiredFields: [],
            supportsLogBucketStep: true
        )
    }

    private static func makeBarDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .bar,
            displayName: "Bar",
            systemImage: "chart.bar",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit, .colourBy, .orientation, .barMode, .categoryBy, .seriesBy],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makePieDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .pie,
            displayName: "Pie Chart",
            systemImage: "chart.pie",
            requiresDataSource: true,
            supportedInputModes: allDataModes,
            namedQueryFilter: .any,
            aggregationPolicy: .additiveOnly,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit, .pieStyle, .showTotal, .pieLabels],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeHeatmapDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .heatmap,
            displayName: "Heatmap",
            systemImage: "square.grid.3x3.fill",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .formula, .inlineMetrics],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .anyCanonical,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.heatmapMode, .unit],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeHistogramDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .histogram,
            displayName: "Histogram",
            systemImage: "chart.bar.doc.horizontal",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .inlineMetrics],
            namedQueryFilter: .metricsOnly,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit, .histogramMode],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeBoxPlotDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .boxPlot,
            displayName: "Box Plot",
            systemImage: "slider.horizontal.below.rectangle",
            requiresDataSource: true,
            supportedInputModes: [.namedQuery, .inlineMetrics],
            namedQueryFilter: .metricsWithoutAggOrStep,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [],
            visualizationFields: [.unit],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeTableDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .table, displayName: "Table", systemImage: "tablecells",
            requiresDataSource: true, supportedInputModes: [.none], namedQueryFilter: .metricsOnly,
            aggregationPolicy: .none, supportsAggregationOrder: false, scopeFields: metricScope,
            staticAndOperationalFields: [.limit], visualizationFields: [.step, .whereFilters, .columns, .sort],
            requiredFields: [.columns], supportsLogBucketStep: false
        )
    }

    private static func makeLogVolumeDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .logVolume,
            displayName: "Log Volume",
            systemImage: "chart.bar.fill",
            requiresDataSource: false,
            supportedInputModes: [.inlineLogs, .namedQuery],
            namedQueryFilter: .logsOnly,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [.search, .levels, .whereFilters, .step, .limit],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: true
        )
    }

    private static func makeLogStreamDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .logStream,
            displayName: "Log Stream",
            systemImage: "text.alignleft",
            requiresDataSource: false,
            supportedInputModes: [.inlineLogs, .namedQuery],
            namedQueryFilter: .logsOnly,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project],
            staticAndOperationalFields: [.search, .levels, .whereFilters, .limit],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeAlertStatusDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .alertStatus,
            displayName: "Alert Status",
            systemImage: "bell.badge",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span],
            staticAndOperationalFields: [.ruleset],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeAlertListDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .alertList,
            displayName: "Alert List",
            systemImage: "list.bullet.rectangle",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span],
            staticAndOperationalFields: [.ruleset, .states, .limit],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeIssueListDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .issueList,
            displayName: "Issue List",
            systemImage: "exclamationmark.triangle",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project],
            staticAndOperationalFields: [.status, .level, .orderBy, .service, .search, .limit],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeTransactionsDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .transactions,
            displayName: "Transactions",
            systemImage: "arrow.left.arrow.right",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [
                .service, .operation, .name, .minimumDurationMilliseconds, .limit,
            ],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeServiceGraphDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .serviceGraph,
            displayName: "Service Dependencies",
            systemImage: "point.3.connected.trianglepath.dotted",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span, .project, .range],
            staticAndOperationalFields: [.limit],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    private static func makeSessionHealthDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .sessionHealth,
            displayName: "Session Health",
            systemImage: "heart.text.square",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [.release, .environment],
            visualizationFields: [],
            requiredFields: [],
            supportsLogBucketStep: false
        )
    }

    internal static func makeDiagramDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .diagram,
            displayName: "Diagram",
            systemImage: "arrow.triangle.branch",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: metricScope,
            staticAndOperationalFields: [.mermaid, .bindings, .whereFilters, .step],
            visualizationFields: [],
            requiredFields: [.mermaid],
            supportsLogBucketStep: false
        )
    }

    internal static func makeNoteDescriptor() -> DashboardWidgetDescriptor {
        DashboardWidgetDescriptor(
            widgetType: .note,
            displayName: "Note",
            systemImage: "doc.text",
            requiresDataSource: false,
            supportedInputModes: [.none],
            namedQueryFilter: .any,
            aggregationPolicy: .none,
            supportsAggregationOrder: false,
            scopeFields: [.title, .span],
            staticAndOperationalFields: [.markdown],
            visualizationFields: [],
            requiredFields: [.markdown],
            supportsLogBucketStep: false
        )
    }
}
