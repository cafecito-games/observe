// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveKit

@testable import ObserveFeatures

extension DashboardWidgetDescriptorMatrixTests {
    internal struct MatrixExpectation {
        let type: DashboardWidgetType
        let requiresDataSource: Bool
        let supportsFormula: Bool
        let supportsInlineLogs: Bool
        let supportsAggOrder: Bool
        let expectedAggregationPolicy: DashboardWidgetAggregationPolicy
        let expectedNamedQueryFilter: DashboardWidgetNamedQueryFilter
        let mustAllowInDefaultMode: [DashboardWidgetField]
        let mustForbidEverywhere: [DashboardWidgetField]
    }

    internal static let metricExpectations: [MatrixExpectation] = [
        MatrixExpectation(
            type: .stat, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: true, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .project, .range, .query, .unit, .compare, .sparkline, .colourBy],
            mustForbidEverywhere: [
                .of, .style, .orientation, .barMode, .categoryBy, .seriesBy,
                .aggregations, .threshold, .markdown, .ruleset, .states, .status,
            ]
        ),
        MatrixExpectation(
            type: .meter, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: true, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .of, .style, .unit, .colourBy, .query],
            mustForbidEverywhere: [.compare, .sparkline, .aggregations, .threshold, .markdown, .ruleset]
        ),
        MatrixExpectation(
            type: .timeseries, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .query, .unit, .compare, .threshold, .step],
            mustForbidEverywhere: [
                .of, .style, .aggregationOrder, .aggregations, .stackMode, .sparkline, .colourBy, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .quantileBand, requiresDataSource: true, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .quantilesListOnly,
            expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [.title, .span, .query, .aggregations, .step, .unit, .threshold],
            mustForbidEverywhere: [.formula, .aggregation, .aggregationOrder, .levels, .search, .of, .markdown]
        ),
        MatrixExpectation(
            type: .stackedArea, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .additiveOnly, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .query, .aggregation, .unit, .stackMode, .threshold],
            mustForbidEverywhere: [.of, .aggregationOrder, .aggregations, .compare, .sparkline, .markdown]
        ),
        MatrixExpectation(
            type: .bar, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [
                .title, .span, .query, .unit, .colourBy, .orientation, .barMode, .categoryBy, .seriesBy,
            ],
            mustForbidEverywhere: [
                .of, .style, .aggregationOrder, .aggregations, .stackMode, .threshold,
                .pieStyle, .showTotal, .pieLabels, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .pie, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .additiveOnly, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [
                .title, .span, .query, .aggregation, .unit, .pieStyle, .showTotal, .pieLabels,
            ],
            mustForbidEverywhere: [
                .of, .style, .orientation, .barMode, .categoryBy, .seriesBy,
                .aggregationOrder, .aggregations, .stackMode, .compare, .sparkline,
                .colourBy, .threshold, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .heatmap, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [.title, .span, .query, .aggregation, .unit],
            mustForbidEverywhere: [.levels, .search, .of, .aggregationOrder, .aggregations, .markdown]
        ),
        MatrixExpectation(
            type: .calendarHeatmap, requiresDataSource: true, supportsFormula: false, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .additiveOnly, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [
                .title, .span, .query, .aggregation, .timeZone, .weekStart, .colourScale, .unit,
            ],
            mustForbidEverywhere: [
                .formula, .groupBy, .top, .step, .limit, .of, .style, .aggregationOrder, .aggregations,
                .stackMode, .histogramMode, .compare, .sparkline, .colourBy, .threshold, .pieStyle, .showTotal,
                .pieLabels, .orientation, .barMode, .categoryBy, .seriesBy, .stateMap, .freshness, .statusSort,
                .tileValues, .mermaid, .bindings, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .statusGrid, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [
                .title, .span, .query, .aggregation, .freshness, .statusSort, .tileValues, .unit, .colourBy,
            ],
            mustForbidEverywhere: [
                .levels, .search, .of, .style, .aggregationOrder, .aggregations, .stackMode, .histogramMode,
                .compare, .sparkline, .threshold, .pieStyle, .showTotal, .pieLabels, .orientation, .barMode,
                .categoryBy, .seriesBy, .mermaid, .bindings, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .histogram, requiresDataSource: true, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [.title, .span, .query, .unit, .histogramMode],
            mustForbidEverywhere: [.formula, .aggregation, .aggregationOrder, .aggregations, .levels, .search]
        ),
        MatrixExpectation(
            type: .boxPlot, requiresDataSource: true, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none,
            expectedNamedQueryFilter: .metricsWithoutAggOrStep,
            mustAllowInDefaultMode: [.title, .span, .query, .whereFilters, .groupBy, .top, .unit],
            mustForbidEverywhere: [.formula, .aggregation, .aggregationOrder, .aggregations, .step, .levels, .search]
        ),
        MatrixExpectation(
            type: .funnel, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .additiveOnly, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [
                .title, .span, .project, .range, .whereFilters, .aggregation, .step, .unit, .steps, .funnelLayout,
            ],
            mustForbidEverywhere: [
                .query, .formula, .metric, .source, .groupBy, .top, .compare, .sparkline, .colourBy, .threshold, .of,
                .levels, .search, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .geoMap, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [
                .title, .span, .query, .aggregation, .mapScope, .regionDimension, .unit, .colourBy,
            ],
            mustForbidEverywhere: [
                .levels, .search, .of, .style, .aggregationOrder, .aggregations, .stackMode, .histogramMode,
                .compare, .sparkline, .threshold, .pieStyle, .showTotal, .pieLabels, .orientation, .barMode,
                .categoryBy, .seriesBy, .freshness, .statusSort, .tileValues, .stateMap, .mermaid, .bindings,
                .markdown,
            ]
        ),
        MatrixExpectation(
            type: .stateTimeline, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .anyCanonical, expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [.title, .span, .query, .aggregation, .stateMap, .unit],
            mustForbidEverywhere: [
                .levels, .search, .of, .aggregationOrder, .aggregations, .markdown, .treemapLabels, .treemapColour,
            ]
        ),
        MatrixExpectation(
            type: .treemap, requiresDataSource: true, supportsFormula: true, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .additiveOnly, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [
                .title, .span, .query, .groupBy, .top, .aggregation, .unit, .treemapLabels, .treemapColour,
            ],
            mustForbidEverywhere: [
                .of, .style, .pieStyle, .showTotal, .pieLabels,
                .orientation, .barMode, .categoryBy, .seriesBy,
                .aggregationOrder, .aggregations, .stackMode, .compare, .compareOffset, .compareDisplay,
                .trendPolarity, .target, .sparkline, .colourBy, .threshold, .annotations,
                .stateMap, .freshness, .statusSort, .tileValues, .columns, .sort,
                .markdown, .mermaid, .bindings,
            ]
        ),
        MatrixExpectation(
            type: .table, requiresDataSource: true, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none,
            expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [
                .title, .span, .project, .range, .step, .whereFilters, .limit, .columns, .sort,
            ],
            mustForbidEverywhere: [
                .query, .formula, .metric, .source, .groupBy, .top, .aggregation, .aggregationOrder,
                .aggregations, .unit, .sparkline, .colourBy, .compare, .compareOffset, .compareDisplay,
                .trendPolarity, .target, .threshold, .of, .style, .treemapLabels, .treemapColour,
                .stateMap, .freshness, .statusSort, .tileValues, .mermaid, .bindings, .markdown,
            ]
        ),
        MatrixExpectation(
            type: .scatter, requiresDataSource: true, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .metricsOnly,
            mustAllowInDefaultMode: [
                .title, .span, .project, .range, .step, .whereFilters,
                .xQuery, .yQuery, .xLabel, .yLabel, .xUnit, .yUnit, .maxPoints,
            ],
            mustForbidEverywhere: [
                .query, .formula, .metric, .source, .aggregation, .groupBy, .top, .unit,
                .compare, .sparkline, .colourBy, .threshold, .of, .search, .levels, .limit,
            ]
        ),
    ]

    internal static let operationalExpectations: [MatrixExpectation] = [
        MatrixExpectation(
            type: .logVolume, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .logsOnly,
            mustAllowInDefaultMode: [.title, .span, .project, .range, .search, .levels, .whereFilters, .step, .limit],
            mustForbidEverywhere: [.formula, .metric, .aggregation, .groupBy, .top, .of, .markdown]
        ),
        MatrixExpectation(
            type: .logStream, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: true,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .logsOnly,
            mustAllowInDefaultMode: [.title, .span, .project, .search, .levels, .whereFilters, .limit],
            mustForbidEverywhere: [.formula, .metric, .range, .step, .aggregation, .groupBy, .top, .markdown]
        ),
        MatrixExpectation(
            type: .alertStatus, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .ruleset],
            mustForbidEverywhere: [.query, .formula, .metric, .source, .states, .limit, .markdown]
        ),
        MatrixExpectation(
            type: .alertList, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .ruleset, .states, .limit],
            mustForbidEverywhere: [.query, .formula, .metric, .source, .status, .markdown]
        ),
        MatrixExpectation(
            type: .issueList, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .project, .status, .level, .orderBy, .service, .search, .limit],
            mustForbidEverywhere: [.query, .formula, .metric, .source, .ruleset, .states, .markdown]
        ),
        MatrixExpectation(
            type: .transactions, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [
                .title, .span, .project, .range, .service, .operation, .name,
                .minimumDurationMilliseconds, .limit,
            ],
            mustForbidEverywhere: [.query, .formula, .metric, .source, .ruleset, .markdown]
        ),
        MatrixExpectation(
            type: .serviceGraph, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .project, .range, .limit],
            mustForbidEverywhere: [
                .query, .formula, .metric, .source, .whereFilters, .groupBy, .top, .aggregation,
                .aggregationOrder, .aggregations, .step, .unit, .compare, .sparkline, .colourBy,
                .threshold, .of, .stateMap, .ruleset, .states, .levels, .search, .status, .level, .orderBy,
                .service, .operation, .name, .minimumDurationMilliseconds, .release, .environment, .markdown,
                .mermaid, .bindings,
            ]
        ),
        MatrixExpectation(
            type: .sessionHealth, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .project, .range, .release, .environment],
            mustForbidEverywhere: [.query, .formula, .metric, .source, .ruleset, .markdown]
        ),
        MatrixExpectation(
            type: .diagram, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .project, .range, .mermaid, .bindings, .whereFilters, .step],
            mustForbidEverywhere: [
                .query, .formula, .metric, .source, .unit, .colourBy, .stateMap, .freshness, .statusSort,
                .tileValues, .mapScope, .regionDimension, .markdown, .of,
            ]
        ),
        MatrixExpectation(
            type: .note, requiresDataSource: false, supportsFormula: false, supportsInlineLogs: false,
            supportsAggOrder: false, expectedAggregationPolicy: .none, expectedNamedQueryFilter: .any,
            mustAllowInDefaultMode: [.title, .span, .markdown],
            mustForbidEverywhere: [.query, .formula, .metric, .source, .project, .range, .ruleset]
        ),
    ]
}
