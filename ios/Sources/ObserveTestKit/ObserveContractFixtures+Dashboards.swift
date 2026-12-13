// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveContractFixtures {
    /// Complete list of committed dashboard contract fixture basenames under `DashboardFixtures/`.
    public static let dashboardFixtureNames: [String] = [
        "box_plot_empty",
        "box_plot_error",
        "box_plot_success",
        "formula_conformance_v1",
        "list_empty",
        "list_populated",
        "mermaid_conformance_v1",
        "record_complete_v1",
        "record_funnel_v1",
        "record_identity_mismatch",
        "record_malformed_known_field",
        "record_pie_donut_v1",
        "record_stacked_area_percent",
        "record_stat_target_trend_v1",
        "record_state_timeline_v1",
        "record_status_grid_v1",
        "record_table",
        "record_geo_map_v1",
        "record_unknown_fields",
        "record_unknown_widget",
        "valid_diagram_sequence_bound.golden",
        "valid_diagram_sequence_static.golden",
        "valid_diagram_state_bound.golden",
        "valid_diagram_state_static.golden",
    ]

    /// Shared Go/iOS `box_plot` contract fixture mappings kept byte-identical to
    /// `sdk/go/client/testdata/box_plot/{success,empty,error}.json`.
    public static let boxPlotFixtureFileMappings: [(bundledName: String, goFileName: String)] = [
        ("box_plot_success", "success.json"),
        ("box_plot_empty", "empty.json"),
        ("box_plot_error", "error.json"),
    ]

    /// Loads raw JSON bytes for the shared Go/Swift dashboard formula conformance corpus.
    public static func rawFormulaConformanceData() throws -> Data {
        try rawDashboardData(named: "formula_conformance_v1")
    }

    /// Loads raw JSON bytes for the shared Go/Swift dashboard Mermaid conformance corpus.
    public static func rawMermaidConformanceData() throws -> Data {
        try rawDashboardData(named: "mermaid_conformance_v1")
    }

    /// Loads raw JSON bytes for a committed dashboard fixture under `DashboardFixtures/`.
    public static func rawDashboardData(named name: String, extension ext: String = "json") throws -> Data {
        guard
            let url = Bundle.module.url(
                forResource: name,
                withExtension: ext,
                subdirectory: "DashboardFixtures"
            )
        else {
            throw ContractFixtureError.missingResource(name: "DashboardFixtures/\(name)", variant: .populated)
        }
        return try Data(contentsOf: url)
    }

    /// Populated `GET /v1/dashboards` summary list fixture.
    public static func populatedDashboardSummaries() throws -> [DashboardSummary] {
        try ObserveWireDecoder.decodeDashboardSummaries(
            from: rawDashboardData(named: "list_populated")
        )
    }

    /// Empty `GET /v1/dashboards` summary list fixture.
    public static func emptyDashboardSummaries() throws -> [DashboardSummary] {
        try ObserveWireDecoder.decodeDashboardSummaries(
            from: rawDashboardData(named: "list_empty")
        )
    }

    /// Complete version-1 `GET /v1/dashboards/{name}` record exercising all 17 widget types.
    public static func populatedDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_complete_v1")
        )
    }

    /// Shared `GET /v1/metrics/distribution` success fixture with skewed, zero-quartile, and singleton groups.
    public static func boxPlotSuccessDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawDashboardData(named: "box_plot_success")
        )
    }

    /// Shared `GET /v1/metrics/distribution` empty-window fixture (`series: []`).
    public static func boxPlotEmptyDistributionResult() throws -> MetricDistributionResult {
        try ObserveWireDecoder.decodeMetricDistributionResult(
            from: rawDashboardData(named: "box_plot_empty")
        )
    }

    /// Shared `GET /v1/metrics/distribution` 400 Problem Details error fixture bytes.
    public static func rawBoxPlotErrorData() throws -> Data {
        try rawDashboardData(named: "box_plot_error")
    }

    /// Version-1 `GET /v1/dashboards/{name}` record exercising extended `stat` target progress
    /// and historical trend comparison fields alongside a legacy `stat` widget.
    public static func dashboardRecordWithStatTargetAndTrends() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_stat_target_trend_v1")
        )
    }
    /// Forward-compatible dashboard record containing additive unknown fields across nested objects.
    public static func dashboardRecordWithUnknownFields() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_unknown_fields")
        )
    }

    /// Forward-compatible dashboard record containing an unrecognized future widget type beside known siblings.
    public static func dashboardRecordWithUnknownWidgetType() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_unknown_widget")
        )
    }

    /// Dashboard record exercising `stacked_area` with `stack_mode: "percent"`, `"absolute"`, and omitted.
    public static func dashboardRecordWithNormalizedStackedArea() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_stacked_area_percent")
        )
    }

    /// Dashboard record exercising `type: pie` with donut, `show_total`, `pie_labels`, and `top` options.
    public static func pieDonutDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_pie_donut_v1")
        )
    }

    /// Dashboard record exercising `type: state_timeline` with exact codes and half-open `[min, max)` ranges.
    public static func stateTimelineDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_state_timeline_v1")
        )
    }

    /// Dashboard record exercising `type: status_grid` with `freshness`, `status_sort`, `tile_values`, and `top`.
    public static func statusGridDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_status_grid_v1")
        )
    }

    /// Dashboard record exercising a multi-column `table` widget with shuffled `group_by`,
    /// formulas, sparklines, and thresholds.
    public static func dashboardRecordWithTable() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_table")
        )
    }

    /// Dashboard record exercising `type: treemap` with multi-level `group_by`, `top`,
    /// `treemap_labels`, and `treemap_colour`.
    public static func treemapDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_treemap_v1")
        )
    }

    /// Dashboard record exercising `type: calendar_heatmap` with `time_zone`, `week_start`, and `colour_scale`.
    public static func calendarHeatmapDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_calendar_heatmap_v1")
        )
    }

    /// Dashboard record exercising `type: funnel` with ordered query and formula stages and layout modes.
    public static func funnelDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_funnel_v1")
        )
    }

    /// Dashboard record exercising `type: geo_map` with `map_scope`, `region_dimension`, `colour_by`, and `top`.
    public static func geoMapDashboardRecord() throws -> DashboardRecord {
        try ObserveWireDecoder.decodeDashboardRecord(
            from: rawDashboardData(named: "record_geo_map_v1")
        )
    }
}
