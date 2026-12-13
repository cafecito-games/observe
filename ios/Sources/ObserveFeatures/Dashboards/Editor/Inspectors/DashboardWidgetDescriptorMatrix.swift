// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

/// Canonical version-1 widget field identifiers used by the inspector descriptor matrix,
/// transition disclosures, and server validation finding navigation.
public enum DashboardWidgetField: String, Sendable, Hashable, CaseIterable {
    case title
    case span
    case project
    case range
    case query
    case formula
    case source
    case metric
    case whereFilters = "where"
    case groupBy = "group_by"
    case top
    case heatmapMode = "heatmap_mode"
    case timeZone = "time_zone"
    case weekStart = "week_start"
    case colourScale = "colour_scale"
    case aggregation = "agg"
    case aggregationOrder = "agg_order"
    case aggregations = "aggs"
    case step
    case unit
    case stackMode = "stack_mode"
    case histogramMode = "histogram_mode"
    case compare
    case compareOffset = "compare_offset"
    case compareDisplay = "compare_display"
    case trendPolarity = "trend_polarity"
    case target
    case sparkline
    case colourBy = "colour_by"
    case threshold
    case annotations
    case of
    case style
    case pieStyle = "pie_style"
    case showTotal = "show_total"
    case pieLabels = "pie_labels"
    case treemapLabels = "treemap_labels"
    case treemapColour = "treemap_colour"
    case orientation
    case barMode = "bar_mode"
    case categoryBy = "category_by"
    case seriesBy = "series_by"
    case stateMap = "state_map"
    case freshness
    case statusSort = "status_sort"
    case tileValues = "tile_values"
    case xQuery = "x_query"
    case yQuery = "y_query"
    case xLabel = "x_label"
    case yLabel = "y_label"
    case xUnit = "x_unit"
    case yUnit = "y_unit"
    case maxPoints = "max_points"
    case steps
    case funnelLayout = "funnel_layout"
    case mapScope = "map_scope"
    case regionDimension = "region_dimension"
    case ruleset
    case states
    case levels
    case search = "q"
    case status
    case level
    case orderBy = "order_by"
    case service
    case operation = "op"
    case name
    case minimumDurationMilliseconds = "min_ms"
    case release
    case environment = "env"
    case limit
    case columns
    case sort
    case markdown
    case mermaid
    case bindings

    private static let displayNames: [DashboardWidgetField: String] = [
        .title: "Title", .span: "Width", .project: "Project", .range: "Time Range",
        .query: "Named Query", .formula: "Formula", .source: "Data Source", .metric: "Metric",
        .whereFilters: "Where Filters", .groupBy: "Group By", .top: "Top N",
        .heatmapMode: "Heatmap Mode",
        .timeZone: "Time Zone", .weekStart: "Week Start", .colourScale: "Colour Scale",
        .aggregation: "Aggregation", .aggregationOrder: "Aggregation Order",
        .aggregations: "Quantiles", .step: "Bucket Step", .unit: "Unit",
        .stackMode: "Stack Mode", .histogramMode: "Display Mode",
        .compare: "Compare", .compareOffset: "Comparison Offset",
        .compareDisplay: "Change Display", .trendPolarity: "Favorable Direction",
        .target: "Goal Target", .sparkline: "Sparkline", .colourBy: "Colour Thresholds",
        .threshold: "Chart Threshold", .annotations: "Annotations", .of: "Budget / Target (of)", .style: "Style",
        .pieStyle: "Pie Style", .showTotal: "Show Center Total", .pieLabels: "Slice Labels",
        .treemapLabels: "Treemap Labels", .treemapColour: "Treemap Colour", .orientation: "Orientation",
        .barMode: "Bar Mode", .categoryBy: "Category Key", .seriesBy: "Series Key", .stateMap: "State Mappings",
        .steps: "Funnel Stages", .funnelLayout: "Funnel Layout",
        .freshness: "Freshness Window", .statusSort: "Tile Sort Order", .tileValues: "Show Tile Values",
        .xQuery: "X Query", .yQuery: "Y Query", .xLabel: "X Axis Label", .yLabel: "Y Axis Label",
        .xUnit: "X Axis Unit", .yUnit: "Y Axis Unit", .maxPoints: "Max Points",
        .mapScope: "Map Scope", .regionDimension: "Region Dimension",
        .ruleset: "Alert Ruleset", .states: "Alert States", .levels: "Log Levels", .search: "Search Query",
        .status: "Issue Status", .level: "Issue Level", .orderBy: "Sort Order", .service: "Service",
        .operation: "Operation", .name: "Transaction Name", .minimumDurationMilliseconds: "Minimum Duration (ms)",
        .release: "Release", .environment: "Environment", .limit: "Limit", .columns: "Columns",
        .sort: "Default Sort", .markdown: "Markdown", .mermaid: "Mermaid Source", .bindings: "Bindings",
    ]

