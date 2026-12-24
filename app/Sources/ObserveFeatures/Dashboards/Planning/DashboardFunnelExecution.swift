// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Ordered stage target metadata inside a compiled ``DashboardFunnelTarget``.
public struct DashboardFunnelStageTarget: Sendable, Hashable {
    public let stageID: String
    public let label: String
    public let formulaName: String
    public let effectiveAggregation: MetricAggregation
    public let sourceQueryName: String?
    public let metricName: String?

    public init(
        stageID: String,
        label: String,
        formulaName: String,
        effectiveAggregation: MetricAggregation,
        sourceQueryName: String? = nil,
        metricName: String? = nil
    ) {
        self.stageID = stageID
        self.label = label
        self.formulaName = formulaName
        self.effectiveAggregation = effectiveAggregation
        self.sourceQueryName = sourceQueryName
        self.metricName = metricName
    }
}

/// Ordered stage semantic specification contributing to ``FunnelWidgetSemanticIdentity``.
internal struct FunnelStageSemanticSpec: Sendable, Hashable {
    let stageID: String
    let label: String
    let expression: String
    let effectiveAggregation: MetricAggregation
}

/// Window-invariant semantic identity of a compiled `funnel` widget for cache invalidation.
internal struct FunnelWidgetSemanticIdentity: Sendable, Hashable {
    let leafQueries: [CanonicalBatchMetricQuery]
    let helperFormulas: [FormulaHelperDefinition]
    let stages: [FunnelStageSemanticSpec]
    let step: TimeInterval
    let unit: String?
    let layout: DashboardFunnelLayout
}

/// Identifies the ordered stage formula results and presentation metadata for a `funnel` widget.
public struct DashboardFunnelTarget: Sendable, Hashable {
    public let stages: [DashboardFunnelStageTarget]
    public let unit: String?
    public let layout: DashboardFunnelLayout
    internal let semanticIdentity: FunnelWidgetSemanticIdentity?

    public init(
        stages: [DashboardFunnelStageTarget],
        unit: String? = nil,
        layout: DashboardFunnelLayout = .vertical
    ) {
        self.stages = stages
        self.unit = unit
        self.layout = layout
        self.semanticIdentity = nil
    }

    internal init(
        stages: [DashboardFunnelStageTarget],
        unit: String?,
        layout: DashboardFunnelLayout,
        semanticIdentity: FunnelWidgetSemanticIdentity?
    ) {
        self.stages = stages
        self.unit = unit
        self.layout = layout
        self.semanticIdentity = semanticIdentity
    }
}
