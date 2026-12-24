// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Evaluated scalar result for one ordered stage inside a `funnel` widget.
public struct DashboardFunnelStageResult: Sendable, Equatable {
    public let stageID: String
    public let label: String
    public let formulaName: String
    public let effectiveAggregation: MetricAggregation
    public let sourceQueryName: String?
    public let metricName: String?
    public let formulaResult: BatchFormulaResult?

    public init(
        stageID: String,
        label: String,
        formulaName: String,
        effectiveAggregation: MetricAggregation,
        sourceQueryName: String? = nil,
        metricName: String? = nil,
        formulaResult: BatchFormulaResult?
    ) {
        self.stageID = stageID
        self.label = label
        self.formulaName = formulaName
        self.effectiveAggregation = effectiveAggregation
        self.sourceQueryName = sourceQueryName
        self.metricName = metricName
        self.formulaResult = formulaResult
    }
}

/// Evaluated conversion funnel payload projected atomically from a ``BatchMetricsResult``.
public struct DashboardFunnelWidgetData: Sendable, Equatable {
    public let from: Date
    public let to: Date
    public let step: TimeInterval
    public let unit: String?
    public let layout: DashboardFunnelLayout
    public let stages: [DashboardFunnelStageResult]

    public var windowDuration: TimeInterval {
        to.timeIntervalSince(from)
    }

    /// Reports whether every stage returned well-formed single-series non-negative finite telemetry (or a gap).
    public var hasValidRuntimeTelemetry: Bool {
        guard stages.count >= 2 else {
            return false
        }
        return stages.allSatisfy { stage in
            guard let formulaResult = stage.formulaResult else {
                return false
            }
            guard formulaResult.series.count <= 1 else {
                return false
            }
            guard let singleSeries = formulaResult.series.first, let number = singleSeries.value else {
                return true
            }
            return number.isFinite && number >= 0
        }
    }

    public init(
        from: Date,
        to: Date,
        step: TimeInterval,
        unit: String? = nil,
        layout: DashboardFunnelLayout = .vertical,
        stages: [DashboardFunnelStageResult]
    ) {
        self.from = from
        self.to = to
        self.step = step
        self.unit = unit
        self.layout = layout
        self.stages = stages
    }
}