    public var displayName: String {
        Self.displayNames[self] ?? rawValue
    }
}

/// Mutually exclusive data-input mode exposed by data-backed widget inspectors.
public enum DashboardWidgetInputMode: String, Sendable, Hashable, CaseIterable {
    case none
    case namedQuery = "named_query"
    case formula
    case inlineMetrics = "inline_metrics"
    case inlineLogs = "inline_logs"
    case pairedQueries = "paired_queries"

    public var displayName: String {
        switch self {
        case .none: return "Built-in"
        case .namedQuery: return "Named Query"
        case .formula: return "Formula"
        case .inlineMetrics: return "Inline Metric"
        case .inlineLogs: return "Inline Logs"
        case .pairedQueries: return "Paired Queries"
        }
    }
}

/// Restricts which named queries are offered in the named-query picker for a widget type.
public enum DashboardWidgetNamedQueryFilter: String, Sendable, Hashable {
    case any
    case metricsOnly = "metrics_only"
    case metricsWithoutAggOrStep = "metrics_without_agg_or_step"
    case logsOnly = "logs_only"

    public func accepts(_ query: DashboardNamedQueryDraft) -> Bool {
        let effectiveSource = query.source ?? .metrics
        switch self {
        case .any:
            return true
        case .metricsOnly:
            return effectiveSource == .metrics
        case .metricsWithoutAggOrStep:
            let hasStep = !(query.step?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            return effectiveSource == .metrics && query.aggregation == nil && !hasStep
        case .logsOnly:
            return effectiveSource == .logs
        }
    }
}

/// Restricts which aggregations are presented in the aggregation picker for a widget type.
public enum DashboardWidgetAggregationPolicy: String, Sendable, Hashable {
    case none
    case anyCanonical = "any_canonical"
    case additiveOnly = "additive_only"
    case quantilesListOnly = "quantiles_list_only"

    public var allowedSingleAggregations: [MetricAggregation] {
        switch self {
        case .none, .quantilesListOnly:
            return []
        case .anyCanonical:
            return DashboardInspectorValidation.canonicalMetricAggregations
        case .additiveOnly:
            return DashboardInspectorValidation.additiveAggregations
        }
    }
}

/// Internal declarative descriptor for one recognized version-1 ``DashboardWidgetType``,
/// mirroring `sdk/go/dashboard/validate_widget.go`.
internal struct DashboardWidgetDescriptor: Sendable, Hashable {
    let widgetType: DashboardWidgetType
    let displayName: String
    let systemImage: String
    let requiresDataSource: Bool
    let supportedInputModes: [DashboardWidgetInputMode]
    let namedQueryFilter: DashboardWidgetNamedQueryFilter
    let aggregationPolicy: DashboardWidgetAggregationPolicy
    let supportsAggregationOrder: Bool
    let scopeFields: Set<DashboardWidgetField>
    let staticAndOperationalFields: Set<DashboardWidgetField>
    let visualizationFields: Set<DashboardWidgetField>
    let requiredFields: Set<DashboardWidgetField>
    let supportsLogBucketStep: Bool

