// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Resolution outcome for one declared dashboard template variable.
public enum DashboardVariableStatus: Sendable, Hashable {
    /// Variable resolved to a valid value within its candidate set.
    case resolved(String)
    /// No valid candidate exists; dependent widgets fail closed without broadening queries.
    case unresolved
    /// Variable declaration itself is malformed (for example, duplicate name or empty values).
    case invalid(reason: String)
}

/// Compiled metadata and selection state for a single declared ``DashboardVariable``.
public struct DashboardResolvedVariable: Sendable, Hashable, Identifiable {
    public var id: String {
        name
    }

    public let name: String
    public let source: DashboardVariableSource?
    public let candidates: [String]
    public let defaultValue: String?
    public let status: DashboardVariableStatus

    /// Selected value when ``status`` is `.resolved`, otherwise `nil`.
    public var selectedValue: String? {
        if case .resolved(let value) = status {
            return value
        }
        return nil
    }

    /// Indicates whether a valid candidate value is currently selected.
    public var isResolved: Bool {
        selectedValue != nil
    }

    public init(
        name: String,
        source: DashboardVariableSource?,
        candidates: [String],
        defaultValue: String?,
        status: DashboardVariableStatus
    ) {
        self.name = name
        self.source = source
        self.candidates = candidates
        self.defaultValue = defaultValue
        self.status = status
    }
}

/// Server capability required to execute a feature-gated dashboard widget.
public enum DashboardServerSupportFeature: String, Sendable, Hashable, CaseIterable {
    case formula
    case histogram
    case distributionHeatmap
    case serviceGraph
}

/// Explicit non-error placeholder reason emitted for unsupported widget types or Stage 2 features.
public enum DashboardPlaceholderReason: Sendable, Hashable {
    /// Widget relies on Stage 2 server endpoints (`POST /v1/metrics/batch` or `GET /v1/metrics/distribution`).
    case serverSupportRequired(DashboardServerSupportFeature)
    /// Forward-compatible opaque widget type preserved losslessly by ``DashboardDecoder``.
    case unsupportedWidgetType(String)
}

/// Fail-closed planning error scoped to one widget (or board-level range/refresh metadata).
public enum DashboardPlanningError: Error, LocalizedError, Sendable, Hashable {
    case invalidDuration(field: String, rawValue: String)
    case invalidTimeRange(reason: String)
    case missingNamedQuery(name: String)
    case namedQueryIsFormula(name: String)
    case invalidDataSource(reason: String)
    case invalidFormula(reason: String)
    case invalidAggregation(reason: String)
    case invalidFilter(reason: String)
    case invalidGroupBy(reason: String)
    case invalidNumericField(field: String, reason: String)
    case invalidWidgetConfiguration(reason: String)
    case undeclaredVariables([String])
    case unresolvedVariables([String])
    case logStreamLimitExceeded(maximum: Int)

    public var errorDescription: String? {
        switch self {
        case .invalidDuration(let field, let rawValue):
            return "Invalid positive duration '\(rawValue)' for '\(field)'."
        case .invalidTimeRange(let reason):
            return "Invalid time range: \(reason)."
        case .missingNamedQuery(let name):
            return "References undeclared query '\(name)'."
        case .namedQueryIsFormula(let name):
            return "'\(name)' is a formula, not a query; reference it with formula instead."
        case .invalidDataSource(let reason):
            return "Invalid widget data source: \(reason)."
        case .invalidFormula(let reason):
            return "Invalid formula: \(reason)."
        case .invalidAggregation(let reason):
            return "Invalid metric aggregation: \(reason)."
        case .invalidFilter(let reason):
            return "Invalid filter: \(reason)."
        case .invalidGroupBy(let reason):
            return "Invalid group_by configuration: \(reason)."
        case .invalidNumericField(let field, let reason):
            return "Invalid '\(field)': \(reason)."
        case .invalidWidgetConfiguration(let reason):
            return "Invalid widget configuration: \(reason)."
        case .undeclaredVariables(let names):
            let formatted = names.map { "$\($0)" }.joined(separator: ", ")
            return "References undeclared variable(s): \(formatted)."
        case .unresolvedVariables(let names):
            let formatted = names.map { "$\($0)" }.joined(separator: ", ")
            return "Required variable(s) have no available values: \(formatted)."
        case .logStreamLimitExceeded(let maximum):
            return "Exceeds maximum of \(maximum) live log_stream widgets per dashboard."
        }
    }
}

/// Compiled annotation log query attached to a `timeseries` widget execution.
public struct DashboardAnnotationExecution: Sendable, Hashable {
    public let queryName: String
    public let kind: DashboardAnnotationKind
    public let label: String?
    public let labelField: String?
    public let request: CanonicalLogRequest

    /// Display category label for legend and unavailable status pills.
    public var displayCategoryLabel: String {
        if let label {
            let trimmed = label.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                return trimmed
            }
        }
        return kind.defaultCategoryLabel
    }

    public init(
        queryName: String,
        kind: DashboardAnnotationKind,
        label: String? = nil,
        labelField: String? = nil,
        request: CanonicalLogRequest
    ) {
        self.queryName = queryName
        self.kind = kind
        self.label = label
        self.labelField = labelField
        self.request = request
    }
}

