// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveTestKit

@testable import ObserveFeatures

/// Shared builders for box plot presentation, planning, store, and editor tests.
internal enum DashboardBoxPlotTestSupport {
    static let baseNow = Date(timeIntervalSince1970: 1_765_200_000)

    static let roundTripImportYAML = """
        version: 1
        dashboard: release-spread
        title: Release Latency Spread
        project: checkout-api
        range: 6h
        variables:
          - name: env
            values: [prod, staging]
            default: prod
        queries:
          latency_raw:
            metric: api.latency
            where:
              env: $env
            group_by: [release]
            top: 5
        sections:
          - id: latency
            title: Latency
            rows:
              - height: medium
                widgets:
                  - type: box_plot
                    title: Named Query Spread
                    span: 6
                    project: checkout-api
                    range: 1h
                    query: latency_raw
                    unit: ms
                  - type: box_plot
                    title: Inline Release Spread
                    span: 6
                    metric: api.latency
                    where:
                      env: $env
                    group_by: [release]
                    top: 8
                    unit: ms
                    future_whiskers: observed
        """

    static func position(_ widgetIndex: Int) -> DashboardWidgetPosition {
        DashboardWidgetPosition(sectionID: "s1", rowIndex: 0, widgetIndex: widgetIndex)
    }

    static func makeBoxPlotWidget(
        index: Int = 0,
        project: String? = nil,
        whereFilters: [String: String] = [:],
        groupBy: [String] = [],
        top: Int? = nil,
        unit: String? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: position(index),
            kind: .known(.boxPlot),
            title: "Latency spread",
            project: project,
            metric: "api.latency",
            whereFilters: whereFilters,
            groupBy: groupBy,
            top: top,
            unit: unit
        )
    }

    static func makeHistogramWidget(
        index: Int = 1,
        groupBy: [String] = [],
        top: Int? = nil
    ) -> DashboardWidget {
        DashboardWidget(
            position: position(index),
            kind: .known(.histogram),
            title: "Latency histogram",
            metric: "api.latency",
            groupBy: groupBy,
            top: top
        )
    }

    static func makeDocument(
        dashboard: String = "box-plot-test",
        project: String? = nil,
        range: String = "1h",
        variables: [DashboardVariable] = [],
        queries: [String: DashboardNamedQuery] = [:],
        widgets: [DashboardWidget]
    ) -> DashboardDocument {
        DashboardDocument(
            dashboard: dashboard,
            title: "Box Plot Test",
            project: project,
            range: range,
            variables: variables,
            queries: queries,
            sections: [
                DashboardSection(
                    id: "s1",
                    title: "Latency",
                    rows: [DashboardRow(height: .medium, widgets: widgets)]
                )
            ]
        )
    }

    static func makeSeries(
        release: String,
        count: Int64,
        min: Double,
        max: Double,
        p25: Double? = nil,
        p50: Double? = nil,
        p75: Double? = nil,
        unit: String? = "millisecond",
        relativeAccuracy: Double = 0.01
    ) -> MetricDistributionSeries {
        let buckets = count >= 1 ? [MetricDistributionBucket(lower: min, upper: max, count: count)] : []
        return MetricDistributionSeries(
            type: .distribution,
            unit: unit,
            labels: ["release": release],
            count: count,
            min: min,
            max: max,
            relativeAccuracy: relativeAccuracy,
            buckets: buckets,
            p25: p25,
            p50: p50,
            p75: p75
        )
    }

    static func makeDistributionResult(series: [MetricDistributionSeries]) -> MetricDistributionResult {
        MetricDistributionResult(
            name: "api.latency",
            from: baseNow.addingTimeInterval(-60),
            to: baseNow,
            series: series
        )
    }

    @MainActor
    static func makeRenderContext(
        widget: DashboardWidget,
        document: DashboardDocument,
        plan: DashboardQueryPlan?
    ) -> DashboardWidgetRenderContext {
        DashboardWidgetRenderContext(
            widget: widget,
            position: widget.position,
            rowHeight: .medium,
            columnSpan: 12,
            widthMode: .regular,
            presentationMode: .viewer,
            document: document,
            plan: plan,
            widgetPlan: plan?.widgetPlan(at: widget.position),
            data: nil,
            isRefreshing: false,
            lastSucceededAt: nil,
            effectiveTimeRange: .last1Hour,
            resolvedWindow: nil,
            issueSparkline: { _ in nil },
            navigation: DashboardNavigationActions(openMetricsQuery: { _ in }),
            now: { baseNow }
        )
    }

    static func makeWriteOutcome(name: String, revision: Int64, dryRun: Bool) -> DashboardSubmissionOutcome {
        DashboardSubmissionOutcome(
            name: name,
            revision: revision,
            isDryRun: dryRun,
            createdAt: baseNow,
            updatedAt: baseNow,
            updatedBy: "operator",
            diff: DashboardDiff()
        )
    }

    @MainActor
    static func makeStoredRecord(
        from session: DashboardEditSession,
        revision: Int64,
        updatedBy: String
    ) throws -> DashboardRecord {
        let json = try session.compile().canonicalJSON
        let document = try DashboardDecoder.decodeDocument(from: json)
        return DashboardRecord(
            name: session.dashboardName,
            revision: revision,
            createdAt: baseNow,
            updatedAt: baseNow,
            updatedBy: updatedBy,
            document: document
        )
    }

    static func makeSummary(from record: DashboardRecord) -> DashboardSummary {
        DashboardSummary(
            name: record.name,
            title: record.document.title,
            project: record.document.project,
            revision: record.revision,
            updatedAt: record.updatedAt,
            updatedBy: record.updatedBy,
            widgetCount: record.document.widgetCount
        )
    }
}