    /// Returns every known field permitted for `mode` and optional referenced named-query source.
    func allowedFields(
        for mode: DashboardWidgetInputMode,
        referencedQuerySource: DashboardQuerySource? = nil
    ) -> Set<DashboardWidgetField> {
        var allowed = scopeFields
        allowed.formUnion(staticAndOperationalFields)
        allowed.formUnion(visualizationFields)
        guard supportedInputModes.contains(mode) else {
            return allowed
        }
        addModeFields(mode, referencedQuerySource: referencedQuerySource, into: &allowed)
        return allowed
    }

    /// Union of every known field permitted in ANY supported input mode for this widget type.
    var allSupportedFields: Set<DashboardWidgetField> {
        var union = scopeFields.union(staticAndOperationalFields).union(visualizationFields)
        for mode in supportedInputModes {
            union.formUnion(allowedFields(for: mode, referencedQuerySource: .metrics))
            union.formUnion(allowedFields(for: mode, referencedQuerySource: .logs))
        }
        return union
    }

    private func addModeFields(
        _ mode: DashboardWidgetInputMode,
        referencedQuerySource: DashboardQuerySource?,
        into allowed: inout Set<DashboardWidgetField>
    ) {
        switch mode {
        case .none:
            break
        case .namedQuery:
            allowed.insert(.query)
            let resolvedSource = resolveNamedQuerySource(referencedQuerySource)
            addFieldsForResolvedSource(resolvedSource, isInline: false, into: &allowed)
        case .formula:
            allowed.insert(.formula)
            if aggregationPolicy == .anyCanonical { allowed.insert(.aggregation) }
            if supportsAggregationOrder { allowed.insert(.aggregationOrder) }
            allowed.insert(.step)
            allowed.insert(.top)
        case .inlineMetrics:
            allowed.insert(.source)
            allowed.insert(.metric)
            addFieldsForResolvedSource(.metrics, isInline: true, into: &allowed)
        case .inlineLogs:
            allowed.insert(.source)
            addFieldsForResolvedSource(.logs, isInline: true, into: &allowed)
        case .pairedQueries:
            allowed.insert(.xQuery)
            allowed.insert(.yQuery)
            allowed.insert(.whereFilters)
            allowed.insert(.step)
        }
    }

    private func resolveNamedQuerySource(
        _ referencedQuerySource: DashboardQuerySource?
    ) -> DashboardQuerySource {
        if namedQueryFilter == .logsOnly { return .logs }
        if namedQueryFilter == .metricsOnly || namedQueryFilter == .metricsWithoutAggOrStep { return .metrics }
        return referencedQuerySource ?? .metrics
    }

    private func addFieldsForResolvedSource(
        _ source: DashboardQuerySource,
        isInline: Bool,
        into allowed: inout Set<DashboardWidgetField>
    ) {
        switch source {
        case .metrics:
            allowed.insert(.whereFilters)
            if widgetType != .calendarHeatmap {
                allowed.formUnion([.groupBy, .top])
            }
            if widgetType != .histogram && widgetType != .boxPlot && widgetType != .calendarHeatmap {
                allowed.insert(.step)
            }
            if aggregationPolicy == .anyCanonical || aggregationPolicy == .additiveOnly {
                allowed.insert(.aggregation)
            } else if aggregationPolicy == .quantilesListOnly {
                allowed.insert(.aggregations)
            }
        case .logs:
            allowed.formUnion([.whereFilters, .search, .levels])
            if widgetType != .calendarHeatmap { allowed.insert(.limit) }
            if widgetType == .bar || widgetType == .treemap {
                allowed.insert(.groupBy)
                allowed.insert(.top)
            }
            if supportsLogBucketStep { allowed.insert(.step) }
            if isInline { allowed.insert(.source) }
        }
    }
}

/// Authoritative internal Swift descriptor matrix covering all 23 version-1 widget types.
internal enum DashboardWidgetDescriptorMatrix: Sendable {
    static let allDescriptors: [DashboardWidgetDescriptor] =
        metricDescriptors + operationalAndLogDescriptors

    private static let descriptorByType: [DashboardWidgetType: DashboardWidgetDescriptor] = Dictionary(
        uniqueKeysWithValues: allDescriptors.map { ($0.widgetType, $0) }
    )

    static func descriptor(for type: DashboardWidgetType) -> DashboardWidgetDescriptor {
        guard let matched = descriptorByType[type] else {
            return makeNoteDescriptor()
        }
        return matched
    }