/// Execution dependencies and local projection parameters for an executable widget.
public struct DashboardWidgetExecution: Sendable, Hashable {
    /// Primary canonical request key that feeds this widget.
    public let primaryRequest: DashboardRequestKey
    /// Optional previous-window or shifted historical canonical request key for `compare`.
    public let previousWindowRequest: DashboardRequestKey?
    /// Resolved backward shift in seconds for historical baseline overlays on `timeseries` widgets.
    public let comparisonOffset: TimeInterval?
    /// When `true`, baseline fetch failures degrade to primary-only data with a warning rather than failing the widget.
    public let allowsBaselineDegradation: Bool
    /// Optional paired secondary canonical request key for `scatter` widgets (`y_query`).
    public let pairedSecondaryRequest: DashboardRequestKey?
    /// Optional local alert projection filter (`alert_status` and `alert_list`).
    public let alertFilter: DashboardAlertFilter?
    /// Optional local sort and post-sort limit projection for `issue_list` widgets.
    public let issueProjection: DashboardIssueProjection?
    /// Resolved bucket step in seconds for log-backed time-series/volume widgets.
    public let logBucketStep: TimeInterval?
    /// Formula result target and metadata when ``primaryRequest`` is `.metricBatch`.
    public let formulaTarget: DashboardFormulaTarget?
    /// Funnel stage targets and metadata when ``primaryRequest`` is `.metricBatch` for a `funnel` widget.
    public let funnelTarget: DashboardFunnelTarget?
    /// Ordered live telemetry bindings for `diagram` widgets (empty for all other widget types).
    public let diagramBindings: [DashboardDiagramBindingExecution]
    /// Multi-column table execution plan for `table` widgets.
    public let tablePlan: DashboardTableExecutionPlan?
    /// Optional bounded event annotation overlays attached to `timeseries` widgets.
    public let annotations: [DashboardAnnotationExecution]

    /// Effective local sort order for `issue_list` widgets, if applicable.
    public var issueOrderBy: DashboardIssueOrderBy? {
        issueProjection?.orderBy
    }

    /// Ordered unique canonical request keys required by this widget.
    public var requestKeys: [DashboardRequestKey] {
        if !diagramBindings.isEmpty {
            var seen: Set<DashboardRequestKey> = []
            var ordered: [DashboardRequestKey] = []
            ordered.reserveCapacity(diagramBindings.count)
            for binding in diagramBindings where seen.insert(binding.primaryRequest).inserted {
                ordered.append(binding.primaryRequest)
            }
            return ordered
        }
        if let tablePlan {
            var seen: Set<DashboardRequestKey> = []
            var ordered: [DashboardRequestKey] = []
            ordered.reserveCapacity(tablePlan.columns.count)
            for column in tablePlan.columns where seen.insert(column.requestKey).inserted {
                ordered.append(column.requestKey)
            }
            return ordered
        }
        var keys: [DashboardRequestKey] = [primaryRequest]
        if let previousWindowRequest, !keys.contains(previousWindowRequest) {
            keys.append(previousWindowRequest)
        }
        if let pairedSecondaryRequest, !keys.contains(pairedSecondaryRequest) {
            keys.append(pairedSecondaryRequest)
        }
        for annotation in annotations {
            let key = DashboardRequestKey.log(annotation.request)
            if !keys.contains(key) {
                keys.append(key)
            }
        }
        return keys
    }

    public init(
        primaryRequest: DashboardRequestKey,
        previousWindowRequest: DashboardRequestKey? = nil,
        comparisonOffset: TimeInterval? = nil,
        allowsBaselineDegradation: Bool = false,
        pairedSecondaryRequest: DashboardRequestKey? = nil,
        alertFilter: DashboardAlertFilter? = nil,
        issueProjection: DashboardIssueProjection? = nil,
        logBucketStep: TimeInterval? = nil,
        formulaTarget: DashboardFormulaTarget? = nil,
        funnelTarget: DashboardFunnelTarget? = nil,
        diagramBindings: [DashboardDiagramBindingExecution] = [],
        tablePlan: DashboardTableExecutionPlan? = nil,
        annotations: [DashboardAnnotationExecution] = []
    ) {
        self.primaryRequest = primaryRequest
        self.previousWindowRequest = previousWindowRequest
        self.comparisonOffset = comparisonOffset
        self.allowsBaselineDegradation = allowsBaselineDegradation
        self.pairedSecondaryRequest = pairedSecondaryRequest
        self.alertFilter = alertFilter
        self.issueProjection = issueProjection
        self.logBucketStep = logBucketStep
        self.formulaTarget = formulaTarget
        self.funnelTarget = funnelTarget
        self.diagramBindings = diagramBindings
        self.tablePlan = tablePlan
        self.annotations = annotations
    }
}

