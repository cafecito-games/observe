// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Execution metadata for one live metric or formula binding inside a `diagram` widget.
public struct DashboardDiagramBindingExecution: Sendable, Hashable {
    public let bindingIndex: Int
    public let target: String
    public let label: String?
    public let queryName: String?
    public let formulaExpression: String?
    public let primaryRequest: DashboardRequestKey
    public let formulaTarget: DashboardFormulaTarget?
    public let unit: String?
    public let colourThresholds: DashboardColourThresholds?
    public let aggregation: MetricAggregation
    public let logBucketStep: TimeInterval?
    public let resolvedProject: String?
    public let resolvedWindow: DashboardAbsoluteWindow?
    public let resolvedWhere: [DashboardCanonicalFilter]
    public let resolvedStep: TimeInterval?

    public init(
        bindingIndex: Int,
        target: String,
        label: String? = nil,
        queryName: String? = nil,
        formulaExpression: String? = nil,
        primaryRequest: DashboardRequestKey,
        formulaTarget: DashboardFormulaTarget? = nil,
        unit: String? = nil,
        colourThresholds: DashboardColourThresholds? = nil,
        aggregation: MetricAggregation = .avg,
        logBucketStep: TimeInterval? = nil,
        resolvedProject: String? = nil,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        resolvedWhere: [DashboardCanonicalFilter] = [],
        resolvedStep: TimeInterval? = nil
    ) {
        self.bindingIndex = bindingIndex
        self.target = target
        self.label = label
        self.queryName = queryName
        self.formulaExpression = formulaExpression
        self.primaryRequest = primaryRequest
        self.formulaTarget = formulaTarget
        self.unit = unit
        self.colourThresholds = colourThresholds
        self.aggregation = aggregation
        self.logBucketStep = logBucketStep
        self.resolvedProject = resolvedProject
        self.resolvedWindow = resolvedWindow
        self.resolvedWhere = resolvedWhere
        self.resolvedStep = resolvedStep
    }

    internal func remapping(
        primaryRequest: DashboardRequestKey,
        formulaTarget: DashboardFormulaTarget?
    ) -> DashboardDiagramBindingExecution {
        DashboardDiagramBindingExecution(
            bindingIndex: bindingIndex,
            target: target,
            label: label,
            queryName: queryName,
            formulaExpression: formulaExpression,
            primaryRequest: primaryRequest,
            formulaTarget: formulaTarget,
            unit: unit,
            colourThresholds: colourThresholds,
            aggregation: aggregation,
            logBucketStep: logBucketStep,
            resolvedProject: resolvedProject,
            resolvedWindow: resolvedWindow,
            resolvedWhere: resolvedWhere,
            resolvedStep: resolvedStep
        )
    }
}
