// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

@testable import ObserveFeatures

/// Input specification for one deterministic diagram overlay reading.
internal struct ShowcaseDiagramReadingSpec: Sendable {
    let index: Int
    let target: String
    let label: String?
    let queryName: String
    let value: Double
    let formatted: String
    let unit: String
    let severity: ObserveSeverity

    init(
        index: Int,
        target: String,
        label: String? = nil,
        queryName: String,
        value: Double,
        formatted: String,
        unit: String,
        severity: ObserveSeverity
    ) {
        self.index = index
        self.target = target
        self.label = label
        self.queryName = queryName
        self.value = value
        self.formatted = formatted
        self.unit = unit
        self.severity = severity
    }
}

/// Input specification for one deterministic box-plot latency distribution series.
internal struct ShowcaseBoxPlotSpec: Sendable {
    let route: String
    let minimum: Double
    let p25: Double
    let p50: Double
    let p75: Double
    let maximum: Double
    let count: Int64
}

/// Deterministic telemetry data helpers shared across all seven showcase boards.
///
/// All timestamps anchor to ``referenceNow`` (`2026-12-10T18:00:00Z`) so charts, relative times,
/// annotations, and 90-day calendars render identically on every machine and run.
internal enum ShowcaseTelemetryFactory {
    /// Fixed UTC anchor: 2026-12-10T18:00:00Z.
    static let referenceNow = Date(timeIntervalSince1970: 1_796_925_600)
    static let oneHourStart = referenceNow.addingTimeInterval(-3_600)
    static let oneHourWindow = DashboardAbsoluteWindow(from: oneHourStart, to: referenceNow)

    private struct DistributionBinSpec {
        let lower: Double
        let upper: Double
        let count: Int64
    }

    static func position(_ sectionID: String, row: Int, widget: Int) -> DashboardWidgetPosition {
        DashboardWidgetPosition(sectionID: sectionID, rowIndex: row, widgetIndex: widget)
    }

    static func makeSeries(
        name: String,
        type: MetricType = .gauge,
        unit: String? = nil,
        labels: [String: String] = [:],
        aggregation: MetricAggregation = .avg,
        values: [Double],
        windowStart: Date = oneHourStart,
        stepSeconds: TimeInterval = 180
    ) -> MetricSeries {
        let points = values.enumerated().map { index, value in
            MetricPoint(
                timestamp: windowStart.addingTimeInterval(Double(index) * stepSeconds),
                values: [aggregation.rawValue: value],
                count: 24
            )
        }
        let summaryValue = summaryAggregate(values: values, aggregation: aggregation)
        return MetricSeries(
            name: name,
            type: type,
            unit: unit,
            labels: labels,
            points: points,
            summary: summaryValue.map { [aggregation.rawValue: $0] } ?? [:]
        )
    }

    static func makeScalarSeries(
        name: String,
        type: MetricType = .gauge,
        unit: String? = nil,
        labels: [String: String] = [:],
        aggregation: MetricAggregation = .avg,
        value: Double,
        timestamp: Date = referenceNow
    ) -> MetricSeries {
        MetricSeries(
            name: name,
            type: type,
            unit: unit,
            labels: labels,
            points: [MetricPoint(timestamp: timestamp, values: [aggregation.rawValue: value], count: 40)],
            summary: [aggregation.rawValue: value]
        )
    }

    static func makeMetricResult(
        name: String,
        from: Date = oneHourStart,
        to: Date = referenceNow,
        step: TimeInterval = 180,
        series: [MetricSeries]
    ) -> MetricQueryResult {
        MetricQueryResult(name: name, from: from, to: to, step: step, series: series)
    }

    static func makeLatencyAnnotations() -> [DashboardAnnotationRuntimeResult] {
        [makeDeployAnnotation(), makeIncidentAnnotation()]
    }

    static func makeDiagramReading(_ spec: ShowcaseDiagramReadingSpec) -> DashboardDiagramBindingReading {
        let request = DashboardRequestKey.metric(
            CanonicalMetricRequest(
                project: "observe-prod",
                name: spec.queryName,
                window: oneHourWindow,
                step: 60,
                aggregations: [.avg],
                whereFilters: [],
                groupBy: [],
                top: nil
            )
        )
        return DashboardDiagramBindingReading(
            bindingIndex: spec.index,
            target: spec.target,
            label: spec.label,
            queryName: spec.queryName,
            unit: spec.unit,
            status: .value(
                spec.value,
                formatted: spec.formatted,
                severity: spec.severity,
                isStale: false,
                lastSucceededAt: referenceNow
            ),
            primaryRequest: request,
            resolvedProject: "observe-prod",
            resolvedWindow: oneHourWindow,
            resolvedStep: 60,
            aggregation: .avg
        )
    }