/// Compiled execution state of a single widget inside a ``DashboardQueryPlan``.
public enum DashboardWidgetPlanState: Sendable, Hashable {
    /// Owning section is collapsed; excluded before request construction with zero dependencies.
    case collapsed
    /// Valid static widget that requires no telemetry requests (for example, `note`).
    case noRequest
    /// Executable widget backed by one or more canonical requests in the enclosing plan.
    case executable(DashboardWidgetExecution)
    /// Explicit placeholder for Stage 2 server features or unknown future widget types.
    case placeholder(DashboardPlaceholderReason)
    /// Per-widget fail-closed planning error; valid siblings remain executable.
    case failed(DashboardPlanningError)
}

/// Compiled plan entry for one widget identified by its positional ``DashboardWidgetPosition``.
public struct DashboardWidgetPlan: Sendable, Hashable, Identifiable {
    public var id: DashboardWidgetPosition {
        position
    }

    public let position: DashboardWidgetPosition
    public let kind: DashboardWidgetKind
    public let state: DashboardWidgetPlanState

    /// Canonical request keys required by this widget (empty unless ``state`` is `.executable`).
    public var requestKeys: [DashboardRequestKey] {
        if case .executable(let execution) = state {
            return execution.requestKeys
        }
        return []
    }

    public init(
        position: DashboardWidgetPosition,
        kind: DashboardWidgetKind,
        state: DashboardWidgetPlanState
    ) {
        self.position = position
        self.kind = kind
        self.state = state
    }
}

/// Compiled plan summary for one dashboard section in document order.
public struct DashboardSectionPlan: Sendable, Hashable, Identifiable {
    public var id: String {
        sectionID
    }

    public let sectionID: String
    public let isExpanded: Bool
    public let widgets: [DashboardWidgetPlan]

    public init(
        sectionID: String,
        isExpanded: Bool,
        widgets: [DashboardWidgetPlan]
    ) {
        self.sectionID = sectionID
        self.isExpanded = isExpanded
        self.widgets = widgets
    }
}

/// Complete, deterministic, side-effect-free execution plan compiled from a ``DashboardDocument``,
/// ``DashboardViewerState``, ``DashboardMetricDiscovery``, and one injected compile clock timestamp.
public struct DashboardQueryPlan: Sendable, Hashable {
    public let dashboardID: String
    public let compiledAt: Date
    public let resolvedRange: TimeRange?
    public let resolvedBoardWindow: DashboardAbsoluteWindow?
    public let rangeError: DashboardPlanningError?
    public let refreshInterval: TimeInterval?
    public let refreshError: DashboardPlanningError?
    public let variables: [DashboardResolvedVariable]
    public let selectedVariables: [String: String]
    public let expandedSectionIDs: Set<String>
    public let sections: [DashboardSectionPlan]
    /// Deduplicated canonical requests required by visible executable widgets, in deterministic first-seen order.
    public let requests: [DashboardRequestKey]
    /// Reverse index mapping each canonical request key to the ordered widget positions depending on it.
    public let dependentsByRequest: [DashboardRequestKey: [DashboardWidgetPosition]]

    /// Deduplicated unary (non-streaming) requests in deterministic first-seen order.
    public var unaryRequests: [DashboardRequestKey] {
        requests.filter { !$0.isStream }
    }

    /// Deduplicated live streaming (`log_stream`) requests in deterministic first-seen order.
    public var streamRequests: [DashboardRequestKey] {
        requests.filter(\.isStream)
    }

    /// All widget plans across every section in document order.
    public var allWidgets: [DashboardWidgetPlan] {
        sections.flatMap(\.widgets)
    }

    /// Lookup map of widget plans keyed by positional identity.
    public var widgetsByPosition: [DashboardWidgetPosition: DashboardWidgetPlan] {
        var result: [DashboardWidgetPosition: DashboardWidgetPlan] = [:]
        for section in sections {
            for widget in section.widgets {
                result[widget.position] = widget
            }
        }
        return result
    }

    /// Returns the compiled plan for the widget at `position`, if present.
    public func widgetPlan(at position: DashboardWidgetPosition) -> DashboardWidgetPlan? {
        for section in sections where section.sectionID == position.sectionID {
            return section.widgets.first { $0.position == position }
        }
        return nil
    }

    public init(
        dashboardID: String,
        compiledAt: Date,
        resolvedRange: TimeRange?,
        resolvedBoardWindow: DashboardAbsoluteWindow?,
        rangeError: DashboardPlanningError?,
        refreshInterval: TimeInterval?,
        refreshError: DashboardPlanningError?,
        variables: [DashboardResolvedVariable],
        selectedVariables: [String: String],
        expandedSectionIDs: Set<String>,
        sections: [DashboardSectionPlan],
        requests: [DashboardRequestKey],
        dependentsByRequest: [DashboardRequestKey: [DashboardWidgetPosition]]
    ) {
        self.dashboardID = dashboardID
        self.compiledAt = compiledAt
        self.resolvedRange = resolvedRange
        self.resolvedBoardWindow = resolvedBoardWindow
        self.rangeError = rangeError
        self.refreshInterval = refreshInterval
        self.refreshError = refreshError
        self.variables = variables
        self.selectedVariables = selectedVariables
        self.expandedSectionIDs = expandedSectionIDs
        self.sections = sections
        self.requests = requests
        self.dependentsByRequest = dependentsByRequest
    }
}