    /// Creates the smallest editable configuration for a palette-created widget of `type`.
    static func makeStarterWidget(
        type: DashboardWidgetType,
        span: Int? = nil
    ) -> DashboardWidgetDraft {
        if type == .note {
            return DashboardWidgetDraft.makeKnown(
                type: .note, span: span, markdown: DashboardEditSession.starterNoteMarkdown)
        }
        if type == .diagram {
            return DashboardWidgetDraft.makeKnown(
                type: .diagram, span: span, mermaid: DashboardWidgetSeedFactory.defaultDiagramMermaid
            )
        }
        return DashboardWidgetDraft.makeKnown(type: type, span: span)
    }

    /// Supported data-input modes for `widget`, honoring `heatmap_mode: distribution`.
    static func supportedInputModes(for widget: DashboardWidgetDraft) -> [DashboardWidgetInputMode] {
        guard let widgetType = widget.kind.knownType else { return [.none] }
        if widgetType == .heatmap && widget.effectiveHeatmapMode == .distribution {
            return [.namedQuery, .inlineMetrics]
        }
        return descriptor(for: widgetType).supportedInputModes
    }

    /// Mode-aware allowed known fields for `widget`, omitting group-only options on distribution heatmaps.
    static func allowedFields(
        for widget: DashboardWidgetDraft,
        inputMode: DashboardWidgetInputMode,
        referencedQuerySource: DashboardQuerySource? = nil
    ) -> Set<DashboardWidgetField> {
        guard let widgetType = widget.kind.knownType else { return [] }
        let descriptor = self.descriptor(for: widgetType)
        if widgetType == .heatmap && widget.effectiveHeatmapMode == .distribution {
            var allowed: Set<DashboardWidgetField> = [
                .title, .span, .project, .range, .heatmapMode,
                .whereFilters, .groupBy, .top, .step, .unit,
            ]
            switch inputMode {
            case .namedQuery:
                allowed.insert(.query)
            case .inlineMetrics:
                allowed.insert(.source)
                allowed.insert(.metric)
            case .none, .formula, .inlineLogs, .pairedQueries:
                break
            }
            return allowed
        }
        return descriptor.allowedFields(for: inputMode, referencedQuerySource: referencedQuerySource)
    }

    /// Determines the active data-input mode represented by `widget`.
    static func activeInputMode(for widget: DashboardWidgetDraft) -> DashboardWidgetInputMode {
        guard let widgetType = widget.kind.knownType else { return .none }
        let modes = supportedInputModes(for: widget)
        guard modes != [.none] else { return .none }
        if modes.contains(.pairedQueries) { return .pairedQueries }
        if let query = widget.query, !query.isEmpty { return .namedQuery }
        if let formula = widget.formula, !formula.isEmpty {
            return modes.contains(.formula) ? .formula : (modes.first ?? .none)
        }
        if widget.source == .logs {
            return modes.contains(.inlineLogs) ? .inlineLogs : (modes.first ?? .none)
        }
        if widget.source == .metrics || (widget.metric?.isEmpty == false) { return .inlineMetrics }
        return modes.first ?? .none
    }

    /// Reports whether `widget` is awaiting a query, formula, or inline source before preview.
    static func needsDataSource(_ widget: DashboardWidgetDraft) -> Bool {
        guard let widgetType = widget.kind.knownType else { return false }
        if widgetType == .table {
            return widget.columns.isEmpty
        }
        let descriptor = self.descriptor(for: widgetType)
        guard descriptor.requiresDataSource else { return false }
        if widgetType == .scatter {
            let hasXQuery = !(widget.xQuery?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            let hasYQuery = !(widget.yQuery?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
            return !(hasXQuery && hasYQuery)
        }
        let modes = supportedInputModes(for: widget)
        let hasQuery = !(widget.query?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasFormula = !(widget.formula?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasMetric = !(widget.metric?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        let hasInlineLogs = widget.source == .logs && modes.contains(.inlineLogs)
        return !(hasQuery || hasFormula || hasMetric || hasInlineLogs)
    }
}
