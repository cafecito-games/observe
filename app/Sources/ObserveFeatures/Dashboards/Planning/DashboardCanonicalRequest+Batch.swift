// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical leaf query operand inside a ``CanonicalMetricBatchRequest``.
///
/// Stores filters, levels, and dimensions in sorted canonical arrays so dictionary ordering never
/// affects equality, deduplication, or cache keys.
public struct CanonicalBatchMetricQuery: Sendable, Hashable {
    public let name: String
    public let source: DashboardQuerySource
    public let project: String?
    public let metric: String?
    public let search: String?
    public let levels: [LogLevel]
    public let whereFilters: [DashboardCanonicalFilter]
    public let groupBy: [String]
    public let aggregation: MetricAggregation?

    public init(
        name: String,
        source: DashboardQuerySource = .metrics,
        project: String? = nil,
        metric: String? = nil,
        search: String? = nil,
        levels: [LogLevel] = [],
        whereFilters: [DashboardCanonicalFilter] = [],
        groupBy: [String] = [],
        aggregation: MetricAggregation? = nil
    ) {
        self.name = name
        self.source = source
        self.project = project
        self.metric = metric
        self.search = search
        self.levels = Array(Set(levels)).sorted()
        self.whereFilters = whereFilters.sorted()
        self.groupBy = Array(Set(groupBy)).sorted()
        self.aggregation = source == .metrics ? aggregation : nil
    }

    /// ObserveKit ``BatchMetricQuery`` ready for `POST /v1/metrics/batch`.
    public var batchMetricQuery: BatchMetricQuery {
        BatchMetricQuery(
            name: name,
            source: source,
            project: project,
            metric: metric,
            search: search,
            levels: levels,
            whereFilters: DashboardCanonicalFilter.dictionary(from: whereFilters),
            groupBy: groupBy,
            aggregation: aggregation
        )
    }
}

/// Canonical formula item inside a ``CanonicalMetricBatchRequest``.
public struct CanonicalBatchMetricFormula: Sendable, Hashable {
    public let name: String
    public let expression: String
    public let output: BatchMetricOutput
    public let aggregation: MetricAggregation?
    public let aggregationOrder: DashboardAggregationOrder?
    public let top: Int?
    public let compare: DashboardCompareMode?

    public init(
        name: String,
        expression: String,
        output: BatchMetricOutput = .series,
        aggregation: MetricAggregation? = nil,
        aggregationOrder: DashboardAggregationOrder? = nil,
        top: Int? = nil,
        compare: DashboardCompareMode? = nil
    ) {
        self.name = name
        self.expression = expression
        self.output = output
        self.aggregation = aggregation
        self.aggregationOrder = output == .scalar ? aggregationOrder : nil
        self.top = top.flatMap { $0 > 0 ? $0 : nil }
        self.compare = output == .scalar ? compare : nil
    }

    /// ObserveKit ``BatchMetricFormula`` ready for `POST /v1/metrics/batch`.
    public var batchMetricFormula: BatchMetricFormula {
        BatchMetricFormula(
            name: name,
            expression: expression,
            output: output,
            aggregation: aggregation,
            aggregationOrder: aggregationOrder,
            top: top,
            compare: compare
        )
    }
}

/// Canonical request identity for `POST /v1/metrics/batch`.
public struct CanonicalMetricBatchRequest: Sendable, Hashable {
    public let window: DashboardAbsoluteWindow
    public let step: TimeInterval
    public let queries: [CanonicalBatchMetricQuery]
    public let formulas: [CanonicalBatchMetricFormula]
    public let includeQueries: Bool

    public init(
        window: DashboardAbsoluteWindow,
        step: TimeInterval,
        queries: [CanonicalBatchMetricQuery],
        formulas: [CanonicalBatchMetricFormula],
        includeQueries: Bool = false
    ) {
        self.window = window
        self.step = step == 0 ? 0 : step
        self.queries = queries
        self.formulas = formulas
        self.includeQueries = includeQueries
    }

    /// ObserveKit ``BatchMetricsRequest`` ready for `MetricService.fetchBatchMetrics(_:)`.
    public var batchMetricsRequest: BatchMetricsRequest {
        BatchMetricsRequest(
            timeRange: window.timeRange,
            step: step,
            queries: queries.map(\.batchMetricQuery),
            formulas: formulas.map(\.batchMetricFormula),
            includeQueries: includeQueries
        )
    }

    /// Returns a batch request with identical parameters over a window shifted by `offset` seconds.
    public func shiftedRequest(by offset: TimeInterval) -> CanonicalMetricBatchRequest {
        CanonicalMetricBatchRequest(
            window: window.shifted(by: offset),
            step: step,
            queries: queries,
            formulas: formulas,
            includeQueries: includeQueries
        )
    }

    /// Returns a batch request with identical operands, formulas, and step over a window shifted backward by `offset`.
    public func shiftedBack(by offset: TimeInterval) -> CanonicalMetricBatchRequest {
        CanonicalMetricBatchRequest(
            window: window.shiftedBack(by: offset),
            step: step,
            queries: queries,
            formulas: formulas,
            includeQueries: includeQueries
        )
    }
}