    static func makeCheckoutLatencyDistributionSeries(
        labels: [String: String] = [:],
        scaleFactor: Double = 1.0,
        offsetMilliseconds: Double = 0.0
    ) -> MetricDistributionSeries {
        let bins: [DistributionBinSpec] = [
            DistributionBinSpec(lower: 8, upper: 16, count: 42),
            DistributionBinSpec(lower: 16, upper: 26, count: 118),
            DistributionBinSpec(lower: 26, upper: 40, count: 264),
            DistributionBinSpec(lower: 40, upper: 58, count: 392),
            DistributionBinSpec(lower: 58, upper: 82, count: 316),
            DistributionBinSpec(lower: 82, upper: 115, count: 204),
            DistributionBinSpec(lower: 115, upper: 160, count: 128),
            DistributionBinSpec(lower: 160, upper: 220, count: 72),
            DistributionBinSpec(lower: 220, upper: 310, count: 38),
            DistributionBinSpec(lower: 310, upper: 440, count: 18),
            DistributionBinSpec(lower: 440, upper: 620, count: 8),
        ]
        let buckets = bins.map { bin in
            MetricDistributionBucket(
                lower: bin.lower * scaleFactor + offsetMilliseconds,
                upper: bin.upper * scaleFactor + offsetMilliseconds,
                count: bin.count
            )
        }
        let total = buckets.reduce(Int64(0)) { $0 + $1.count }
        return MetricDistributionSeries(
            type: .distribution,
            unit: "ms",
            labels: labels,
            count: total,
            min: buckets.first?.lower ?? 8,
            max: buckets.last?.upper ?? 620,
            relativeAccuracy: 0.01,
            buckets: buckets,
            p25: 38 * scaleFactor + offsetMilliseconds,
            p50: 64 * scaleFactor + offsetMilliseconds,
            p75: 108 * scaleFactor + offsetMilliseconds
        )
    }
}

extension ShowcaseTelemetryFactory {
    static func makeBoxPlotDistributionSeries(_ spec: ShowcaseBoxPlotSpec) -> MetricDistributionSeries {
        let quarter = spec.count / 4
        let remainder = spec.count - quarter * 3
        let buckets = [
            MetricDistributionBucket(lower: spec.minimum, upper: spec.p25, count: quarter),
            MetricDistributionBucket(lower: spec.p25, upper: spec.p50, count: quarter),
            MetricDistributionBucket(lower: spec.p50, upper: spec.p75, count: quarter),
            MetricDistributionBucket(lower: spec.p75, upper: spec.maximum, count: remainder),
        ]
        return MetricDistributionSeries(
            type: .distribution,
            unit: "ms",
            labels: ["route": spec.route],
            count: spec.count,
            min: spec.minimum,
            max: spec.maximum,
            relativeAccuracy: 0.01,
            buckets: buckets,
            p25: spec.p25,
            p50: spec.p50,
            p75: spec.p75
        )
    }

    static func makeGlobalLatencyGeoResult() -> MetricQueryResult {
        let countryLatencies: [(String, Double)] = [
            ("US", 72), ("CA", 78), ("MX", 96), ("BR", 138), ("AR", 158), ("CL", 146),
            ("GB", 62), ("IE", 65), ("FR", 68), ("DE", 58), ("NL", 55), ("ES", 82),
            ("IT", 86), ("SE", 74), ("NO", 76), ("PL", 84), ("CH", 64), ("PT", 88),
            ("JP", 88), ("KR", 92), ("AU", 118), ("NZ", 128), ("IN", 132), ("SG", 94),
            ("ZA", 168), ("AE", 112), ("TR", 104), ("ID", 136),
        ]
        let series = countryLatencies.map { code, latency in
            makeScalarSeries(
                name: "edge.request.duration",
                type: .distribution,
                unit: "ms",
                labels: ["country": code],
                aggregation: .p95,
                value: latency
            )
        }
        return makeMetricResult(name: "edge.request.duration", series: series)
    }

    private static func makeDeployAnnotation() -> DashboardAnnotationRuntimeResult {
        let deployRequest = CanonicalLogRequest(
            project: "observe-prod",
            window: oneHourWindow,
            search: "deploy",
            levels: [],
            service: nil,
            serverID: nil,
            environment: nil,
            release: nil,
            traceID: nil,
            attributes: [],
            limit: 50
        )
        let execution = DashboardAnnotationExecution(
            queryName: "deploys",
            kind: .deployment,
            label: "Deploys",
            request: deployRequest
        )
        let record = LogRecord(
            recordID: 101,
            timestamp: oneHourStart.addingTimeInterval(1_140),
            projectID: "observe-prod",
            level: .info,
            service: "checkout-api",
            environment: "prod",
            release: "v4.18.2",
            body: "Deployed checkout-api v4.18.2 to us-east and eu-west"
        )
        return DashboardAnnotationRuntimeResult(
            execution: execution,
            state: .loaded(LogPage(logs: [record], hasMore: false))
        )
    }

    private static func makeIncidentAnnotation() -> DashboardAnnotationRuntimeResult {
        let incidentRequest = CanonicalLogRequest(
            project: "observe-prod",
            window: oneHourWindow,
            search: "incident",
            levels: [.error],
            service: nil,
            serverID: nil,
            environment: nil,
            release: nil,
            traceID: nil,
            attributes: [],
            limit: 50
        )
        let execution = DashboardAnnotationExecution(
            queryName: "incidents",
            kind: .incident,
            label: "Incidents",
            request: incidentRequest
        )
        let record = LogRecord(
            recordID: 102,
            timestamp: oneHourStart.addingTimeInterval(2_460),
            projectID: "observe-prod",
            level: .error,
            service: "payments",
            environment: "prod",
            body: "Stripe gateway retry spike mitigated",
            attributes: ["title": .string("Stripe retry burst")]
        )
        return DashboardAnnotationRuntimeResult(
            execution: execution,
            state: .loaded(LogPage(logs: [record], hasMore: false))
        )
    }

    private static func summaryAggregate(values: [Double], aggregation: MetricAggregation) -> Double? {
        guard !values.isEmpty else {
            return nil
        }
        switch aggregation {
        case .sum, .count:
            return values.reduce(0, +)
        case .min:
            return values.min()
        case .max:
            return values.max()
        case .last:
            return values.last
        case .avg, .rate, .p50, .p90, .p95, .p99:
            return values.reduce(0, +) / Double(values.count)
        }
    }
}
