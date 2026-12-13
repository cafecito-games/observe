// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import ObserveUI

/// Live runtime resolution state for one binding attached to a Mermaid diagram target.
public enum DashboardDiagramBindingStatus: Sendable, Equatable {
    case loading
    case value(
        Double,
        formatted: String,
        severity: ObserveSeverity,
        isStale: Bool,
        lastSucceededAt: Date?
    )
    case missing(isStale: Bool)
    case ambiguous(seriesCount: Int, reason: String)
    case failed(ObserveError)

    public var lastSucceededAt: Date? {
        if case .value(_, _, _, _, let date) = self { return date }
        return nil
    }
}

/// Resolved live reading for one binding inside a `diagram` widget.
public struct DashboardDiagramBindingReading: Sendable, Equatable, Identifiable {
    public var id: Int { bindingIndex }

    public let bindingIndex: Int
    public let target: String
    public let label: String?
    public let queryName: String?
    public let formulaExpression: String?
    public let unit: String?
    public let status: DashboardDiagramBindingStatus
    public let refreshError: ObserveError?
    public let primaryRequest: DashboardRequestKey
    public let resolvedProject: String?
    public let resolvedWindow: DashboardAbsoluteWindow?
    public let resolvedWhere: [DashboardCanonicalFilter]
    public let resolvedStep: TimeInterval?
    public let aggregation: MetricAggregation

    public init(
        bindingIndex: Int,
        target: String,
        label: String? = nil,
        queryName: String? = nil,
        formulaExpression: String? = nil,
        unit: String? = nil,
        status: DashboardDiagramBindingStatus,
        refreshError: ObserveError? = nil,
        primaryRequest: DashboardRequestKey,
        resolvedProject: String? = nil,
        resolvedWindow: DashboardAbsoluteWindow? = nil,
        resolvedWhere: [DashboardCanonicalFilter] = [],
        resolvedStep: TimeInterval? = nil,
        aggregation: MetricAggregation = .avg
    ) {
        self.bindingIndex = bindingIndex
        self.target = target
        self.label = label
        self.queryName = queryName
        self.formulaExpression = formulaExpression
        self.unit = unit
        self.status = status
        self.refreshError = refreshError
        self.primaryRequest = primaryRequest
        self.resolvedProject = resolvedProject
        self.resolvedWindow = resolvedWindow
        self.resolvedWhere = resolvedWhere
        self.resolvedStep = resolvedStep
        self.aggregation = aggregation
    }
}

/// Aggregated runtime readings for all live bindings attached to a `diagram` widget.
public struct DashboardDiagramData: Sendable, Equatable {
    public let readings: [DashboardDiagramBindingReading]

    public init(readings: [DashboardDiagramBindingReading]) {
        self.readings = readings
    }
}