/// Widget-scoped semantic formula specification independent of sibling coalescing.
internal struct FormulaOutputSemanticSpec: Sendable, Hashable {
    let expression: String
    let output: BatchMetricOutput
    let aggregation: MetricAggregation?
    let aggregationOrder: DashboardAggregationOrder?
    let top: Int?
    let compare: DashboardCompareMode?
}

/// Helper named-formula definition referenced transitively by a formula widget.
internal struct FormulaHelperDefinition: Sendable, Hashable {
    let name: String
    let expression: String
}

/// Semantic identity of one formula-backed widget independent of unrelated siblings coalesced into
/// the same ``CanonicalMetricBatchRequest``.
internal struct FormulaWidgetSemanticIdentity: Sendable, Hashable {
    let leafQueries: [CanonicalBatchMetricQuery]
    let helperFormulas: [FormulaHelperDefinition]
    let primarySpec: FormulaOutputSemanticSpec
    let sparklineSpec: FormulaOutputSemanticSpec?
    let step: TimeInterval
}

/// Identifies the evaluated formula result(s) inside a ``CanonicalMetricBatchRequest`` that feed
/// one formula-backed widget, alongside its resolved display metadata.
public struct DashboardFormulaTarget: Sendable, Hashable {
    /// Name of the primary ``BatchMetricFormula`` inside the enclosing batch request.
    public let primaryFormulaName: String
    /// Optional name of the secondary `.series` ``BatchMetricFormula`` used for `stat` sparklines.
    public let sparklineFormulaName: String?
    /// Optional name of the baseline `.scalar` ``BatchMetricFormula`` inside a shifted comparison batch.
    public let comparisonFormulaName: String?
    /// Optional name of the shifted historical `.series` ``BatchMetricFormula`` inside `previousWindowRequest`.
    public let baselineFormulaName: String?
    /// Effective aggregation for presentation metadata, unit defaults, and multi-series reduction.
    public let effectiveAggregation: MetricAggregation
    /// Ordered grouping dimensions inherited from the formula's grouped leaf queries.
    public let groupedDimensions: [String]
    /// Optional top-N limit configured on the widget.
    public let top: Int?
    /// Widget-scoped semantic identity used for stale-while-refresh cache stability across coalescing.
    internal let semanticIdentity: FormulaWidgetSemanticIdentity?

    public init(
        primaryFormulaName: String,
        sparklineFormulaName: String? = nil,
        comparisonFormulaName: String? = nil,
        baselineFormulaName: String? = nil,
        effectiveAggregation: MetricAggregation = .avg,
        groupedDimensions: [String] = [],
        top: Int? = nil
    ) {
        self.primaryFormulaName = primaryFormulaName
        self.sparklineFormulaName = sparklineFormulaName
        self.comparisonFormulaName = comparisonFormulaName
        self.baselineFormulaName = baselineFormulaName
        self.effectiveAggregation = effectiveAggregation
        self.groupedDimensions = groupedDimensions
        self.top = top.flatMap { $0 > 0 ? $0 : nil }
        self.semanticIdentity = nil
    }

    internal init(
        primaryFormulaName: String,
        sparklineFormulaName: String?,
        comparisonFormulaName: String? = nil,
        baselineFormulaName: String? = nil,
        effectiveAggregation: MetricAggregation,
        groupedDimensions: [String],
        top: Int?,
        semanticIdentity: FormulaWidgetSemanticIdentity?
    ) {
        self.primaryFormulaName = primaryFormulaName
        self.sparklineFormulaName = sparklineFormulaName
        self.comparisonFormulaName = comparisonFormulaName
        self.baselineFormulaName = baselineFormulaName
        self.effectiveAggregation = effectiveAggregation
        self.groupedDimensions = groupedDimensions
        self.top = top.flatMap { $0 > 0 ? $0 : nil }
        self.semanticIdentity = semanticIdentity
    }

    internal func remapping(
        primaryFormulaName: String,
        sparklineFormulaName: String?
    ) -> DashboardFormulaTarget {
        DashboardFormulaTarget(
            primaryFormulaName: primaryFormulaName,
            sparklineFormulaName: sparklineFormulaName,
            comparisonFormulaName: comparisonFormulaName,
            baselineFormulaName: baselineFormulaName,
            effectiveAggregation: effectiveAggregation,
            groupedDimensions: groupedDimensions,
            top: top,
            semanticIdentity: semanticIdentity
        )
    }

    internal func remappingBaseline(
        baselineFormulaName: String?
    ) -> DashboardFormulaTarget {
        DashboardFormulaTarget(
            primaryFormulaName: primaryFormulaName,
            sparklineFormulaName: sparklineFormulaName,
            comparisonFormulaName: comparisonFormulaName,
            baselineFormulaName: baselineFormulaName,
            effectiveAggregation: effectiveAggregation,
            groupedDimensions: groupedDimensions,
            top: top,
            semanticIdentity: semanticIdentity
        )
    }
}
